package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/internal/models"
)

// RecoveryCodes accede a la tabla recovery_codes. Solo maneja hashes.
type RecoveryCodes struct{ db *sql.DB }

// NewRecoveryCodes crea el repositorio de códigos de recuperación.
func NewRecoveryCodes(db *sql.DB) *RecoveryCodes { return &RecoveryCodes{db: db} }

// Replace elimina los códigos anteriores del usuario y guarda el nuevo.
func (r *RecoveryCodes) Replace(ctx context.Context, userID int64, codeHash []byte, expiresAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO recovery_codes (user_id, code_hash, expires_at) VALUES (?, ?, ?)`,
		userID, codeHash, expiresAt.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// TakeAttempt registra un intento sobre el código vigente del usuario y lo
// devuelve. Responde ErrNotFound si no hay código utilizable.
func (r *RecoveryCodes) TakeAttempt(ctx context.Context, userID int64, maxAttempts int,
	now time.Time) (models.RecoveryCode, error) {
	var (
		c       models.RecoveryCode
		expires int64
	)
	err := r.db.QueryRowContext(ctx,
		`UPDATE recovery_codes SET attempts = attempts + 1
		 WHERE user_id = ? AND used_at IS NULL AND expires_at > ? AND attempts < ?
		 RETURNING id, user_id, code_hash, expires_at`,
		userID, now.Unix(), maxAttempts).Scan(&c.ID, &c.UserID, &c.CodeHash, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	c.ExpiresAt = time.Unix(expires, 0).UTC()
	return c, err
}

// Consume marca el código como usado, cambia la contraseña y revoca las
// sesiones del usuario en una sola transacción.
func (r *RecoveryCodes) Consume(ctx context.Context, code models.RecoveryCode,
	passwordHash string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE recovery_codes SET used_at = ? WHERE id = ? AND used_at IS NULL AND expires_at > ?`,
		now.Unix(), code.ID, now.Unix())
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
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, code.UserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, code.UserID); err != nil {
		return err
	}
	return tx.Commit()
}
