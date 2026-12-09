package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/database"
	"ticketflow/internal/mail"
	"ticketflow/internal/repositories"
	"ticketflow/internal/services"
)

const (
	testEmail = "lucia@example.com"
	testPass  = "Correcta-Bateria-42"
	newPass   = "Otra-Clave-Segura-77"
)

func setup(t *testing.T) (http.Handler, *mail.Memory) {
	t.Helper()
	db, err := database.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box := &mail.Memory{}
	auth, err := services.NewAuth(repositories.NewUsers(db.DB), repositories.NewSessions(db.DB),
		repositories.NewRecoveryCodes(db.DB), box,
		services.NewAuditor(repositories.NewAudit(db.DB), nil), services.Options{
			BcryptCost: bcrypt.MinCost, TokenTTL: time.Hour, RecoveryTTL: 15 * time.Minute,
			MaxLoginAttempts: 3, RateWindow: 15 * time.Minute,
		})
	if err != nil {
		t.Fatal(err)
	}
	return New(Services{Auth: auth}), box
}

func call(h http.Handler, method, path, body string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	return call(h, "POST", path, body, map[string]string{"Content-Type": "application/json"})
}

func postForm(h http.Handler, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return call(h, "POST", path, form.Encode(),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, cookies...)
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("estado %d, se esperaba %d: %s", rec.Code, status, rec.Body)
	}
}

const (
	registerBody = `{"email":"lucia@example.com","name":"Lucía","password":"Correcta-Bateria-42"}`
	loginBody    = `{"email":"lucia@example.com","password":"Correcta-Bateria-42"}`
)

func recoveryCode(t *testing.T, box *mail.Memory) string {
	t.Helper()
	messages := box.Messages()
	if len(messages) == 0 {
		t.Fatal("no hay correos")
	}
	match := regexp.MustCompile(`es: ([A-Z2-7]+)`).FindStringSubmatch(messages[len(messages)-1].Body)
	if match == nil {
		t.Fatal("sin código")
	}
	return match[1]
}

