// Package config loads and validates the API server configuration from
// environment variables. All secrets are supplied through the environment (or a
// secrets manager that populates it); nothing secret has a default value.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Environment names.
const (
	EnvDevelopment = "development"
	EnvStaging     = "staging"
	EnvProduction  = "production"
	EnvTest        = "test"
)

// Config is the fully validated runtime configuration of the API server.
type Config struct {
	Env         string
	HTTPAddr    string
	MetricsAddr string
	LogLevel    string

	PublicBaseURL string // externally visible API URL, e.g. https://api.example.com
	WebBaseURL    string // customer website URL used in e-mail links

	DatabaseURL string
	RedisURL    string // optional; enables distributed rate limiting and node fan-out
	AutoMigrate bool
	RunWorkers  bool

	JWTKeys         map[string][]byte // kid -> HMAC key (>= 32 bytes)
	JWTActiveKID    string
	JWTIssuer       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration

	DataKeys      map[string][]byte // key id -> AES-256 key for encrypting secrets at rest
	DataActiveKey string

	CORSOrigins    []string
	TrustedProxies []netip.Prefix
	CookieSecure   bool
	CookieDomain   string

	RequireEmailVerification bool

	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string

	PaymentProvider     string // "sandbox" (non-production only) or "stripe"
	StripeSecretKey     string
	StripeWebhookSecret string
	StripePrices        map[string]string // plan id -> Stripe price id

	ConnectionHistoryRetention time.Duration
	SecurityEventRetention     time.Duration
	AuditLogRetention          time.Duration
	NodeOfflineAfter           time.Duration
	PeerIdleRevokeAfter        time.Duration
}

// IsProduction reports whether strict production checks apply.
func (c *Config) IsProduction() bool { return c.Env == EnvProduction }

