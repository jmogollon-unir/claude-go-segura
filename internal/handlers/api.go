package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

type credentials struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type recoveryRequest struct {
	Email string `json:"email"`
}

type resetRequest struct {
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

type messageResponse struct {
	Message string `json:"message"`
}

const (
	registerMessage = "Solicitud recibida. Si el correo no estaba registrado, ya puedes iniciar sesión."
	recoveryMessage = "Si el correo está registrado, recibirás un código de recuperación."
	resetMessage    = "Contraseña actualizada. Inicia sesión de nuevo."
)

func (h *handler) apiRegister(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := h.auth.Register(r.Context(), clientIP(r), in.Email, in.Name, in.Password); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, messageResponse{registerMessage})
}

func (h *handler) apiLogin(w http.ResponseWriter, r *http.Request) {
	var in loginRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	token, err := h.auth.Login(r.Context(), clientIP(r), in.Email, in.Password, models.SessionAPI)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, loginResponse{token.Value, "Bearer", token.ExpiresAt})
}

func (h *handler) apiLogout(w http.ResponseWriter, r *http.Request) {
	token, _, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	if err := h.auth.Logout(r.Context(), token); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) apiMe(w http.ResponseWriter, r *http.Request) {
	if _, user, ok := h.requireBearer(w, r); ok {
		writeJSON(w, http.StatusOK, user)
	}
}

func (h *handler) apiRecovery(w http.ResponseWriter, r *http.Request) {
	var in recoveryRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := h.auth.RequestRecovery(r.Context(), clientIP(r), in.Email); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, messageResponse{recoveryMessage})
}

func (h *handler) apiReset(w http.ResponseWriter, r *http.Request) {
	var in resetRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := h.auth.ResetPassword(r.Context(), clientIP(r), in.Email, in.Code, in.Password); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, messageResponse{resetMessage})
}

// requireBearer autentica la petición con la cabecera Authorization.
func (h *handler) requireBearer(w http.ResponseWriter, r *http.Request) (string, models.User, bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		token = ""
	}
	user, err := h.auth.Authenticate(r.Context(), token, models.SessionAPI)
	if err != nil {
		if errors.Is(err, services.ErrUnauthorized) {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		writeError(w, r, err)
		return "", models.User{}, false
	}
	return token, user, true
}

// decodeJSON lee un único objeto JSON sin campos desconocidos. Si falla,
// responde y devuelve false.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writeErrorBody(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "se requiere application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if _, extra := dec.Token(); extra != io.EOF {
			err = errors.New("datos tras el objeto")
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, r, err)
		} else {
			writeErrorBody(w, http.StatusBadRequest, "invalid_json", "el cuerpo JSON no es válido")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// El estado ya se ha enviado: un fallo de escritura no es recuperable.
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := classify(w, r, err)
	writeErrorBody(w, status, code, message)
}

func writeErrorBody(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]map[string]string{
		"error": {"code": code, "message": message},
	})
}
