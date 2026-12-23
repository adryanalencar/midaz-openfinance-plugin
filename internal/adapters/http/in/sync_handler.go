package in

import (
	"context"
	"errors"
	"time"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// SyncHandler handles manual sync triggers and status queries.
type SyncHandler struct {
	syncCmd *command.SyncTransactionsUseCase
	statusQ *query.GetSyncStatusUseCase
	logger  libLog.Logger
}

// NewSyncHandler creates a new SyncHandler.
func NewSyncHandler(syncCmd *command.SyncTransactionsUseCase, statusQ *query.GetSyncStatusUseCase) *SyncHandler {
	return &SyncHandler{
		syncCmd: syncCmd,
		statusQ: statusQ,
		logger:  &libLog.NoneLogger{},
	}
}

// WithLogger sets the logger used to record background sync failures.
func (h *SyncHandler) WithLogger(logger libLog.Logger) *SyncHandler {
	if logger != nil {
		h.logger = logger
	}
	return h
}

// parseOptionalDate parses a YYYY-MM-DD date; an empty string yields the zero time.
func parseOptionalDate(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", raw)
}

// TriggerSyncRequest represents the body of a manual sync trigger.
type TriggerSyncRequest struct {
	BankAccountID           string `json:"bank_account_id"`
	TargetMidazAccountAlias string `json:"target_midaz_account_alias"`
	FromDate                string `json:"from_date,omitempty"`
	ToDate                  string `json:"to_date,omitempty"`
}

// TriggerSync accepts manual sync trigger requests.
func (h *SyncHandler) TriggerSync(c *fiber.Ctx) error {
	var req TriggerSyncRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid request body",
		})
	}

	// The posting target is always the one stored in the connection, so a company does not inform it.
	company := callerCompany(c)
	if req.BankAccountID == "" || (company == "" && req.TargetMidazAccountAlias == "") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "bank_account_id and target_midaz_account_alias are required",
		})
	}

	fromDate, err := parseOptionalDate(req.FromDate)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "from_date must be in YYYY-MM-DD format",
		})
	}
	toDate, err := parseOptionalDate(req.ToDate)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "to_date must be in YYYY-MM-DD format",
		})
	}

	if company != "" {
		if h.syncCmd == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "sync is not available"})
		}
		err := h.syncCmd.CheckAccess(c.Context(), company, req.BankAccountID)
		if errors.Is(err, command.ErrSyncConnectionNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
		}
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}

	input := command.SyncTransactionsInput{
		CompanyID:               company,
		BankAccountID:           req.BankAccountID,
		TargetMidazAccountAlias: req.TargetMidazAccountAlias,
		FromDate:                fromDate,
		ToDate:                  toDate,
	}

	// Trigger execution (can be run in background worker goroutine or synchronously)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if h.syncCmd != nil {
			if _, err := h.syncCmd.Execute(ctx, input); err != nil {
				h.logger.Errorf("Manual sync for bank account %s failed: %v", input.BankAccountID, err)
			}
		}
	}()

	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
		"status":  "queued",
		"message": "Synchronization triggered successfully",
	})
}

// GetStatus returns the current sync status and metrics.
func (h *SyncHandler) GetStatus(c *fiber.Ctx) error {
	status, err := h.statusQ.Execute(c.Context(), callerCompany(c))
	if errors.Is(err, query.ErrStorageUnavailable) {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		// Don't mask the failure with placeholder metrics.
		h.logger.Errorf("Failed to compute sync status: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "failed to compute sync status: " + err.Error(),
		})
	}
	return c.Status(fiber.StatusOK).JSON(status)
}
