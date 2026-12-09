package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Límites de los campos de un ticket y del listado.
const (
	MinTitleChars       = 3
	MaxTitleChars       = 200
	MaxDescriptionChars = 5000
	MaxCategoryChars    = 50
	MaxTags             = 10
	MaxTagChars         = 30
	MaxSearchChars      = 200

	DefaultPageSize = 20
	MaxPageSize     = 100
	maxPage         = 1_000_000
)

// TicketInput son los datos de alta. OrganizationID solo lo necesita el
// administrador global.
type TicketInput struct {
	OrganizationID *int64
	Title          string
	Description    string
	Priority       models.Priority // vacía equivale a media
	Category       string
	Tags           []string
}

// TicketChanges es la lista blanca de campos editables; nil no cambia nada.
type TicketChanges struct {
	Title       *string
	Description *string
	Priority    *models.Priority
	Category    *string
	Tags        *[]string
}

// TicketQuery son los parámetros del listado tal como llegan del cliente.
type TicketQuery struct {
	Text, Status, Priority, Category, Tag, Assignee string
	CreatedFrom, CreatedTo                          string
	Sort, Dir, Page, PageSize                       string
}

// TicketPage es una página del listado.
type TicketPage struct {
	Tickets  []models.Ticket `json:"tickets"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
	Total    int             `json:"total"`
}

// Tickets gestiona los tickets y decide quién puede hacer qué con ellos.
type Tickets struct {
	repo     *repositories.Tickets
	users    *repositories.Users
	audit    *Auditor
	notifier *Notifier
	now      func() time.Time
}

// NewTickets crea el servicio de tickets; now nil usa time.Now.
func NewTickets(repo *repositories.Tickets, users *repositories.Users, audit *Auditor,
	notifier *Notifier, now func() time.Time) *Tickets {
	if now == nil {
		now = time.Now
	}
	return &Tickets{repo: repo, users: users, audit: audit, notifier: notifier, now: now}
}

// scopeFor devuelve lo que el actor puede ver; false si no puede ver nada.
//   - administrador global: todo;
//   - administrador de organización y agente: su organización;
//   - cliente: lo que él creó dentro de su organización.
func scopeFor(actor models.User) (repositories.TicketScope, bool) {
	switch {
	case actor.Role == models.RoleGlobalAdmin:
		return repositories.TicketScope{}, true
	case actor.OrganizationID == nil:
	case actor.Role == models.RoleOrgAdmin || actor.Role == models.RoleAgent:
		return repositories.TicketScope{OrganizationID: actor.OrganizationID}, true
	case actor.Role == models.RoleClient:
		return repositories.TicketScope{OrganizationID: actor.OrganizationID, CreatorID: &actor.ID}, true
	}
	return repositories.TicketScope{}, false
}

// IsStaff indica si el actor atiende tickets: cambia cualquier estado y asigna.
func IsStaff(actor models.User) bool {
	switch actor.Role {
	case models.RoleGlobalAdmin, models.RoleOrgAdmin, models.RoleAgent:
		return true
	}
	return false
}

// Get devuelve un ticket visible para el actor.
func (s *Tickets) Get(ctx context.Context, actor models.User, id int64) (models.Ticket, error) {
	scope, ok := scopeFor(actor)
	if !ok {
		return models.Ticket{}, ErrNotFound
	}
	t, err := s.repo.Get(ctx, scope, id)
	return t, notFound(err)
}

// Create abre un ticket a nombre del actor.
func (s *Tickets) Create(ctx context.Context, actor models.User, in TicketInput) (models.Ticket, error) {
	var none models.Ticket
	var orgID int64
	switch {
	case actor.Role == models.RoleGlobalAdmin:
		if in.OrganizationID == nil {
			return none, &ValidationError{"indica la organización"}
		}
		orgID = *in.OrganizationID
	case actor.OrganizationID == nil:
		return none, ErrForbidden
	default:
		orgID = *actor.OrganizationID
		if in.OrganizationID != nil && *in.OrganizationID != orgID {
			return none, ErrNotFound
		}
	}

	now := s.now().UTC().Truncate(time.Second)
	t := models.Ticket{
		OrganizationID: orgID, Status: models.StatusOpen, CreatorID: actor.ID,
		CreatedAt: now, UpdatedAt: now,
	}
	if in.Priority == "" {
		in.Priority = models.PriorityMedium
	}
	if err := apply(&t, TicketChanges{
		Title: &in.Title, Description: &in.Description, Priority: &in.Priority,
		Category: &in.Category, Tags: &in.Tags,
	}); err != nil {
		return none, err
	}
	err := s.repo.Create(ctx, &t)
	if errors.Is(err, repositories.ErrNotFound) {
		return none, &ConflictError{"la organización no existe o está desactivada"}
	}
	if err != nil {
		return t, err
	}
	s.audit.record(ctx, entry(actor.ID, ActionTicketCreate, entityTicket, t.ID, &t.OrganizationID,
		map[string]any{"title": t.Title, "priority": t.Priority, "status": t.Status,
			"category": t.Category, "tags": t.Tags}))
	return t, nil
}

// Update modifica los campos editables.
func (s *Tickets) Update(ctx context.Context, actor models.User, id int64, changes TicketChanges) (models.Ticket, error) {
	if changes == (TicketChanges{}) {
		return models.Ticket{}, &ValidationError{"no se ha indicado ningún campo"}
	}
	var before models.Ticket
	t, err := s.change(ctx, actor, id, func(t *models.Ticket) error {
		if !IsStaff(actor) && t.Status == models.StatusClosed {
			return &ConflictError{"el ticket está cerrado; reábrelo para editarlo"}
		}
		before = *t
		return apply(t, changes)
	})
	if err != nil {
		return t, err
	}
	if diff := ticketDiff(before, t); len(diff) > 0 {
		s.audit.record(ctx, entry(actor.ID, ActionTicketUpdate, entityTicket, t.ID, &t.OrganizationID, diff))
	}
	return t, nil
}

// ticketDiff describe qué cambió. De la descripción solo consta que cambió: es
// texto libre que puede contener datos personales.
func ticketDiff(before, after models.Ticket) map[string]any {
	diff := map[string]any{}
	compare := func(field string, from, to any, equal bool) {
		if !equal {
			diff[field] = map[string]any{"from": from, "to": to}
		}
	}
	compare("title", before.Title, after.Title, before.Title == after.Title)
	compare("priority", before.Priority, after.Priority, before.Priority == after.Priority)
	compare("category", before.Category, after.Category, before.Category == after.Category)
	compare("tags", before.Tags, after.Tags, slices.Equal(before.Tags, after.Tags))
	if before.Description != after.Description {
		diff["description"] = map[string]any{"changed": true}
	}
	return diff
}

// SetStatus cambia el estado. Un cliente solo puede cerrar sus tickets, o
// reabrir los resueltos o cerrados.
func (s *Tickets) SetStatus(ctx context.Context, actor models.User, id int64, status models.Status) (models.Ticket, error) {
	if !slices.Contains(models.Statuses, status) {
		return models.Ticket{}, &ValidationError{"el estado debe ser open, in_progress, on_hold, resolved o closed"}
	}
	var previous models.Status
	t, err := s.change(ctx, actor, id, func(t *models.Ticket) error {
		if !IsStaff(actor) && !clientMayMove(t.Status, status) {
			return ErrNotFound
		}
		previous, t.Status = t.Status, status
		return nil
	})
	if err != nil || previous == status {
		return t, err
	}
	s.audit.record(ctx, entry(actor.ID, ActionTicketStatus, entityTicket, t.ID, &t.OrganizationID,
		map[string]any{"from": previous, "to": status}))
	s.notifier.statusChanged(ctx, actor.ID, t)
	return t, nil
}

func clientMayMove(from, to models.Status) bool {
	switch to {
	case models.StatusClosed:
		return true
	case models.StatusOpen:
		return from == models.StatusResolved || from == models.StatusClosed
	}
	return false
}

func (s *Tickets) change(ctx context.Context, actor models.User, id int64,
	fn func(*models.Ticket) error) (models.Ticket, error) {
	scope, ok := scopeFor(actor)
	if !ok {
		return models.Ticket{}, ErrNotFound
	}
	t, err := s.repo.Update(ctx, scope, id, s.now(), fn)
	return t, notFound(err)
}

// Assign asigna el ticket a un agente, o lo libera con nil.
func (s *Tickets) Assign(ctx context.Context, actor models.User, id int64, assigneeID *int64) (models.Ticket, error) {
	scope, ok := scopeFor(actor)
	if !ok || !IsStaff(actor) {
		return models.Ticket{}, ErrNotFound
	}
	t, previous, err := s.repo.Assign(ctx, scope, id, assigneeID, s.now())
	if errors.Is(err, repositories.ErrInvalidAssignee) {
		// Mismo mensaje para un usuario inexistente o de otra organización.
		return models.Ticket{}, &ValidationError{"el agente indicado no es válido"}
	}
	if err != nil {
		return t, notFound(err)
	}
	if sameID(previous, t.AssigneeID) {
		return t, nil
	}
	s.audit.record(ctx, entry(actor.ID, ActionTicketAssign, entityTicket, t.ID, &t.OrganizationID,
		map[string]any{"from": previous, "to": t.AssigneeID}))
	s.notifier.ticketAssigned(ctx, actor.ID, t)
	return t, nil
}

// Delete elimina un ticket; solo administradores.
func (s *Tickets) Delete(ctx context.Context, actor models.User, id int64) error {
	scope, ok := scopeFor(actor)
	if !ok || (actor.Role != models.RoleGlobalAdmin && actor.Role != models.RoleOrgAdmin) {
		return ErrNotFound
	}
	t, err := s.repo.Delete(ctx, scope, id)
	if err != nil {
		return notFound(err)
	}
	s.audit.record(ctx, entry(actor.ID, ActionTicketDelete, entityTicket, t.ID, &t.OrganizationID,
		map[string]any{"title": t.Title, "status": t.Status}))
	return nil
}

// CountByStatus cuenta por estado los tickets visibles para el actor.
func (s *Tickets) CountByStatus(ctx context.Context, actor models.User) (map[models.Status]int, error) {
	scope, ok := scopeFor(actor)
	if !ok {
		counts := map[models.Status]int{}
		for _, st := range models.Statuses {
			counts[st] = 0
		}
		return counts, nil
	}
	return s.repo.CountByStatus(ctx, scope)
}

// Agents devuelve, solo al personal de soporte, quién puede atender tickets en
// la organización indicada. Salvo el administrador global, cada uno ve la suya.
func (s *Tickets) Agents(ctx context.Context, actor models.User, orgID *int64) ([]models.User, error) {
	if !IsStaff(actor) {
		return nil, nil
	}
	if actor.Role != models.RoleGlobalAdmin {
		orgID = actor.OrganizationID
	}
	return s.users.ListAgents(ctx, orgID)
}

// AllowedStatuses son los estados que el actor puede fijar en un ticket; solo
// sirve para pintar la interfaz, SetStatus vuelve a comprobarlo.
func AllowedStatuses(actor models.User, from models.Status) []models.Status {
	var out []models.Status
	for _, to := range models.Statuses {
		if IsStaff(actor) || to == from || clientMayMove(from, to) {
			out = append(out, to)
		}
	}
	return out
}

// List busca, filtra, ordena y pagina los tickets visibles para el actor.
func (s *Tickets) List(ctx context.Context, actor models.User, q TicketQuery) (TicketPage, error) {
	page := TicketPage{Tickets: []models.Ticket{}, Page: 1, PageSize: DefaultPageSize}
	filter, sort, desc, err := parseCriteria(q)
	if err != nil {
		return page, err
	}

	if page.Page, page.PageSize, err = parsePage(q.Page, q.PageSize); err != nil {
		return page, err
	}

	scope, ok := scopeFor(actor)
	if !ok {
		return page, nil
	}
	page.Tickets, page.Total, err = s.repo.List(ctx, scope, filter, sort, desc,
		page.PageSize, (page.Page-1)*page.PageSize)
	return page, err
}

// parseCriteria valida los filtros y el orden, comunes al listado y a las
// exportaciones.
func parseCriteria(q TicketQuery) (repositories.TicketFilter, string, bool, error) {
	filter, err := parseFilter(q)
	if err != nil {
		return filter, "", false, err
	}
	sort := q.Sort
	if sort == "" {
		sort = "created_at"
	}
	if !repositories.IsSortColumn(sort) {
		return filter, "", false, &ValidationError{"el parámetro sort no es una columna permitida"}
	}
	if q.Dir != "" && q.Dir != "asc" && q.Dir != "desc" {
		return filter, "", false, &ValidationError{"el parámetro dir debe ser asc o desc"}
	}
	return filter, sort, q.Dir == "desc" || (q.Dir == "" && q.Sort == ""), nil
}

func parseFilter(q TicketQuery) (repositories.TicketFilter, error) {
	f := repositories.TicketFilter{
		Text:     strings.ToLower(strings.TrimSpace(q.Text)),
		Status:   models.Status(q.Status),
		Priority: models.Priority(q.Priority),
		Category: normalizeLabel(q.Category),
		Tag:      normalizeLabel(q.Tag),
	}
	invalid := func(name string) (repositories.TicketFilter, error) {
		return repositories.TicketFilter{}, &ValidationError{"el filtro " + name + " no es válido"}
	}
	switch {
	case !utf8.ValidString(f.Text) || utf8.RuneCountInString(f.Text) > MaxSearchChars:
		return invalid("q")
	case f.Status != "" && !slices.Contains(models.Statuses, f.Status):
		return invalid("status")
	case f.Priority != "" && !slices.Contains(models.Priorities, f.Priority):
		return invalid("priority")
	case utf8.RuneCountInString(f.Category) > MaxCategoryChars:
		return invalid("category")
	case utf8.RuneCountInString(f.Tag) > MaxTagChars:
		return invalid("tag")
	}
	switch q.Assignee {
	case "":
	case "none":
		f.Unassigned = true
	default:
		id, err := strconv.ParseInt(q.Assignee, 10, 64)
		if err != nil || id < 1 {
			return invalid("assignee")
		}
		f.AssigneeID = &id
	}
	var err error
	if f.CreatedFrom, err = parseBound(q.CreatedFrom, false); err != nil {
		return invalid("created_from")
	}
	if f.CreatedBefore, err = parseBound(q.CreatedTo, true); err != nil {
		return invalid("created_to")
	}
	if f.CreatedFrom != nil && f.CreatedBefore != nil && !f.CreatedFrom.Before(*f.CreatedBefore) {
		return invalid("created_to")
	}
	return f, nil
}

// parseBound admite una fecha (AAAA-MM-DD, en UTC) o un instante RFC 3339. Como
// límite superior se incluye el día o el segundo indicado.
func parseBound(value string, upper bool) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, value)
	step := 24 * time.Hour
	if err != nil {
		t, err = time.Parse(time.RFC3339, value)
		step = time.Second
	}
	if err != nil {
		return nil, fmt.Errorf("fecha no válida: %w", err)
	}
	if upper {
		t = t.Add(step)
	}
	return &t, nil
}

// normalizeLabel unifica categorías y etiquetas.
func normalizeLabel(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// validText comprueba longitud y rechaza caracteres de control; multiline
// admite saltos de línea y tabuladores.
func validText(s string, minChars, maxChars int, multiline bool) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= minChars && n <= maxChars &&
		strings.IndexFunc(s, func(r rune) bool {
			return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t'))
		}) < 0
}

// apply valida los cambios y los aplica sobre el ticket.
func apply(t *models.Ticket, c TicketChanges) error {
	if c.Title != nil {
		title := strings.TrimSpace(*c.Title)
		if !validText(title, MinTitleChars, MaxTitleChars, false) {
			return &ValidationError{"el título debe tener entre 3 y 200 caracteres"}
		}
		t.Title = title
	}
	if c.Description != nil {
		description := strings.TrimSpace(strings.ReplaceAll(*c.Description, "\r\n", "\n"))
		if !validText(description, 1, MaxDescriptionChars, true) {
			return &ValidationError{"la descripción es obligatoria y admite hasta 5000 caracteres"}
		}
		t.Description = description
	}
	if c.Priority != nil {
		if !slices.Contains(models.Priorities, *c.Priority) {
			return &ValidationError{"la prioridad debe ser low, medium, high o urgent"}
		}
		t.Priority = *c.Priority
	}
	if c.Category != nil {
		category := normalizeLabel(*c.Category)
		if !validText(category, 1, MaxCategoryChars, false) {
			return &ValidationError{"la categoría es obligatoria y admite hasta 50 caracteres"}
		}
		t.Category = category
	}
	if c.Tags != nil {
		tags := []string{}
		for _, raw := range *c.Tags {
			tag := normalizeLabel(raw)
			if !validText(tag, 1, MaxTagChars, false) || strings.Contains(tag, ",") {
				return &ValidationError{"cada etiqueta debe tener entre 1 y 30 caracteres, sin comas"}
			}
			tags = append(tags, tag)
		}
		slices.Sort(tags)
		tags = slices.Compact(tags)
		if len(tags) > MaxTags {
			return &ValidationError{"se admiten como máximo 10 etiquetas"}
		}
		t.Tags = tags
	}
	return nil
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
