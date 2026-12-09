// Package repositories contiene el acceso a datos mediante database/sql.
package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/internal/models"
)

var (
	// ErrNotFound indica que no existe el registro buscado.
	ErrNotFound = errors.New("registro no encontrado")
	// ErrDuplicateEmail indica que el correo ya está registrado.
	ErrDuplicateEmail = errors.New("correo ya registrado")
)

// Users accede a la tabla users.
type Users struct{ db *sql.DB }

// NewUsers crea el repositorio de usuarios.
func NewUsers(db *sql.DB) *Users { return &Users{db: db} }

// Create inserta el usuario y completa su ID.
func (r *Users) Create(ctx context.Context, u *models.User) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO users (organization_id, email, name, password_hash, role, created_at)
		 VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (email) DO NOTHING`,
		u.OrganizationID, u.Email, u.Name, u.PasswordHash, u.Role, u.CreatedAt.Unix())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrDuplicateEmail
	}
	u.ID, err = res.LastInsertId()
	u.Active, u.OrgActive = true, true
	return err
}

const userColumns = `u.id, u.organization_id, u.email, u.name, u.password_hash, u.role, u.active,
	(u.organization_id IS NULL OR EXISTS (SELECT 1 FROM organizations o WHERE o.id = u.organization_id AND o.active = 1)),
	u.created_at`

// ByEmail busca un usuario por su correo ya normalizado.
func (r *Users) ByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ?`, email))
}

// rowScanner abstrae *sql.Row y *sql.Rows.
type rowScanner interface{ Scan(dest ...any) error }

func scanUser(row rowScanner) (models.User, error) {
	var (
		u       models.User
		orgID   sql.NullInt64
		created int64
	)
	err := row.Scan(&u.ID, &orgID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.Active, &u.OrgActive, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	if err != nil {
		return models.User{}, err
	}
	if orgID.Valid {
		u.OrganizationID = &orgID.Int64
	}
	u.CreatedAt = time.Unix(created, 0).UTC()
	return u, nil
}

// InOrganization busca un usuario solo dentro de la organización indicada.
func (r *Users) InOrganization(ctx context.Context, orgID, userID int64) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.id = ? AND u.organization_id = ?`, userID, orgID))
}

// ListByOrganization devuelve los usuarios de una organización.
func (r *Users) ListByOrganization(ctx context.Context, orgID int64) ([]models.User, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.organization_id = ? ORDER BY u.id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []models.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// UpdateName cambia únicamente el nombre.
func (r *Users) UpdateName(ctx context.Context, userID int64, name string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, userID)
	return err
}

// SetRole cambia únicamente el rol y, si el usuario deja de ser administrador,
// anula las invitaciones pendientes que hubiera emitido.
func (r *Users) SetRole(ctx context.Context, orgID, userID int64, role models.Role) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx,
			`UPDATE users SET role = ? WHERE id = ? AND organization_id = ?`, role, userID, orgID); err != nil {
			return err
		}
		if role == models.RoleClient {
			if err := unassignOpenTickets(ctx, tx, userID); err != nil {
				return err
			}
		}
		if role == models.RoleOrgAdmin {
			return nil
		}
		_, err := tx.ExecContext(ctx,
			`DELETE FROM invitations WHERE invited_by = ? AND used_at IS NULL`, userID)
		return err
	})
}

// SetActive activa o desactiva un usuario. Al desactivarlo revoca en la misma
// transacción sus sesiones, códigos e invitaciones pendientes.
func (r *Users) SetActive(ctx context.Context, orgID, userID int64, active bool) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx,
			`UPDATE users SET active = ? WHERE id = ? AND organization_id = ?`, active, userID, orgID); err != nil {
			return err
		}
		if active {
			return nil
		}
		if err := unassignOpenTickets(ctx, tx, userID); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM sessions WHERE user_id = ?`,
			`DELETE FROM recovery_codes WHERE user_id = ?`,
			`DELETE FROM invitations WHERE invited_by = ? AND used_at IS NULL`,
		} {
			if _, err := tx.ExecContext(ctx, query, userID); err != nil {
				return err
			}
		}
		return nil
	})
}

func unassignOpenTickets(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE tickets SET assignee_id = NULL WHERE assignee_id = ? AND status <> 'closed'`, userID)
	return err
}

// ListAgents devuelve los agentes y administradores activos de una
// organización, o de todas si orgID es nil.
func (r *Users) ListAgents(ctx context.Context, orgID *int64) ([]models.User, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.active = 1 AND u.role IN ('agent', 'org_admin')
		 AND (?1 IS NULL OR u.organization_id = ?1) ORDER BY u.name, u.id`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []models.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// ByID busca un usuario por su identificador.
func (r *Users) ByID(ctx context.Context, id int64) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = ?`, id))
}
