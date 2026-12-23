package in

import (
	"errors"
	"fmt"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// PluggyHandler exposes HTTP endpoints for managing Pluggy Connect Widget and account links.
type PluggyHandler struct {
	pluggyClient        *pluggy.PluggyClient
	createConnectionCmd *command.CreatePluggyConnectionUseCase
	syncNow             func() // optional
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

// WithSyncNow sets what starts a sync as soon as a bank is connected or renewed, instead of leaving it to
// the next cycle.
func (h *PluggyHandler) WithSyncNow(syncNow func()) *PluggyHandler {
	h.syncNow = syncNow
	return h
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

	if company := callerCompany(c); company != "" {
		if req.ItemID != "" {
			if _, err := h.companyItem(c, req.ItemID); err != nil {
				return itemError(c, err)
			}
		}
		// The item created with this token is tied to the company, which is what authorizes it to
		// read the item later. The webhook is the one configured in Pluggy.
		if req.Options == nil {
			req.Options = &pluggy.ConnectTokenOptions{}
		}
		req.Options.ClientUserID = company
		// A second item for the same bank login would bring every line again under new IDs, and they
		// would be posted twice.
		req.Options.AvoidDuplicates = true
		req.Options.WebhookURL = ""
	}

	resp, err := h.pluggyClient.CreateConnectToken(c.Context(), &req)
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(resp)
}

// RenewConnection opens the bank login of an existing connection again: it answers the token and the
// item the Connect Widget needs to update it, instead of creating a new one.
func (h *PluggyHandler) RenewConnection(c *fiber.Ctx) error {
	conn, err := h.ownConnection(c)
	if err != nil {
		return itemError(c, err)
	}

	resp, err := h.pluggyClient.CreateConnectToken(c.Context(), &pluggy.ConnectTokenRequest{
		ItemID:  conn.ConsentID,
		Options: &pluggy.ConnectTokenOptions{ClientUserID: conn.CompanyID},
	})
	if err != nil {
		return itemError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{"accessToken": resp.AccessToken, "itemId": conn.ConsentID})
}

// RefreshConnection reads the status of the bank login at Pluggy and stores it, so that a renewed
// connection goes back to syncing without waiting for the webhook.
func (h *PluggyHandler) RefreshConnection(c *fiber.Ctx) error {
	conn, err := h.ownConnection(c)
	if err != nil {
		return itemError(c, err)
	}

	status, err := h.createConnectionCmd.RefreshStatus(c.Context(), conn)
	if err != nil {
		return itemError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": status})
}

// Disconnect ends the connection of a bank account. What was already ingested stays.
func (h *PluggyHandler) Disconnect(c *fiber.Ctx) error {
	conn, err := h.ownConnection(c)
	if err != nil {
		return itemError(c, err)
	}
	if err := h.createConnectionCmd.Disconnect(c.Context(), conn); err != nil {
		return itemError(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ownConnection loads the Pluggy connection in :connectionId. The one of another company does not exist
// for the caller.
func (h *PluggyHandler) ownConnection(c *fiber.Ctx) (*domain.BankConnection, error) {
	if h.pluggyClient == nil || h.createConnectionCmd == nil {
		return nil, errors.New("pluggy is not configured")
	}
	return h.createConnectionCmd.FindConnection(c.Context(), callerCompany(c), c.Params("connectionId"))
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
	item, err := h.companyItem(c, itemID)
	if err != nil {
		return itemError(c, err)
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

// companyItem retrieves an item, or command.ErrNotFound when it was not created by the caller company.
func (h *PluggyHandler) companyItem(c *fiber.Ctx, itemID string) (*pluggy.PluggyItem, error) {
	item, err := h.pluggyClient.GetItem(c.Context(), itemID)
	if err != nil {
		return nil, err
	}
	if company := callerCompany(c); company != "" && item.ClientUserID != company {
		return nil, fmt.Errorf("%w: Pluggy item %s", command.ErrNotFound, itemID)
	}
	return item, nil
}

func itemError(c *fiber.Ctx, err error) error {
	if errors.Is(err, command.ErrNotFound) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
		"error": "Pluggy request failed: " + err.Error(),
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

	cmd.CompanyID = callerCompany(c)
	cmd.CompanyDocument = callerCompanyDocument(c)

	result, err := h.createConnectionCmd.Execute(c.Context(), &cmd)
	if err != nil {
		return c.Status(connectionErrorStatus(err)).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	if h.syncNow != nil {
		h.syncNow()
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
