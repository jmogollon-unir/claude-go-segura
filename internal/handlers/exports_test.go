package handlers

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ticketflow/internal/services"
)

func (e *env) download(token, path string, params url.Values) *httptest.ResponseRecorder {
	return e.api(token, "GET", path+"?"+params.Encode(), "")
}

func readCSV(t *testing.T, data []byte) [][]string {
	t.Helper()
	text, ok := strings.CutPrefix(string(data), "\uFEFF")
	if !ok {
		t.Fatal("el CSV no lleva BOM")
	}
	records, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// column devuelve los valores de una columna, sin la cabecera.
func column(t *testing.T, records [][]string, name string) []string {
	t.Helper()
	i := slices.Index(records[0], name)
	if i < 0 {
		t.Fatalf("no existe la columna %s", name)
	}
	var out []string
	for _, r := range records[1:] {
		out = append(out, r[i])
	}
	return out
}

var pdfStream = regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`)

// pdfText descomprime el contenido de las páginas.
func pdfText(t *testing.T, data []byte) string {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		t.Fatal("no es un PDF")
	}
	var out strings.Builder
	for _, m := range pdfStream.FindAllSubmatch(data, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			continue
		}
		if _, err := io.Copy(&out, r); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

func readZIP(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name], err = io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

const exportTickets, exportMonthly = "/exports/tickets", "/reports/monthly/export"

func TestExportFormatsAndHeaders(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	for format, contentType := range map[string]string{
		"csv": "text/csv; charset=utf-8", "pdf": "application/pdf", "zip": "application/zip",
	} {
		for _, path := range []string{exportTickets, exportMonthly} {
			rec := e.download(admin, path, url.Values{"format": {format}, "name": {"mi_informe-1"}, "month": {"2026-12"}})
			expect(t, rec, http.StatusOK)
			h := rec.Header()
			if h.Get("Content-Type") != contentType ||
				h.Get("Content-Disposition") != `attachment; filename="mi_informe-1.`+format+`"` ||
				h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" ||
				h.Get("Content-Length") == "" {
				t.Errorf("%s %s: cabeceras %v", path, format, h)
			}
		}
	}

	rec := e.download(admin, exportTickets, url.Values{"format": {"zip"}, "name": {"salida"}})
	files := readZIP(t, rec.Body.Bytes())
	if len(files) != 2 || files["salida.csv"] == nil || files["salida.pdf"] == nil {
		t.Fatalf("contenido del ZIP: %v", files)
	}
	if got := column(t, readCSV(t, files["salida.csv"]), "id"); !slices.Equal(got, []string{"4", "3", "2", "1"}) {
		t.Fatal(got)
	}
	text := pdfText(t, files["salida.pdf"])
	// El PDF usa cp1252: la í de "Caída" es el byte 0xED.
	for _, want := range []string{"Resumen de tickets", "Ca\xedda de la VPN", "En progreso", "Urgente", "20/11/2026"} {
		if !strings.Contains(text, want) {
			t.Errorf("falta %q en el PDF", want)
		}
	}
	if strings.Contains(text, "exportar informes") {
		t.Error("el PDF incluye un ticket de otra organización")
	}

	rec = e.download(admin, exportTickets, url.Values{"format": {"csv"}})
	if !regexp.MustCompile(`^attachment; filename="tickets-\d{8}\.csv"$`).MatchString(rec.Header().Get("Content-Disposition")) {
		t.Fatal(rec.Header().Get("Content-Disposition"))
	}
}

func TestExportFileNameIsValidated(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	bad := []string{"../etc/passwd", "a/b", `a\b`, "..", "a.csv", "con espacio", "año", "a;rm -rf", "$(id)",
		"a\"b", "a\r\nSet-Cookie: x=1", "a\n", "a\x00", strings.Repeat("a", 65)}
	for _, name := range bad {
		for _, path := range []string{exportTickets, exportMonthly} {
			rec := e.download(admin, path, url.Values{"format": {"zip"}, "name": {name}})
			if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Disposition") != "" ||
				rec.Header().Get("Set-Cookie") != "" {
				t.Errorf("%s %q: estado %d, cabeceras %v", path, name, rec.Code, rec.Header())
			}
		}
	}
	for _, format := range []string{"", "xlsx", "CSV", "csv/../x"} {
		expect(t, e.download(admin, exportTickets, url.Values{"format": {format}}), http.StatusBadRequest)
	}
}

func TestExportsRespectVisibility(t *testing.T) {
	e := seeded(t)
	for email, want := range map[string][]string{
		globalAdmin:  {"1", "2", "3", "4", "5"},
		acmeAdmin:    {"1", "2", "3", "4"},
		acmeAgent:    {"1", "2", "3", "4"},
		acmeClient:   {"1", "2"},
		globexClient: {"5"},
	} {
		// Los parámetros no amplían lo visible.
		rec := e.download(e.token(email), exportTickets, url.Values{
			"format": {"csv"}, "sort": {"id"}, "organization_id": {"2"}, "creator_id": {"5"},
		})
		expect(t, rec, http.StatusOK)
		if got := column(t, readCSV(t, rec.Body.Bytes()), "id"); !slices.Equal(got, want) {
			t.Errorf("%s exporta %v, se esperaba %v", email, got, want)
		}
	}
	for _, path := range []string{exportTickets, exportMonthly} {
		expect(t, e.download("", path, url.Values{"format": {"csv"}}), http.StatusUnauthorized)
	}
}

func TestExportAppliesSearchAndFilters(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	rec := e.download(admin, exportTickets, url.Values{
		"format": {"csv"}, "q": {"vpn"}, "priority": {"urgent"}, "assignee": {"3"}, "page_size": {"1"},
	})
	if got := column(t, readCSV(t, rec.Body.Bytes()), "id"); !slices.Equal(got, []string{"3"}) {
		t.Fatal(got)
	}
	expect(t, e.download(admin, exportTickets,
		url.Values{"format": {"csv"}, "sort": {"password_hash"}}), http.StatusBadRequest)
}

func TestExportNeutralizesFormulas(t *testing.T) {
	e := seeded(t)
	client := e.token(acmeClient)
	body, err := json.Marshal(map[string]any{
		"title": `=HYPERLINK("http://evil.example","x")`, "description": "@SUM(1)\n=2+2;=3",
		"category": "+cmd", "tags": []string{"-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.api(client, "PATCH", "/tickets/1", string(body)), http.StatusOK)

	rec := e.download(e.token(acmeAdmin), exportTickets, url.Values{"format": {"csv"}, "sort": {"id"}})
	records := readCSV(t, rec.Body.Bytes())
	for name, want := range map[string]string{
		"title":       `'=HYPERLINK("http://evil.example","x")`,
		"description": "'@SUM(1) =2+2;'=3",
		"category":    "'+cmd",
		"tags":        "'-1",
	} {
		if got := column(t, records, name)[0]; got != want {
			t.Errorf("%s: %q, se esperaba %q", name, got, want)
		}
	}
}

