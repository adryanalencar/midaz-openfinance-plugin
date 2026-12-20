package in

import (
	"crypto/subtle"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// RequireInternalToken protects /v1/internal/* (called by the Arcv reconciler and by the
// receivables plugin) with the shared INTERNAL_API_TOKEN, sent as "Authorization: Bearer <token>".
// The comparison is constant-time. When no token is configured the routes stay closed (503)
// instead of silently accepting any caller.
func RequireInternalToken(expected string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if expected == "" {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "internal API is disabled: INTERNAL_API_TOKEN is not configured",
			})
		}

		provided := ""
		auth := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
		if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
			provided = strings.TrimSpace(auth[7:])
		}
		if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "invalid or missing internal API token (Authorization: Bearer)",
			})
		}

		return c.Next()
	}
}
