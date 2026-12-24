package in

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net"
	"net/url"
	"strings"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/LerianStudio/midaz-plugin-receivables/internal/services/command"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// failure turns an error into the status and the message of the answer. Errors it does not recognise get the fallback status.
// What the database or another service said is logged, never answered.
func failure(c *fiber.Ctx, err error, fallback int) (int, string) {
	var fromDatabase interface{ SQLState() string }

	status, message := fallback, err.Error()
	switch {
	case errors.Is(err, domain.ErrAccountNotFound), errors.Is(err, domain.ErrConnectionNotFound), errors.Is(err, domain.ErrSaleNotFound):
		return fiber.StatusNotFound, message
	case errors.As(err, &fromDatabase) && strings.HasPrefix(fromDatabase.SQLState(), "22"): // data exception: the caller's value does not fit
		status, message = fiber.StatusBadRequest, "the request has an invalid value"
	case fromDatabase != nil:
		status, message = fiber.StatusInternalServerError, "internal error"
	case errors.Is(err, domain.ErrMidazUnavailable), unreachable(err):
		status, message = fiber.StatusBadGateway, "a service this request depends on is unavailable, try again"
	case errors.Is(err, command.ErrZeroGrossAmount), errors.Is(err, command.ErrZeroInstallments),
		errors.Is(err, domain.ErrNoAgreedRate), errors.Is(err, domain.ErrNoAgreedRates):
		return fiber.StatusUnprocessableEntity, message
	case fallback == fiber.StatusInternalServerError:
		message = "internal error"
	default:
		return status, message
	}
	log.Printf("%s %s: %v", c.Method(), c.Path(), err)
	return status, message
}

// unreachable tells whether a call to another service got no answer.
func unreachable(err error) bool {
	var call *url.Error
	var network *net.OpError
	return errors.As(err, &call) && (call.Timeout() || errors.As(err, &network) || errors.Is(err, io.EOF))
}

func fail(c *fiber.Ctx, err error, fallback int) error {
	status, message := failure(c, err, fallback)
	return c.Status(status).JSON(fiber.Map{"error": message})
}

func queryError(c *fiber.Ctx, err error) error {
	return fail(c, err, fiber.StatusInternalServerError)
}

func notFound(c *fiber.Ctx, message string) error {
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": message})
}

// isUUID tells whether an id can be looked up at all.
func isUUID(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil
}

// refuseNUL answers 400 to a JSON body with the character U+0000: the database cannot store it, and finding that out there is
// too late when the request already created something in Midaz.
func refuseNUL(c *fiber.Ctx) error {
	if bytes.Contains(c.Body(), []byte(`\u0000`)) {
		return badRequest(c, "the request has an invalid value")
	}
	return c.Next()
}
