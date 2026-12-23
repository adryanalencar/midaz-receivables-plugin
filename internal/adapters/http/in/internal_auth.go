package in

import (
	"crypto/subtle"
	"errors"
	"strings"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/domain"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// headerCompanyID carries the company the gateway already checked the user belongs to.
const headerCompanyID = "X-Arcv-Company-Id"

// localCompanyID is where RequireCaller stores the company of a gateway request.
const localCompanyID = "arcv_company_id"

// RequireInternalToken protects /v1/internal/* (called by the Arcv reconciler and by the
// other Arcv plugin) with the shared INTERNAL_API_TOKEN, sent as "Authorization: Bearer <token>".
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

// ownAccount answers 404 when the receivables account in :id is not the caller company's.
func ownAccount(repo domain.IReceivablesRepository) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if callerCompany(c) == "" || c.Params("id") == "" {
			return c.Next()
		}
		return requireOwnAccount(c, repo, c.Params("id"), "receivables account not found")
	}
}

// ownConnection answers 404 when the acquirer connection in :id is not the caller company's.
func ownConnection(repo domain.IReceivablesRepository) fiber.Handler {
	const notFound = "acquirer connection not found"

	return func(c *fiber.Ctx) error {
		id := c.Params("id")
		if callerCompany(c) == "" || id == "" {
			return c.Next()
		}
		if _, err := uuid.Parse(id); err != nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": notFound})
		}

		conn, err := repo.FindAcquirerConnectionByID(c.Context(), id)
		if err != nil && !errors.Is(err, domain.ErrConnectionNotFound) {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		if conn == nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": notFound})
		}
		return requireOwnAccount(c, repo, conn.ReceivablesAccountID, notFound)
	}
}

func requireOwnAccount(c *fiber.Ctx, repo domain.IReceivablesRepository, accountID, notFound string) error {
	if _, err := uuid.Parse(accountID); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": notFound})
	}

	acc, err := repo.FindReceivablesAccountByID(c.Context(), accountID)
	if err != nil && !errors.Is(err, domain.ErrAccountNotFound) {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if acc == nil || acc.CompanyID != callerCompany(c) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": notFound})
	}
	return c.Next()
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
