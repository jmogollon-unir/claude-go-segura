// Package handlers expone la API REST y el panel web.
package handlers

import (
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"

	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// maxBodyBytes limita el tamaño de cualquier petición.
const maxBodyBytes = 16 << 10

type handler struct{ auth *services.Auth }

// New construye el manejador HTTP de la aplicación.
func New(auth *services.Auth) http.Handler {
	h := &handler{auth: auth}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/register", h.apiRegister)
	mux.HandleFunc("POST /api/v1/auth/login", h.apiLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", h.apiLogout)
	mux.HandleFunc("GET /api/v1/auth/me", h.apiMe)
	mux.HandleFunc("POST /api/v1/auth/password-recovery", h.apiRecovery)
	mux.HandleFunc("POST /api/v1/auth/password-reset", h.apiReset)

	mux.HandleFunc("GET /app", h.webHome)
	mux.HandleFunc("GET /app/{$}", h.webHome)
	mux.HandleFunc("GET /app/register", h.webPage("register"))
	mux.HandleFunc("POST /app/register", h.webRegister)
	mux.HandleFunc("GET /app/login", h.webLoginPage)
	mux.HandleFunc("POST /app/login", h.webLogin)
	mux.HandleFunc("POST /app/logout", h.webLogout)
	mux.HandleFunc("GET /app/recovery", h.webPage("recovery"))
	mux.HandleFunc("POST /app/recovery", h.webRecovery)
	mux.HandleFunc("GET /app/recovery/reset", h.webPage("reset"))
	mux.HandleFunc("POST /app/recovery/reset", h.webReset)

	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(templates.Static())))

	// CrossOriginProtection rechaza las peticiones de escritura que un navegador
	// envía desde otro origen (CSRF).
	return logRequests(recoverPanics(secureHeaders(http.NewCrossOriginProtection().Handler(mux))))
}

// classify traduce un error de servicio a estado, código y mensaje públicos.
func classify(w http.ResponseWriter, r *http.Request, err error) (int, string, string) {
	var (
		invalid *services.ValidationError
		limited *services.RateLimitError
		tooBig  *http.MaxBytesError
	)
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest, "validation_error", invalid.Message
	case errors.As(err, &limited):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		return http.StatusTooManyRequests, "rate_limited", limited.Error()
	case errors.As(err, &tooBig):
		return http.StatusRequestEntityTooLarge, "body_too_large", "la petición es demasiado grande"
	case errors.Is(err, services.ErrInvalidCredentials):
		return http.StatusUnauthorized, "invalid_credentials", err.Error()
	case errors.Is(err, services.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized", err.Error()
	case errors.Is(err, services.ErrInvalidCode):
		return http.StatusBadRequest, "invalid_code", err.Error()
	default:
		slog.ErrorContext(r.Context(), "error interno", "path", r.URL.Path, "error", err)
		return http.StatusInternalServerError, "internal_error", "se ha producido un error interno"
	}
}

// clientIP usa la dirección de la conexión. No se confía en X-Forwarded-For,
// que el cliente puede falsificar.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
