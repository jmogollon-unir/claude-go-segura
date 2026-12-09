package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"ticketflow/internal/services"
)

// Tickets de las fixtures: 1 y 2 los creó el cliente de Acme, 3 su
// administrador, 4 (cerrado) su agente y 5 el cliente de Globex.

const validTicket = `{"title":"Pantalla azul","description":"Al arrancar el portátil","category":"Hardware"`

func (e *env) ticketSnapshot() string {
	e.t.Helper()
	var out string
	if err := e.db.QueryRowContext(context.Background(), `SELECT
		(SELECT group_concat(id||':'||organization_id||':'||title||':'||description||':'||status||':'||priority||':'||
		 category||':'||creator_id||':'||ifnull(assignee_id,'-')||':'||updated_at, ';') FROM tickets) || '|' ||
		(SELECT ifnull(group_concat(ticket_id||tag, ';'), '') FROM ticket_tags)`).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) list(token string, params url.Values) (ids []int64, page services.TicketPage) {
	e.t.Helper()
	rec := e.api(token, "GET", "/tickets?"+params.Encode(), "")
	expect(e.t, rec, http.StatusOK)
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		e.t.Fatal(err)
	}
	for _, t := range page.Tickets {
		ids = append(ids, t.ID)
	}
	return ids, page
}

func ticketEndpoints(id string) []endpoint {
	base := "/tickets/" + id
	return []endpoint{
		{"GET", base, ""},
		{"PATCH", base, `{"title":"Secuestrado"}`},
		{"PUT", base + "/status", `{"status":"closed"}`},
		{"PUT", base + "/assignee", `{"assignee_id":3}`},
		{"DELETE", base, ""},
	}
}

func (e *env) expectTicketsRejected(token string, status int, endpoints []endpoint) {
	e.t.Helper()
	before := e.ticketSnapshot()
	for _, ep := range endpoints {
		if rec := e.api(token, ep.method, ep.path, ep.body); rec.Code != status {
			e.t.Errorf("%s %s: estado %d, se esperaba %d: %s", ep.method, ep.path, rec.Code, status, rec.Body)
		}
	}
	if e.ticketSnapshot() != before {
		e.t.Error("una petición rechazada modificó tickets")
	}
}

func TestTicketEndpointsRequireAuthentication(t *testing.T) {
	e := seeded(t)
	e.expectTicketsRejected("", http.StatusUnauthorized, append(ticketEndpoints("1"),
		endpoint{"GET", "/tickets", ""}, endpoint{"GET", "/tickets/stats", ""},
		endpoint{"POST", "/tickets", validTicket + "}"}))
}

func TestTicketVisibilityByRole(t *testing.T) {
	e := seeded(t)
	for email, want := range map[string][]int64{
		globalAdmin:  {1, 2, 3, 4, 5},
		acmeAdmin:    {1, 2, 3, 4},
		acmeAgent:    {1, 2, 3, 4},
		acmeClient:   {1, 2},
		globexClient: {5},
	} {
		ids, page := e.list(e.token(email), url.Values{"sort": {"id"}})
		if !slices.Equal(ids, want) || page.Total != len(want) {
			t.Errorf("%s ve %v (total %d), se esperaba %v", email, ids, page.Total, want)
		}
	}
}

func TestInvisibleTicketsReturnNotFound(t *testing.T) {
	e := seeded(t)
	for email, ids := range map[string][]string{
		acmeAdmin:    {"5", "999", "0", "-1", "abc"},
		acmeAgent:    {"5", "999"},
		acmeClient:   {"3", "4", "5", "999"}, // 3 y 4 son de su organización pero no suyos
		globexClient: {"1", "3"},
	} {
		token := e.token(email)
		for _, id := range ids {
			e.expectTicketsRejected(token, http.StatusNotFound, ticketEndpoints(id))
		}
	}
}

