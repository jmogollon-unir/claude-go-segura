package repositories

import (
	"context"
	"database/sql"
	"time"

	"ticketflow/internal/models"
)

// Notifications accede a la tabla notifications.
type Notifications struct{ db *sql.DB }

// NewNotifications crea el repositorio de notificaciones.
func NewNotifications(db *sql.DB) *Notifications { return &Notifications{db: db} }

// Add guarda una notificación.
func (r *Notifications) Add(ctx context.Context, n models.Notification) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO notifications (user_id, type, ticket_id, message, created_at) VALUES (?, ?, ?, ?, ?)`,
		n.UserID, n.Type, n.TicketID, n.Message, n.CreatedAt.Unix())
	return err
}

// ByUser devuelve las notificaciones de un usuario, las recientes primero.
func (r *Notifications) ByUser(ctx context.Context, userID int64, limit, offset int) ([]models.Notification, int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM notifications WHERE user_id = ?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, type, ticket_id, message, created_at FROM notifications
		 WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []models.Notification{}
	for rows.Next() {
		var (
			n      = models.Notification{UserID: userID}
			ticket sql.NullInt64
			at     int64
		)
		if err := rows.Scan(&n.ID, &n.Type, &ticket, &n.Message, &at); err != nil {
			return nil, 0, err
		}
		n.TicketID, n.CreatedAt = nullable(ticket), time.Unix(at, 0).UTC()
		out = append(out, n)
	}
	return out, total, rows.Err()
}
