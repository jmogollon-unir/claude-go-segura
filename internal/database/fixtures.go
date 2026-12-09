package database

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"time"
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

// LoadFixtures inserta los datos de organizations.json y users.json.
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
