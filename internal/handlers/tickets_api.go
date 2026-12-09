package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
)

type createTicketRequest struct {
	OrganizationID *int64          `json:"organization_id"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	Priority       models.Priority `json:"priority"`
	Category       string          `json:"category"`
	Tags           []string        `json:"tags"`
}

type updateTicketRequest struct {
	Title       *string          `json:"title"`
	Description *string          `json:"description"`
	Priority    *models.Priority `json:"priority"`
	Category    *string          `json:"category"`
	Tags        *[]string        `json:"tags"`
}

type ticketStatusRequest struct {
	Status models.Status `json:"status"`
}

type assigneeRequest struct {
	// RawMessage distingue un campo ausente de null, que libera el ticket.
	AssigneeID json.RawMessage `json:"assignee_id"`
}

func ticketQuery(v url.Values) services.TicketQuery {
	return services.TicketQuery{
		Text: v.Get("q"), Status: v.Get("status"), Priority: v.Get("priority"),
		Category: v.Get("category"), Tag: v.Get("tag"), Assignee: v.Get("assignee"),
		CreatedFrom: v.Get("created_from"), CreatedTo: v.Get("created_to"),
		Sort: v.Get("sort"), Dir: v.Get("dir"), Page: v.Get("page"), PageSize: v.Get("page_size"),
	}
}

func (h *handler) apiCreateTicket(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in createTicketRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	t, err := h.tickets.Create(r.Context(), actor, services.TicketInput(in))
	respond(w, r, http.StatusCreated, t, err)
}

func (h *handler) apiListTickets(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	page, err := h.tickets.List(r.Context(), actor, ticketQuery(r.URL.Query()))
	respond(w, r, http.StatusOK, page, err)
}

func (h *handler) apiTicketStats(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	counts, err := h.tickets.CountByStatus(r.Context(), actor)
	respond(w, r, http.StatusOK, map[string]any{"counts": counts}, err)
}

func (h *handler) apiGetTicket(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	t, err := h.tickets.Get(r.Context(), actor, pathID(r, "ticketID"))
	respond(w, r, http.StatusOK, t, err)
}

func (h *handler) apiUpdateTicket(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in updateTicketRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	t, err := h.tickets.Update(r.Context(), actor, pathID(r, "ticketID"), services.TicketChanges(in))
	respond(w, r, http.StatusOK, t, err)
}

func (h *handler) apiSetTicketStatus(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in ticketStatusRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	t, err := h.tickets.SetStatus(r.Context(), actor, pathID(r, "ticketID"), in.Status)
	respond(w, r, http.StatusOK, t, err)
}

func (h *handler) apiAssignTicket(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in assigneeRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	var assignee *int64
	if in.AssigneeID == nil || json.Unmarshal(in.AssigneeID, &assignee) != nil {
		writeError(w, r, &services.ValidationError{Message: "assignee_id debe ser un número o null"})
		return
	}
	t, err := h.tickets.Assign(r.Context(), actor, pathID(r, "ticketID"), assignee)
	respond(w, r, http.StatusOK, t, err)
}

func (h *handler) apiDeleteTicket(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	if err := h.tickets.Delete(r.Context(), actor, pathID(r, "ticketID")); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
