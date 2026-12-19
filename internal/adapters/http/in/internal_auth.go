package in

import (
	"crypto/subtle"

	"github.com/gofiber/fiber/v2"
)

// InternalTokenHeader carries the shared secret used by the Arcv reconciler on /v1/internal/* routes.
const InternalTokenHeader = "X-Internal-Token"

// RequireInternalToken protects internal routes with a shared token. When no token is
// configured the routes stay closed (503) instead of silently accepting any caller.
func RequireInternalToken(expected string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if expected == "" {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "internal API is disabled: INTERNAL_API_TOKEN is not configured",
			})
		}

		provided := c.Get(InternalTokenHeader)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "invalid or missing " + InternalTokenHeader,
			})
		}

		return c.Next()
	}
}
