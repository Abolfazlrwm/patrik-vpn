package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func base() map[string]string {
	return map[string]string{
		"PATRIK_DATABASE_URL": "postgres://x",
		"PATRIK_JWT_KEYS":     "k1:" + strings.Repeat("A", 44),
		"PATRIK_DATA_KEYS":    "d1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Env != EnvDevelopment || c.PaymentProvider != "sandbox" || c.CookieSecure || !c.AutoMigrate {
		t.Fatalf("unexpected defaults %+v", c)
	}
}

func TestLoadRejectsInsecureProduction(t *testing.T) {
	m := base()
	m["PATRIK_ENV"] = "production"
	_, err := Load(env(m))
	if err == nil {
		t.Fatal("production with sandbox payments/http URLs/no SMTP must fail")
	}
	for _, want := range []string{"sandbox is not allowed", "https", "SMTP"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestLoadValidatesKeysAndOrigins(t *testing.T) {
	m := base()
	m["PATRIK_JWT_KEYS"] = "k1:c2hvcnQ="
	m["PATRIK_CORS_ORIGINS"] = "*"
	m["PATRIK_DATA_KEYS"] = "d1:c2hvcnQ="
	_, err := Load(env(m))
	if err == nil || !strings.Contains(err.Error(), "at least 32 bytes") || !strings.Contains(err.Error(), "wildcards") ||
		!strings.Contains(err.Error(), "exactly 32 bytes") {
		t.Fatalf("expected key/origin errors, got %v", err)
	}
}
