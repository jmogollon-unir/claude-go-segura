package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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

// Cuentas e identificadores de las fixtures.
const (
	globalAdmin  = "admin@ticketflow.example"
	acmeAdmin    = "admin@acme.example"
	acmeAgent    = "agente@acme.example"
	acmeClient   = "cliente@acme.example"
	globexClient = "cliente@globex.example"
	seedPass     = "Clave-De-Pruebas-2026"

	testMaxRows  = 50
	testMaxBytes = 64 << 10

	acme, globex                            = "1", "2"
	acmeAdminID, acmeClientID, globexUserID = "2", "4", "5"
)

type env struct {
	t    *testing.T
	h    http.Handler
	db   *database.DB
	mail *mail.Memory
}

// seeded levanta la aplicación completa con las fixtures cargadas.
func seeded(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hash, err := bcrypt.GenerateFromPassword([]byte(seedPass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.LoadFixtures(ctx, db, os.DirFS("../../fixtures"), string(hash)); err != nil {
		t.Fatal(err)
	}

	box := &mail.Memory{}
	users, orgs := repositories.NewUsers(db.DB), repositories.NewOrganizations(db.DB)
	auditor := services.NewAuditor(repositories.NewAudit(db.DB), nil)
	notifier := services.NewNotifier(repositories.NewNotifications(db.DB), users, box, "https://tickets.example", nil)
	auth, err := services.NewAuth(users, repositories.NewSessions(db.DB),
		repositories.NewRecoveryCodes(db.DB), box, auditor, services.Options{
			BcryptCost: bcrypt.MinCost, TokenTTL: time.Hour, RecoveryTTL: 15 * time.Minute,
			MaxLoginAttempts: 20, RateWindow: 15 * time.Minute,
		})
	if err != nil {
		t.Fatal(err)
	}
	members := services.NewMembers(users, orgs, repositories.NewInvitations(db.DB), box, auditor, notifier,
		services.MembersOptions{
			BcryptCost: bcrypt.MinCost, InvitationTTL: time.Hour, AcceptLimit: 50,
			RateWindow: 15 * time.Minute, BaseURL: "https://tickets.example",
		})
	tickets := repositories.NewTickets(db.DB)
	h := New(Services{Auth: auth, Organizations: services.NewOrganizations(orgs, auditor), Members: members,
		Tickets: services.NewTickets(tickets, users, auditor, notifier, nil),
		Exports: services.NewExports(tickets, auditor,
			services.ExportLimits{MaxRows: testMaxRows, MaxBytes: testMaxBytes}, nil),
		Audit: auditor, Notifications: notifier})
	return &env{t: t, h: h, db: db, mail: box}
}

func (e *env) login(email, password string) *httptest.ResponseRecorder {
	return postJSON(e.h, "/api/v1/auth/login", `{"email":"`+email+`","password":"`+password+`"}`)
}

func (e *env) token(email string) string {
	e.t.Helper()
	rec := e.login(email, seedPass)
	expect(e.t, rec, http.StatusOK)
	var out loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out.AccessToken
}

func (e *env) api(token, method, path, body string) *httptest.ResponseRecorder {
	headers := map[string]string{"Content-Type": "application/json"}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	return call(e.h, method, "/api/v1"+path, body, headers)
}

// snapshot resume el estado que un atacante querría alterar.
func (e *env) snapshot() string {
	e.t.Helper()
	var out string
	err := e.db.QueryRowContext(context.Background(), `SELECT
		(SELECT group_concat(id||':'||role||':'||ifnull(organization_id,'-')||':'||active||':'||name, ';') FROM users) || '|' ||
		(SELECT group_concat(id||':'||name||':'||active, ';') FROM organizations) || '|' ||
		(SELECT COUNT(*) FROM invitations)`).Scan(&out)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

var linkPattern = regexp.MustCompile(`https://tickets\.example/app/invitations/accept\?token=([A-Z2-7]+)`)

func (e *env) invitationToken() string {
	e.t.Helper()
	messages := e.mail.Messages()
	if len(messages) == 0 {
		e.t.Fatal("no se envió la invitación")
	}
	match := linkPattern.FindStringSubmatch(messages[len(messages)-1].Body)
	if match == nil {
		e.t.Fatal("el correo no contiene el enlace")
	}
	return match[1]
}

func acceptBody(token string) string {
	return `{"token":"` + token + `","name":"Nueva Persona","password":"` + newPass + `"}`
}

type endpoint struct{ method, path, body string }

func userEndpoints(orgID, userID string) []endpoint {
	base := "/organizations/" + orgID
	return []endpoint{
		{"GET", base + "/users", ""},
		{"POST", base + "/invitations", `{"email":"x@example.com","role":"agent"}`},
		{"PUT", base + "/users/" + userID + "/role", `{"role":"agent"}`},
		{"POST", base + "/users/" + userID + "/deactivate", ""},
		{"POST", base + "/users/" + userID + "/reactivate", ""},
	}
}

func orgEndpoints(orgID string) []endpoint {
	return []endpoint{
		{"POST", "/organizations", `{"name":"Intrusa"}`},
		{"GET", "/organizations", ""},
		{"GET", "/organizations/" + orgID, ""},
		{"POST", "/organizations/" + orgID + "/deactivate", ""},
	}
}

func (e *env) expectAll(token string, status int, endpoints []endpoint) {
	e.t.Helper()
	before := e.snapshot()
	for _, ep := range endpoints {
		if rec := e.api(token, ep.method, ep.path, ep.body); rec.Code != status {
			e.t.Errorf("%s %s: estado %d, se esperaba %d: %s", ep.method, ep.path, rec.Code, status, rec.Body)
		}
	}
	if after := e.snapshot(); after != before {
		e.t.Errorf("una petición rechazada modificó datos:\n%s\n%s", before, after)
	}
}

func TestEndpointsRequireAuthentication(t *testing.T) {
	e := seeded(t)
	all := append(userEndpoints(acme, acmeClientID), orgEndpoints(acme)...)
	all = append(all, endpoint{"PATCH", "/auth/me", `{"name":"x"}`})
	e.expectAll("", http.StatusUnauthorized, all)
}

func TestRolesAreEnforcedOnEveryEndpoint(t *testing.T) {
	e := seeded(t)
	for _, email := range []string{acmeAgent, acmeClient, globexClient} {
		token := e.token(email)
		e.expectAll(token, http.StatusForbidden, userEndpoints(acme, acmeClientID))
		e.expectAll(token, http.StatusForbidden, orgEndpoints(acme))
	}
	e.expectAll(e.token(acmeAdmin), http.StatusForbidden, orgEndpoints(acme))
}

func TestTenantIsolation(t *testing.T) {
	e := seeded(t)
	token := e.token(acmeAdmin)
	// Otra organización, o una inexistente.
	e.expectAll(token, http.StatusNotFound, userEndpoints(globex, globexUserID))
	e.expectAll(token, http.StatusNotFound, userEndpoints("999", acmeClientID))
	e.expectAll(token, http.StatusNotFound, userEndpoints("abc", acmeClientID))
	// Organización propia en la ruta, usuario ajeno como objeto.
	for _, userID := range []string{globexUserID, "1", "999"} {
		e.expectAll(token, http.StatusNotFound, userEndpoints(acme, userID)[2:])
	}
	// Ni siquiera el administrador global mezcla usuario y organización.
	e.expectAll(e.token(globalAdmin), http.StatusNotFound, userEndpoints(globex, acmeClientID)[2:])

	rec := e.api(token, "GET", "/organizations/"+acme+"/users", "")
	expect(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), globexClient) || strings.Contains(rec.Body.String(), globalAdmin) {
		t.Fatalf("la lista incluye usuarios ajenos: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "$2a$") {
		t.Fatal("la lista expone hashes")
	}
}

func TestGlobalAdminManagesOrganizations(t *testing.T) {
	e := seeded(t)
	admin := e.token(globalAdmin)
	rec := e.api(admin, "POST", "/organizations", `{"name":"Initech"}`)
	expect(t, rec, http.StatusCreated)
	if !strings.Contains(rec.Body.String(), `"id":3`) {
		t.Fatal(rec.Body.String())
	}
	expect(t, e.api(admin, "POST", "/organizations", `{"name":"initech"}`), http.StatusConflict)
	expect(t, e.api(admin, "POST", "/organizations", `{"name":"  "}`), http.StatusBadRequest)
	expect(t, e.api(admin, "GET", "/organizations", ""), http.StatusOK)
	expect(t, e.api(admin, "GET", "/organizations/3", ""), http.StatusOK)
	expect(t, e.api(admin, "GET", "/organizations/999", ""), http.StatusNotFound)
	expect(t, e.api(admin, "POST", "/organizations/999/deactivate", ""), http.StatusNotFound)
	expect(t, e.api(admin, "GET", "/organizations/"+globex+"/users", ""), http.StatusOK)
}

func TestDeactivatingOrganizationLocksOutMembers(t *testing.T) {
	e := seeded(t)
	global, orgAdmin := e.token(globalAdmin), e.token(acmeAdmin)
	expect(t, e.api(orgAdmin, "POST", "/organizations/1/invitations",
		`{"email":"nueva@example.com","role":"agent"}`), http.StatusCreated)
	invitation := e.invitationToken()

	expect(t, e.api(global, "POST", "/organizations/1/deactivate", ""), http.StatusNoContent)

	expect(t, e.api(orgAdmin, "GET", "/auth/me", ""), http.StatusUnauthorized)
	expect(t, e.login(acmeClient, seedPass), http.StatusUnauthorized)
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(invitation)), http.StatusBadRequest)
	expect(t, e.api(global, "POST", "/organizations/1/invitations",
		`{"email":"otra@example.com","role":"agent"}`), http.StatusConflict)
	expect(t, e.login(globexClient, seedPass), http.StatusOK)
}

func TestInvitationFlow(t *testing.T) {
	e := seeded(t)
	rec := e.api(e.token(acmeAdmin), "POST", "/organizations/1/invitations",
		`{"email":" Nueva@Example.com ","role":"agent"}`)
	expect(t, rec, http.StatusCreated)
	token := e.invitationToken()
	if strings.Contains(rec.Body.String(), token) {
		t.Fatal("la respuesta expone el token")
	}
	var plain int
	if err := e.db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM invitations WHERE token_hash = ?`, []byte(token)).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain != 0 || len(token) < 40 {
		t.Fatal("token débil o guardado en claro")
	}

	rec = e.api("", "POST", "/invitations/accept", acceptBody(token))
	expect(t, rec, http.StatusCreated)
	for _, want := range []string{`"organization_id":1`, `"role":"agent"`, `"email":"nueva@example.com"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("falta %s en %s", want, rec.Body)
		}
	}
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(token)), http.StatusBadRequest)
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody("AAAA")), http.StatusBadRequest)
	expect(t, e.login("nueva@example.com", newPass), http.StatusOK)
}

