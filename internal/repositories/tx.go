package repositories

import (
	"context"
	"database/sql"
)

// canSignIn es la condición SQL, sobre el alias u, de una cuenta utilizable.
const canSignIn = `u.active = 1 AND (u.organization_id IS NULL OR
	EXISTS (SELECT 1 FROM organizations o WHERE o.id = u.organization_id AND o.active = 1))`

// inTx ejecuta fn en una transacción.
func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// execOne ejecuta una escritura que debe afectar a una fila.
func execOne(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	res, err := tx.ExecContext(ctx, query, args...)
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
