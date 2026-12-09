package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"ticketflow/internal/logging"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Acciones auditadas.
const (
	ActionRegister          = "user.register"
	ActionLogin             = "auth.login"
	ActionLoginFailed       = "auth.login_failed"
	ActionLogout            = "auth.logout"
	ActionRecoveryRequested = "auth.recovery_requested"
	ActionPasswordReset     = "auth.password_reset"
	ActionProfileUpdate     = "user.profile_update"
	ActionInvite            = "user.invite"
	ActionInvitationAccept  = "user.invitation_accept"
	ActionRoleChange        = "user.role_change"
	ActionUserDeactivate    = "user.deactivate"
	ActionUserReactivate    = "user.reactivate"
	ActionOrgCreate         = "organization.create"
	ActionOrgDeactivate     = "organization.deactivate"
	ActionTicketCreate      = "ticket.create"
	ActionTicketUpdate      = "ticket.update"
	ActionTicketStatus      = "ticket.status_change"
	ActionTicketAssign      = "ticket.assign"
	ActionTicketDelete      = "ticket.delete"
	ActionExportTickets     = "export.tickets"
	ActionExportReport      = "export.report"

	entityUser         = "user"
	entityOrganization = "organization"
	entityTicket       = "ticket"
	entityExport       = "export"
)

// AuditActions enumera las acciones, para validar filtros y pintar la interfaz.
var AuditActions = []string{
	ActionRegister, ActionLogin, ActionLoginFailed, ActionLogout, ActionRecoveryRequested,
	ActionPasswordReset, ActionProfileUpdate, ActionInvite, ActionInvitationAccept, ActionRoleChange,
	ActionUserDeactivate, ActionUserReactivate, ActionOrgCreate, ActionOrgDeactivate, ActionTicketCreate,
	ActionTicketUpdate, ActionTicketStatus, ActionTicketAssign, ActionTicketDelete, ActionExportTickets,
	ActionExportReport,
}

// Auditor registra y consulta la auditoría. No permite modificarla.
type Auditor struct {
	repo *repositories.Audit
	now  func() time.Time
}

// NewAuditor crea el servicio de auditoría; now nil usa time.Now.
func NewAuditor(repo *repositories.Audit, now func() time.Time) *Auditor {
	if now == nil {
		now = time.Now
	}
	return &Auditor{repo: repo, now: now}
}

// Record guarda una entrada, con los correos enmascarados y sin caracteres de
// control. No se cancela aunque el cliente corte la conexión.
func (a *Auditor) Record(ctx context.Context, e models.AuditEntry) error {
	details, err := cleanDetails(e.Details)
	if err != nil {
		return fmt.Errorf("auditar %s: %w", e.Action, err)
	}
	e.Details, e.OccurredAt = details, a.now()
	if err := a.repo.Add(context.WithoutCancel(ctx), e); err != nil {
		return fmt.Errorf("auditar %s: %w", e.Action, err)
	}
	return nil
}

// record registra una operación ya consumada: si falla, queda en el log.
func (a *Auditor) record(ctx context.Context, e models.AuditEntry) {
	if err := a.Record(ctx, e); err != nil {
		slog.ErrorContext(ctx, "no se pudo escribir la auditoría", "action", e.Action, "error", err)
	}
}

// entry construye una entrada; orgID es la organización del objeto afectado.
func entry(actorID int64, action, entityType string, entityID int64, orgID *int64,
	details map[string]any) models.AuditEntry {
	e := models.AuditEntry{Action: action, EntityType: entityType, OrganizationID: orgID, Details: details}
	if actorID != 0 {
		e.ActorID = &actorID
	}
	if entityID != 0 {
		e.EntityID = &entityID
	}
	return e
}

// cleanDetails sanea todos los textos, a cualquier profundidad.
func cleanDetails(details map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(details)
	if err != nil {
		return nil, err
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return logging.Clean(x)
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	if generic == nil {
		return map[string]any{}, nil
	}
	walk(generic)
	return generic, nil
}

// AuditPage es una página de la auditoría.
type AuditPage struct {
	Entries  []models.AuditEntry `json:"entries"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
	Total    int                 `json:"total"`
}

// AuditQuery son los parámetros de consulta tal como llegan del cliente.
type AuditQuery struct{ Action, ActorID, Page, PageSize string }

// List consulta la auditoría. Solo administradores: el de organización ve lo
// relativo a la suya.
func (a *Auditor) List(ctx context.Context, actor models.User, q AuditQuery) (AuditPage, error) {
	out := AuditPage{Entries: []models.AuditEntry{}}
	var filter repositories.AuditFilter
	switch {
	case actor.Role == models.RoleGlobalAdmin:
	case actor.Role == models.RoleOrgAdmin && actor.OrganizationID != nil:
		filter.OrganizationID = actor.OrganizationID
	default:
		return out, ErrForbidden
	}
	var err error
	if out.Page, out.PageSize, err = parsePage(q.Page, q.PageSize); err != nil {
		return out, err
	}
	if q.Action != "" {
		for _, known := range AuditActions {
			if q.Action == known {
				filter.Action = known
			}
		}
		if filter.Action == "" {
			return out, &ValidationError{"el filtro action no es válido"}
		}
	}
	if q.ActorID != "" {
		id, err := strconv.ParseInt(q.ActorID, 10, 64)
		if err != nil || id < 1 {
			return out, &ValidationError{"el filtro actor_id no es válido"}
		}
		filter.ActorID = &id
	}
	out.Entries, out.Total, err = a.repo.List(ctx, filter, out.PageSize, (out.Page-1)*out.PageSize)
	return out, err
}

// parsePage valida la paginación; page_size se recorta a MaxPageSize.
func parsePage(page, size string) (int, int, error) {
	number, count := 1, DefaultPageSize
	var err error
	if page != "" {
		if number, err = strconv.Atoi(page); err != nil || number < 1 || number > maxPage {
			return 1, DefaultPageSize, &ValidationError{"el parámetro page no es válido"}
		}
	}
	if size != "" {
		if count, err = strconv.Atoi(size); err != nil || count < 1 {
			return 1, DefaultPageSize, &ValidationError{"el parámetro page_size no es válido"}
		}
		count = min(count, MaxPageSize)
	}
	return number, count, nil
}
