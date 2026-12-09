package models

import "time"

// AuditEntry es un hecho registrado. No se modifica una vez guardado.
type AuditEntry struct {
	ID             int64          `json:"id"`
	OccurredAt     time.Time      `json:"occurred_at"`
	ActorID        *int64         `json:"actor_id"` // nil si no había sesión
	Actor          string         `json:"actor"`    // nombre actual; solo lectura
	OrganizationID *int64         `json:"organization_id"`
	Action         string         `json:"action"`
	EntityType     string         `json:"entity_type"`
	EntityID       *int64         `json:"entity_id"`
	Details        map[string]any `json:"details"`
}

// Notification es un aviso dirigido a un usuario.
type Notification struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"-"`
	Type      string    `json:"type"`
	TicketID  *int64    `json:"ticket_id"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}