func TestRoleDecidesTicketOperations(t *testing.T) {
	e := seeded(t)
	client, agent, admin := e.token(acmeClient), e.token(acmeAgent), e.token(acmeAdmin)

	// Operaciones sobre su propio ticket que un cliente no puede hacer.
	e.expectTicketsRejected(client, http.StatusNotFound, []endpoint{
		{"PUT", "/tickets/1/assignee", `{"assignee_id":null}`},
		{"PUT", "/tickets/1/status", `{"status":"resolved"}`},
		{"PUT", "/tickets/1/status", `{"status":"in_progress"}`},
		{"PUT", "/tickets/2/status", `{"status":"open"}`}, // en espera: no es una reapertura
		{"DELETE", "/tickets/1", ""},
	})
	e.expectTicketsRejected(agent, http.StatusNotFound, []endpoint{{"DELETE", "/tickets/1", ""}})

	expect(t, e.api(client, "PATCH", "/tickets/1", `{"priority":"urgent"}`), http.StatusOK)
	expect(t, e.api(client, "PUT", "/tickets/1/status", `{"status":"closed"}`), http.StatusOK)
	expect(t, e.api(client, "PATCH", "/tickets/1", `{"title":"Cambio tardío"}`), http.StatusConflict)
	expect(t, e.api(client, "PUT", "/tickets/1/status", `{"status":"open"}`), http.StatusOK)
	expect(t, e.api(agent, "PUT", "/tickets/1/status", `{"status":"resolved"}`), http.StatusOK)

	expect(t, e.api(admin, "DELETE", "/tickets/1", ""), http.StatusNoContent)
	expect(t, e.api(admin, "GET", "/tickets/1", ""), http.StatusNotFound)
	expect(t, e.api(e.token(globalAdmin), "DELETE", "/tickets/5", ""), http.StatusNoContent)
}

func TestCreateTicket(t *testing.T) {
	e := seeded(t)
	client := e.token(acmeClient)
	rec := e.api(client, "POST", "/tickets", validTicket+`,"tags":["Portátil"," URGE ","urge"]}`)
	expect(t, rec, http.StatusCreated)
	for _, want := range []string{`"organization_id":1`, `"creator_id":4`, `"status":"open"`, `"priority":"medium"`,
		`"category":"hardware"`, `"tags":["portátil","urge"]`, `"assignee_id":null`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("falta %s en %s", want, rec.Body)
		}
	}

	e.expectTicketsRejected(client, http.StatusNotFound,
		[]endpoint{{"POST", "/tickets", validTicket + `,"organization_id":2}`}})
	global := e.token(globalAdmin)
	expect(t, e.api(global, "POST", "/tickets", validTicket+`}`), http.StatusBadRequest)
	expect(t, e.api(global, "POST", "/tickets", validTicket+`,"organization_id":2}`), http.StatusCreated)
	expect(t, e.api(global, "POST", "/tickets", validTicket+`,"organization_id":99}`), http.StatusConflict)

	expect(t, postJSON(e.h, "/api/v1/auth/register", registerBody), http.StatusAccepted)
	var login loginResponse
	if err := json.Unmarshal(e.login(testEmail, testPass).Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	e.expectTicketsRejected(login.AccessToken, http.StatusForbidden,
		[]endpoint{{"POST", "/tickets", validTicket + "}"}})
	if ids, _ := e.list(login.AccessToken, nil); len(ids) != 0 {
		t.Fatalf("una cuenta sin organización ve tickets: %v", ids)
	}
}