// Load reads configuration using getenv (normally os.Getenv).
func Load(getenv func(string) string) (*Config, error) {
	var errs []error
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	dur := func(key string, def time.Duration) time.Duration {
		raw := get(key, "")
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: invalid duration %q", key, raw))
			return def
		}
		return d
	}
	boolean := func(key string, def bool) bool {
		raw := get(key, "")
		if raw == "" {
			return def
		}
		b, err := strconv.ParseBool(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid boolean %q", key, raw))
			return def
		}
		return b
	}

	c := &Config{
		Env:           get("PATRIK_ENV", EnvDevelopment),
		HTTPAddr:      get("PATRIK_HTTP_ADDR", ":8080"),
		MetricsAddr:   get("PATRIK_METRICS_ADDR", "127.0.0.1:9091"),
		LogLevel:      get("PATRIK_LOG_LEVEL", "info"),
		PublicBaseURL: strings.TrimRight(get("PATRIK_PUBLIC_BASE_URL", "http://localhost:8080"), "/"),
		WebBaseURL:    strings.TrimRight(get("PATRIK_WEB_BASE_URL", "http://localhost:3000"), "/"),
		DatabaseURL:   get("PATRIK_DATABASE_URL", ""),
		RedisURL:      get("PATRIK_REDIS_URL", ""),
		JWTIssuer:     get("PATRIK_JWT_ISSUER", "patrik-vpn"),
		CookieDomain:  get("PATRIK_COOKIE_DOMAIN", ""),
		SMTPHost:      get("PATRIK_SMTP_HOST", ""),
		SMTPUsername:  get("PATRIK_SMTP_USERNAME", ""),
		SMTPPassword:  get("PATRIK_SMTP_PASSWORD", ""),
		SMTPFrom:      get("PATRIK_SMTP_FROM", "PATRIK VPN <no-reply@localhost>"),

		PaymentProvider:     get("PATRIK_PAYMENT_PROVIDER", "sandbox"),
		StripeSecretKey:     get("PATRIK_STRIPE_SECRET_KEY", ""),
		StripeWebhookSecret: get("PATRIK_STRIPE_WEBHOOK_SECRET", ""),
	}
	switch c.Env {
	case EnvDevelopment, EnvStaging, EnvProduction, EnvTest:
	default:
		errs = append(errs, fmt.Errorf("PATRIK_ENV: unknown environment %q", c.Env))
	}
	prod := c.Env == EnvProduction

	c.AutoMigrate = boolean("PATRIK_AUTO_MIGRATE", !prod)
	c.RunWorkers = boolean("PATRIK_RUN_WORKERS", true)
	c.CookieSecure = boolean("PATRIK_COOKIE_SECURE", prod || c.Env == EnvStaging)
	c.RequireEmailVerification = boolean("PATRIK_REQUIRE_EMAIL_VERIFICATION", prod)
	c.AccessTokenTTL = dur("PATRIK_ACCESS_TOKEN_TTL", 15*time.Minute)
	c.RefreshTokenTTL = dur("PATRIK_REFRESH_TOKEN_TTL", 30*24*time.Hour)
	c.ConnectionHistoryRetention = dur("PATRIK_CONNECTION_HISTORY_RETENTION", 30*24*time.Hour)
	c.SecurityEventRetention = dur("PATRIK_SECURITY_EVENT_RETENTION", 90*24*time.Hour)
	c.AuditLogRetention = dur("PATRIK_AUDIT_LOG_RETENTION", 365*24*time.Hour)
	c.NodeOfflineAfter = dur("PATRIK_NODE_OFFLINE_AFTER", 90*time.Second)
	c.PeerIdleRevokeAfter = dur("PATRIK_PEER_IDLE_REVOKE_AFTER", 30*24*time.Hour)

	port, err := strconv.Atoi(get("PATRIK_SMTP_PORT", "587"))
	if err != nil || port <= 0 || port > 65535 {
		errs = append(errs, errors.New("PATRIK_SMTP_PORT: invalid port"))
	}
	c.SMTPPort = port

	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("PATRIK_DATABASE_URL is required"))
	}

	c.JWTKeys, c.JWTActiveKID, err = parseKeyRing(get("PATRIK_JWT_KEYS", ""), get("PATRIK_JWT_ACTIVE_KID", ""), 32, 0)
	if err != nil {
		errs = append(errs, fmt.Errorf("PATRIK_JWT_KEYS: %w", err))
	}
	c.DataKeys, c.DataActiveKey, err = parseKeyRing(get("PATRIK_DATA_KEYS", ""), get("PATRIK_DATA_ACTIVE_KEY", ""), 32, 32)
	if err != nil {
		errs = append(errs, fmt.Errorf("PATRIK_DATA_KEYS: %w", err))
	}

	for _, o := range splitList(get("PATRIK_CORS_ORIGINS", "")) {
		u, perr := url.Parse(o)
		if perr != nil || u.Scheme == "" || u.Host == "" || o == "*" {
			errs = append(errs, fmt.Errorf("PATRIK_CORS_ORIGINS: invalid origin %q (wildcards are not allowed)", o))
			continue
		}
		c.CORSOrigins = append(c.CORSOrigins, strings.TrimRight(o, "/"))
	}
	for _, p := range splitList(get("PATRIK_TRUSTED_PROXIES", "")) {
		pfx, perr := netip.ParsePrefix(p)
		if perr != nil {
			errs = append(errs, fmt.Errorf("PATRIK_TRUSTED_PROXIES: invalid CIDR %q", p))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, pfx.Masked())
	}

	c.StripePrices = map[string]string{}
	for _, kv := range splitList(get("PATRIK_STRIPE_PRICES", "")) {
		plan, price, ok := strings.Cut(kv, "=")
		if !ok || plan == "" || price == "" {
			errs = append(errs, fmt.Errorf("PATRIK_STRIPE_PRICES: expected plan=price, got %q", kv))
			continue
		}
		c.StripePrices[plan] = price
	}

	switch c.PaymentProvider {
	case "sandbox":
		if prod {
			errs = append(errs, errors.New("PATRIK_PAYMENT_PROVIDER=sandbox is not allowed in production"))
		}
	case "stripe":
		if c.StripeSecretKey == "" || c.StripeWebhookSecret == "" {
			errs = append(errs, errors.New("stripe provider requires PATRIK_STRIPE_SECRET_KEY and PATRIK_STRIPE_WEBHOOK_SECRET"))
		}
	default:
		errs = append(errs, fmt.Errorf("PATRIK_PAYMENT_PROVIDER: unknown provider %q", c.PaymentProvider))
	}

	if prod {
		if !strings.HasPrefix(c.PublicBaseURL, "https://") || !strings.HasPrefix(c.WebBaseURL, "https://") {
			errs = append(errs, errors.New("production requires https PATRIK_PUBLIC_BASE_URL and PATRIK_WEB_BASE_URL"))
		}
		if !c.CookieSecure {
			errs = append(errs, errors.New("production requires PATRIK_COOKIE_SECURE=true"))
		}
		if c.SMTPHost == "" {
			errs = append(errs, errors.New("production requires PATRIK_SMTP_HOST for account e-mails"))
		}
	}
	return c, errors.Join(errs...)
}

// parseKeyRing parses "kid1:base64,kid2:base64". exact > 0 requires that exact
// key length; otherwise min applies.
func parseKeyRing(raw, active string, min, exact int) (map[string][]byte, string, error) {
	if raw == "" {
		return nil, "", errors.New("at least one key is required (format kid:base64key)")
	}
	keys := map[string][]byte{}
	var first string
	for _, item := range splitList(raw) {
		kid, b64, ok := strings.Cut(item, ":")
		if !ok || kid == "" {
			return nil, "", fmt.Errorf("invalid key entry (expected kid:base64)")
		}
		key, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			key, err = base64.RawURLEncoding.DecodeString(b64)
		}
		if err != nil {
			return nil, "", fmt.Errorf("key %q is not valid base64", kid)
		}
		if exact > 0 && len(key) != exact {
			return nil, "", fmt.Errorf("key %q must be exactly %d bytes", kid, exact)
		}
		if len(key) < min {
			return nil, "", fmt.Errorf("key %q must be at least %d bytes", kid, min)
		}
		if _, dup := keys[kid]; dup {
			return nil, "", fmt.Errorf("duplicate key id %q", kid)
		}
		keys[kid] = key
		if first == "" {
			first = kid
		}
	}
	if active == "" {
		active = first
	}
	if _, ok := keys[active]; !ok {
		return nil, "", fmt.Errorf("active key id %q not present", active)
	}
	return keys, active, nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