func TestExportLimits(t *testing.T) {
	e := seeded(t)
	admin := e.token(acmeAdmin)
	create := func(title, description string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"title": title, "description": description, "category": "x"})
		if err != nil {
			t.Fatal(err)
		}
		expect(t, e.api(admin, "POST", "/tickets", string(body)), http.StatusCreated)
	}
	// Tamaño: 20 descripciones de 5000 caracteres superan los 64 KiB.
	for range 20 {
		create("Grande", strings.Repeat("a", 5000))
	}
	for _, format := range []string{"csv", "zip"} {
		rec := e.download(admin, exportTickets, url.Values{"format": {format}})
		expect(t, rec, http.StatusUnprocessableEntity)
		if rec.Header().Get("Content-Disposition") != "" {
			t.Fatal("se envió una descarga parcial")
		}
	}
	// Filas: más de 50.
	for range testMaxRows {
		create("Fila", "d")
	}
	rec := e.download(admin, exportTickets, url.Values{"format": {"pdf"}})
	expect(t, rec, http.StatusUnprocessableEntity)
	if !strings.Contains(rec.Body.String(), "export_too_large") {
		t.Fatal(rec.Body.String())
	}
	expect(t, e.download(admin, exportTickets, url.Values{"format": {"pdf"}, "status": {"on_hold"}}), http.StatusOK)
}

