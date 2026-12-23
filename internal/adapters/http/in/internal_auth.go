package in

import (
	"crypto/subtle"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

const (
	// headerCompanyID carries the company the gateway already checked the user belongs to.
	headerCompanyID = "X-Arcv-Company-Id"
	// headerCompanyDocument carries the CNPJ of that company.
	headerCompanyDocument = "X-Arcv-Company-Document"
)

// localCompanyID is where RequireCaller stores the company of a gateway request.
const localCompanyID = "arcv_company_id"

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
		if !tokenMatches(bearerToken(c), expected) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "invalid or missing internal API token (Authorization: Bearer)",
			})
		}

		return c.Next()
	}
}

// RequireCaller protects the user-facing /v1 routes. Two callers are accepted:
//   - an internal service, with INTERNAL_API_TOKEN: sees every company;
//   - the Arcv gateway, with GATEWAY_API_TOKEN: acts for the company in X-Arcv-Company-Id,
//     and only reaches what belongs to it.
//
// X-Arcv-* headers are only trusted together with the gateway token.
func RequireCaller(internalToken, gatewayToken string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		token := bearerToken(c)

		if tokenMatches(token, internalToken) {
			return c.Next()
		}
		if !tokenMatches(token, gatewayToken) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "invalid or missing API token (Authorization: Bearer)",
			})
		}

		companyID, err := uuid.Parse(c.Get(headerCompanyID))
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": headerCompanyID + " must be a UUID",
			})
		}
		c.Locals(localCompanyID, companyID.String())

		return c.Next()
	}
}

// callerCompany returns the company the request is restricted to, or "" for internal services.
func callerCompany(c *fiber.Ctx) string {
	company, _ := c.Locals(localCompanyID).(string)
	return company
}

// callerCompanyDocument returns the CNPJ of the caller company, as registered in the gateway.
func callerCompanyDocument(c *fiber.Ctx) string {
	if callerCompany(c) == "" {
		return ""
	}
	return c.Get(headerCompanyDocument)
}

func bearerToken(c *fiber.Ctx) string {
	auth := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// tokenMatches never matches an empty (not configured) token.
func tokenMatches(provided, expected string) bool {
	return expected != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}
