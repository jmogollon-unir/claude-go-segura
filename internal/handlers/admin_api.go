package handlers

import (
	"net/http"

	"ticketflow/internal/models"
)

const acceptedMessage = "Invitación aceptada. Ya puedes iniciar sesión."

// Cada DTO es la lista blanca de lo que admite su operación: decodeJSON rechaza
// cualquier otro campo.
type profileRequest struct {
	Name string `json:"name"`
}

type organizationRequest struct {
	Name string `json:"name"`
}

type inviteRequest struct {
	Email string      `json:"email"`
	Role  models.Role `json:"role"`
}

type acceptRequest struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

type roleRequest struct {
	Role models.Role `json:"role"`
}

func (h *handler) apiUpdateMe(w http.ResponseWriter, r *http.Request) {
	_, user, ok := h.requireBearer(w, r)
	var in profileRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	updated, err := h.auth.UpdateProfile(r.Context(), user, in.Name)
	respond(w, r, http.StatusOK, updated, err)
}

func (h *handler) apiCreateOrganization(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in organizationRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	org, err := h.orgs.Create(r.Context(), actor, in.Name)
	respond(w, r, http.StatusCreated, org, err)
}

func (h *handler) apiListOrganizations(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	orgs, err := h.orgs.List(r.Context(), actor)
	respond(w, r, http.StatusOK, map[string]any{"organizations": orgs}, err)
}

func (h *handler) apiGetOrganization(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	org, err := h.orgs.Get(r.Context(), actor, pathID(r, "orgID"))
	respond(w, r, http.StatusOK, org, err)
}

func (h *handler) apiDeactivateOrganization(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	if err := h.orgs.Deactivate(r.Context(), actor, pathID(r, "orgID")); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) apiListUsers(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	if !ok {
		return
	}
	_, users, err := h.members.List(r.Context(), actor, pathID(r, "orgID"))
	respond(w, r, http.StatusOK, map[string]any{"users": users}, err)
}

func (h *handler) apiInvite(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in inviteRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	inv, err := h.members.Invite(r.Context(), actor, pathID(r, "orgID"), in.Email, in.Role)
	respond(w, r, http.StatusCreated, inv, err)
}

func (h *handler) apiAcceptInvitation(w http.ResponseWriter, r *http.Request) {
	var in acceptRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	user, err := h.members.Accept(r.Context(), clientIP(r), in.Token, in.Name, in.Password)
	respond(w, r, http.StatusCreated, user, err)
}

func (h *handler) apiChangeRole(w http.ResponseWriter, r *http.Request) {
	_, actor, ok := h.requireBearer(w, r)
	var in roleRequest
	if !ok || !decodeJSON(w, r, &in) {
		return
	}
	user, err := h.members.ChangeRole(r.Context(), actor, pathID(r, "orgID"), pathID(r, "userID"), in.Role)
	respond(w, r, http.StatusOK, user, err)
}

func (h *handler) apiSetActive(active bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, actor, ok := h.requireBearer(w, r)
		if !ok {
			return
		}
		user, err := h.members.SetActive(r.Context(), actor, pathID(r, "orgID"), pathID(r, "userID"), active)
		respond(w, r, http.StatusOK, user, err)
	}
}

// respond escribe el resultado de una operación o su error.
func respond(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, status, body)
}
