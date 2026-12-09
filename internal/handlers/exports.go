package handlers

import (
	"net/http"
	"strconv"
	"time"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// writeFile envía una descarga. El nombre ya está validado por el servicio.
func writeFile(w http.ResponseWriter, f services.File) {
	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+f.Name+`"`)
	h.Set("Content-Length", strconv.Itoa(len(f.Data)))
	w.WriteHeader(http.StatusOK)
	// El estado ya se ha enviado: un fallo de escritura no es recuperable.
	_, _ = w.Write(f.Data)
}

func (h *handler) apiExportTickets(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	v := r.URL.Query()
	file, err := h.exports.Tickets(r.Context(), actor, ticketQuery(v), v.Get("format"), v.Get("name"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeFile(w, file)
}

func (h *handler) apiMonthlyReport(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	report, err := h.exports.Monthly(r.Context(), actor, r.URL.Query().Get("month"))
	respond(w, r, http.StatusOK, report, err)
}

func (h *handler) apiExportMonthly(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	v := r.URL.Query()
	file, err := h.exports.MonthlyFile(r.Context(), actor, v.Get("month"), v.Get("format"), v.Get("name"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeFile(w, file)
}

// exportPage prepara los formularios conservando lo que se envió.
func (h *handler) exportPage(r *http.Request, actor models.User) (templates.Page, error) {
	agents, err := h.tickets.Agents(r.Context(), actor, nil)
	if err != nil {
		return templates.Page{}, err
	}
	v := r.URL.Query()
	month := v.Get("month")
	if month == "" {
		month = time.Now().UTC().Format("2006-01")
	}
	return templates.Page{Export: &templates.Export{
		Text: v.Get("q"), Category: v.Get("category"), Tag: v.Get("tag"),
		CreatedFrom: v.Get("created_from"), CreatedTo: v.Get("created_to"),
		Name: v.Get("name"), Month: month,
		Statuses: append([]templates.Option{{Label: "Todos"}},
			statusOptions(models.Statuses, v.Get("status"))...),
		Priorities: append([]templates.Option{{Label: "Todas"}}, priorityOptions(v.Get("priority"))...),
		Agents: append([]templates.Option{{Label: "Todos"}, option("none", "Sin asignar", v.Get("assignee"))},
			agentOptions(agents, v.Get("assignee"))...),
		Formats: []templates.Option{
			option(services.FormatCSV, "CSV", v.Get("format")),
			option(services.FormatPDF, "PDF", v.Get("format")),
			option(services.FormatZIP, "ZIP (CSV y PDF)", v.Get("format")),
		},
		CanReport: services.IsStaff(actor),
	}}, nil
}

func (h *handler) webExportPage(w http.ResponseWriter, r *http.Request) {
	actor, _, ok := h.webSession(w, r)
	if !ok {
		return
	}
	data, err := h.exportPage(r, actor)
	if err != nil {
		webFail(w, r, err)
		return
	}
	render(w, http.StatusOK, "export", data)
}

// webDownload envía el archivo o vuelve a mostrar el formulario con el error.
// Son peticiones GET sin efectos, así que no necesitan token CSRF.
func (h *handler) webDownload(w http.ResponseWriter, r *http.Request,
	build func(models.User) (services.File, error)) {
	actor, _, ok := h.webSession(w, r)
	if !ok {
		return
	}
	file, err := build(actor)
	if err == nil {
		writeFile(w, file)
		return
	}
	data, pageErr := h.exportPage(r, actor)
	if pageErr != nil {
		webFail(w, r, pageErr)
		return
	}
	renderError(w, r, "export", data, err)
}

func (h *handler) webExportTickets(w http.ResponseWriter, r *http.Request) {
	h.webDownload(w, r, func(actor models.User) (services.File, error) {
		v := r.URL.Query()
		return h.exports.Tickets(r.Context(), actor, ticketQuery(v), v.Get("format"), v.Get("name"))
	})
}

func (h *handler) webExportMonthly(w http.ResponseWriter, r *http.Request) {
	h.webDownload(w, r, func(actor models.User) (services.File, error) {
		v := r.URL.Query()
		return h.exports.MonthlyFile(r.Context(), actor, v.Get("month"), v.Get("format"), v.Get("name"))
	})
}
