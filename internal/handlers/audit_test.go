package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"ticketflow/internal/logging"
	"ticketflow/internal/services"
)

// captureLogs instala el log de la aplicación sobre un búfer.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(logging.New(&out, slog.LevelDebug))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &out
}

func (e *env) auditPage(token, query string) services.AuditPage {
	e.t.Helper()
	rec := e.api(token, "GET", "/audit?page_size=100&"+query, "")
	expect(e.t, rec, http.StatusOK)
	var page services.AuditPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		e.t.Fatal(err)
	}
	return page
}

func actions(page services.AuditPage) []string {
	var out []string
	for _, entry := range page.Entries {
		out = append(out, entry.Action)
	}
	slices.Reverse(out)
	return out
}

func TestRelevantActionsAreAudited(t *testing.T) {
	e := seeded(t)
	global := e.token(globalAdmin)
	admin := e.token(acmeAdmin)
	client := e.token(acmeClient)
	e.login(acmeAgent, "Incorrecta-12345")

	expect(t, e.api(client, "POST", "/tickets", validTicket+"}"), http.StatusCreated)
	expect(t, e.api(admin, "PATCH", "/tickets/6", `{"title":"Nuevo título","description":"secreto médico"}`), http.StatusOK)
	expect(t, e.api(admin, "PUT", "/tickets/6/assignee", `{"assignee_id":3}`), http.StatusOK)
	expect(t, e.api(admin, "PUT", "/tickets/6/status", `{"status":"in_progress"}`), http.StatusOK)
	expect(t, e.api(admin, "PUT", "/organizations/1/users/4/role", `{"role":"agent"}`), http.StatusOK)
	expect(t, e.api(admin, "POST", "/organizations/1/invitations",
		`{"email":"nueva.persona@example.com","role":"client"}`), http.StatusCreated)
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(e.invitationToken())), http.StatusCreated)
	expect(t, e.api(admin, "GET", "/exports/tickets?format=csv&q=pantalla", ""), http.StatusOK)
	expect(t, e.api(admin, "DELETE", "/tickets/6", ""), http.StatusNoContent)
	expect(t, e.api(client, "POST", "/auth/logout", ""), http.StatusNoContent)

	page := e.auditPage(global, "")
	want := []string{"auth.login", "auth.login", "auth.login", "auth.login_failed", "ticket.create",
		"ticket.update", "ticket.assign", "ticket.status_change", "user.role_change", "user.invite",
		"user.invitation_accept", "export.tickets", "ticket.delete", "auth.logout"}
	if got := actions(page); !slices.Equal(got, want) {
		t.Fatalf("acciones: %v", got)
	}
	for _, entry := range page.Entries {
		if entry.OccurredAt.IsZero() || (entry.Action != "auth.login_failed" && entry.ActorID == nil) {
			t.Errorf("entrada incompleta: %+v", entry)
		}
	}
	raw := e.api(global, "GET", "/audit?page_size=100", "").Body.String()
	for _, want := range []string{`"from":"client","to":"agent"`, `"from":"open","to":"in_progress"`,
		`"title":{"from":"Pantalla azul","to":"Nuevo título"}`, `"description":{"changed":true}`,
		`n***@example.com`, `"rows":`} {
		if !strings.Contains(raw, want) {
			t.Errorf("falta %s en la auditoría", want)
		}
	}
	for _, secret := range []string{"secreto médico", "nueva.persona@", acmeAgent, seedPass, newPass,
		e.invitationToken(), admin} {
		if strings.Contains(raw, secret) {
			t.Errorf("la auditoría contiene %q", secret)
		}
	}
}

