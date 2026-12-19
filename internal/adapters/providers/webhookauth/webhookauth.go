// Package webhookauth holds the primitives used by acquirer adapters to
// authenticate inbound webhooks before any payload is trusted.
package webhookauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// Header returns the value of a header using a case-insensitive name lookup.
func Header(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// HMACSHA256 returns the raw HMAC-SHA256 of body keyed by secret.
func HMACSHA256(secret string, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return mac.Sum(nil)
}

// SHA256 returns the raw SHA-256 digest of data.
func SHA256(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

// MatchDigest compares a received signature (hex or base64, optionally with a
// "sha256=" prefix) against the expected digest in constant time.
func MatchDigest(received string, expected []byte) bool {
	received = strings.TrimSpace(received)
	if received == "" || len(expected) == 0 {
		return false
	}
	if i := strings.Index(received, "="); i > 0 && strings.EqualFold(received[:i], "sha256") {
		received = received[i+1:]
	}

	if decoded, err := hex.DecodeString(strings.ToLower(received)); err == nil {
		if subtle.ConstantTimeCompare(decoded, expected) == 1 {
			return true
		}
	}
	if decoded, err := base64.StdEncoding.DecodeString(received); err == nil {
		if subtle.ConstantTimeCompare(decoded, expected) == 1 {
			return true
		}
	}
	return false
}

// EqualString compares two secrets in constant time. Empty values never match.
func EqualString(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
