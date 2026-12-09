package repositories

import (
	"context"
	"database/sql"
	"errors"

	"ticketflow/internal/models"
)

// ErrDuplicateName indica que ya existe una organización con ese nombre.
var ErrDuplicateName = errors.New("nombre ya en uso")

// Organizations accede a la tabla organizations.
type Organizations struct{ db *sql.DB }

// NewOrganizations crea el repositorio de organizaciones.
func NewOrganizations(db *sql.DB) *Organizations { return &Organizations{db: db} }

// Create inserta una organización activa.
func (r *Organizations) Create(ctx context.Context, name string) (models.Organization, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO organizations (name) VALUES (?) ON CONFLICT (name) DO NOTHING`, name)
	if err != nil {
		return models.Organization{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return models.Organization{}, err
	}
	if n == 0 {
		return models.Organization{}, ErrDuplicateName
	}
	id, err := res.LastInsertId()
	return models.Organization{ID: id, Name: name, Active: true}, err
}

// ByID busca una organización.
func (r *Organizations) ByID(ctx context.Context, id int64) (models.Organization, error) {
	var o models.Organization
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, active FROM organizations WHERE id = ?`, id).Scan(&o.ID, &o.Name, &o.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// List devuelve todas las organizaciones.
func (r *Organizations) List(ctx context.Context) ([]models.Organization, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, active FROM organizations ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Organization{}
	for rows.Next() {
		var o models.Organization
		if err := rows.Scan(&o.ID, &o.Name, &o.Active); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Deactivate desactiva la organización y revoca las sesiones, códigos e
// invitaciones de sus miembros.
func (r *Organizations) Deactivate(ctx context.Context, id int64) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx, `UPDATE organizations SET active = 0 WHERE id = ?`, id); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE organization_id = ?)`,
			`DELETE FROM recovery_codes WHERE user_id IN (SELECT id FROM users WHERE organization_id = ?)`,
			`DELETE FROM invitations WHERE organization_id = ? AND used_at IS NULL`,
		} {
			if _, err := tx.ExecContext(ctx, query, id); err != nil {
				return err
			}
		}
		return nil
	})
}
