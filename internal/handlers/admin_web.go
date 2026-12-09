package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"ticketflow/internal/models"
	"ticketflow/internal/services"
	"ticketflow/internal/templates"
)

// webUsersIndex lleva al administrador de organización a su lista y muestra al
// administrador global las organizaciones.
func (h *handler) webUsersIndex(w http.ResponseWriter, r *http.Request) {
	user, _, ok := h.webSession(w, r)
	if !ok {
		return
	}
	if user.Role == models.RoleOrgAdmin && user.OrganizationID != nil {
		http.Redirect(w, r, "/app/organizations/"+strconv.FormatInt(*user.OrganizationID, 10)+"/users",
			http.StatusSeeOther)
		return
	}
	orgs, err := h.orgs.List(r.Context(), user)
	if err != nil {
		webFail(w, r, err)
		return
	}
	render(w, http.StatusOK, "organizations", templates.Page{Organizations: orgs})
}

// usersPage prepara la lista de usuarios; el servicio autoriza el acceso.
func (h *handler) usersPage(r *http.Request, actor models.User, session string) (templates.Page, error) {
	org, users, err := h.members.List(r.Context(), actor, pathID(r, "orgID"))
	if err != nil {
		return templates.Page{}, err
	}
	data := templates.Page{Organization: org, CSRF: h.csrfToken(session)}
	for _, u := range users {
		data.Users = append(data.Users, templates.UserRow{
			Name: u.Name, Email: u.Email, RoleName: roleNames[u.Role], Active: u.Active,
		})
	}
	return data, nil
}

func (h *handler) webUsers(w http.ResponseWriter, r *http.Request) {
	user, session, ok := h.webSession(w, r)
	if !ok {
		return
	}
	data, err := h.usersPage(r, user, session)
	if err != nil {
		webFail(w, r, err)
		return
	}
	render(w, http.StatusOK, "users", data)
}

func (h *handler) webInvite(w http.ResponseWriter, r *http.Request) {
	actor, session, ok := h.webPost(w, r)
	if !ok {
		return
	}
	email := r.PostForm.Get("email")
	_, inviteErr := h.members.Invite(r.Context(), actor, pathID(r, "orgID"),
		email, models.Role(r.PostForm.Get("role")))

	// Si el actor no puede ver la lista, esta autorización falla también.
	data, err := h.usersPage(r, actor, session)
	if err != nil {
		webFail(w, r, err)
		return
	}
	if inviteErr != nil {
		data.Email = email
		renderError(w, r, "users", data, inviteErr)
		return
	}
	data.Notice = "Invitación enviada."
	render(w, http.StatusOK, "users", data)
}

func (h *handler) webAcceptPage(w http.ResponseWriter, r *http.Request) {
	render(w, http.StatusOK, "accept", templates.Page{Token: r.URL.Query().Get("token")})
}

// webAccept no usa token CSRF de sesión porque no la hay: lo protegen la
// comprobación de origen y el propio token secreto de la invitación.
func (h *handler) webAccept(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	data := templates.Page{Token: r.PostForm.Get("token"), Name: r.PostForm.Get("name")}
	_, err := h.members.Accept(r.Context(), clientIP(r), data.Token, data.Name, r.PostForm.Get("password"))
	if err != nil {
		if errors.Is(err, services.ErrInvalidInvitation) {
			renderError(w, r, "error", templates.Page{}, err)
			return
		}
		renderError(w, r, "accept", data, err)
		return
	}
	http.Redirect(w, r, "/app/login?notice=accepted", http.StatusSeeOther)
}