func TestAuditIsForAdminsOnlyAndScoped(t *testing.T) {
	e := seeded(t)
	global, admin := e.token(globalAdmin), e.token(acmeAdmin)
	other := e.token(globexClient)
	expect(t, e.api(other, "POST", "/tickets", validTicket+"}"), http.StatusCreated)

	expect(t, e.api("", "GET", "/audit", ""), http.StatusUnauthorized)
	for _, email := range []string{acmeAgent, acmeClient, globexClient} {
		expect(t, e.api(e.token(email), "GET", "/audit", ""), http.StatusForbidden)
		expect(t, call(e.h, "GET", "/app/audit", "", nil, e.webLogin(email)), http.StatusForbidden)
	}
	for _, entry := range e.auditPage(admin, "").Entries {
		if entry.OrganizationID == nil || *entry.OrganizationID != 1 {
			t.Fatalf("el administrador de organización ve %+v", entry)
		}
	}
	// Los filtros no amplían el ámbito.
	if page := e.auditPage(admin, "actor_id=5"); page.Total != 0 {
		t.Fatalf("entradas ajenas: %+v", page.Entries)
	}
	if page := e.auditPage(global, "actor_id=5&action=ticket.create"); page.Total != 1 {
		t.Fatal(page.Total)
	}
	for _, q := range []string{"action=x", "actor_id=a", "page=0", "page_size=-1"} {
		expect(t, e.api(admin, "GET", "/audit?"+q, ""), http.StatusBadRequest)
	}

	rec := call(e.h, "GET", "/app/audit?action=auth.login", "", nil, e.webLogin(acmeAdmin))
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "auth.login") || strings.Contains(rec.Body.String(), "Cris Globex") {
		t.Fatal(rec.Body.String())
	}
}

func TestAuditCannotBeModified(t *testing.T) {
	e := seeded(t)
	global := e.token(globalAdmin)
	before := e.auditPage(global, "").Total
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, path := range []string{"/audit", "/audit/1"} {
			if rec := e.api(global, method, path, "{}"); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: %d", method, path, rec.Code)
			}
		}
	}
	for _, query := range []string{`DELETE FROM audit_log`, `UPDATE audit_log SET action = 'x'`} {
		if _, err := e.db.ExecContext(context.Background(), query); err == nil {
			t.Errorf("la base de datos permitió: %s", query)
		}
	}
	if e.auditPage(global, "").Total != before {
		t.Fatal("la auditoría cambió")
	}
}

