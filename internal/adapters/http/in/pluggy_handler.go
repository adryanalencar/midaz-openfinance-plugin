package in

import (
	"errors"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// PluggyHandler exposes HTTP endpoints for managing Pluggy Connect Widget and account links.
type PluggyHandler struct {
	pluggyClient        *pluggy.PluggyClient
	createConnectionCmd *command.CreatePluggyConnectionUseCase
}

// NewPluggyHandler creates a new Pluggy HTTP handler.
func NewPluggyHandler(
	pluggyClient *pluggy.PluggyClient,
	createConnectionCmd *command.CreatePluggyConnectionUseCase,
) *PluggyHandler {
	return &PluggyHandler{
		pluggyClient:        pluggyClient,
		createConnectionCmd: createConnectionCmd,
	}
}

// CreateConnectToken generates a widget initialization token for Pluggy Connect.
// @Summary Generate Connect Token
// @Description Generates a temporary accessToken to initialize the client-side Pluggy Connect Widget
// @Tags Pluggy
// @Accept json
// @Produce json
// @Success 200 {object} pluggy.ConnectTokenResponse
// @Router /v1/connect-token/pluggy [post]
func (h *PluggyHandler) CreateConnectToken(c *fiber.Ctx) error {
	if h.pluggyClient == nil {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"error": "pluggy provider client is not configured",
		})
	}

	var req pluggy.ConnectTokenRequest
	// The payload is optional, but a malformed one must not be silently ignored.
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid request body",
			})
		}
	}

	resp, err := h.pluggyClient.CreateConnectToken(c.Context(), &req)
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(resp)
}

// ListItemAccounts lists the bank accounts of a Pluggy item, so the user picks the exact one to connect.
// @Summary List Pluggy Item Accounts
// @Tags Pluggy
// @Produce json
// @Success 200 {object} map[string]any
// @Router /v1/pluggy/items/{itemId}/accounts [get]
func (h *PluggyHandler) ListItemAccounts(c *fiber.Ctx) error {
	if h.pluggyClient == nil {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"error": "pluggy provider client is not configured",
		})
	}

	itemID := c.Params("itemId")
	item, err := h.pluggyClient.GetItem(c.Context(), itemID)
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": "failed to retrieve item from Pluggy: " + err.Error(),
		})
	}

	accounts, err := h.pluggyClient.ListAccounts(c.Context(), itemID)
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": "failed to list accounts from Pluggy: " + err.Error(),
		})
	}

	institution := ""
	if item.Connector != nil {
		institution = item.Connector.Name
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"itemId":      item.ID,
		"status":      item.Status,
		"institution": institution,
		"items":       accounts,
		"count":       len(accounts),
	})
}

// CreateConnection registers a new bank connection from the Pluggy Connect Widget.
// @Summary Register Pluggy Connection
// @Description Creates (or reuses) the mother account, creates the Open Finance subaccount in Midaz and binds the Pluggy account to it
// @Tags Pluggy
// @Accept json
// @Produce json
// @Success 201 {object} command.CreatePluggyConnectionResult
// @Router /v1/connections/pluggy [post]
func (h *PluggyHandler) CreateConnection(c *fiber.Ctx) error {
	if h.createConnectionCmd == nil {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"error": "pluggy connection use case is not configured",
		})
	}

	var cmd command.CreatePluggyConnectionCommand
	if err := c.BodyParser(&cmd); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid connection payload: " + err.Error(),
		})
	}

	result, err := h.createConnectionCmd.Execute(c.Context(), &cmd)
	if err != nil {
		return c.Status(connectionErrorStatus(err)).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(result)
}

func connectionErrorStatus(err error) int {
	var apiErr *midaz.APIError
	switch {
	case errors.Is(err, command.ErrInvalidInput):
		return fiber.StatusBadRequest
	case errors.Is(err, command.ErrNotFound):
		return fiber.StatusNotFound
	case errors.Is(err, command.ErrConflict):
		return fiber.StatusConflict
	case errors.As(err, &apiErr) && apiErr.StatusCode >= 400 && apiErr.StatusCode < 500:
		return fiber.StatusUnprocessableEntity
	default:
		return fiber.StatusBadGateway
	}
}
