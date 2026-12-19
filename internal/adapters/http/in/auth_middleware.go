package in

import (
	"crypto/subtle"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// RequireSharedSecret rejects requests whose header does not carry the expected
// secret (compared in constant time). "Authorization: Bearer <secret>" is also
// accepted. An empty secret rejects every request (fail closed).
func RequireSharedSecret(header, secret string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		got := strings.TrimSpace(c.Get(header))
		if got == "" {
			auth := strings.TrimSpace(c.Get(fiber.HeaderAuthorization))
			if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
				got = strings.TrimSpace(auth[7:])
			}
		}
		if secret == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.Next()
	}
}