func TestTicketFieldValidationAndWhitelist(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	long := func(n int) string { return strings.Repeat("a", n) }
	var bad []endpoint
	for _, body := range []string{
		`{}`, `{"title":"ab"}`, `{"title":"` + long(201) + `"}`, `{"title":"con\nsalto"}`, `{"title":7}`,
		`{"description":"   "}`, `{"description":"` + long(5001) + `"}`, `{"description":"nul\u0000"}`,
		`{"priority":"critical"}`, `{"category":""}`, `{"category":"` + long(51) + `"}`,
		`{"tags":"vpn"}`, `{"tags":[""]}`, `{"tags":["a,b"]}`, `{"tags":["` + long(31) + `"]}`,
		`{"tags":["1","2","3","4","5","6","7","8","9","10","11"]}`,
		`{"status":"closed"}`, `{"creator_id":2}`, `{"assignee_id":3}`, `{"organization_id":2}`, `{"id":9}`,
		`{"created_at":"2020-01-01T00:00:00Z"}`,
	} {
		bad = append(bad, endpoint{"PATCH", "/tickets/1", body})
	}
	for _, extra := range []string{`,"status":"closed"}`, `,"creator_id":2}`, `,"assignee_id":3}`} {
		bad = append(bad, endpoint{"POST", "/tickets", validTicket + extra})
	}
	bad = append(bad,
		endpoint{"POST", "/tickets", `{"title":"Sin descripción","category":"x"}`},
		endpoint{"PUT", "/tickets/1/status", `{"status":"done"}`},
		endpoint{"PUT", "/tickets/1/assignee", `{}`},
		endpoint{"PUT", "/tickets/1/assignee", `{"assignee_id":"3"}`},
	)
	e.expectTicketsRejected(admin, http.StatusBadRequest, bad)
}

func TestAssignAgent(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	// Cliente, usuario de otra organización, administrador global e inexistente:
	// la misma respuesta.
	var bodies []string
	for _, id := range []string{"4", "5", "1", "999", "0"} {
		rec := e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":`+id+`}`)
		expect(t, rec, http.StatusBadRequest)
		bodies = append(bodies, rec.Body.String())
	}
	if len(slices.Compact(bodies)) != 1 {
		t.Fatalf("el error distingue usuarios: %v", bodies)
	}
	expect(t, e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":3}`), http.StatusOK)
	rec := e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":null}`)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"assignee_id":null`) {
		t.Fatal(rec.Body.String())
	}

	// Desactivar al agente libera sus tickets no cerrados.
	expect(t, e.api(admin, "POST", "/organizations/1/users/3/deactivate", ""), http.StatusOK)
	if ids, _ := e.list(admin, url.Values{"assignee": {"3"}}); !slices.Equal(ids, []int64{4}) {
		t.Fatalf("asignaciones tras desactivar: %v", ids)
	}
	expect(t, e.api(admin, "PUT", "/tickets/2/assignee", `{"assignee_id":3}`), http.StatusBadRequest)
}

func TestSearchAndFilters(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	cases := []struct {
		query string
		want  []int64
	}{
		{"q=VPN", []int64{3}},
		{"q=CONTRASEÑA", []int64{1}},
		{"q=cola", []int64{2}}, // solo en la descripción
		{"status=open", []int64{1}},
		{"priority=urgent", []int64{3}},
		{"category=Hardware", []int64{2}},
		{"tag=vpn", []int64{3}},
		{"assignee=3", []int64{1, 3, 4}},
		{"assignee=none", []int64{2}},
		{"created_from=2026-11-10&created_to=2026-11-20", []int64{2, 3}},
		{"created_from=2026-11-20T08:30:00Z&created_to=2026-11-20T08:30:00Z", []int64{3}},
		{"assignee=3&status=in_progress&priority=urgent&q=ventas&tag=remoto&category=red", []int64{3}},
		{"assignee=3&status=open&priority=urgent", nil},
		{"q=informes", nil}, // es de Globex
		{"assignee=5", nil},
	}
	for _, c := range cases {
		params, err := url.ParseQuery(c.query + "&sort=id")
		if err != nil {
			t.Fatal(err)
		}
		if ids, _ := e.list(admin, params); !slices.Equal(ids, c.want) {
			t.Errorf("%s: %v, se esperaba %v", c.query, ids, c.want)
		}
	}
}

