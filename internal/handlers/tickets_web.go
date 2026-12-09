package handlers

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

var statusNames = map[models.Status]string{
	models.StatusOpen: "Abierto", models.StatusInProgress: "En progreso", models.StatusOnHold: "En espera",
	models.StatusResolved: "Resuelto", models.StatusClosed: "Cerrado",
}

var priorityNames = map[models.Priority]string{
	models.PriorityLow: "Baja", models.PriorityMedium: "Media",
	models.PriorityHigh: "Alta", models.PriorityUrgent: "Urgente",
}

var ticketNotices = map[string]string{
	"created": "Ticket creado.", "saved": "Cambios guardados.",
}

// option marca como seleccionada la opción que coincide con current.
func option(value, label, current string) templates.Option {
	return templates.Option{Value: value, Label: label, Selected: value == current}
}

func statusOptions(statuses []models.Status, current string) []templates.Option {
	var out []templates.Option
	for _, s := range statuses {
		out = append(out, option(string(s), statusNames[s], current))
	}
	return out
}

func priorityOptions(current string) []templates.Option {
	var out []templates.Option
	for _, p := range models.Priorities {
		out = append(out, option(string(p), priorityNames[p], current))
	}
	return out
}

func agentOptions(agents []models.User, current string) []templates.Option {
	var out []templates.Option
	for _, a := range agents {
		id := strconv.FormatInt(a.ID, 10)
		out = append(out, option(id, a.Name, current))
	}
	return out
}

