package bootstrap

import (
	"fmt"
	"strings"
)

const ApplicationName = "plugin-openfinance"

// MinSecretLength is the minimum length accepted for shared secrets loaded from env.
const MinSecretLength = 32

// Config encapsulates all environment configurations for the Open Finance Plugin.
type Config struct {
	EnvName       string `env:"ENV_NAME" default:"development"`
	LogLevel      string `env:"LOG_LEVEL" default:"info"`
	ServerAddress string `env:"SERVER_ADDRESS" default:"0.0.0.0:8085"`
	PluginHost    string `env:"PLUGIN_HOST" default:"http://localhost:8085"`

	// Provider selection: 'openfinance' or 'pluggy'
	Provider string `env:"PROVIDER" default:"openfinance"`

	// Sync scheduling
	SyncIntervalMinutes int `env:"SYNC_INTERVAL_MINUTES" default:"60"`
	LookbackWindowHours int `env:"LOOKBACK_WINDOW_HOURS" default:"24"`

	// PostgreSQL Database Settings (URL connection string takes precedence over discrete DB_* parameters)
	DatabaseURL   string `env:"DATABASE_URL" default:""`
	DBURI         string `env:"DB_URI" default:""`
	DBHost        string `env:"DB_HOST" default:"localhost"`
	DBPort        string `env:"DB_PORT" default:"5432"`
	DBUser        string `env:"DB_USER" default:"midaz"`
	DBPassword    string `env:"DB_PASSWORD"` // required unless DATABASE_URL/DB_URI is set; no default
	DBName        string `env:"DB_NAME" default:"plugin_openfinance"`
	DBSSLMode     string `env:"DB_SSLMODE" default:"disable"`
	DBAutoMigrate bool   `env:"DB_AUTO_MIGRATE" default:"true"`

	// Midaz Core Settings
	MidazOnboardingURL  string `env:"MIDAZ_ONBOARDING_URL" default:"http://localhost:3000"`
	MidazTransactionURL string `env:"MIDAZ_TRANSACTION_URL" default:"http://localhost:3001"`
	MidazOrganizationID string `env:"MIDAZ_ORGANIZATION_ID"`
	MidazLedgerID       string `env:"MIDAZ_LEDGER_ID"`
	MidazAuthToken      string `env:"MIDAZ_AUTH_TOKEN" default:""`
	// TTL (seconds) of the X-Idempotency key kept by Midaz in Redis. 0 = DefaultMidazIdempotencyTTLSeconds.
	MidazIdempotencyTTLSeconds int `env:"MIDAZ_IDEMPOTENCY_TTL_SECONDS" default:"86400"`
	// Account type used for mother accounts and Open Finance subaccounts created on connect
	MidazAccountType string `env:"MIDAZ_ACCOUNT_TYPE" default:"deposit"`

	// Direct Open Finance Settings
	OpenFinanceEnvironment   string `env:"OPENFINANCE_ENVIRONMENT" default:"sandbox"`
	OpenFinanceDirectoryURL  string `env:"OPENFINANCE_DIRECTORY_URL" default:"https://matls-auth.sandbox.directory.openbankingbrasil.org.br"`
	OpenFinanceClientID      string `env:"OPENFINANCE_CLIENT_ID" default:""`
	OpenFinanceTransportCert string `env:"OPENFINANCE_TRANSPORT_CERT_PATH" default:""`
	OpenFinanceTransportKey  string `env:"OPENFINANCE_TRANSPORT_KEY_PATH" default:""`
	OpenFinanceSigningCert   string `env:"OPENFINANCE_SIGNING_CERT_PATH" default:""`
	OpenFinanceSigningKey    string `env:"OPENFINANCE_SIGNING_KEY_PATH" default:""`

	// Pluggy Aggregator Settings
	PluggyBaseURL      string `env:"PLUGGY_BASE_URL" default:"https://api.pluggy.ai"`
	PluggyClientID     string `env:"PLUGGY_CLIENT_ID" default:""`
	PluggyClientSecret string `env:"PLUGGY_CLIENT_SECRET" default:""`
	// Signing secret(s) of the Pluggy application (whsec_...), comma-separated during rotation.
	// Required whenever the Pluggy webhook endpoint is enabled.
	PluggyWebhookSecret string `env:"PLUGGY_WEBHOOK_SECRET"`

	// Shared secret of the Arcv internal API, required as "Authorization: Bearer <token>" on
	// /v1/internal/* (called by the Arcv reconciler and by the receivables plugin). Same value
	// in both plugins and in the reconciler. Required, no default.
	InternalAPIToken string `env:"INTERNAL_API_TOKEN"`

	// Secret of the Arcv gateway, the only public entry point. Requests with it act for the company
	// in X-Arcv-Company-Id. Empty = the user-facing /v1 routes only accept INTERNAL_API_TOKEN.
	GatewayAPIToken string `env:"GATEWAY_API_TOKEN"`

	// Telemetry & Logging
	OtelServiceName         string `env:"OTEL_RESOURCE_SERVICE_NAME" default:"plugin-openfinance"`
	OtelLibraryName         string `env:"OTEL_LIBRARY_NAME" default:"midaz-plugin-openfinance"`
	OtelServiceVersion      string `env:"OTEL_RESOURCE_SERVICE_VERSION" default:"v1.0.0"`
	OtelDeploymentEnv       string `env:"OTEL_RESOURCE_DEPLOYMENT_ENVIRONMENT" default:"development"`
	OtelColExporterEndpoint string `env:"OTEL_EXPORTER_OTLP_ENDPOINT" default:""`
	EnableTelemetry         bool   `env:"ENABLE_TELEMETRY" default:"false"`
}

