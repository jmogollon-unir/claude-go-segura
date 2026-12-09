package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

func auditQuery(v url.Values) services.AuditQuery {
	return services.AuditQuery{
		Action: v.Get("action"), ActorID: v.Get("actor_id"), Page: v.Get("page"), PageSize: v.Get("page_size"),
	}
}

func (h *handler) apiAudit(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	page, err := h.audit.List(r.Context(), actor, auditQuery(r.URL.Query()))
	respond(w, r, http.StatusOK, page, err)
}

func (h *handler) apiNotifications(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	v := r.URL.Query()
	page, err := h.notices.List(r.Context(), actor, v.Get("page"), v.Get("page_size"))
	respond(w, r, http.StatusOK, page, err)
}

func (h *handler) webAudit(w http.ResponseWriter, r *http.Request) {
	actor, _, ok := h.webSession(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	page, err := h.audit.List(r.Context(), actor, auditQuery(values))
	if err != nil {
		webFail(w, r, err)
		return
	}
	view := &templates.Audit{
		Actions: []templates.Option{{Label: "Todas"}},
		Total:   page.Total, Number: page.Page, Pages: max(1, (page.Total+page.PageSize-1)/page.PageSize),
	}
	for _, a := range services.AuditActions {
		view.Actions = append(view.Actions, option(a, a, values.Get("action")))
	}
	for _, e := range page.Entries {
		details, err := json.Marshal(e.Details)
		if err != nil {
			webFail(w, r, err)
			return
		}
		row := templates.AuditRow{
			When: e.OccurredAt.Format("02/01/2006 15:04:05"), Actor: "—", Action: e.Action,
			Entity: e.EntityType, Details: string(details),
		}
		if e.ActorID != nil {
			row.Actor = e.Actor + " (#" + strconv.FormatInt(*e.ActorID, 10) + ")"
		}
		if e.EntityID != nil {
			row.Entity += " #" + strconv.FormatInt(*e.EntityID, 10)
		}
		view.Rows = append(view.Rows, row)
	}
	link := func(number int) string {
		v := url.Values{"page": {strconv.Itoa(number)}}
		if action := values.Get("action"); action != "" {
			v.Set("action", action)
		}
		return "/app/audit?" + v.Encode()
	}
	if page.Page > 1 {
		view.PrevURL = link(page.Page - 1)
	}
	if page.Page < view.Pages {
		view.NextURL = link(page.Page + 1)
	}
	render(w, http.StatusOK, "audit", templates.Page{Audit: view})
}
