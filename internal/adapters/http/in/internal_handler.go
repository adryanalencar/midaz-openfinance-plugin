package in

import (
	"errors"
	"strconv"
	"strings"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// InternalHandler exposes the bank lines held for reconciliation and the endpoints the external
// Arcv reconciler uses to resolve them. Routes under /v1/internal are token protected.
type InternalHandler struct {
	storage  command.HeldStorage
	resolver *command.ResolveHeldTransactionUseCase
}

// NewInternalHandler builds the handler. storage may be nil when the database is unavailable.
func NewInternalHandler(storage command.HeldStorage, resolver *command.ResolveHeldTransactionUseCase) *InternalHandler {
	return &InternalHandler{storage: storage, resolver: resolver}
}

func (h *InternalHandler) unavailable(c *fiber.Ctx) error {
	return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
		"error": "storage is not available",
	})
}

// ListAwaitingReconciliation lists credits held (not posted to Midaz) until the reconciler decides.
// Query params: connectionId, limit, offset.
func (h *InternalHandler) ListAwaitingReconciliation(c *fiber.Ctx) error {
	if h.storage == nil {
		return h.unavailable(c)
	}

	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))

	items, err := h.storage.ListAwaitingReconciliation(c.Context(), domain.HeldTransactionFilter{
		CompanyID:    callerCompany(c),
		ConnectionID: strings.TrimSpace(c.Query("connectionId")),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"items": items,
		"count": len(items),
	})
}

// connectionView is what the reconciler needs to know about a bank connection. Consent and tokens
// are deliberately left out.
type connectionView struct {
	ID                               string `json:"id"`
	CompanyID                        string `json:"companyId,omitempty"`
	BankCompe                        string `json:"bankCompe"`
	Status                           string `json:"status"`
	MidazAccountAlias                string `json:"midazAccountAlias"`
	MotherAccountAlias               string `json:"motherAccountAlias,omitempty"`
	ReconciliationEnabled            bool   `json:"reconciliationEnabled"`
	ReconciliationReceivablesAccount string `json:"reconciliationReceivablesAccount,omitempty"`
}

// GetConnection returns the ledger side of a bank connection, whatever its status: a deposit held
// before the consent expired still has to be resolved.
func (h *InternalHandler) GetConnection(c *fiber.Ctx) error {
	if h.storage == nil {
		return h.unavailable(c)
	}

	conn, err := h.storage.FindConnectionByID(c.Context(), c.Params("connectionId"))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if conn == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "bank connection not found"})
	}

	return c.Status(fiber.StatusOK).JSON(connectionView{
		ID:                               conn.ID,
		CompanyID:                        conn.CompanyID,
		BankCompe:                        conn.BankCompe,
		Status:                           conn.Status,
		MidazAccountAlias:                conn.MidazAccountAlias,
		MotherAccountAlias:               conn.MotherAccountAlias,
		ReconciliationEnabled:            conn.ReconciliationEnabled,
		ReconciliationReceivablesAccount: conn.ReconciliationReceivablesAccount,
	})
}

// PostHeldRequest: sourceAccountAlias is the Midaz account the deposit comes from. Omit it to use
// @external/BRL (deposit not related to receivables).
type PostHeldRequest struct {
	SourceAccountAlias string `json:"sourceAccountAlias,omitempty"`
}

// PostHeld posts a held bank line to Midaz with the source decided by the reconciler.
func (h *InternalHandler) PostHeld(c *fiber.Ctx) error {
	if h.resolver == nil {
		return h.unavailable(c)
	}

	var req PostHeldRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
		}
	}

	tx, err := h.resolver.PostHeld(c.Context(), command.PostHeldInput{
		BankTransactionID:  c.Params("bankTransactionId"),
		SourceAccountAlias: req.SourceAccountAlias,
	})
	if err != nil {
		return resolveError(c, err, tx)
	}

	return c.Status(fiber.StatusOK).JSON(tx)
}

type MarkProcessedRequest struct {
	BankTransactionID    string `json:"bankTransactionId"`
	MidazTransactionCode string `json:"midazTransactionCode"`
	ConnectionID         string `json:"connectionId,omitempty"`
	Status               string `json:"status"` // defaults to "SETTLED_VIA_RECEIVABLES"
}

// MarkProcessed records that a held bank line was already posted in Midaz by another component
// (e.g. the receivables plugin settlement, whose source is the receivables account).
func (h *InternalHandler) MarkProcessed(c *fiber.Ctx) error {
	var req MarkProcessedRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}

	if req.BankTransactionID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "bankTransactionId is required"})
	}
	if req.MidazTransactionCode == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "midazTransactionCode is required"})
	}

	if h.resolver == nil {
		return h.unavailable(c)
	}

	tx, err := h.resolver.MarkSettled(c.Context(), command.MarkSettledInput{
		BankTransactionID:    req.BankTransactionID,
		MidazTransactionCode: req.MidazTransactionCode,
		ConnectionID:         req.ConnectionID,
		Status:               req.Status,
	})
	if err != nil {
		return resolveError(c, err, tx)
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status":            "recorded",
		"bankTransactionId": req.BankTransactionID,
		"transaction":       tx,
	})
}

func resolveError(c *fiber.Ctx, err error, tx *domain.ProcessedTransaction) error {
	switch {
	case errors.Is(err, command.ErrHeldTxNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	case errors.Is(err, command.ErrHeldTxNotAwaiting), errors.Is(err, command.ErrHeldTxConflict):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": err.Error(), "transaction": tx})
	default:
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": err.Error()})
	}
}
