package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// invitationsPerWindow limita los correos que un administrador puede provocar.
const invitationsPerWindow = 50

// MembersOptions configura la gestión de usuarios.
type MembersOptions struct {
	BcryptCost    int
	InvitationTTL time.Duration
	AcceptLimit   int // aceptaciones por origen y ventana
	RateWindow    time.Duration
	BaseURL       string
	Now           func() time.Time // nil usa time.Now
}

// Members gestiona los usuarios de una organización y las invitaciones.
type Members struct {
	users       *repositories.Users
	orgs        *repositories.Organizations
	invitations *repositories.Invitations
	mailer      mail.Sender
	audit       *Auditor
	notifier    *Notifier
	opts        MembersOptions
	limits      *limiter
}

// NewMembers crea el servicio de usuarios.
func NewMembers(users *repositories.Users, orgs *repositories.Organizations,
	invitations *repositories.Invitations, mailer mail.Sender, audit *Auditor, notifier *Notifier,
	opts MembersOptions) *Members {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Members{users: users, orgs: orgs, invitations: invitations, mailer: mailer,
		audit: audit, notifier: notifier, opts: opts, limits: newLimiter(opts.RateWindow, opts.Now)}
}

// authorize comprueba, por este orden, que el rol administra usuarios (403) y
// que la organización es la del actor (404). El administrador global accede a
// cualquier organización existente.
func (s *Members) authorize(ctx context.Context, actor models.User, orgID int64) (models.Organization, error) {
	switch actor.Role {
	case models.RoleGlobalAdmin:
	case models.RoleOrgAdmin:
		if actor.OrganizationID == nil || *actor.OrganizationID != orgID {
			return models.Organization{}, ErrNotFound
		}
	default:
		return models.Organization{}, ErrForbidden
	}
	org, err := s.orgs.ByID(ctx, orgID)
	return org, notFound(err)
}

// List devuelve la organización y sus usuarios.
func (s *Members) List(ctx context.Context, actor models.User, orgID int64) (models.Organization, []models.User, error) {
	org, err := s.authorize(ctx, actor, orgID)
	if err != nil {
		return org, nil, err
	}
	users, err := s.users.ListByOrganization(ctx, orgID)
	return org, users, err
}

// assignableRole es la lista blanca de roles que se pueden conceder. El de
// administrador global no se otorga desde la aplicación.
func assignableRole(role models.Role) error {
	switch role {
	case models.RoleOrgAdmin, models.RoleAgent, models.RoleClient:
		return nil
	}
	return &ValidationError{"el rol debe ser org_admin, agent o client"}
}

// Invite envía por correo un enlace de un solo uso para unirse a la organización.
func (s *Members) Invite(ctx context.Context, actor models.User, orgID int64,
	email string, role models.Role) (models.Invitation, error) {
	var none models.Invitation
	org, err := s.authorize(ctx, actor, orgID)
	if err != nil {
		return none, err
	}
	email = normalizeEmail(email)
	if err := validateEmail(email); err != nil {
		return none, err
	}
	if err := assignableRole(role); err != nil {
		return none, err
	}
	if !org.Active {
		return none, &ConflictError{"la organización está desactivada"}
	}
	if err := s.limits.take("invite:"+strconv.FormatInt(actor.ID, 10), invitationsPerWindow); err != nil {
		return none, err
	}
	// Solo se informa de la pertenencia a la propia organización: saber si el
	// correo existe en otra revelaría datos ajenos.
	existing, err := s.users.ByEmail(ctx, email)
	if err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return none, err
	}
	if err == nil && existing.OrganizationID != nil && *existing.OrganizationID == orgID {
		return none, &ConflictError{"ese usuario ya pertenece a la organización"}
	}

	token := rand.Text() + rand.Text()
	inv := models.Invitation{
		OrganizationID: orgID, Email: email, Role: role, InvitedBy: actor.ID,
		ExpiresAt: s.opts.Now().Add(s.opts.InvitationTTL).UTC().Truncate(time.Second),
	}
	if err := s.invitations.Replace(ctx, &inv, digest(token)); err != nil {
		return none, err
	}
	link := s.opts.BaseURL + "/app/invitations/accept?token=" + url.QueryEscape(token)
	if err := s.mailer.Send(ctx, mail.Message{
		To:      email,
		Subject: "Invitación a TicketFlow",
		// Sin nombres de organización ni de personas: solo el enlace necesario.
		Body: fmt.Sprintf("Te han invitado a unirte a una organización en TicketFlow.\n"+
			"Acepta la invitación aquí: %s\nEl enlace caduca en %s y solo puede usarse una vez.",
			link, s.opts.InvitationTTL),
	}); err != nil {
		return none, fmt.Errorf("enviar la invitación: %w", err)
	}
	// Si ya tiene cuenta, el aviso queda también en sus notificaciones.
	if existing.ID != 0 {
		s.notifier.save(ctx, models.Notification{UserID: existing.ID, Type: NotifyInvited,
			Message: "Has recibido una invitación. Revisa tu correo para aceptarla."})
	}
	s.audit.record(ctx, entry(actor.ID, ActionInvite, entityUser, 0, &orgID,
		map[string]any{"email": email, "role": role}))
	return inv, nil
}

