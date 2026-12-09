// Package models define las entidades del dominio.
package models

import "time"

// Role es el rol de un usuario en la plataforma.
type Role string

const (
	RoleGlobalAdmin Role = "global_admin"
	RoleOrgAdmin    Role = "org_admin"
	RoleAgent       Role = "agent"
	RoleClient      Role = "client"
)

// SessionKind separa los tokens de la API de las cookies del panel, de modo
// que uno no sirva en lugar del otro.
type SessionKind string

const (
	SessionAPI SessionKind = "api"
	SessionWeb SessionKind = "web"
)

// User es una cuenta de la plataforma. PasswordHash nunca se serializa.
type User struct {
	ID             int64     `json:"id"`
	OrganizationID *int64    `json:"organization_id"`
	Email          string    `json:"email"`
	Name           string    `json:"name"`
	PasswordHash   string    `json:"-"`
	Role           Role      `json:"role"`
	Active         bool      `json:"active"`
	OrgActive      bool      `json:"-"` // true si no pertenece a ninguna organización
	CreatedAt      time.Time `json:"created_at"`
}

// CanSignIn indica si la cuenta y su organización están activas.
func (u User) CanSignIn() bool { return u.Active && u.OrgActive }

// Organization es un cliente de la plataforma que agrupa usuarios.
type Organization struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// Invitation es una invitación pendiente. El token solo viaja por correo.
type Invitation struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organization_id"`
	Email          string    `json:"email"`
	Role           Role      `json:"role"`
	InvitedBy      int64     `json:"-"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// RecoveryCode es un código de recuperación pendiente de consumir.
type RecoveryCode struct {
	ID        int64
	UserID    int64
	CodeHash  []byte
	ExpiresAt time.Time
}