// PostgreSQLDSN builds the PostgreSQL connection string.
// If DATABASE_URL or DB_URI is set, it returns the connection string URL directly.
// Otherwise, it constructs the DSN from individual DB_* environment variables.
func (c *Config) PostgreSQLDSN() string {
	if c.DatabaseURL != "" {
		return c.DatabaseURL
	}
	if c.DBURI != "" {
		return c.DBURI
	}
	return fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		c.DBHost, c.DBPort, c.DBUser, c.DBPassword, c.DBName, c.DBSSLMode)
}

// IsExternalDatabase returns true if an explicit database URL or external connection was configured.
func (c *Config) IsExternalDatabase() bool {
	return c.DatabaseURL != "" || c.DBURI != ""
}

// RedactedPostgreSQLDSN returns a safe representation of the DSN with passwords hidden for logging.
func (c *Config) RedactedPostgreSQLDSN() string {
	if c.DatabaseURL != "" {
		return "DATABASE_URL (configured)"
	}
	if c.DBURI != "" {
		return "DB_URI (configured)"
	}
	return fmt.Sprintf("host=%s port=%s user=%s dbname=%s sslmode=%s",
		c.DBHost, c.DBPort, c.DBUser, c.DBName, c.DBSSLMode)
}

// PluggyEnabled reports whether the Pluggy integration (and its webhook) is active.
func (c *Config) PluggyEnabled() bool {
	return c.PluggyClientID != "" || c.Provider == "pluggy"
}

// PluggyWebhookSecrets returns the configured Pluggy signing secrets.
func (c *Config) PluggyWebhookSecrets() []string {
	var out []string
	for _, s := range strings.Split(c.PluggyWebhookSecret, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Validate fails fast when a secret the plugin depends on is missing, so the
// service never starts with open or default-protected endpoints.
func (c *Config) Validate() error {
	if !c.IsExternalDatabase() && c.DBPassword == "" {
		return fmt.Errorf("config: DB_PASSWORD is required when DATABASE_URL/DB_URI is not set")
	}
	if len(c.InternalAPIToken) < MinSecretLength {
		return fmt.Errorf("config: INTERNAL_API_TOKEN must be set (at least %d characters)", MinSecretLength)
	}
	if c.GatewayAPIToken != "" && len(c.GatewayAPIToken) < MinSecretLength {
		return fmt.Errorf("config: GATEWAY_API_TOKEN must have at least %d characters", MinSecretLength)
	}
	if c.GatewayAPIToken == c.InternalAPIToken {
		return fmt.Errorf("config: GATEWAY_API_TOKEN and INTERNAL_API_TOKEN must be different")
	}
	if c.PluggyEnabled() && len(c.PluggyWebhookSecrets()) == 0 {
		return fmt.Errorf("config: PLUGGY_WEBHOOK_SECRET is required when the Pluggy provider is enabled")
	}
	return nil
}