// Accept crea o vincula la cuenta invitada. El correo, el rol y la organización
// salen de la invitación, nunca de la petición.
func (s *Members) Accept(ctx context.Context, ip, token, name, password string) (models.User, error) {
	var none models.User
	if err := s.limits.take("accept:"+ip, s.opts.AcceptLimit); err != nil {
		return none, err
	}
	inv, err := s.invitations.Pending(ctx, digest(token), s.opts.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return none, ErrInvalidInvitation
	}
	if err != nil {
		return none, err
	}
	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return none, err
	}
	if err := ValidatePassword(password, inv.Email, name); err != nil {
		return none, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.opts.BcryptCost)
	if err != nil {
		return none, fmt.Errorf("calcular el hash: %w", err)
	}
	user, err := s.invitations.Accept(ctx, inv, name, string(hash), s.opts.Now())
	switch {
	case errors.Is(err, repositories.ErrNotFound):
		return none, ErrInvalidInvitation
	case errors.Is(err, repositories.ErrNotLinkable):
		return none, &ConflictError{"ya existe una cuenta con este correo que no puede unirse a la organización"}
	}
	if err != nil {
		return user, err
	}
	s.audit.record(ctx, entry(user.ID, ActionInvitationAccept, entityUser, user.ID, user.OrganizationID,
		map[string]any{"role": user.Role, "invited_by": inv.InvitedBy}))
	return user, nil
}

// target autoriza al actor y localiza al usuario dentro de la organización. Un
// usuario de otra organización es indistinguible de uno inexistente.
func (s *Members) target(ctx context.Context, actor models.User, orgID, userID int64) (models.User, error) {
	if _, err := s.authorize(ctx, actor, orgID); err != nil {
		return models.User{}, err
	}
	user, err := s.users.InOrganization(ctx, orgID, userID)
	return user, notFound(err)
}

// ChangeRole cambia únicamente el rol de un usuario.
func (s *Members) ChangeRole(ctx context.Context, actor models.User, orgID, userID int64,
	role models.Role) (models.User, error) {
	user, err := s.target(ctx, actor, orgID, userID)
	if err != nil {
		return models.User{}, err
	}
	if err := assignableRole(role); err != nil {
		return models.User{}, err
	}
	if user.ID == actor.ID {
		return models.User{}, &ConflictError{"no puedes cambiar tu propio rol"}
	}
	if err := s.users.SetRole(ctx, orgID, userID, role); err != nil {
		return models.User{}, notFound(err)
	}
	s.audit.record(ctx, entry(actor.ID, ActionRoleChange, entityUser, userID, &orgID,
		map[string]any{"from": user.Role, "to": role}))
	user.Role = role
	return user, nil
}

// SetActive desactiva o reactiva un usuario.
func (s *Members) SetActive(ctx context.Context, actor models.User, orgID, userID int64,
	active bool) (models.User, error) {
	user, err := s.target(ctx, actor, orgID, userID)
	if err != nil {
		return models.User{}, err
	}
	if user.ID == actor.ID {
		return models.User{}, &ConflictError{"no puedes desactivar ni reactivar tu propia cuenta"}
	}
	if err := s.users.SetActive(ctx, orgID, userID, active); err != nil {
		return models.User{}, notFound(err)
	}
	action := ActionUserDeactivate
	if active {
		action = ActionUserReactivate
	}
	s.audit.record(ctx, entry(actor.ID, action, entityUser, userID, &orgID,
		map[string]any{"from": user.Active, "to": active}))
	user.Active = active
	return user, nil
}
