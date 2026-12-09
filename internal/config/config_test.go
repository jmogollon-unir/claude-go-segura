package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:8080" || cfg.TokenTTL != time.Hour || cfg.BcryptCost != 12 {
		t.Fatalf("valores por defecto inesperados: %+v", cfg)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []map[string]string{
		{"TICKETFLOW_BCRYPT_COST": "4"},
		{"TICKETFLOW_TOKEN_TTL": "-1h"},
		{"TICKETFLOW_LOGIN_MAX_ATTEMPTS": "0"},
		{"TICKETFLOW_TLS_CERT": "cert.pem"},
		{"TICKETFLOW_LOG_LEVEL": "todo"},
		{"TICKETFLOW_EXPORT_MAX_ROWS": "1000000"},
		{"TICKETFLOW_EXPORT_MAX_BYTES": "0"},
		{"TICKETFLOW_BASE_URL": "javascript:alert(1)"},
		{"TICKETFLOW_BASE_URL": "https://example.com/ruta"},
	}
	for _, c := range cases {
		if _, err := Load(env(c)); err == nil {
			t.Errorf("se esperaba error con %v", c)
		}
	}
}
