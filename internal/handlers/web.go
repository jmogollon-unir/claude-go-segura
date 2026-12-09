package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

const sessionCookie = "ticketflow_session"

var roleNames = map[models.Role]string{
	models.RoleGlobalAdmin: "Administrador global",
	models.RoleOrgAdmin:    "Administrador de organización",
	models.RoleAgent:       "Agente de soporte",
	models.RoleClient:      "Cliente",
}

func render(w http.ResponseWriter, status int, name string, data templates.Page) {
	var buf bytes.Buffer
	if err := templates.Render(&buf, name, data); err != nil {
		slog.Error("no se pudo renderizar la plantilla", "template", name, "error", err)
		http.Error(w, "se ha producido un error interno", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func renderError(w http.ResponseWriter, r *http.Request, name string, data templates.Page, err error) {
	status, _, message := classify(w, r, err)
	data.Error = message
	render(w, status, name, data)
}

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "formulario no válido", http.StatusBadRequest)
		return false
	}
	return true
}

func (h *handler) webPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		render(w, http.StatusOK, name, templates.Page{})
	}
}

func (h *handler) webLoginPage(w http.ResponseWriter, r *http.Request) {
	var data templates.Page
	// El texto sale de una lista fija, nunca del parámetro.
	switch r.URL.Query().Get("notice") {
	case "registered":
		data.Notice = registerMessage
	case "reset":
		data.Notice = resetMessage
	case "accepted":
		data.Notice = acceptedMessage
	}
	render(w, http.StatusOK, "login", data)
}

func (h *handler) webRegister(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	data := templates.Page{Email: r.PostForm.Get("email"), Name: r.PostForm.Get("name")}
	if err := h.auth.Register(r.Context(), clientIP(r), data.Email, data.Name, r.PostForm.Get("password")); err != nil {
		renderError(w, r, "register", data, err)
		return
	}
	http.Redirect(w, r, "/app/login?notice=registered", http.StatusSeeOther)
}

func (h *handler) webLogin(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	data := templates.Page{Email: r.PostForm.Get("email")}
	token, err := h.auth.Login(r.Context(), clientIP(r), data.Email, r.PostForm.Get("password"), models.SessionWeb)
	if err != nil {
		renderError(w, r, "login", data, err)
		return
	}
	// La sesión anterior de este navegador deja de ser válida.
	if old, err := r.Cookie(sessionCookie); err == nil {
		if err := h.auth.Logout(r.Context(), old.Value); err != nil {
			slog.ErrorContext(r.Context(), "no se pudo revocar la sesión anterior", "error", err)
		}
	}
	setSessionCookie(w, token.Value, token.ExpiresAt, 0)
	http.Redirect(w, r, "/app", http.StatusSeeOther)
}

// webSession autentica la cookie del panel. Si no es válida, redirige al inicio
// de sesión y devuelve false.
func (h *handler) webSession(w http.ResponseWriter, r *http.Request) (models.User, string, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return models.User{}, "", false
	}
	user, err := h.auth.Authenticate(r.Context(), cookie.Value, models.SessionWeb)
	if errors.Is(err, services.ErrUnauthorized) {
		setSessionCookie(w, "", time.Time{}, -1)
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return models.User{}, "", false
	}
	if err != nil {
		webFail(w, r, err)
		return models.User{}, "", false
	}
	return user, cookie.Value, true
}

// csrfToken deriva de la sesión un token que otro origen no puede conocer.
func (h *handler) csrfToken(session string) string {
	mac := hmac.New(sha256.New, h.csrfKey)
	mac.Write([]byte(session))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// webPost autentica un formulario del panel y exige su token CSRF.
func (h *handler) webPost(w http.ResponseWriter, r *http.Request) (models.User, string, bool) {
	user, session, ok := h.webSession(w, r)
	if !ok || !parseForm(w, r) {
		return models.User{}, "", false
	}
	if !hmac.Equal([]byte(r.PostForm.Get("csrf_token")), []byte(h.csrfToken(session))) {
		render(w, http.StatusForbidden, "error", templates.Page{
			Error: "El formulario ha caducado. Vuelve a cargar la página.",
		})
		return models.User{}, "", false
	}
	return user, session, true
}

func webFail(w http.ResponseWriter, r *http.Request, err error) {
	renderError(w, r, "error", templates.Page{}, err)
}

func (h *handler) webHome(w http.ResponseWriter, r *http.Request) {
	user, session, ok := h.webSession(w, r)
	if !ok {
		return
	}
	render(w, http.StatusOK, "home", templates.Page{
		Name: user.Name, Email: user.Email, RoleName: roleNames[user.Role],
		CSRF:      h.csrfToken(session),
		ShowUsers: user.Role == models.RoleOrgAdmin || user.Role == models.RoleGlobalAdmin,
	})
}

func (h *handler) webLogout(w http.ResponseWriter, r *http.Request) {
	_, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	if err := h.auth.Logout(r.Context(), session); err != nil {
		webFail(w, r, err)
		return
	}
	setSessionCookie(w, "", time.Time{}, -1)
	http.Redirect(w, r, "/app/login", http.StatusSeeOther)
}

func (h *handler) webRecovery(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	data := templates.Page{Email: r.PostForm.Get("email")}
	if err := h.auth.RequestRecovery(r.Context(), clientIP(r), data.Email); err != nil {
		renderError(w, r, "recovery", data, err)
		return
	}
	data.Notice = recoveryMessage
	render(w, http.StatusOK, "reset", data)
}

func (h *handler) webReset(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	data := templates.Page{Email: r.PostForm.Get("email")}
	err := h.auth.ResetPassword(r.Context(), clientIP(r), data.Email,
		r.PostForm.Get("code"), r.PostForm.Get("password"))
	if err != nil {
		renderError(w, r, "reset", data, err)
		return
	}
	http.Redirect(w, r, "/app/login?notice=reset", http.StatusSeeOther)
}

// setSessionCookie fija o borra (maxAge < 0) la cookie de sesión.
func setSessionCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}
