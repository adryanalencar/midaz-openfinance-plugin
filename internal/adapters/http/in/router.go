package in

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

// NewRouter registers all HTTP routes for the Open Finance Plugin.
func NewRouter(mh *ManifestHandler, sh *SyncHandler, wh *WebhookHandler, ph *PluggyHandler, ih *InternalHandler, internalToken, gatewayToken string) *fiber.App {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})

	app.Use(recover.New())

	// Health check
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status": "healthy",
			"app":    "midaz-plugin-openfinance",
		})
	})

	// Midaz Console Manifest
	app.Get("/api/manifest", mh.GetManifest)

	// Webhook endpoints
	if wh != nil {
		app.Post("/webhooks/pluggy", wh.HandlePluggyWebhook)
	}

	// Core API Group
	v1 := app.Group("/v1", refuseNUL)

	// Internal endpoints for the external reconciler and the receivables plugin
	internal := v1.Group("/internal", RequireInternalToken(internalToken))
	if ih != nil {
		internal.Get("/transactions/awaiting-reconciliation", ih.ListAwaitingReconciliation)
		internal.Get("/connections/:connectionId", ih.GetConnection)
		internal.Post("/transactions/mark-processed", ih.MarkProcessed)
		internal.Post("/transactions/:bankTransactionId/post", ih.PostHeld)
	}

	// Everything registered under /v1 from here on (also after NewRouter returns) needs a caller:
	// the gateway acting for a company, or an internal service.
	v1.Use(RequireCaller(internalToken, gatewayToken))

	v1.Post("/sync", sh.TriggerSync)
	v1.Get("/sync/status", sh.GetStatus)

	// Pluggy Connect endpoints
	if ph != nil {
		v1.Post("/connect-token/pluggy", ph.CreateConnectToken)
		v1.Post("/connections/pluggy", ph.CreateConnection)
		v1.Post("/connections/:connectionId/renew", ph.RenewConnection)
		v1.Post("/connections/:connectionId/refresh", ph.RefreshConnection)
		v1.Delete("/connections/:connectionId", ph.Disconnect)
		v1.Get("/pluggy/items/:itemId/accounts", ph.ListItemAccounts)
	}

	// Bank lines held until the external reconciler decides their Midaz source
	if ih != nil {
		v1.Get("/transactions/awaiting-reconciliation", ih.ListAwaitingReconciliation)
	}

	return app
}
