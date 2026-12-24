package in

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

// WebhookHandler handles inbound webhook notifications from external providers like Pluggy.
type WebhookHandler struct {
	pluggyWebhookCmd *command.HandlePluggyWebhookUseCase
	signingSecrets   []string
	now              func() time.Time
}

// NewWebhookHandler creates a new webhook HTTP handler. Every delivery must carry
// a valid X-Pluggy-Signature for one of signingSecrets; with no secrets all
// deliveries are rejected (fail closed).
func NewWebhookHandler(pluggyWebhookCmd *command.HandlePluggyWebhookUseCase, signingSecrets []string) *WebhookHandler {
	return &WebhookHandler{
		pluggyWebhookCmd: pluggyWebhookCmd,
		signingSecrets:   signingSecrets,
		now:              time.Now,
	}
}

// HandlePluggyWebhook receives and processes webhook events from Pluggy.
// @Summary Handle Pluggy Webhook
// @Description Ingests event-driven webhook notifications from the Pluggy aggregation platform
// @Tags Webhooks
// @Accept json
// @Produce json
// @Success 200 {object} map[string]string
// @Router /webhooks/pluggy [post]
func (h *WebhookHandler) HandlePluggyWebhook(c *fiber.Ctx) error {
	// Verify the signature over the raw body before trusting anything in it.
	body := c.Body()
	if err := pluggy.VerifyWebhookSignature(c.Get(pluggy.SignatureHeader), body, h.signingSecrets, h.now()); err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "invalid webhook signature",
		})
	}

	var event pluggy.WebhookEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "invalid webhook json payload",
		})
	}

	if event.Event == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "missing event type",
		})
	}

	if h.pluggyWebhookCmd != nil {
		if err := h.pluggyWebhookCmd.Execute(c.Context(), &event); err != nil {
			if errors.Is(err, command.ErrWebhookUnauthorized) {
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": err.Error()})
			}
			return fail(c, err, fiber.StatusInternalServerError)
		}
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"status":  "received",
		"eventId": event.EventID,
	})
}
