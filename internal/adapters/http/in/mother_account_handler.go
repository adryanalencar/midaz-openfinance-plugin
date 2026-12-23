package in

import (
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/gofiber/fiber/v2"
)

// MotherAccountHandler lists the mother accounts (client CNPJ accounts) that Open Finance accounts hang under.
type MotherAccountHandler struct {
	midazClient *midaz.Client
}

// NewMotherAccountHandler creates a new MotherAccountHandler.
func NewMotherAccountHandler(midazClient *midaz.Client) *MotherAccountHandler {
	return &MotherAccountHandler{midazClient: midazClient}
}

// Register adds the handler routes to the app.
func (h *MotherAccountHandler) Register(app *fiber.App) {
	app.Get("/v1/mother-accounts", h.ListMotherAccounts)
}

// ListMotherAccounts returns the Midaz accounts marked as mother accounts. A company only sees its own.
// @Summary List Mother Accounts
// @Description Returns the Midaz accounts with metadata arcv_role=mother_account
// @Tags Accounts
// @Produce json
// @Success 200 {object} map[string]any
// @Router /v1/mother-accounts [get]
func (h *MotherAccountHandler) ListMotherAccounts(c *fiber.Ctx) error {
	if h.midazClient == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": "midaz client is not configured",
		})
	}

	accounts, err := h.midazClient.ListMotherAccounts(c.Context(), callerCompany(c))
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"items": accounts,
		"count": len(accounts),
	})
}