func TestSearchTreatsInputAsData(t *testing.T) {
	e := seeded(t)
	client := e.token(acmeClient)
	before := e.ticketSnapshot()
	for _, payload := range []string{
		`' OR '1'='1`, `') OR 1=1 --`, `x'; DROP TABLE tickets; --`, `%`, `_`, `\`,
		`' UNION SELECT password_hash FROM users --`,
	} {
		for _, param := range []string{"q", "category", "tag"} {
			// Se busca como texto (sin resultados) o se rechaza por longitud.
			rec := e.api(client, "GET", "/tickets?"+url.Values{param: {payload}}.Encode(), "")
			tooLong := param == "tag" && len(payload) > services.MaxTagChars
			if tooLong && rec.Code == http.StatusBadRequest {
				continue
			}
			var page services.TicketPage
			expect(t, rec, http.StatusOK)
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Tickets) != 0 || page.Total != 0 {
				t.Errorf("%s=%q devolvió %+v", param, payload, page)
			}
		}
	}
	if e.ticketSnapshot() != before {
		t.Fatal("la búsqueda alteró los datos")
	}
	// Los comodines se buscan literalmente.
	expect(t, e.api(client, "PATCH", "/tickets/1", `{"title":"Disco al 100% lleno"}`), http.StatusOK)
	if ids, _ := e.list(client, url.Values{"q": {"100%"}}); !slices.Equal(ids, []int64{1}) {
		t.Fatal(ids)
	}
}

func TestInvalidListParametersAreRejected(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	for _, q := range []url.Values{
		{"sort": {"password_hash"}}, {"sort": {"title; DROP TABLE tickets"}}, {"sort": {"t.id"}},
		{"sort": {"(SELECT 1)"}}, {"sort": {"TITLE"}}, {"dir": {"sideways"}}, {"dir": {"asc, id"}},
		{"dir": {"ASC"}}, {"page": {"0"}}, {"page": {"-1"}}, {"page": {"a"}}, {"page": {"99999999999"}},
		{"page_size": {"0"}}, {"page_size": {"x"}}, {"status": {"done"}}, {"priority": {"1"}},
		{"assignee": {"me"}}, {"created_from": {"ayer"}}, {"created_to": {"2026-13-01"}},
		{"created_from": {"2026-12-01"}, "created_to": {"2026-11-01"}},
		{"q": {strings.Repeat("a", 201)}}, {"tag": {strings.Repeat("a", 31)}},
		{"category": {strings.Repeat("a", 51)}},
	} {
		if rec := e.api(admin, "GET", "/tickets?"+q.Encode(), ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%v: estado %d", q, rec.Code)
		}
	}
}

func TestSorting(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	for _, column := range []string{"id", "organization_id", "title", "description", "priority", "status",
		"category", "creator_id", "assignee_id", "created_at", "updated_at"} {
		asc, _ := e.list(admin, url.Values{"sort": {column}, "dir": {"asc"}})
		desc, _ := e.list(admin, url.Values{"sort": {column}, "dir": {"desc"}})
		slices.Reverse(desc)
		if len(asc) != 4 || !slices.Equal(asc, desc) {
			t.Errorf("%s: asc %v, desc invertido %v", column, asc, desc)
		}
	}
	for query, want := range map[string][]int64{
		"sort=priority&dir=asc": {2, 4, 1, 3}, // por gravedad, no alfabético
		"sort=status&dir=asc":   {1, 3, 2, 4},
		"":                      {4, 3, 2, 1}, // más recientes primero
	} {
		params, _ := url.ParseQuery(query)
		if ids, _ := e.list(admin, params); !slices.Equal(ids, want) {
			t.Errorf("%q: %v, se esperaba %v", query, ids, want)
		}
	}
}

func TestPagination(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	ids, page := e.list(admin, url.Values{"sort": {"id"}, "page": {"2"}, "page_size": {"3"}})
	if !slices.Equal(ids, []int64{4}) || page.Total != 4 || page.Page != 2 || page.PageSize != 3 {
		t.Fatalf("%v %+v", ids, page)
	}
	for i := range 120 {
		expect(t, e.api(admin, "POST", "/tickets", fmt.Sprintf(
			`{"title":"Masivo %d","description":"d","category":"x"}`, i)), http.StatusCreated)
	}
	for _, size := range []string{"101", "1000000"} {
		ids, page := e.list(admin, url.Values{"page_size": {size}})
		if len(ids) != services.MaxPageSize || page.PageSize != services.MaxPageSize || page.Total != 124 {
			t.Fatalf("page_size=%s: %d elementos, %+v", size, len(ids), page.PageSize)
		}
	}
	if ids, _ := e.list(admin, nil); len(ids) != services.DefaultPageSize {
		t.Fatal(len(ids))
	}
}