func (h *handler) webTickets(w http.ResponseWriter, r *http.Request) {
	actor, _, ok := h.webSession(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	q := ticketQuery(values)
	page, listErr := h.tickets.List(r.Context(), actor, q)
	counts, err := h.tickets.CountByStatus(r.Context(), actor)
	if err != nil {
		webFail(w, r, err)
		return
	}
	agents, err := h.tickets.Agents(r.Context(), actor, nil)
	if err != nil {
		webFail(w, r, err)
		return
	}

	withAll := func(label string, rest []templates.Option) []templates.Option {
		return append([]templates.Option{{Label: label}}, rest...)
	}
	view := &templates.Tickets{
		Text: q.Text, Category: q.Category, Tag: q.Tag, CreatedFrom: q.CreatedFrom, CreatedTo: q.CreatedTo,
		Total: page.Total, Number: page.Page, Pages: max(1, (page.Total+page.PageSize-1)/page.PageSize),
		Statuses:         withAll("Todos", statusOptions(models.Statuses, q.Status)),
		Priorities:       withAll("Todas", priorityOptions(q.Priority)),
		CanFilterByAgent: services.IsStaff(actor),
		Agents: withAll("Todos", append([]templates.Option{option("none", "Sin asignar", q.Assignee)},
			agentOptions(agents, q.Assignee)...)),
		Directions: withAll("Por defecto", []templates.Option{
			option("asc", "Ascendente", q.Dir), option("desc", "Descendente", q.Dir),
		}),
	}
	view.Sorts = withAll("Por defecto", []templates.Option{
		option("created_at", "Fecha de creación", q.Sort), option("updated_at", "Última actualización", q.Sort),
		option("title", "Título", q.Sort), option("description", "Descripción", q.Sort),
		option("priority", "Prioridad", q.Sort), option("status", "Estado", q.Sort),
		option("category", "Categoría", q.Sort), option("assignee_id", "Agente", q.Sort),
		option("creator_id", "Creador", q.Sort), option("organization_id", "Organización", q.Sort),
		option("id", "Número", q.Sort),
	})
	for _, s := range models.Statuses {
		view.Counts = append(view.Counts, templates.Option{Label: statusNames[s], Value: strconv.Itoa(counts[s])})
	}

	names := map[int64]string{}
	for _, a := range agents {
		names[a.ID] = a.Name
	}
	for _, t := range page.Tickets {
		assignee := "Sin asignar"
		if t.AssigneeID != nil {
			if assignee = names[*t.AssigneeID]; assignee == "" {
				assignee = "Asignado"
			}
		}
		view.Rows = append(view.Rows, templates.TicketRow{
			ID: t.ID, Title: t.Title, Priority: priorityNames[t.Priority], Status: statusNames[t.Status],
			Category: t.Category, Tags: strings.Join(t.Tags, ", "), Assignee: assignee,
			CreatedAt: t.CreatedAt.Format("02/01/2006"),
		})
	}
	link := func(number int) string {
		v := url.Values{}
		for k, vals := range values {
			v[k] = vals
		}
		v.Set("page", strconv.Itoa(number))
		return "/app/tickets?" + v.Encode()
	}
	if page.Page > 1 {
		view.PrevURL = link(page.Page - 1)
	}
	if page.Page < view.Pages {
		view.NextURL = link(page.Page + 1)
	}

	data := templates.Page{Tickets: view}
	if listErr != nil {
		renderError(w, r, "tickets", data, listErr)
		return
	}
	render(w, http.StatusOK, "tickets", data)
}

// ticketForm lee los campos de texto del formulario de alta y edición.
func ticketForm(r *http.Request) (title, description string, priority models.Priority, category string, tags []string) {
	tags = []string{}
	for tag := range strings.SplitSeq(r.PostForm.Get("tags"), ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return r.PostForm.Get("title"), r.PostForm.Get("description"),
		models.Priority(r.PostForm.Get("priority")), r.PostForm.Get("category"), tags
}

// submitted conserva lo escrito cuando hay que volver a mostrar el formulario.
func submitted(view *templates.Tickets, r *http.Request) {
	view.Title, view.Description = r.PostForm.Get("title"), r.PostForm.Get("description")
	view.Category, view.TagList = r.PostForm.Get("category"), r.PostForm.Get("tags")
	view.Priorities = priorityOptions(r.PostForm.Get("priority"))
}

// newTicketView prepara el formulario de alta.
func (h *handler) newTicketView(r *http.Request, actor models.User) (*templates.Tickets, error) {
	view := &templates.Tickets{Priorities: priorityOptions(string(models.PriorityMedium))}
	if actor.Role != models.RoleGlobalAdmin {
		return view, nil
	}
	orgs, err := h.orgs.List(r.Context(), actor)
	if err != nil {
		return nil, err
	}
	for _, o := range orgs {
		if o.Active {
			view.Organizations = append(view.Organizations,
				option(strconv.FormatInt(o.ID, 10), o.Name, r.PostForm.Get("organization_id")))
		}
	}
	return view, nil
}

func (h *handler) webNewTicket(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webSession(w, r)
	if !ok {
		return
	}
	view, err := h.newTicketView(r, actor)
	if err != nil {
		webFail(w, r, err)
		return
	}
	render(w, http.StatusOK, "ticket_form", templates.Page{CSRF: h.csrfToken(session), Tickets: view})
}

func (h *handler) webCreateTicket(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	var in services.TicketInput
	in.Title, in.Description, in.Priority, in.Category, in.Tags = ticketForm(r)
	if raw := r.PostForm.Get("organization_id"); raw != "" {
		id, _ := strconv.ParseInt(raw, 10, 64) // un valor inválido queda en 0
		in.OrganizationID = &id
	}
	t, createErr := h.tickets.Create(r.Context(), actor, in)
	if createErr != nil {
		view, err := h.newTicketView(r, actor)
		if err != nil {
			webFail(w, r, err)
			return
		}
		submitted(view, r)
		renderError(w, r, "ticket_form", templates.Page{CSRF: h.csrfToken(session), Tickets: view}, createErr)
		return
	}
	http.Redirect(w, r, "/app/tickets/"+strconv.FormatInt(t.ID, 10)+"?notice=created", http.StatusSeeOther)
}

// editTicketPage carga un ticket visible para el actor y prepara su formulario.
func (h *handler) editTicketPage(r *http.Request, actor models.User, session string) (templates.Page, error) {
	t, err := h.tickets.Get(r.Context(), actor, pathID(r, "ticketID"))
	if err != nil {
		return templates.Page{}, err
	}
	agents, err := h.tickets.Agents(r.Context(), actor, &t.OrganizationID)
	if err != nil {
		return templates.Page{}, err
	}
	assignee := ""
	if t.AssigneeID != nil {
		assignee = strconv.FormatInt(*t.AssigneeID, 10)
	}
	return templates.Page{CSRF: h.csrfToken(session), Tickets: &templates.Tickets{
		ID: t.ID, Title: t.Title, Description: t.Description, Category: t.Category,
		TagList: strings.Join(t.Tags, ", "), Priorities: priorityOptions(string(t.Priority)),
		CurrentStatus: statusNames[t.Status],
		Statuses:      statusOptions(services.AllowedStatuses(actor, t.Status), string(t.Status)),
		CanAssign:     services.IsStaff(actor),
		Agents: append([]templates.Option{{Label: "Sin asignar"}},
			agentOptions(agents, assignee)...),
	}}, nil
}

func (h *handler) webEditTicket(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webSession(w, r)
	if !ok {
		return
	}
	data, err := h.editTicketPage(r, actor, session)
	if err != nil {
		webFail(w, r, err)
		return
	}
	data.Notice = ticketNotices[r.URL.Query().Get("notice")]
	render(w, http.StatusOK, "ticket_form", data)
}

// ticketResult redirige tras un cambio, o vuelve a mostrar el ticket con el error.
func (h *handler) ticketResult(w http.ResponseWriter, r *http.Request, actor models.User,
	session string, keepInput bool, changeErr error) {
	if changeErr == nil {
		http.Redirect(w, r, "/app/tickets/"+strconv.FormatInt(pathID(r, "ticketID"), 10)+"?notice=saved",
			http.StatusSeeOther)
		return
	}
	// Si el ticket no es visible, no se muestra nada de él.
	data, err := h.editTicketPage(r, actor, session)
	if err != nil {
		webFail(w, r, err)
		return
	}
	if keepInput {
		submitted(data.Tickets, r)
	}
	renderError(w, r, "ticket_form", data, changeErr)
}

func (h *handler) webUpdateTicket(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	title, description, priority, category, tags := ticketForm(r)
	_, err := h.tickets.Update(r.Context(), actor, pathID(r, "ticketID"), services.TicketChanges{
		Title: &title, Description: &description, Priority: &priority, Category: &category, Tags: &tags,
	})
	h.ticketResult(w, r, actor, session, true, err)
}

func (h *handler) webTicketStatus(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	_, err := h.tickets.SetStatus(r.Context(), actor, pathID(r, "ticketID"), models.Status(r.PostForm.Get("status")))
	h.ticketResult(w, r, actor, session, false, err)
}

func (h *handler) webTicketAssignee(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	var assignee *int64
	if raw := r.PostForm.Get("assignee_id"); raw != "" {
		id, _ := strconv.ParseInt(raw, 10, 64) // 0 no corresponde a ningún agente
		assignee = &id
	}
	_, err := h.tickets.Assign(r.Context(), actor, pathID(r, "ticketID"), assignee)
	h.ticketResult(w, r, actor, session, false, err)
}
