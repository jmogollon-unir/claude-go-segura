// Package services contiene la lógica de negocio.
package services

import (
	"errors"
	"time"
)

var (
	// ErrInvalidCredentials no distingue entre correo desconocido y contraseña errónea.
	ErrInvalidCredentials = errors.New("correo o contraseña incorrectos")
	// ErrUnauthorized indica un token ausente, desconocido o caducado.
	ErrUnauthorized = errors.New("autenticación requerida")
	// ErrInvalidCode no distingue la causa del rechazo de un código.
	ErrInvalidCode = errors.New("código no válido o caducado")
)

// ValidationError describe un dato de entrada incorrecto.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// RateLimitError indica que se superó el límite de intentos.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return "demasiados intentos; inténtalo más tarde" }
