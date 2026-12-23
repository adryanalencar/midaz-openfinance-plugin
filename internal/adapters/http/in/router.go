package in

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
)

// NewRouter registers all HTTP routes for the Open Finance Plugin.
func NewRouter(mh *ManifestHandler, sh *SyncHandler, wh *WebhookHandler, ph *PluggyHandler, ih *InternalHandler) *fiber.App {
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
	})

	app.Use(recover.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowHeaders: "Origin, Content-Type, Accept, Authorization",
	}))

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
	v1 := app.Group("/v1")
	v1.Post("/sync", sh.TriggerSync)
	v1.Get("/sync/status", sh.GetStatus)

	// Pluggy Connect endpoints
	if ph != nil {
		v1.Post("/connect-token/pluggy", ph.CreateConnectToken)
		v1.Post("/connections/pluggy", ph.CreateConnection)
		v1.Get("/pluggy/items/:itemId/accounts", ph.ListItemAccounts)
	}

	// Bank lines held until the external reconciler decides their Midaz source
	if ih != nil {
		v1.Get("/transactions/awaiting-reconciliation", ih.ListAwaitingReconciliation)

		// Internal endpoints for the external reconciler (shared-token protected)
		internal := v1.Group("/internal", RequireInternalToken(ih.token))
		internal.Get("/transactions/awaiting-reconciliation", ih.ListAwaitingReconciliation)
		internal.Get("/connections/:connectionId", ih.GetConnection)
		internal.Post("/transactions/mark-processed", ih.MarkProcessed)
		internal.Post("/transactions/:bankTransactionId/post", ih.PostHeld)
	}

	return app
}
