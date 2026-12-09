package database

import (
	"context"
	"os"
	"testing"
)

func TestLoadRepositoryFixtures(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := LoadFixtures(ctx, db, os.DirFS("../../fixtures"), ""); err != nil {
		t.Fatal(err)
	}
	var roles int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT role) FROM users`).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if roles != 4 {
		t.Fatalf("las fixtures deben cubrir los 4 roles, cubren %d", roles)
	}
}

func TestDatabasesAreIsolated(t *testing.T) {
	ctx := context.Background()
	a, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	if _, err := a.ExecContext(ctx, `INSERT INTO organizations (name) VALUES ('x')`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.QueryRowContext(ctx, `SELECT COUNT(*) FROM organizations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("las bases de datos en memoria comparten datos")
	}
}
