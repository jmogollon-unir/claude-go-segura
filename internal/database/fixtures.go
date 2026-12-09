package database

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"ticketflow/internal/models"
)

type organizationFixture struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type userFixture struct {
	ID             int64  `json:"id"`
	OrganizationID *int64 `json:"organization_id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	Role           string `json:"role"`
}

type ticketFixture struct {
	ID             int64      `json:"id"`
	OrganizationID int64      `json:"organization_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Priority       string     `json:"priority"`
	Status         string     `json:"status"`
	Category       string     `json:"category"`
	Tags           []string   `json:"tags"`
	CreatorID      int64      `json:"creator_id"`
	AssigneeID     *int64     `json:"assignee_id"`
	CreatedAt      time.Time  `json:"created_at"`
	ClosedAt       *time.Time `json:"closed_at"`
}

// LoadFixtures inserta los datos de organizations.json, users.json y tickets.json.
// passwordHash se asigna a todos los usuarios de prueba; si está vacío, esas
// cuentas no pueden iniciar sesión. Los archivos no contienen contraseñas.
func LoadFixtures(ctx context.Context, db *DB, files fs.FS, passwordHash string) error {
	var orgs []organizationFixture
	if err := readJSON(files, "organizations.json", &orgs); err != nil {
		return err
	}
	var users []userFixture
	if err := readJSON(files, "users.json", &users); err != nil {
		return err
	}

	var tickets []ticketFixture
	if err := readJSON(files, "tickets.json", &tickets); err != nil {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, o := range orgs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO organizations (id, name) VALUES (?, ?)`, o.ID, o.Name); err != nil {
			return fmt.Errorf("organización %d: %w", o.ID, err)
		}
	}
	now := time.Now().Unix()
	for _, u := range users {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO users (id, organization_id, email, name, password_hash, role, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			u.ID, u.OrganizationID, strings.ToLower(u.Email), u.Name, passwordHash, u.Role, now); err != nil {
			return fmt.Errorf("usuario %d: %w", u.ID, err)
		}
	}
	for _, t := range tickets {
		search := models.Ticket{Title: t.Title, Description: t.Description}.SearchText()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tickets (id, organization_id, title, description, search_text, priority, status,
			 category, creator_id, assignee_id, created_at, updated_at, closed_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.OrganizationID, t.Title, t.Description, search, t.Priority, t.Status,
			t.Category, t.CreatorID, t.AssigneeID, t.CreatedAt.Unix(), t.CreatedAt.Unix(), unixOrNil(t.ClosedAt)); err != nil {
			return fmt.Errorf("ticket %d: %w", t.ID, err)
		}
		for _, tag := range t.Tags {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO ticket_tags (ticket_id, tag) VALUES (?, ?)`, t.ID, tag); err != nil {
				return fmt.Errorf("ticket %d: %w", t.ID, err)
			}
		}
	}
	return tx.Commit()
}

func readJSON(files fs.FS, name string, dst any) error {
	f, err := files.Open(name)
	if err != nil {
		return fmt.Errorf("abrir %s: %w", name, err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("leer %s: %w", name, err)
	}
	return nil
}

func unixOrNil(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Unix()
}
