// Package config lee la configuración de la aplicación desde variables de entorno.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Config agrupa los parámetros de ejecución.
type Config struct {
	Addr         string
	FixturesDir  string
	SeedPassword string
	TLSCertFile  string
	TLSKeyFile   string
	BaseURL      string // origen público, para los enlaces de los correos

	BcryptCost       int
	TokenTTL         time.Duration
	RecoveryTTL      time.Duration
	MaxLoginAttempts int
	RateWindow       time.Duration
	InvitationTTL    time.Duration
	ExportMaxRows    int
	ExportMaxBytes   int
	LogLevel         slog.Level
}

// Load construye la configuración a partir de getenv (normalmente os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	var errs []error

	str := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	integer := func(key string, def, lowest, highest int) int {
		v := getenv(key)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lowest || n > highest {
			errs = append(errs, fmt.Errorf("%s: debe ser un entero entre %d y %d", key, lowest, highest))
			return def
		}
		return n
	}
	duration := func(key string, def time.Duration) time.Duration {
		v := getenv(key)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			errs = append(errs, fmt.Errorf("%s: debe ser una duración de al menos 1s (por ejemplo 30m)", key))
			return def
		}
		return d
	}

	cfg := Config{
		Addr:             str("TICKETFLOW_ADDR", "127.0.0.1:8080"),
		FixturesDir:      str("TICKETFLOW_FIXTURES_DIR", "fixtures"),
		SeedPassword:     getenv("TICKETFLOW_SEED_PASSWORD"),
		TLSCertFile:      getenv("TICKETFLOW_TLS_CERT"),
		ExportMaxRows:    integer("TICKETFLOW_EXPORT_MAX_ROWS", 5000, 1, 20_000),
		ExportMaxBytes:   integer("TICKETFLOW_EXPORT_MAX_BYTES", 10<<20, 1024, 50<<20),
		TLSKeyFile:       getenv("TICKETFLOW_TLS_KEY"),
		BcryptCost:       integer("TICKETFLOW_BCRYPT_COST", 12, 10, bcrypt.MaxCost),
		TokenTTL:         duration("TICKETFLOW_TOKEN_TTL", time.Hour),
		RecoveryTTL:      duration("TICKETFLOW_RECOVERY_TTL", 15*time.Minute),
		MaxLoginAttempts: integer("TICKETFLOW_LOGIN_MAX_ATTEMPTS", 5, 1, 1000),
		RateWindow:       duration("TICKETFLOW_RATE_WINDOW", 15*time.Minute),
		InvitationTTL:    duration("TICKETFLOW_INVITATION_TTL", 72*time.Hour),
		BaseURL:          strings.TrimRight(str("TICKETFLOW_BASE_URL", "http://localhost:8080"), "/"),
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(str("TICKETFLOW_LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, errors.New("TICKETFLOW_LOG_LEVEL: debe ser debug, info, warn o error"))
	}
	if u, err := url.Parse(cfg.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.Path != "" || u.RawQuery != "" || u.User != nil {
		errs = append(errs, errors.New("TICKETFLOW_BASE_URL: debe ser un origen como https://soporte.example.com"))
	}
	if (cfg.TLSCertFile == "") != (cfg.TLSKeyFile == "") {
		errs = append(errs, errors.New("TICKETFLOW_TLS_CERT y TICKETFLOW_TLS_KEY deben definirse juntas"))
	}
	return cfg, errors.Join(errs...)
}
