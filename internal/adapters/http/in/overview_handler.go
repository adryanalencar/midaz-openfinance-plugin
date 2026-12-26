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
	// For internal services, over every company: the group in NewRouter already asked for the internal token.
	app.Get("/v1/internal/transactions/changes", h.ListLineChanges)
	app.Get("/v1/internal/statement", h.Statement)
	app.Get("/v1/internal/statement/:bankTransactionId", h.StatementLine)
	app.Get("/v1/internal/loans", h.ListLoans)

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

// ListTransactions returns the bank statement as Midaz has it, newest first.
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

	filter, err := statementFilter(c, callerCompany(c))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	filter.Limit, filter.Offset = limit, offset

	items, totals, err := h.overview.ListTransactions(c.Context(), filter)
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"items": items, "count": len(items), "total": totals.Count, "credit": totals.Credit, "debit": totals.Debit,
	})
}

// statementFilter reads the filters of the statement.
func statementFilter(c *fiber.Ctx, companyID string) (domain.StatementFilter, error) {
	f := domain.StatementFilter{
		CompanyID:    companyID,
		ConnectionID: strings.TrimSpace(c.Query("connectionId")),
		Direction:    strings.ToUpper(strings.TrimSpace(c.Query("type"))),
		Search:       strings.TrimSpace(c.Query("q")),
	}
	if f.Direction != "" && f.Direction != domain.DirectionCredit && f.Direction != domain.DirectionDebit {
		return f, errors.New("type must be CREDIT or DEBIT")
	}
	var err error
	if f.From, err = parseDay(c.Query("from")); err != nil {
		return f, errors.New("from must be YYYY-MM-DD")
	}
	if f.To, err = parseDay(c.Query("to")); err != nil {
		return f, errors.New("to must be YYYY-MM-DD")
	}
	return f, nil
}

// Statement gives another service every line of a period, of one company or of all, with the filters of ListTransactions.
func (h *OverviewHandler) Statement(c *fiber.Ctx) error {
	filter, err := statementFilter(c, c.Query("companyId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	items, err := h.overview.Statement(c.Context(), filter)
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items})
}

// StatementLine gives another service one line of the statement.
func (h *OverviewHandler) StatementLine(c *fiber.Ctx) error {
	line, err := h.overview.Line(c.Context(), c.Params("bankTransactionId"))
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(line)
}

// ListLineChanges lets another service follow the statement of every company. since is the syncedAt, and afterId the id, of
// the last line it read.
func (h *OverviewHandler) ListLineChanges(c *fiber.Ctx) error {
	var since time.Time
	if raw := c.Query("since"); raw != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, raw); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "since must be an RFC 3339 time"})
		}
	}
	limit, err := parseCount(c.Query("limit"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "limit must be a non-negative integer"})
	}
	items, err := h.overview.ListLineChanges(c.Context(), since, c.Query("afterId"), limit)
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items})
}

// ListLoans returns the credit contracts the banks tell about, of one company or of all.
func (h *OverviewHandler) ListLoans(c *fiber.Ctx) error {
	items, failed, err := h.overview.ListLoans(c.Context(), c.Query("companyId"))
	if err != nil {
		return overviewError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"items": items, "failed": failed})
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
	if errors.Is(err, query.ErrStorageUnavailable) {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": err.Error()})
	}
	if errors.Is(err, query.ErrLineNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if errors.Is(err, query.ErrLedgerUnavailable) {
		return fail(c, err, fiber.StatusBadGateway)
	}
	return fail(c, err, fiber.StatusInternalServerError)
}