func TestInvitingExistingMember(t *testing.T) {
	e := seeded(t)
	token := e.token(acmeAdmin)
	expect(t, e.api(token, "POST", "/organizations/1/invitations",
		`{"email":"agente@acme.example","role":"org_admin"}`), http.StatusConflict)

	// Un correo de otra organización responde como uno nuevo...
	expect(t, e.api(token, "POST", "/organizations/1/invitations",
		`{"email":"cliente@globex.example","role":"agent"}`), http.StatusCreated)
	// ...pero la cuenta no se puede mover.
	before := e.snapshot()
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(e.invitationToken())), http.StatusConflict)
	if e.snapshot() != before {
		t.Fatal("se modificó una cuenta de otra organización")
	}
}

// Alguien registra el correo de otra persona antes de que la inviten: al aceptar,
// el titular del buzón recupera la cuenta y la sesión ajena queda revocada.
func TestAcceptingClaimsSelfRegisteredAccount(t *testing.T) {
	e := seeded(t)
	expect(t, postJSON(e.h, "/api/v1/auth/register", registerBody), http.StatusAccepted)
	rec := e.login(testEmail, testPass)
	var squatter loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &squatter); err != nil {
		t.Fatal(err)
	}

	expect(t, e.api(e.token(acmeAdmin), "POST", "/organizations/1/invitations",
		`{"email":"lucia@example.com","role":"agent"}`), http.StatusCreated)
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(e.invitationToken())), http.StatusCreated)

	expect(t, e.api(squatter.AccessToken, "GET", "/auth/me", ""), http.StatusUnauthorized)
	expect(t, e.login(testEmail, testPass), http.StatusUnauthorized)
	expect(t, e.login(testEmail, newPass), http.StatusOK)
}

