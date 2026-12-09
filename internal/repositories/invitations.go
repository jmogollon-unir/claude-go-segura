package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/internal/models"
)

// ErrNotLinkable indica que el correo invitado pertenece a una cuenta que no
// puede incorporarse a la organización.
var ErrNotLinkable = errors.New("la cuenta no puede vincularse")

// Invitations accede a la tabla invitations. Solo maneja hashes de tokens.
type Invitations struct{ db *sql.DB }

// NewInvitations crea el repositorio de invitaciones.
func NewInvitations(db *sql.DB) *Invitations { return &Invitations{db: db} }

// Replace sustituye cualquier invitación pendiente al mismo correo en la misma
// organización y completa el ID.
func (r *Invitations) Replace(ctx context.Context, inv *models.Invitation, tokenHash []byte) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM invitations WHERE organization_id = ? AND email = ? AND used_at IS NULL`,
			inv.OrganizationID, inv.Email); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`INSERT INTO invitations (organization_id, email, role, token_hash, invited_by, expires_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			inv.OrganizationID, inv.Email, inv.Role, tokenHash, inv.InvitedBy, inv.ExpiresAt.Unix())
		if err != nil {
			return err
		}
		inv.ID, err = res.LastInsertId()
		return err
	})
}

// Pending devuelve la invitación utilizable que corresponde al token.
func (r *Invitations) Pending(ctx context.Context, tokenHash []byte, now time.Time) (models.Invitation, error) {
	var (
		inv     models.Invitation
		expires int64
	)
	err := r.db.QueryRowContext(ctx,
		`SELECT i.id, i.organization_id, i.email, i.role, i.invited_by, i.expires_at
		 FROM invitations i JOIN organizations o ON o.id = i.organization_id
		 WHERE i.token_hash = ? AND i.used_at IS NULL AND i.expires_at > ? AND o.active = 1`,
		tokenHash, now.Unix()).Scan(&inv.ID, &inv.OrganizationID, &inv.Email, &inv.Role, &inv.InvitedBy, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return inv, ErrNotFound
	}
	inv.ExpiresAt = time.Unix(expires, 0).UTC()
	return inv, err
}

// Accept consume la invitación y crea la cuenta. Si ya existe una cuenta de
// cliente sin organización con ese correo, la incorpora: quien tiene el enlace
// ha demostrado controlar el correo, así que se sustituyen sus credenciales y
// se revocan las sesiones previas (que pudo crear otra persona al registrarse).
func (r *Invitations) Accept(ctx context.Context, inv models.Invitation,
	name, passwordHash string, now time.Time) (models.User, error) {
	var user models.User
	byEmail := `SELECT ` + userColumns + ` FROM users u WHERE u.email = ?`
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx,
			`UPDATE invitations SET used_at = ? WHERE id = ? AND used_at IS NULL AND expires_at > ?
			 AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = organization_id AND o.active = 1)`,
			now.Unix(), inv.ID, now.Unix()); err != nil {
			return err
		}
		existing, err := scanUser(tx.QueryRowContext(ctx, byEmail, inv.Email))
		switch {
		case errors.Is(err, ErrNotFound):
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO users (organization_id, email, name, password_hash, role, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				inv.OrganizationID, inv.Email, name, passwordHash, inv.Role, now.Unix()); err != nil {
				return err
			}
		case err != nil:
			return err
		case existing.OrganizationID != nil || existing.Role != models.RoleClient || !existing.Active:
			return ErrNotLinkable
		default:
			for _, query := range []string{
				`DELETE FROM sessions WHERE user_id = ?`,
				`DELETE FROM recovery_codes WHERE user_id = ?`,
			} {
				if _, err := tx.ExecContext(ctx, query, existing.ID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET organization_id = ?, name = ?, password_hash = ?, role = ? WHERE id = ?`,
				inv.OrganizationID, name, passwordHash, inv.Role, existing.ID); err != nil {
				return err
			}
		}
		user, err = scanUser(tx.QueryRowContext(ctx, byEmail, inv.Email))
		return err
	})
	return user, err
}