func TestTicketStats(t *testing.T) {
	e := seeded(t)
	for email, want := range map[string]map[string]int{
		globalAdmin: {"open": 2, "in_progress": 1, "on_hold": 1, "resolved": 0, "closed": 1},
		acmeAgent:   {"open": 1, "in_progress": 1, "on_hold": 1, "resolved": 0, "closed": 1},
		acmeClient:  {"open": 1, "in_progress": 0, "on_hold": 1, "resolved": 0, "closed": 0},
	} {
		rec := e.api(e.token(email), "GET", "/tickets/stats", "")
		expect(t, rec, http.StatusOK)
		var out struct{ Counts map[string]int }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(out.Counts) != fmt.Sprint(want) {
			t.Errorf("%s: %v, se esperaba %v", email, out.Counts, want)
		}
	}
}

func TestPanelEscapesUserContent(t *testing.T) {
	e := seeded(t)
	client := e.token(acmeClient)
	const payload = `"><script>x()</script>`
	body, err := json.Marshal(map[string]any{
		"title": payload, "description": "</textarea>" + payload,
		"category": payload, "tags": []string{"<img src=x>"},
	})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.api(client, "PATCH", "/tickets/1", string(body)), http.StatusOK)
	expect(t, e.api(e.token(acmeAgent), "PATCH", "/auth/me", `{"name":"<script>agente</script>"}`), http.StatusOK)

	session := e.webLogin(acmeAdmin)
	for _, path := range []string{
		"/app/tickets", "/app/tickets/1",
		"/app/tickets?" + url.Values{"q": {payload}, "category": {payload}, "tag": {payload},
			"created_from": {payload}, "sort": {payload}, "page": {payload}}.Encode(),
	} {
		rec := call(e.h, "GET", path, "", nil, session)
		html := rec.Body.String()
		if strings.Count(html, "</textarea>") > 1 {
			t.Errorf("%s: la descripción cierra el área de texto", path)
		}
		for _, raw := range []string{"<script>", "<img"} {
			if strings.Contains(html, raw) {
				t.Errorf("%s: contenido sin escapar %q", path, raw)
			}
		}
		if !strings.Contains(html, "&lt;script&gt;") && !strings.Contains(html, "&#34;&gt;") {
			t.Errorf("%s: no aparece el contenido escapado", path)
		}
	}
}

