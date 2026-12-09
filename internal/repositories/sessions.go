package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/internal/models"
)

// Sessions accede a la tabla sessions. Solo maneja hashes de tokens.
type Sessions struct{ db *sql.DB }

// NewSessions crea el repositorio de sesiones.
func NewSessions(db *sql.DB) *Sessions { return &Sessions{db: db} }

// Create guarda una sesión siempre que la contraseña del usuario siga siendo la
// que se verificó; así un restablecimiento concurrente no deja sesiones vivas.
func (r *Sessions) Create(ctx context.Context, tokenHash []byte, user models.User,
	kind models.SessionKind, now, expiresAt time.Time) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, kind, expires_at, created_at)
		 SELECT ?, u.id, ?, ?, ? FROM users u WHERE u.id = ? AND u.password_hash = ? AND `+canSignIn,
		tokenHash, kind, expiresAt.Unix(), now.Unix(), user.ID, user.PasswordHash)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// User devuelve el usuario de una sesión vigente del tipo indicado.
func (r *Sessions) User(ctx context.Context, tokenHash []byte, kind models.SessionKind,
	now time.Time) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.kind = ? AND s.expires_at > ? AND `+canSignIn,
		tokenHash, kind, now.Unix()))
}

// Delete elimina una sesión y devuelve su usuario; ErrNotFound si no existía.
func (r *Sessions) Delete(ctx context.Context, tokenHash []byte) (int64, error) {
	var userID int64
	err := r.db.QueryRowContext(ctx,
		`DELETE FROM sessions WHERE token_hash = ? RETURNING user_id`, tokenHash).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return userID, err
}

// DeleteExpired purga las sesiones caducadas.
func (r *Sessions) DeleteExpired(ctx context.Context, now time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now.Unix())
	return err
}
