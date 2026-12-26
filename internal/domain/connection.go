package domain

import (
	"cmp"
	"time"
)

type ConnectionStatus string

const (
	ConnectionStatusActive   ConnectionStatus = "ACTIVE"
	ConnectionStatusInactive ConnectionStatus = "INACTIVE" // disconnected by the merchant, without the key
	ConnectionStatusExpired  ConnectionStatus = "EXPIRED"
	ConnectionStatusError    ConnectionStatus = "ERROR"
)

// AcquirerConnection stores encrypted credentials and sync state for a specific acquirer.
type AcquirerConnection struct {
	ID                   string           `json:"id"`
	ReceivablesAccountID string           `json:"receivablesAccountId"`
	AcquirerType         AcquirerType     `json:"acquirerType"` // "SUMUP", "PAGBANK"
	DisplayName          string           `json:"displayName"`
	CredentialsEncrypted string           `json:"-"` // AES-256-GCM base64 ciphertext (never marshaled to JSON)
	Status               ConnectionStatus `json:"status"`
	AutoSyncEnabled      bool             `json:"autoSyncEnabled"`
	SyncIntervalMinutes  int              `json:"syncIntervalMinutes"`
	LastSyncAt           *time.Time       `json:"lastSyncAt,omitempty"`
	LastSyncStatus       string           `json:"lastSyncStatus,omitempty"`
	LastSyncError        *string          `json:"lastSyncError,omitempty"`
	CreatedAt            time.Time        `json:"createdAt"`
	UpdatedAt            time.Time        `json:"updatedAt"`

	// AgreedRates is filled in when a single connection is read, and published in ConnectionOverview.
	AgreedRates []AgreedRate `json:"-"`
	// ReversalRule is read and published like AgreedRates.
	ReversalRule ReversalRule `json:"-"`
}

// ConnectionCredentials represents the in-memory decrypted credentials structure.
type ConnectionCredentials struct {
	APIKey               string         `json:"api_key,omitempty"`
	MerchantCode         string         `json:"merchant_code,omitempty"`
	ClientID             string         `json:"client_id,omitempty"`
	ClientSecret         string         `json:"client_secret,omitempty"`
	Token                string         `json:"token,omitempty"`
	WebhookSecret        string         `json:"webhook_secret,omitempty"`
	AdditionalProperties map[string]any `json:"additional_properties,omitempty"`
}

// SameAccount tells whether both credentials open the same account at the acquirer.
func (c *ConnectionCredentials) SameAccount(other *ConnectionCredentials) bool {
	same := func(a, b string) bool { return a != "" && a == b }
	return same(c.MerchantCode, other.MerchantCode) || same(c.secret(), other.secret())
}

// secret returns the key sent to the acquirer. The adapters accept it in any of these fields.
func (c *ConnectionCredentials) secret() string {
	return cmp.Or(c.Token, c.APIKey, c.ClientSecret)
}

// WithoutSecret returns a copy without the keys that open the account at the acquirer.
func (c ConnectionCredentials) WithoutSecret() ConnectionCredentials {
	c.Token, c.APIKey, c.ClientID, c.ClientSecret, c.AdditionalProperties = "", "", "", "", nil
	return c
}

// WithSecret returns a copy that uses another key and keeps everything else, such as the merchant
// code and the webhook secret. The acquirer decides the field when there was no key.
func (c ConnectionCredentials) WithSecret(acquirer AcquirerType, secret string) ConnectionCredentials {
	switch {
	case c.Token != "":
		c.Token = secret
	case c.APIKey != "":
		c.APIKey = secret
	case c.ClientSecret != "":
		c.ClientSecret = secret
	case acquirer == AcquirerSumUp:
		c.APIKey = secret
	default:
		c.Token = secret
	}
	return c
}

// IsActive returns whether the acquirer connection is operational.
func (c *AcquirerConnection) IsActive() bool {
	return c.Status == ConnectionStatusActive
}
