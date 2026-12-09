package services

import (
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minPasswordChars = 12
	maxPasswordBytes = 72 // límite de bcrypt
	maxEmailBytes    = 254
	maxNameChars     = 100
)

// commonPasswords cumplen las reglas de composición pero son predecibles.
var commonPasswords = map[string]bool{
	"password1234": true, "password123!": true, "passw0rd1234": true,
	"qwerty123456": true, "welcome12345": true, "admin1234567": true,
	"contraseña123": true, "ticketflow123": true,
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validateEmail(email string) error {
	invalid := &ValidationError{"el correo no es válido"}
	if len(email) > maxEmailBytes {
		return invalid
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return invalid
	}
	_, domain, ok := strings.Cut(email, "@")
	if !ok || !strings.Contains(domain, ".") {
		return invalid
	}
	return nil
}

func validateName(name string) error {
	n := utf8.RuneCountInString(name)
	if n == 0 || n > maxNameChars || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return &ValidationError{"el nombre es obligatorio y admite hasta 100 caracteres"}
	}
	return nil
}

// ValidatePassword comprueba la fortaleza de una contraseña.
func ValidatePassword(password, email, name string) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < minPasswordChars {
		return &ValidationError{"la contraseña debe tener al menos 12 caracteres"}
	}
	if len(password) > maxPasswordBytes {
		return &ValidationError{"la contraseña no puede superar los 72 bytes"}
	}

	var lower, upper, digit, other int
	distinct := map[rune]bool{}
	for _, r := range password {
		distinct[r] = true
		switch {
		case unicode.IsLower(r):
			lower = 1
		case unicode.IsUpper(r):
			upper = 1
		case unicode.IsDigit(r):
			digit = 1
		default:
			other = 1
		}
	}
	if lower+upper+digit+other < 3 {
		return &ValidationError{"la contraseña debe combinar al menos 3 de: minúsculas, mayúsculas, números y símbolos"}
	}
	folded := strings.ToLower(password)
	if len(distinct) < 5 || commonPasswords[folded] {
		return &ValidationError{"la contraseña es demasiado predecible"}
	}
	local, _, _ := strings.Cut(normalizeEmail(email), "@")
	for _, personal := range []string{local, strings.ToLower(strings.TrimSpace(name))} {
		if utf8.RuneCountInString(personal) >= 4 && strings.Contains(folded, personal) {
			return &ValidationError{"la contraseña no puede contener tu nombre ni tu correo"}
		}
	}
	return nil
}
