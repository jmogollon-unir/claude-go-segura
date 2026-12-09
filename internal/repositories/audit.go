package repositories

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"ticketflow/internal/models"
)

// Audit accede a audit_log. Solo ofrece inserción y lectura.
type Audit struct{ db *sql.DB }

// NewAudit crea el repositorio de auditoría.
func NewAudit(db *sql.DB) *Audit { return &Audit{db: db} }

// Add inserta una entrada.
func (r *Audit) Add(ctx context.Context, e models.AuditEntry) error {
	details, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO audit_log (occurred_at, actor_id, organization_id, action, entity_type, entity_id, details)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.OccurredAt.Unix(), e.ActorID, e.OrganizationID, e.Action, e.EntityType, e.EntityID, string(details))
	return err
}

// AuditFilter son los filtros de la consulta; los valores cero no filtran.
type AuditFilter struct {
	OrganizationID *int64
	Action         string
	ActorID        *int64
}

// List devuelve las entradas más recientes primero y el total.
func (r *Audit) List(ctx context.Context, f AuditFilter, limit, offset int) ([]models.AuditEntry, int, error) {
	w := &where{}
	if f.OrganizationID != nil {
		w.add("a.organization_id = ?", *f.OrganizationID)
	}
	if f.Action != "" {
		w.add("a.action = ?", f.Action)
	}
	if f.ActorID != nil {
		w.add("a.actor_id = ?", *f.ActorID)
	}
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log a`+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT a.id, a.occurred_at, a.actor_id, COALESCE(u.name, ''), a.organization_id, a.action,
		 a.entity_type, a.entity_id, a.details
		 FROM audit_log a LEFT JOIN users u ON u.id = a.actor_id`+w.sql()+` ORDER BY a.id DESC LIMIT ? OFFSET ?`,
		append(w.args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []models.AuditEntry{}
	for rows.Next() {
		var (
			e                  models.AuditEntry
			at                 int64
			actor, org, entity sql.NullInt64
			details            string
		)
		if err := rows.Scan(&e.ID, &at, &actor, &e.Actor, &org, &e.Action, &e.EntityType, &entity, &details); err != nil {
			return nil, 0, err
		}
		e.OccurredAt = time.Unix(at, 0).UTC()
		e.ActorID, e.OrganizationID, e.EntityID = nullable(actor), nullable(org), nullable(entity)
		if err := json.Unmarshal([]byte(details), &e.Details); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func nullable(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}