func TestMonthlyReport(t *testing.T) {
	e := seeded(t)
	get := func(token, month string) services.MonthlyReport {
		t.Helper()
		rec := e.api(token, "GET", "/reports/monthly?month="+month, "")
		expect(t, rec, http.StatusOK)
		var out services.MonthlyReport
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	summary := func(r services.MonthlyReport) map[string][2]int {
		out := map[string][2]int{}
		for _, a := range r.Agents {
			out[a.Agent] = [2]int{a.Opened, a.Closed}
		}
		return out
	}
	check := func(token, month string, want map[string][2]int) {
		t.Helper()
		got := summary(get(token, month))
		if len(got) != len(want) {
			t.Fatalf("%s: %v, se esperaba %v", month, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %v, se esperaba %v", month, got, want)
			}
		}
	}
	agent, global := e.token(acmeAgent), e.token(globalAdmin)
	check(agent, "2026-11", map[string][2]int{"Sam Agente": {2, 0}, "Sin asignar": {1, 0}})
	check(agent, "2026-12", map[string][2]int{"Sam Agente": {1, 1}})
	check(global, "2026-12", map[string][2]int{"Sam Agente": {1, 1}, "Sin asignar": {1, 0}})
	check(agent, "2025-01", map[string][2]int{})

	// Cerrar cuenta en el mes actual; reabrir lo descuenta.
	current := get(agent, "").Month
	expect(t, e.api(agent, "PUT", "/tickets/1/status", `{"status":"closed"}`), http.StatusOK)
	if summary(get(agent, current))["Sam Agente"][1] < 1 {
		t.Fatal("el cierre no se contabiliza")
	}
	expect(t, e.api(agent, "PUT", "/tickets/1/status", `{"status":"open"}`), http.StatusOK)
	rec := e.api(agent, "GET", "/tickets/1", "")
	if !strings.Contains(rec.Body.String(), `"closed_at":null`) {
		t.Fatal(rec.Body.String())
	}

	rec = e.download(agent, exportMonthly, url.Values{"format": {"csv"}, "month": {"2026-11"}})
	if got := column(t, readCSV(t, rec.Body.Bytes()), "agent"); !slices.Equal(got, []string{"Sam Agente", "Sin asignar"}) {
		t.Fatal(got)
	}
	for _, month := range []string{"2026-13", "2026-1", "ayer", "2026-11-01"} {
		expect(t, e.api(agent, "GET", "/reports/monthly?month="+month, ""), http.StatusBadRequest)
	}
	client := e.token(acmeClient)
	expect(t, e.api(client, "GET", "/reports/monthly", ""), http.StatusForbidden)
	expect(t, e.download(client, exportMonthly, url.Values{"format": {"csv"}}), http.StatusForbidden)
}

func TestMonthlyReportNeutralizesAgentNames(t *testing.T) {
	e := seeded(t)
	agent := e.token(acmeAgent)
	expect(t, e.api(agent, "PATCH", "/auth/me", `{"name":"=1+1"}`), http.StatusOK)
	rec := e.download(agent, exportMonthly, url.Values{"format": {"csv"}, "month": {"2026-12"}})
	if got := column(t, readCSV(t, rec.Body.Bytes()), "agent"); !slices.Equal(got, []string{"'=1+1"}) {
		t.Fatal(got)
	}
}

func TestPanelExport(t *testing.T) {
	e := seeded(t)
	client, agent := e.webLogin(acmeClient), e.webLogin(acmeAgent)

	rec := call(e.h, "GET", "/app/export", "", nil, agent)
	expect(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "/app/export/monthly") {
		t.Fatal("falta el formulario del informe")
	}
	rec = call(e.h, "GET", "/app/export", "", nil, client)
	if strings.Contains(rec.Body.String(), "/app/export/monthly") {
		t.Fatal("un cliente ve el informe por agente")
	}

	rec = call(e.h, "GET", "/app/export/tickets?format=csv&name=mios&sort=id&status=", "", nil, client)
	expect(t, rec, http.StatusOK)
	if rec.Header().Get("Content-Disposition") != `attachment; filename="mios.csv"` {
		t.Fatal(rec.Header())
	}
	records := readCSV(t, rec.Body.Bytes())
	if len(records) != 3 {
		t.Fatal(records)
	}
	expect(t, call(e.h, "GET", "/app/export/monthly?format=zip&month=2026-12", "", nil, agent), http.StatusOK)
	expect(t, call(e.h, "GET", "/app/export/monthly?format=csv", "", nil, client), http.StatusForbidden)

	rec = call(e.h, "GET", "/app/export/tickets?format=csv&name=..%2Fx", "", nil, client)
	expect(t, rec, http.StatusBadRequest)
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatal(rec.Header())
	}
	expect(t, call(e.h, "GET", "/app/export/tickets?format=csv", "", nil), http.StatusSeeOther)
}
