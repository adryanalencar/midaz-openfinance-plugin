package in

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"net/url"
	"strings"

	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/gofiber/fiber/v2"
)

const unavailableMessage = "a service this request depends on is unavailable, try again"

// fail turns an error into an answer. Errors it does not recognise get the fallback status. What the database or another
// service said is logged, never answered.
func fail(c *fiber.Ctx, err error, fallback int) error {
	var fromDatabase interface{ SQLState() string }

	status, message := fallback, err.Error()
	switch {
	case errors.Is(err, command.ErrNotFound), errors.Is(err, command.ErrHeldTxNotFound):
		status = fiber.StatusNotFound
	case errors.Is(err, pluggy.ErrItemNotFound):
		status, message = fiber.StatusNotFound, "bank item not found"
	case errors.Is(err, pluggy.ErrUntrustedLink):
		status, message = fiber.StatusBadRequest, "the request has an invalid value"
	case errors.As(err, &fromDatabase) && strings.HasPrefix(fromDatabase.SQLState(), "22"): // data exception: the caller's value does not fit
		status, message = fiber.StatusBadRequest, "the request has an invalid value"
	case fromDatabase != nil:
		status, message = fiber.StatusInternalServerError, "internal error"
	case unreachable(err), fallback == fiber.StatusBadGateway:
		status, message = fiber.StatusBadGateway, unavailableMessage
	case fallback == fiber.StatusInternalServerError:
		message = "internal error"
	}
	if status != fiber.StatusNotFound {
		log.Printf("%s %s: %v", c.Method(), c.Path(), err)
	}
	return c.Status(status).JSON(fiber.Map{"error": message})
}

// unreachable tells whether a call to another service got no answer, or a failure of its own.
func unreachable(err error) bool {
	var ledger *midaz.APIError
	if errors.As(err, &ledger) {
		return ledger.StatusCode >= fiber.StatusInternalServerError
	}
	var call *url.Error
	var network *net.OpError
	return errors.As(err, &call) && (call.Timeout() || errors.As(err, &network) || errors.Is(err, io.EOF))
}

// refuseNUL answers 400 to a JSON body with the character U+0000: the database cannot store it, and finding that out there is
// too late when the request already created something in Midaz.
func refuseNUL(c *fiber.Ctx) error {
	if bytes.Contains(c.Body(), []byte(`\u0000`)) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "the request has an invalid value"})
	}
	return c.Next()
}
