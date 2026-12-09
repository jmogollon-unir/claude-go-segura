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
	u.Active = true
	return err
}

const userColumns = `u.id, u.organization_id, u.email, u.name, u.password_hash, u.role, u.active, u.created_at`

// ByEmail busca un usuario por su correo ya normalizado.
func (r *Users) ByEmail(ctx context.Context, email string) (models.User, error) {
	return scanUser(r.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.email = ?`, email))
}

func scanUser(row *sql.Row) (models.User, error) {
	var (
		u       models.User
		orgID   sql.NullInt64
		created int64
	)
	err := row.Scan(&u.ID, &orgID, &u.Email, &u.Name, &u.PasswordHash, &u.Role, &u.Active, &created)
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
