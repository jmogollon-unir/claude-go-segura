// Package handlers expone la API REST y el panel web.
package handlers

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"

	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// maxBodyBytes limita el tamaño de cualquier petición. Debe admitir un ticket con
// todos los campos al máximo: cada carácter puede ocupar 12 bytes codificado en
// un formulario o escapado en JSON, unos 66 KB en total.
const maxBodyBytes = 128 << 10

// Services son las dependencias de la capa HTTP.
type Services struct {
	Auth          *services.Auth
	Organizations *services.Organizations
	Members       *services.Members
	Tickets       *services.Tickets
	Exports       *services.Exports
	Audit         *services.Auditor
	Notifications *services.Notifier
}

type handler struct {
	auth    *services.Auth
	orgs    *services.Organizations
	members *services.Members
	tickets *services.Tickets
	exports *services.Exports
	audit   *services.Auditor
	notices *services.Notifier
	csrfKey []byte // firma los tokens CSRF; nuevo en cada arranque
}

// New construye el manejador HTTP de la aplicación.
func New(s Services) http.Handler {
	h := &handler{auth: s.Auth, orgs: s.Organizations, members: s.Members,
		tickets: s.Tickets, exports: s.Exports,
		audit: s.Audit, notices: s.Notifications, csrfKey: []byte(rand.Text())}
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/auth/register", h.apiRegister)
	mux.HandleFunc("POST /api/v1/auth/login", h.apiLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", h.apiLogout)
	mux.HandleFunc("GET /api/v1/auth/me", h.apiMe)
	mux.HandleFunc("POST /api/v1/auth/password-recovery", h.apiRecovery)
	mux.HandleFunc("POST /api/v1/auth/password-reset", h.apiReset)

	mux.HandleFunc("PATCH /api/v1/auth/me", h.apiUpdateMe)

	mux.HandleFunc("POST /api/v1/organizations", h.apiCreateOrganization)
	mux.HandleFunc("GET /api/v1/organizations", h.apiListOrganizations)
	mux.HandleFunc("GET /api/v1/organizations/{orgID}", h.apiGetOrganization)
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/deactivate", h.apiDeactivateOrganization)

	mux.HandleFunc("GET /api/v1/organizations/{orgID}/users", h.apiListUsers)
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/invitations", h.apiInvite)
	mux.HandleFunc("PUT /api/v1/organizations/{orgID}/users/{userID}/role", h.apiChangeRole)
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/users/{userID}/deactivate", h.apiSetActive(false))
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/users/{userID}/reactivate", h.apiSetActive(true))
	mux.HandleFunc("POST /api/v1/invitations/accept", h.apiAcceptInvitation)

	mux.HandleFunc("POST /api/v1/tickets", h.apiCreateTicket)
	mux.HandleFunc("GET /api/v1/tickets", h.apiListTickets)
	mux.HandleFunc("GET /api/v1/tickets/stats", h.apiTicketStats)
	mux.HandleFunc("GET /api/v1/tickets/{ticketID}", h.apiGetTicket)
	mux.HandleFunc("PATCH /api/v1/tickets/{ticketID}", h.apiUpdateTicket)
	mux.HandleFunc("PUT /api/v1/tickets/{ticketID}/status", h.apiSetTicketStatus)
	mux.HandleFunc("PUT /api/v1/tickets/{ticketID}/assignee", h.apiAssignTicket)
	mux.HandleFunc("DELETE /api/v1/tickets/{ticketID}", h.apiDeleteTicket)

	// La auditoría solo se lee: no existen rutas para modificarla ni borrarla.
	mux.HandleFunc("GET /api/v1/audit", h.apiAudit)
	mux.HandleFunc("GET /app/audit", h.webAudit)
	mux.HandleFunc("GET /api/v1/notifications", h.apiNotifications)

	mux.HandleFunc("GET /api/v1/exports/tickets", h.apiExportTickets)
	mux.HandleFunc("GET /api/v1/reports/monthly", h.apiMonthlyReport)
	mux.HandleFunc("GET /api/v1/reports/monthly/export", h.apiExportMonthly)

	mux.HandleFunc("GET /app/export", h.webExportPage)
	mux.HandleFunc("GET /app/export/tickets", h.webExportTickets)
	mux.HandleFunc("GET /app/export/monthly", h.webExportMonthly)

	mux.HandleFunc("GET /app/tickets", h.webTickets)
	mux.HandleFunc("POST /app/tickets", h.webCreateTicket)
	mux.HandleFunc("GET /app/tickets/new", h.webNewTicket)
	mux.HandleFunc("GET /app/tickets/{ticketID}", h.webEditTicket)
	mux.HandleFunc("POST /app/tickets/{ticketID}", h.webUpdateTicket)
	mux.HandleFunc("POST /app/tickets/{ticketID}/status", h.webTicketStatus)
	mux.HandleFunc("POST /app/tickets/{ticketID}/assignee", h.webTicketAssignee)

	mux.HandleFunc("GET /app/users", h.webUsersIndex)
	mux.HandleFunc("GET /app/organizations/{orgID}/users", h.webUsers)
	mux.HandleFunc("POST /app/organizations/{orgID}/invitations", h.webInvite)
	mux.HandleFunc("GET /app/invitations/accept", h.webAcceptPage)
	mux.HandleFunc("POST /app/invitations/accept", h.webAccept)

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
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeErrorBody(w, http.StatusForbidden, "forbidden", "petición rechazada")
	}))
	// secureHeaders va por fuera para cubrir también errores y pánicos.
	return secureHeaders(logRequests(recoverPanics(csrf.Handler(mux))))
}

// classify traduce un error de servicio a estado, código y mensaje públicos.
func classify(w http.ResponseWriter, r *http.Request, err error) (int, string, string) {
	var (
		invalid *services.ValidationError
		limited *services.RateLimitError
		tooBig  *http.MaxBytesError
		clash   *services.ConflictError
		huge    *services.ExportTooLargeError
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
	case errors.As(err, &huge):
		return http.StatusUnprocessableEntity, "export_too_large", huge.Message
	case errors.As(err, &clash):
		return http.StatusConflict, "conflict", clash.Message
	case errors.Is(err, services.ErrForbidden):
		return http.StatusForbidden, "forbidden", err.Error()
	case errors.Is(err, services.ErrNotFound):
		return http.StatusNotFound, "not_found", err.Error()
	case errors.Is(err, services.ErrInvalidInvitation):
		return http.StatusBadRequest, "invalid_invitation", err.Error()
	case errors.Is(err, services.ErrInvalidCode):
		return http.StatusBadRequest, "invalid_code", err.Error()
	default:
		slog.ErrorContext(r.Context(), "error interno", "path", r.URL.Path, "error", err)
		return http.StatusInternalServerError, "internal_error", "se ha producido un error interno"
	}
}

// pathID lee un identificador de la ruta; si no es válido devuelve 0, que no
// corresponde a ningún registro.
func pathID(r *http.Request, name string) int64 {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		return 0
	}
	return id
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