func TestPanelTickets(t *testing.T) {
	e := seeded(t)
	client, agent := e.webLogin(acmeClient), e.webLogin(acmeAgent)

	rec := call(e.h, "GET", "/app/tickets", "", nil, client)
	expect(t, rec, http.StatusOK)
	if html := rec.Body.String(); !strings.Contains(html, "No puedo acceder") ||
		strings.Contains(html, "VPN") || strings.Contains(html, "exportar") || strings.Contains(html, `name="assignee"`) {
		t.Fatalf("lista del cliente incorrecta: %s", html)
	}
	rec = call(e.h, "GET", "/app/tickets?q=vpn&assignee=3&sort=title&dir=asc&status=&page_size=1", "", nil, agent)
	expect(t, rec, http.StatusOK)
	if html := rec.Body.String(); !strings.Contains(html, "Caída de la VPN") || strings.Contains(html, "impresora") {
		t.Fatal("los filtros no se aplican")
	}
	expect(t, call(e.h, "GET", "/app/tickets?sort=nada", "", nil, agent), http.StatusBadRequest)

	form := url.Values{"title": {"Ratón roto"}, "description": {"No hace clic\r\nDesde ayer"},
		"priority": {"low"}, "category": {"hardware"}, "tags": {"ratón, usb,"}}
	before := e.ticketSnapshot()
	expect(t, postForm(e.h, "/app/tickets", form, client), http.StatusForbidden)
	if e.ticketSnapshot() != before {
		t.Fatal("se creó un ticket sin token CSRF")
	}
	token := e.csrf("/app/tickets/new", client)
	form.Set("csrf_token", token)
	rec = postForm(e.h, "/app/tickets", form, client)
	expect(t, rec, http.StatusSeeOther)
	path := strings.TrimSuffix(rec.Header().Get("Location"), "?notice=created")
	expect(t, call(e.h, "GET", path, "", nil, client), http.StatusOK)

	form.Set("title", "no")
	rec = postForm(e.h, path, form, client)
	expect(t, rec, http.StatusBadRequest)
	if !strings.Contains(rec.Body.String(), `value="no"`) {
		t.Fatal("se pierde lo escrito")
	}
	form.Set("title", "Ratón estropeado")
	expect(t, postForm(e.h, path, form, client), http.StatusSeeOther)

	agentToken := e.csrf(path, agent)
	expect(t, postForm(e.h, path+"/status",
		url.Values{"csrf_token": {agentToken}, "status": {"in_progress"}}, agent), http.StatusSeeOther)
	expect(t, postForm(e.h, path+"/assignee",
		url.Values{"csrf_token": {agentToken}, "assignee_id": {"3"}}, agent), http.StatusSeeOther)

	// Acciones y páginas que el cliente no tiene, enviadas a mano.
	before = e.ticketSnapshot()
	expect(t, postForm(e.h, path+"/assignee",
		url.Values{"csrf_token": {token}, "assignee_id": {""}}, client), http.StatusNotFound)
	for _, id := range []string{"3", "5"} {
		expect(t, call(e.h, "GET", "/app/tickets/"+id, "", nil, client), http.StatusNotFound)
		form.Set("title", "Intruso")
		expect(t, postForm(e.h, "/app/tickets/"+id, form, client), http.StatusNotFound)
	}
	for _, p := range []string{path, path + "/status", path + "/assignee"} {
		expect(t, postForm(e.h, p, url.Values{"status": {"closed"}}, client), http.StatusForbidden)
	}
	if e.ticketSnapshot() != before {
		t.Fatal("una petición rechazada modificó tickets")
	}

	global := e.webLogin(globalAdmin)
	rec = call(e.h, "GET", "/app/tickets/new", "", nil, global)
	if !strings.Contains(rec.Body.String(), `name="organization_id"`) {
		t.Fatal("el administrador global no puede elegir organización")
	}
}

// Un ticket con todos los campos al máximo y caracteres de 4 bytes debe caber en
// una petición, tanto desde el panel como desde la API.
func TestMaximumSizeTicketFitsInARequest(t *testing.T) {
	e := seeded(t)
	wide := func(n int) string { return strings.Repeat("\U0001F600", n) }
	var tags []string
	for i := range services.MaxTags {
		tags = append(tags, fmt.Sprint(i)+wide(services.MaxTagChars-1))
	}
	title, description, category := wide(services.MaxTitleChars),
		wide(services.MaxDescriptionChars), wide(services.MaxCategoryChars)

	session := e.webLogin(acmeClient)
	expect(t, postForm(e.h, "/app/tickets", url.Values{
		"csrf_token": {e.csrf("/app/tickets/new", session)}, "title": {title}, "description": {description},
		"category": {category}, "tags": {strings.Join(tags, ", ")}, "priority": {"low"},
	}, session), http.StatusSeeOther)

	body := `{"title":"` + title + `","description":"` + description + `","category":"` + category +
		`","tags":["` + strings.Join(tags, `","`) + `"]}`
	body = strings.ReplaceAll(body, "\U0001F600", `\ud83d\ude00`)
	expect(t, e.api(e.token(acmeClient), "POST", "/tickets", body), http.StatusCreated)
}
