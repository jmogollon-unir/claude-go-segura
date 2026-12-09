// Package database crea la base de datos SQLite en memoria y la carga con
// los datos de prueba.
package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite" // driver "sqlite" sin CGO
)

//go:embed schema.sql
var schema string

// DB es la base de datos en memoria. Mantiene una conexión de anclaje para que
// los datos no desaparezcan si el pool cierra la conexión de trabajo.
type DB struct {
	*sql.DB
	anchor *sql.Conn
}

// Open crea una base de datos nueva, aislada de cualquier otra, con el esquema.
func Open(ctx context.Context) (*DB, error) {
	dsn := fmt.Sprintf("file:ticketflow-%s?mode=memory&cache=shared&_pragma=foreign_keys(1)", rand.Text())
	pool, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("abrir la base de datos: %w", err)
	}
	// Una conexión de anclaje y otra de trabajo: los accesos se serializan.
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)

	anchor, err := pool.Conn(ctx)
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("conectar con la base de datos: %w", err)
	}
	db := &DB{DB: pool, anchor: anchor}
	if _, err := pool.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("crear el esquema: %w", err)
	}
	return db, nil
}

// Close libera la conexión de anclaje y el pool.
func (db *DB) Close() error {
	db.anchor.Close()
	return db.DB.Close()
}
