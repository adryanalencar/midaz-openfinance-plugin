package in

import (
	"crypto/subtle"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/shopspring/decimal"
)

type InternalHandler struct {
	storageRepo domain.StorageRepository
	token       string
}

// WithToken sets the shared secret required on every /v1/internal/* request.
// Without a token the internal routes reject all calls (fail closed).
func (h *InternalHandler) WithToken(token string) *InternalHandler {
	h.token = token
	return h
}

// RequireToken authenticates internal callers with "Authorization: Bearer <token>"
// (or "X-Internal-Token"), compared in constant time.
func (h *InternalHandler) RequireToken(c *fiber.Ctx) error {
	got := strings.TrimSpace(c.Get("X-Internal-Token"))
	if got == "" {
		auth := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			got = strings.TrimSpace(auth[7:])
		}
	}
	if h.token == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) != 1 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	return c.Next()
}

func NewInternalHandler(storageRepo domain.StorageRepository) *InternalHandler {
	return &InternalHandler{
		storageRepo: storageRepo,
	}
}

type MarkProcessedRequest struct {
	BankTransactionID    string          `json:"bankTransactionId"`
	MidazTransactionCode string          `json:"midazTransactionCode"`
	ConnectionID         string          `json:"connectionId,omitempty"`
	Amount               decimal.Decimal `json:"amount,omitempty"`
	CreditDebit          string          `json:"creditDebit,omitempty"`
	Status               string          `json:"status"` // "SETTLED_VIA_RECEIVABLES"
}

// MarkProcessed records a bank statement transaction as already reconciled and settled by the receivables plugin.
func (h *InternalHandler) MarkProcessed(c *fiber.Ctx) error {
	var req MarkProcessedRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid request body",
		})
	}

	if req.BankTransactionID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "bankTransactionId is required",
		})
	}

	if h.storageRepo == nil {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status": "acknowledged",
		})
	}

	// Idempotently record into processed_transactions
	if err := h.storageRepo.RecordProcessedTransaction(c.Context(), &domain.ProcessedTransaction{
		ConnectionID:         req.ConnectionID,
		BankTransactionID:    req.BankTransactionID,
		MidazTransactionCode: req.MidazTransactionCode,
		Amount:               req.Amount,
		CreditDebit:          req.CreditDebit,
		Status:               req.Status,
		SyncedAt:             time.Now().UTC(),
	}); err != nil {
		// Must not answer "recorded": the caller relies on this to know the deposit won't be posted again.
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":             "failed to record processed transaction: " + err.Error(),
			"bankTransactionId": req.BankTransactionID,
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status":            "recorded",
		"bankTransactionId": req.BankTransactionID,
	})
}
