package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestMaskEmails(t *testing.T) {
	cases := map[string]string{
		"lucia@example.com":                 "l***@example.com",
		"a la.dir+x@sub.example.es, adiós":  "a l***@sub.example.es, adiós",
		"/app/x/ñandú@correo.example":       "/app/x/ñ***@correo.example",
		"l***@example.com":                  "l***@example.com",
		"sin correo @ aquí":                 "sin correo @ aquí",
		"dos: uno@a.com y otra@b.org final": "dos: u***@a.com y o***@b.org final",
	}
	for in, want := range cases {
		if got := MaskEmails(in); got != want {
			t.Errorf("MaskEmails(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}

func TestLoggerSanitizesEverything(t *testing.T) {
	var out bytes.Buffer
	log := New(&out, slog.LevelDebug)
	token := "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567ABCDEFGHIJKLMNOPQRST"

	log.With("who", "lucia@example.com").Error("fallo de\nlucia@example.com\x1b[31m",
		"password", "Secreta-123456",
		"Authorization", "Bearer abc",
		"code", "ABCDEF234567",
		"error", errors.New("consulta de pepe@example.com\r\nINFO falso‮ Bearer "+token),
		"url", "/app/invitations/accept?token="+token,
		slog.Group("req", "cookie", "ticketflow_session="+token, "note", "x "+token),
		"struct", struct{ Email string }{"marta@example.com"},
	)

	line := out.String()
	if strings.Count(line, "\n") != 1 {
		t.Fatalf("hay más de una línea: %q", line)
	}
	for _, secret := range []string{"lucia@", "pepe@", "marta@", "Secreta-123456", "ABCDEF234567", token, "Bearer abc"} {
		if strings.Contains(line, secret) {
			t.Errorf("el log contiene %q: %s", secret, line)
		}
	}
	var entry map[string]any
	if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	for key, value := range entry {
		if s, ok := value.(string); ok && s != StripControl(s) {
			t.Errorf("%s conserva caracteres de control: %q", key, s)
		}
	}
	if entry["level"] != "ERROR" || entry["who"] != "l***@example.com" {
		t.Fatal(line)
	}
}