func TestMassAssignmentIsRejected(t *testing.T) {
	e := seeded(t)
	client, admin := e.token(acmeClient), e.token(acmeAdmin)
	expect(t, e.api(admin, "POST", "/organizations/1/invitations",
		`{"email":"nueva@example.com","role":"client"}`), http.StatusCreated)
	invitation := e.invitationToken()
	before := e.snapshot()

	for _, c := range []struct{ token, method, path, body string }{
		{client, "PATCH", "/auth/me", `{"name":"x","role":"global_admin"}`},
		{client, "PATCH", "/auth/me", `{"name":"x","organization_id":2}`},
		{client, "PATCH", "/auth/me", `{"name":"x","active":true}`},
		{admin, "PUT", "/organizations/1/users/4/role", `{"role":"agent","organization_id":2}`},
		{admin, "POST", "/organizations/1/invitations", `{"email":"y@example.com","role":"agent","organization_id":2}`},
		{"", "POST", "/invitations/accept", `{"token":"` + invitation + `","name":"N","password":"` + newPass + `","role":"org_admin"}`},
		{"", "POST", "/invitations/accept", `{"token":"` + invitation + `","name":"N","password":"` + newPass + `","email":"z@example.com"}`},
	} {
		expect(t, e.api(c.token, c.method, c.path, c.body), http.StatusBadRequest)
	}
	if e.snapshot() != before {
		t.Fatal("una petición rechazada modificó datos")
	}

	rec := e.api(client, "PATCH", "/auth/me", `{"name":"Nombre Nuevo"}`)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"role":"client"`) || !strings.Contains(rec.Body.String(), `"organization_id":1`) {
		t.Fatal(rec.Body.String())
	}
}

func TestGlobalAdminRoleCannotBeGranted(t *testing.T) {
	e := seeded(t)
	before := e.snapshot()
	for _, email := range []string{acmeAdmin, globalAdmin} {
		token := e.token(email)
		for _, role := range []string{"global_admin", "root", ""} {
			expect(t, e.api(token, "PUT", "/organizations/1/users/4/role",
				`{"role":"`+role+`"}`), http.StatusBadRequest)
			expect(t, e.api(token, "POST", "/organizations/1/invitations",
				`{"email":"y@example.com","role":"`+role+`"}`), http.StatusBadRequest)
		}
	}
	admin := e.token(acmeAdmin)
	expect(t, e.api(admin, "PUT", "/organizations/1/users/"+acmeAdminID+"/role",
		`{"role":"global_admin"}`), http.StatusBadRequest)
	expect(t, e.api(admin, "PUT", "/organizations/1/users/"+acmeAdminID+"/role",
		`{"role":"agent"}`), http.StatusConflict)
	expect(t, e.api(admin, "POST", "/organizations/1/users/"+acmeAdminID+"/deactivate", ""), http.StatusConflict)
	if e.snapshot() != before {
		t.Fatal("cambiaron datos")
	}
}

func TestRoleChangeAppliesToLiveSessions(t *testing.T) {
	e := seeded(t)
	admin, client := e.token(acmeAdmin), e.token(acmeClient)
	expect(t, e.api(admin, "PUT", "/organizations/1/users/4/role", `{"role":"org_admin"}`), http.StatusOK)
	expect(t, e.api(client, "GET", "/organizations/1/users", ""), http.StatusOK)
	expect(t, e.api(client, "POST", "/organizations/1/invitations",
		`{"email":"nueva@example.com","role":"org_admin"}`), http.StatusCreated)
	invitation := e.invitationToken()

	expect(t, e.api(admin, "PUT", "/organizations/1/users/4/role", `{"role":"client"}`), http.StatusOK)
	expect(t, e.api(client, "GET", "/organizations/1/users", ""), http.StatusForbidden)
	// Sus invitaciones pendientes quedan anuladas.
	expect(t, e.api("", "POST", "/invitations/accept", acceptBody(invitation)), http.StatusBadRequest)
}

func TestDeactivatedUserCannotSignIn(t *testing.T) {
	e := seeded(t)
	admin, client := e.token(acmeAdmin), e.token(acmeClient)
	expect(t, e.api(admin, "POST", "/organizations/1/users/4/deactivate", ""), http.StatusOK)

	expect(t, e.api(client, "GET", "/auth/me", ""), http.StatusUnauthorized)
	disabled, wrong := e.login(acmeClient, seedPass), e.login(acmeAgent, "Incorrecta-12345")
	expect(t, disabled, http.StatusUnauthorized)
	if disabled.Body.String() != wrong.Body.String() {
		t.Fatal("el mensaje revela que la cuenta está desactivada")
	}
	sent := len(e.mail.Messages())
	expect(t, postJSON(e.h, "/api/v1/auth/password-recovery", `{"email":"`+acmeClient+`"}`), http.StatusAccepted)
	if len(e.mail.Messages()) != sent {
		t.Fatal("se envió un código a una cuenta desactivada")
	}

	expect(t, e.api(admin, "POST", "/organizations/1/users/4/reactivate", ""), http.StatusOK)
	expect(t, e.login(acmeClient, seedPass), http.StatusOK)
	expect(t, e.api(client, "GET", "/auth/me", ""), http.StatusUnauthorized)
}

func (e *env) webLogin(email string) *http.Cookie {
	e.t.Helper()
	rec := postForm(e.h, "/app/login", url.Values{"email": {email}, "password": {seedPass}})
	expect(e.t, rec, http.StatusSeeOther)
	return rec.Result().Cookies()[0]
}

var csrfPattern = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func (e *env) csrf(path string, session *http.Cookie) string {
	e.t.Helper()
	rec := call(e.h, "GET", path, "", nil, session)
	expect(e.t, rec, http.StatusOK)
	match := csrfPattern.FindStringSubmatch(rec.Body.String())
	if match == nil {
		e.t.Fatal("formulario sin token CSRF")
	}
	return match[1]
}

func TestPanelInviteAndCSRF(t *testing.T) {
	e := seeded(t)
	session, other := e.webLogin(acmeAdmin), e.webLogin(globalAdmin)
	const list, invite = "/app/organizations/1/users", "/app/organizations/1/invitations"
	token := e.csrf(list, session)
	form := url.Values{"email": {"nueva@example.com"}, "role": {"agent"}}

	before := e.snapshot()
	expect(t, postForm(e.h, invite, form, session), http.StatusForbidden)
	form.Set("csrf_token", e.csrf(list, other)) // token de otra sesión
	expect(t, postForm(e.h, invite, form, session), http.StatusForbidden)
	form.Set("csrf_token", token)
	expect(t, call(e.h, "POST", invite, form.Encode(), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "cross-site",
	}, session), http.StatusForbidden)
	expect(t, postForm(e.h, "/app/logout", url.Values{}, session), http.StatusForbidden)
	if e.snapshot() != before {
		t.Fatal("una petición sin CSRF válido modificó datos")
	}

	expect(t, postForm(e.h, invite, form, session), http.StatusOK)
	invitation := e.invitationToken()

	rec := call(e.h, "GET", "/app/invitations/accept?token="+invitation, "", nil)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), invitation) {
		t.Fatal("el formulario no conserva el token")
	}
	accept := url.Values{"token": {invitation}, "name": {"Nueva"}, "password": {"corta"}}
	expect(t, postForm(e.h, "/app/invitations/accept", accept), http.StatusBadRequest)
	accept.Set("password", newPass)
	expect(t, postForm(e.h, "/app/invitations/accept", accept), http.StatusSeeOther)
	expect(t, postForm(e.h, "/app/invitations/accept", accept), http.StatusBadRequest)
}

func TestPanelAuthorization(t *testing.T) {
	e := seeded(t)
	cases := []struct {
		email, path string
		status      int
	}{
		{acmeAdmin, "/app/users", http.StatusSeeOther},
		{acmeAdmin, "/app/organizations/1/users", http.StatusOK},
		{acmeAdmin, "/app/organizations/2/users", http.StatusNotFound},
		{acmeAgent, "/app/users", http.StatusForbidden},
		{acmeClient, "/app/organizations/1/users", http.StatusForbidden},
		{globalAdmin, "/app/users", http.StatusOK},
		{globalAdmin, "/app/organizations/2/users", http.StatusOK},
	}
	for _, c := range cases {
		rec := call(e.h, "GET", c.path, "", nil, e.webLogin(c.email))
		if rec.Code != c.status {
			t.Errorf("%s %s: %d, se esperaba %d", c.email, c.path, rec.Code, c.status)
		}
	}
	expect(t, call(e.h, "GET", "/app/organizations/1/users", "", nil), http.StatusSeeOther)

	// Un POST directo, sin pasar por la interfaz, también se autoriza.
	session := e.webLogin(acmeClient)
	form := url.Values{"email": {"y@example.com"}, "role": {"org_admin"}, "csrf_token": {e.csrf("/app", session)}}
	before := e.snapshot()
	expect(t, postForm(e.h, "/app/organizations/1/invitations", form, session), http.StatusForbidden)
	if e.snapshot() != before {
		t.Fatal("un cliente pudo invitar")
	}
}

func TestInvitationTokenIsNotLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	e := seeded(t)
	expect(t, e.api(e.token(acmeAdmin), "POST", "/organizations/1/invitations",
		`{"email":"nueva@example.com","role":"agent"}`), http.StatusCreated)
	token := e.invitationToken()
	call(e.h, "GET", "/app/invitations/accept?token="+token, "", nil)
	e.api("", "POST", "/invitations/accept", acceptBody(token))
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), newPass) {
		t.Fatal("secretos en los registros")
	}
}
