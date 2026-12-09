// Package logging crea el log estructurado de la aplicación. El saneado se hace
// aquí, en un único punto, para que ninguna llamada pueda saltárselo: se
// eliminan los caracteres de control, se enmascaran los correos y se ocultan
// los secretos.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"unicode"
)

const hidden = "[oculto]"

// sensitiveKeys son atributos cuyo valor nunca se escribe.
var sensitiveKeys = map[string]bool{
	"password": true, "token": true, "access_token": true, "csrf_token": true, "code": true,
	"authorization": true, "cookie": true, "set-cookie": true, "secret": true, "body": true,
}

var (
	emailPattern = regexp.MustCompile(
		`([^\s@<>"'(),;:=/?&\[\]])[^\s@<>"'(),;:=/?&\[\]]*@([\p{L}\p{N}\-]+(?:\.[\p{L}\p{N}\-]+)+)`)

	// secretPatterns reconoce secretos que llegaran dentro de un texto libre.
	secretPatterns = []struct {
		pattern     *regexp.Regexp
		replacement string
	}{
		{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]+`), "$1 " + hidden},
		{regexp.MustCompile(`(?i)\b(token|code|password|ticketflow_session)=[^&\s;"]+`), "$1=" + hidden},
		{regexp.MustCompile(`\$2[aby]\$\d\d\$[./A-Za-z0-9]{53}`), hidden},
		{regexp.MustCompile(`\b[A-Z2-7]{26,}\b`), hidden}, // tokens generados con rand.Text
	}
)

// MaskEmails deja solo la inicial y el dominio de cada correo.
func MaskEmails(s string) string {
	return emailPattern.ReplaceAllString(s, "$1***@$2")
}

// StripControl sustituye saltos de línea, caracteres de control y marcas de
// formato (como las que invierten el sentido del texto) por espacios.
func StripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, s)
}

// Clean prepara un texto para escribirlo en un log o en la auditoría.
func Clean(s string) string {
	s = StripControl(s)
	for _, p := range secretPatterns {
		s = p.pattern.ReplaceAllString(s, p.replacement)
	}
	return MaskEmails(s)
}

func sanitize(groups []string, a slog.Attr) slog.Attr {
	if sensitiveKeys[strings.ToLower(a.Key)] {
		return slog.String(a.Key, hidden)
	}
	if len(groups) == 0 && a.Key == slog.LevelKey {
		return a
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, Clean(a.Value.String()))
	case slog.KindAny:
		// Errores y estructuras se convierten a texto para poder sanearlos.
		return slog.String(a.Key, Clean(fmt.Sprintf("%v", a.Value.Any())))
	}
	return a
}

// New crea un log JSON con el nivel mínimo indicado.
func New(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: sanitize}))
}
