package in

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/gofiber/fiber/v2"
)

// OverviewHandler serves the read-only screens: connected accounts, consents and bank statement.
type OverviewHandler struct {
	overview *query.OverviewUseCase
}

// NewOverviewHandler creates a new OverviewHandler.
func NewOverviewHandler(overview *query.OverviewUseCase) *OverviewHandler {
	return &OverviewHandler{overview: overview}
}

// Register adds the handler routes to the app.
func (h *OverviewHandler) Register(app *fiber.App) {
	app.Get("/v1/accounts", h.ListAccounts)
	app.Get("/v1/consents", h.ListConsents)
	app.Get("/v1/transactions", h.ListTransactions)
}

// ListAccounts returns the connected bank accounts.
// @Summary List Connected Bank Accounts
// @Tags Accounts
// @Produce json
// @Success 200 {object} map[string]any
// @Router /v1/accounts [get]
func (h *OverviewHandler) ListAccounts(c *fiber.Ctx) error {
	items, err := h.overview.ListAccounts(c.Context(), callerCompany(c))
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items, "count": len(items)})
}

// ListConsents returns the Open Finance authorizations behind the connected accounts.
// @Summary List Consents
// @Tags Consents
// @Produce json
// @Success 200 {object} map[string]any
// @Router /v1/consents [get]
func (h *OverviewHandler) ListConsents(c *fiber.Ctx) error {
	items, err := h.overview.ListConsents(c.Context(), callerCompany(c))
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items, "count": len(items)})
}

// ListTransactions returns the ingested bank statement, newest first.
// @Summary List Bank Statement Lines
// @Tags Transactions
// @Produce json
// @Param connectionId query string false "Only lines of this connection"
// @Param type query string false "CREDIT or DEBIT"
// @Param from query string false "First booking day, YYYY-MM-DD"
// @Param to query string false "Last booking day, YYYY-MM-DD"
// @Param q query string false "Part of the description"
// @Param limit query int false "Page size, 100 by default and 500 at most"
// @Param offset query int false "Lines to skip"
// @Success 200 {object} map[string]any
// @Router /v1/transactions [get]
func (h *OverviewHandler) ListTransactions(c *fiber.Ctx) error {
	limit, err := parseCount(c.Query("limit"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "limit must be a non-negative integer"})
	}
	offset, err := parseCount(c.Query("offset"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "offset must be a non-negative integer"})
	}

	direction := strings.ToUpper(strings.TrimSpace(c.Query("type")))
	if direction != "" && direction != domain.DirectionCredit && direction != domain.DirectionDebit {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "type must be CREDIT or DEBIT"})
	}
	from, err := parseDay(c.Query("from"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "from must be YYYY-MM-DD"})
	}
	to, err := parseDay(c.Query("to"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "to must be YYYY-MM-DD"})
	}

	items, totals, err := h.overview.ListTransactions(c.Context(), domain.StatementFilter{
		CompanyID:    callerCompany(c),
		ConnectionID: strings.TrimSpace(c.Query("connectionId")),
		Direction:    direction,
		Search:       strings.TrimSpace(c.Query("q")),
		From:         from,
		To:           to,
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"items": items, "count": len(items), "total": totals.Count, "credit": totals.Credit, "debit": totals.Debit,
	})
}

func parseDay(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	day, err := time.Parse("2006-01-02", raw)
	return &day, err
}

func parseCount(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(raw, 10, 31)
	return int(n), err
}

func overviewError(c *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	if errors.Is(err, query.ErrStorageUnavailable) {
		status = fiber.StatusServiceUnavailable
	}
	return c.Status(status).JSON(fiber.Map{"error": err.Error()})
}