func TestAPIFlow(t *testing.T) {
	h, box := setup(t)
	expect(t, postJSON(h, "/api/v1/auth/register", registerBody), http.StatusAccepted)

	rec := postJSON(h, "/api/v1/auth/login", loginBody)
	expect(t, rec, http.StatusOK)
	var login loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	if login.AccessToken == "" || login.TokenType != "Bearer" || !login.ExpiresAt.After(time.Now()) {
		t.Fatalf("respuesta de login incompleta: %+v", login)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("la respuesta con el token es cacheable")
	}

	bearer := map[string]string{"Authorization": "Bearer " + login.AccessToken}
	rec = call(h, "GET", "/api/v1/auth/me", "", bearer)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"role":"client"`) || strings.Contains(rec.Body.String(), "$2a$") ||
		strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("usuario inesperado: %s", rec.Body)
	}

	expect(t, call(h, "POST", "/api/v1/auth/logout", "", bearer), http.StatusNoContent)
	expect(t, call(h, "GET", "/api/v1/auth/me", "", bearer), http.StatusUnauthorized)
	expect(t, call(h, "GET", "/api/v1/auth/me", "", nil), http.StatusUnauthorized)

	expect(t, postJSON(h, "/api/v1/auth/password-recovery", `{"email":"lucia@example.com"}`), http.StatusAccepted)
	reset := `{"email":"lucia@example.com","code":"` + recoveryCode(t, box) + `","password":"` + newPass + `"}`
	expect(t, postJSON(h, "/api/v1/auth/password-reset", reset), http.StatusOK)
	expect(t, postJSON(h, "/api/v1/auth/password-reset", reset), http.StatusBadRequest)
}

func TestAPIResponsesDoNotRevealAccounts(t *testing.T) {
	h, _ := setup(t)
	newAccount := postJSON(h, "/api/v1/auth/register", registerBody)
	duplicate := postJSON(h, "/api/v1/auth/register", registerBody)

	wrong := postJSON(h, "/api/v1/auth/login", `{"email":"lucia@example.com","password":"Incorrecta-12345"}`)
	unknown := postJSON(h, "/api/v1/auth/login", `{"email":"nadie@example.com","password":"Incorrecta-12345"}`)

	known := postJSON(h, "/api/v1/auth/password-recovery", `{"email":"lucia@example.com"}`)
	missing := postJSON(h, "/api/v1/auth/password-recovery", `{"email":"nadie@example.com"}`)

	for name, pair := range map[string][2]*httptest.ResponseRecorder{
		"registro": {newAccount, duplicate}, "login": {wrong, unknown}, "recuperación": {known, missing},
	} {
		if pair[0].Code != pair[1].Code || pair[0].Body.String() != pair[1].Body.String() {
			t.Errorf("%s distingue cuentas: %d %s / %d %s", name,
				pair[0].Code, pair[0].Body, pair[1].Code, pair[1].Body)
		}
	}
}

func TestAPILoginRateLimit(t *testing.T) {
	h, _ := setup(t)
	bad := `{"email":"lucia@example.com","password":"Incorrecta-12345"}`
	for range 3 {
		expect(t, postJSON(h, "/api/v1/auth/login", bad), http.StatusUnauthorized)
	}
	rec := postJSON(h, "/api/v1/auth/login", bad)
	expect(t, rec, http.StatusTooManyRequests)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("falta Retry-After")
	}
}

func TestAPIRejectsMalformedRequests(t *testing.T) {
	h, _ := setup(t)
	cases := map[string]struct {
		body   string
		status int
	}{
		"campo desconocido": {`{"email":"a@example.com","name":"A","password":"x","role":"global_admin"}`, 400},
		"dos objetos":       {loginBody + loginBody, 400},
		"no es JSON":        {`email=a`, 400},
		"demasiado grande":  {`{"email":"` + strings.Repeat("a", maxBodyBytes) + `"}`, 413},
	}
	for name, c := range cases {
		if rec := postJSON(h, "/api/v1/auth/register", c.body); rec.Code != c.status {
			t.Errorf("%s: estado %d, se esperaba %d", name, rec.Code, c.status)
		}
	}
	expect(t, call(h, "POST", "/api/v1/auth/login", loginBody, map[string]string{"Content-Type": "text/plain"}), 415)
}

func TestWebFlowAndCookieFlags(t *testing.T) {
	h, box := setup(t)
	for _, path := range []string{"/app/register", "/app/login", "/app/recovery", "/app/recovery/reset"} {
		expect(t, call(h, "GET", path, "", nil), http.StatusOK)
	}

	form := url.Values{"email": {testEmail}, "name": {"Lucía"}, "password": {testPass}}
	expect(t, postForm(h, "/app/register", form), http.StatusSeeOther)

	rec := postForm(h, "/app/login", url.Values{"email": {testEmail}, "password": {testPass}})
	expect(t, rec, http.StatusSeeOther)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("se esperaba una cookie, hay %d", len(cookies))
	}
	session := cookies[0]
	if !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode || session.Expires.IsZero() {
		t.Fatalf("atributos de cookie insuficientes: %+v", session)
	}

	rec = call(h, "GET", "/app", "", nil, session)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), testEmail) {
		t.Fatal("la página no muestra el usuario")
	}
	// La cookie del panel no sirve como token de la API.
	expect(t, call(h, "GET", "/api/v1/auth/me", "",
		map[string]string{"Authorization": "Bearer " + session.Value}), http.StatusUnauthorized)

	token := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if token == nil {
		t.Fatal("el formulario no lleva token CSRF")
	}
	expect(t, postForm(h, "/app/logout", url.Values{"csrf_token": {token[1]}}, session), http.StatusSeeOther)
	expect(t, call(h, "GET", "/app", "", nil, session), http.StatusSeeOther)

	rec = postForm(h, "/app/recovery", url.Values{"email": {testEmail}})
	expect(t, rec, http.StatusOK)
	reset := url.Values{"email": {testEmail}, "code": {recoveryCode(t, box)}, "password": {newPass}}
	expect(t, postForm(h, "/app/recovery/reset", reset), http.StatusSeeOther)
	expect(t, postForm(h, "/app/login", url.Values{"email": {testEmail}, "password": {newPass}}), http.StatusSeeOther)
}

func TestWebRejectsCrossOriginPosts(t *testing.T) {
	h, _ := setup(t)
	for _, headers := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"},
		{"Origin": "https://evil.example"},
	} {
		headers["Content-Type"] = "application/x-www-form-urlencoded"
		expect(t, call(h, "POST", "/app/logout", "", headers), http.StatusForbidden)
	}
}

func TestWebEscapesInputAndNeverEchoesPassword(t *testing.T) {
	h, _ := setup(t)
	form := url.Values{"email": {`"><script>x</script>`}, "password": {testPass}}
	rec := postForm(h, "/app/login", form)
	body := rec.Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, testPass) {
		t.Fatalf("entrada reflejada sin protección: %s", body)
	}
}

func TestSecretsAreNotLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)

	h, box := setup(t)
	postJSON(h, "/api/v1/auth/register", registerBody)
	rec := postJSON(h, "/api/v1/auth/login", loginBody)
	var login loginResponse
	if err := json.NewDecoder(io.Reader(rec.Body)).Decode(&login); err != nil {
		t.Fatal(err)
	}
	call(h, "GET", "/api/v1/auth/me?token="+login.AccessToken, "",
		map[string]string{"Authorization": "Bearer " + login.AccessToken})
	postJSON(h, "/api/v1/auth/password-recovery", `{"email":"lucia@example.com"}`)
	code := recoveryCode(t, box)
	postJSON(h, "/api/v1/auth/password-reset",
		`{"email":"lucia@example.com","code":"`+code+`","password":"`+newPass+`"}`)

	if logs.Len() == 0 {
		t.Fatal("no se capturaron registros")
	}
	for _, secret := range []string{testPass, newPass, login.AccessToken, code} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("un secreto aparece en los registros")
		}
	}
}
