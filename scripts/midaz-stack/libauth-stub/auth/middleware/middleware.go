// Package middleware is a no-op stand-in for lib-auth v2.3.0 (no longer downloadable).
// Used only to build Midaz for integration tests with PLUGIN_AUTH_ENABLED=false.
package middleware

import (
	"context"

	libLog "github.com/LerianStudio/lib-commons/v2/commons/log"
	"github.com/gofiber/fiber/v2"
	"google.golang.org/grpc"
)

type AuthClient struct {
	Address string
	Enabled bool
}

func NewAuthClient(address string, enabled bool, _ *libLog.Logger) *AuthClient {
	return &AuthClient{Address: address, Enabled: enabled}
}

func (a *AuthClient) Authorize(_, _, _ string) fiber.Handler {
	return func(c *fiber.Ctx) error { return c.Next() }
}

type Policy struct {
	Resource string
	Action   string
}

type PolicyConfig struct {
	MethodPolicies map[string]Policy
	SubResolver    func(ctx context.Context, method string, req any) (string, error)
}

func NewGRPCAuthUnaryPolicy(_ *AuthClient, _ PolicyConfig) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
		return h(ctx, req)
	}
}