func TestNotifications(t *testing.T) {
	e := seeded(t)
	admin, agent, client := e.token(acmeAdmin), e.token(acmeAgent), e.token(acmeClient)
	// Datos que no deben salir en ningún correo.
	expect(t, e.api(client, "PATCH", "/tickets/2",
		`{"title":"CONFIDENCIAL nómina","description":"DNI 12345678Z"}`), http.StatusOK)

	sent := len(e.mail.Messages())
	expect(t, e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":3}`), http.StatusOK)
	expect(t, e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":3}`), http.StatusOK) // sin cambio
	expect(t, e.api(admin, "PUT", "/tickets/2/status", `{"status":"resolved"}`), http.StatusOK)

	messages := e.mail.Messages()[sent:]
	var recipients []string
	for _, m := range messages {
		recipients = append(recipients, m.To)
		text := m.Subject + "\n" + m.Body
		for _, secret := range []string{"CONFIDENCIAL", "nómina", "12345678Z", "Noa", "Sam", "Alex", "Acme", "@"} {
			if strings.Contains(text, secret) {
				t.Errorf("el correo contiene %q: %s", secret, text)
			}
		}
	}
	// Asignación al agente; cambio de estado al creador y al agente.
	if want := []string{acmeAgent, acmeClient, acmeAgent}; !slices.Equal(recipients, want) {
		t.Fatalf("destinatarios: %v", recipients)
	}

	list := func(token string) services.NotificationPage {
		rec := e.api(token, "GET", "/notifications", "")
		expect(t, rec, http.StatusOK)
		var page services.NotificationPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	if got := list(agent); got.Total != 2 || got.Notifications[0].Type != services.NotifyStatus {
		t.Fatalf("%+v", got)
	}
	if got := list(client); got.Total != 1 {
		t.Fatalf("%+v", got)
	}
	// Quien hace el cambio no se avisa a sí mismo, y nadie ve avisos ajenos.
	rec := e.api(admin, "GET", "/notifications?user_id=3", "")
	if !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatal(rec.Body.String())
	}
	expect(t, e.api("", "GET", "/notifications", ""), http.StatusUnauthorized)
}

func TestInvitationEmailHasNoPersonalData(t *testing.T) {
	e := seeded(t)
	expect(t, e.api(e.token(acmeAdmin), "POST", "/organizations/1/invitations",
		`{"email":"nueva@example.com","role":"agent"}`), http.StatusCreated)
	m := e.mail.Messages()[0]
	for _, value := range []string{"Acme", "Alex", "@", "agent"} {
		if strings.Contains(m.Subject+m.Body, value) {
			t.Errorf("la invitación contiene %q", value)
		}
	}
}

func assertSecurityHeaders(t *testing.T, name string, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, header := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options",
		"Referrer-Policy", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy", "Permissions-Policy"} {
		if rec.Header().Get(header) == "" {
			t.Errorf("%s (%d): falta %s", name, rec.Code, header)
		}
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	e := seeded(t)
	session := e.webLogin(acmeAdmin)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"página":    call(e.h, "GET", "/app/login", "", nil),
		"redirect":  call(e.h, "GET", "/app", "", nil),
		"estático":  call(e.h, "GET", "/static/app.css", "", nil),
		"404":       call(e.h, "GET", "/no-existe", "", nil),
		"405":       call(e.h, "DELETE", "/app/login", "", nil),
		"401":       e.api("", "GET", "/tickets", ""),
		"csrf":      call(e.h, "POST", "/app/logout", "", map[string]string{"Sec-Fetch-Site": "cross-site"}),
		"auditoría": call(e.h, "GET", "/app/audit", "", nil, session),
		"descarga":  call(e.h, "GET", "/app/export/tickets?format=csv", "", nil, session),
	} {
		assertSecurityHeaders(t, name, rec)
	}
}

func TestErrorsAreGenericAndDetailsOnlyLogged(t *testing.T) {
	e := seeded(t)
	token := e.token(acmeAdmin)
	logs := captureLogs(t)

	// Un fallo interno real: desaparece una tabla.
	if _, err := e.db.ExecContext(context.Background(), `DROP TABLE ticket_tags`); err != nil {
		t.Fatal(err)
	}
	api := e.api(token, "GET", "/tickets/1", "")
	expect(t, api, http.StatusInternalServerError)
	web := call(e.h, "GET", "/app/tickets", "", nil, e.webLogin(acmeAdmin))
	expect(t, web, http.StatusInternalServerError)

	panicking := secureHeaders(logRequests(recoverPanics(http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("SELECT roto en /ruta/interna.go") }))))
	crashed := call(panicking, "GET", "/x", "", nil)
	expect(t, crashed, http.StatusInternalServerError)
	assertSecurityHeaders(t, "pánico", crashed)

	for _, rec := range []*httptest.ResponseRecorder{api, web, crashed} {
		for _, detail := range []string{"ticket_tags", "SELECT", "no such table", "goroutine", ".go"} {
			if strings.Contains(rec.Body.String(), detail) {
				t.Errorf("la respuesta revela %q: %s", detail, rec.Body)
			}
		}
	}
	for _, want := range []string{"no such table", "SELECT roto", "goroutine"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("el log del servidor no contiene %q", want)
		}
	}
}

func TestApplicationLogIsStructuredAndClean(t *testing.T) {
	logs := captureLogs(t)
	e := seeded(t)
	token := e.token(acmeAdmin)
	session := e.webLogin(acmeAdmin)
	forged := "/api/v1/tickets/1%0A%7B%22level%22:%22ERROR%22%7D"
	call(e.h, "GET", forged, "", map[string]string{"Authorization": "Bearer " + token})
	call(e.h, "GET", "/buscar/persona.privada@example.com", "", nil)
	call(e.h, "GET", "/app/tickets?"+url.Values{"q": {"persona.privada@example.com"}}.Encode(), "", nil, session)
	e.login("persona.privada@example.com", "Incorrecta-12345")
	postJSON(e.h, "/api/v1/auth/password-recovery", `{"email":"`+acmeClient+`"}`)
	code := recoveryCode(t, e.mail)
	e.api(token, "POST", "/organizations/1/invitations", `{"email":"nueva@example.com","role":"agent"}`)

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("línea no estructurada: %q", line)
		}
		for key, value := range entry {
			if s, ok := value.(string); ok && s != logging.StripControl(s) {
				t.Errorf("%s con caracteres de control: %q", key, s)
			}
		}
	}
	for _, secret := range []string{"persona.privada@", acmeClient, acmeAdmin, token, session.Value, seedPass,
		"Incorrecta-12345", code, e.invitationToken(), "Authorization"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("el log contiene %q", secret)
		}
	}
	if !strings.Contains(logs.String(), "p***@example.com") {
		t.Error("el correo no aparece enmascarado")
	}
}
