package bootstrap

import (
	"fmt"
	"strings"
)

const ApplicationName = "midaz-plugin-receivables"

// MinSecretLength is the minimum length accepted for shared secrets loaded from env.
const MinSecretLength = 32

// Config encapsulates all environment configurations for the Receivables Plugin.
type Config struct {
	EnvName       string `env:"ENV_NAME" default:"development"`
	LogLevel      string `env:"LOG_LEVEL" default:"info"`
	ServerAddress string `env:"SERVER_ADDRESS" default:"0.0.0.0:8082"`
	PluginHost    string `env:"PLUGIN_HOST" default:"http://localhost:8082"`

	// Cryptographic master key for credentials encryption at rest (32 bytes or 64 hex characters)
	CredentialsEncryptionKey string `env:"CREDENTIALS_ENCRYPTION_KEY"`

	// PostgreSQL Database Settings (DATABASE_URL connection string takes precedence over discrete DB_* parameters)
	DatabaseURL   string `env:"DATABASE_URL" default:""`
	DBURI         string `env:"DB_URI" default:""`
	DBHost        string `env:"DB_HOST" default:"localhost"`
	DBPort        string `env:"DB_PORT" default:"5432"`
	DBUser        string `env:"DB_USER" default:"midaz"`
	DBPassword    string `env:"DB_PASSWORD"` // required unless DATABASE_URL/DB_URI is set; no default
	DBName        string `env:"DB_NAME" default:"plugin_receivables"`
	DBSSLMode     string `env:"DB_SSLMODE" default:"disable"`
	DBAutoMigrate bool   `env:"DB_AUTO_MIGRATE" default:"true"`

	// Midaz Ledger Core Settings
	MidazOnboardingURL  string `env:"MIDAZ_ONBOARDING_URL" default:"http://localhost:3000"`
	MidazTransactionURL string `env:"MIDAZ_TRANSACTION_URL" default:"http://localhost:3001"`
	MidazOrganizationID string `env:"MIDAZ_ORGANIZATION_ID"`
	MidazLedgerID       string `env:"MIDAZ_LEDGER_ID"`
	MidazClearingAccountAlias string `env:"MIDAZ_CLEARING_ACCOUNT_ALIAS" default:"@external/BRL:universal"`
	MidazAuthToken      string `env:"MIDAZ_AUTH_TOKEN" default:""`
	// TTL (seconds) of the X-Idempotency key kept by Midaz in Redis. 0 = 24h.
	MidazIdempotencyTTLSeconds int `env:"MIDAZ_IDEMPOTENCY_TTL_SECONDS" default:"86400"`

	// Matcher 6 Reconciliation Settings (:4018)
	MatcherURL              string `env:"MATCHER_URL" default:"http://localhost:4018"`
	MatcherContextSlug      string `env:"MATCHER_CONTEXT_SLUG" default:"acquirers-settlement"`
	MatcherWebhookSecret    string `env:"MATCHER_WEBHOOK_SECRET"` // no default: the Matcher webhook route is disabled when unset
	MatcherUploadWindowDays int    `env:"MATCHER_UPLOAD_WINDOW_DAYS" default:"7"`

	// Inter-Plugin Integration (Open Finance Plugin :8085)
	OpenFinancePluginURL string `env:"OPENFINANCE_PLUGIN_URL" default:"http://localhost:8085"`
	// Shared secret sent as "Authorization: Bearer <token>" on calls to the Open Finance
	// plugin's /v1/internal/* routes. Must match INTERNAL_API_TOKEN there. No default.
	InternalAPIToken string `env:"INTERNAL_API_TOKEN"`

	// Worker Schedule Settings
	SyncIntervalMinutes int `env:"SYNC_INTERVAL_MINUTES" default:"60"`
	WorkerBatchLimit    int `env:"WORKER_BATCH_LIMIT" default:"500"`
}

// GetDatabaseURI resolves the active PostgreSQL connection string.
func (c *Config) GetDatabaseURI() string {
	if strings.TrimSpace(c.DatabaseURL) != "" {
		return c.DatabaseURL
	}
	if strings.TrimSpace(c.DBURI) != "" {
		return c.DBURI
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		c.DBUser, c.DBPassword, c.DBHost, c.DBPort, c.DBName, c.DBSSLMode,
	)
}

// Validate ensures all mandatory configurations are present and valid.
func (c *Config) Validate() error {
	if len(c.CredentialsEncryptionKey) != 32 && len(c.CredentialsEncryptionKey) != 64 {
		return fmt.Errorf("config: CREDENTIALS_ENCRYPTION_KEY must be 32 raw bytes or 64 hex characters (received %d bytes)", len(c.CredentialsEncryptionKey))
	}
	if strings.TrimSpace(c.MidazOrganizationID) == "" {
		return fmt.Errorf("config: MIDAZ_ORGANIZATION_ID is required")
	}
	if strings.TrimSpace(c.MidazLedgerID) == "" {
		return fmt.Errorf("config: MIDAZ_LEDGER_ID is required")
	}
	if strings.TrimSpace(c.DatabaseURL) == "" && strings.TrimSpace(c.DBURI) == "" && c.DBPassword == "" {
		return fmt.Errorf("config: DB_PASSWORD is required when DATABASE_URL/DB_URI is not set")
	}
	if strings.TrimSpace(c.OpenFinancePluginURL) != "" && len(c.InternalAPIToken) < MinSecretLength {
		return fmt.Errorf("config: INTERNAL_API_TOKEN must be set (at least %d characters) when OPENFINANCE_PLUGIN_URL is set", MinSecretLength)
	}
	if c.MatcherWebhookSecret != "" && len(c.MatcherWebhookSecret) < MinSecretLength {
		return fmt.Errorf("config: MATCHER_WEBHOOK_SECRET must be at least %d characters", MinSecretLength)
	}
	return nil
}
