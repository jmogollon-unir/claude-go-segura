package services

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/database"
	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

const (
	testEmail = "lucia@example.com"
	testPass  = "Correcta-Bateria-42"
	newPass   = "Otra-Clave-Segura-77"
	testIP    = "192.0.2.1"
)

type fixture struct {
	auth *Auth
	db   *database.DB
	mail *mail.Memory
	mu   sync.Mutex
	now  time.Time
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := database.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{db: db, mail: &mail.Memory{}, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	f.auth, err = NewAuth(repositories.NewUsers(db.DB), repositories.NewSessions(db.DB),
		repositories.NewRecoveryCodes(db.DB), f.mail,
		NewAuditor(repositories.NewAudit(db.DB), f.clock), Options{
			BcryptCost: bcrypt.MinCost, TokenTTL: time.Hour, RecoveryTTL: 15 * time.Minute,
			MaxLoginAttempts: 3, RateWindow: 15 * time.Minute, Now: f.clock,
		})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) register(t *testing.T) {
	t.Helper()
	if err := f.auth.Register(context.Background(), testIP, testEmail, "Lucía Pérez", testPass); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) login(password string) (Token, error) {
	return f.auth.Login(context.Background(), testIP, testEmail, password, models.SessionAPI)
}

var codePattern = regexp.MustCompile(`recuperación es: ([A-Z2-7]+)`)

// requestCode pide un código y lo lee del buzón en memoria.
func (f *fixture) requestCode(t *testing.T) string {
	t.Helper()
	if err := f.auth.RequestRecovery(context.Background(), testIP, testEmail); err != nil {
		t.Fatal(err)
	}
	messages := f.mail.Messages()
	if len(messages) == 0 {
		t.Fatal("no se envió ningún correo")
	}
	match := codePattern.FindStringSubmatch(messages[len(messages)-1].Body)
	if match == nil {
		t.Fatal("el correo no contiene un código")
	}
	return match[1]
}

func (f *fixture) reset(code, password string) error {
	return f.auth.ResetPassword(context.Background(), testIP, testEmail, code, password)
}

func TestPasswordIsStoredAsSaltedAdaptiveHash(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.register(t)
	if err := f.auth.Register(ctx, testIP, "otra@example.com", "Otra", testPass); err != nil {
		t.Fatal(err)
	}
	var first, second string
	row := f.db.QueryRowContext(ctx, `SELECT a.password_hash, b.password_hash FROM users a, users b
		WHERE a.email = ? AND b.email = ?`, testEmail, "otra@example.com")
	if err := row.Scan(&first, &second); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first, testPass) || first == second {
		t.Fatal("la contraseña se guarda en claro o sin sal")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(first), []byte(testPass)); err != nil {
		t.Fatalf("no es un hash bcrypt de la contraseña: %v", err)
	}
}

func TestPasswordPolicy(t *testing.T) {
	weak := []string{
		"", "Ab1!", "sololetrasminusculas", "123456789012", "Password1234",
		"Aa1Aa1Aa1Aa1", "Lucia-Segura-2026", "Mi-lucía pérez-9", strings.Repeat("Aa1-xyz", 12),
	}
	for _, p := range weak {
		if err := ValidatePassword(p, testEmail, "Lucía Pérez"); err == nil {
			t.Errorf("se aceptó la contraseña débil %q", p)
		}
	}
	if err := ValidatePassword(testPass, testEmail, "Lucía Pérez"); err != nil {
		t.Errorf("se rechazó una contraseña fuerte: %v", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	cases := []struct{ email, name, password string }{
		{"sin-arroba", "Ana", testPass},
		{"Ana <ana@example.com>", "Ana", testPass},
		{"ana@localhost", "Ana", testPass},
		{"ana@example.com", "   ", testPass},
		{"ana@example.com", "Ana\r\nBcc: x", testPass},
		{"ana@example.com", "Ana", "corta"},
	}
	f := setup(t)
	for i, c := range cases {
		err := f.auth.Register(context.Background(), testIP, c.email, c.name, c.password)
		var invalid *ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("caso %d: se esperaba ValidationError, llegó %v", i, err)
		}
	}
}

func TestDuplicateRegistrationDoesNotRevealOrOverwrite(t *testing.T) {
	f := setup(t)
	f.register(t)
	err := f.auth.Register(context.Background(), testIP, "  LUCIA@example.com ", "Intruso", newPass)
	if err != nil {
		t.Fatalf("el registro duplicado debe responder igual que uno nuevo: %v", err)
	}
	if _, err := f.login(testPass); err != nil {
		t.Fatalf("la cuenta original dejó de funcionar: %v", err)
	}
	if _, err := f.login(newPass); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("se sobrescribió la contraseña: %v", err)
	}
	if len(f.mail.Messages()) != 1 {
		t.Fatal("no se avisó al titular")
	}
}

func TestLoginFailuresAreIndistinguishable(t *testing.T) {
	f := setup(t)
	f.register(t)
	_, wrongPassword := f.login("Incorrecta-123456")
	_, unknownEmail := f.auth.Login(context.Background(), testIP, "nadie@example.com", testPass, models.SessionAPI)
	if !errors.Is(wrongPassword, ErrInvalidCredentials) || !errors.Is(unknownEmail, ErrInvalidCredentials) {
		t.Fatalf("errores distintos: %v / %v", wrongPassword, unknownEmail)
	}
	if wrongPassword.Error() != unknownEmail.Error() {
		t.Fatal("el mensaje revela si el correo existe")
	}
}

func TestLoginRateLimit(t *testing.T) {
	f := setup(t)
	f.register(t)
	for range 3 {
		if _, err := f.login("Incorrecta-123456"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	var limited *RateLimitError
	if _, err := f.login(testPass); !errors.As(err, &limited) || limited.RetryAfter <= 0 {
		t.Fatalf("se esperaba bloqueo incluso con la contraseña correcta: %v", err)
	}
	f.advance(15 * time.Minute)
	if _, err := f.login(testPass); err != nil {
		t.Fatalf("el bloqueo no expiró: %v", err)
	}
}

func TestLoginRateLimitPerOriginAndPerEmail(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var limited *RateLimitError

	// Un origen que prueba muchos correos: límite 3×4.
	var err error
	for i := range 13 {
		_, err = f.auth.Login(ctx, testIP, strings.Repeat("a", i+1)+"@example.com", testPass, models.SessionAPI)
	}
	if !errors.As(err, &limited) {
		t.Fatalf("no se limitó el origen: %v", err)
	}

	// Muchos orígenes contra un correo: límite 3×10.
	for i := range 31 {
		_, err = f.auth.Login(ctx, "198.51.100."+strings.Repeat("1", i+1), testEmail, testPass, models.SessionAPI)
	}
	if !errors.As(err, &limited) {
		t.Fatalf("no se limitó el correo: %v", err)
	}
}

func TestConcurrentGuessesRespectLimit(t *testing.T) {
	f := setup(t)
	f.register(t)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		verified int
	)
	for range 20 {
		wg.Go(func() {
			if _, err := f.login("Incorrecta-123456"); errors.Is(err, ErrInvalidCredentials) {
				mu.Lock()
				verified++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if verified != 3 {
		t.Fatalf("se verificaron %d contraseñas, el límite es 3", verified)
	}
}

func TestTokenIsHashedExpiresAndIsRevocable(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.register(t)
	first, err := f.login(testPass)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.login(testPass)
	if err != nil {
		t.Fatal(err)
	}
	if first.Value == second.Value || len(first.Value) < 40 {
		t.Fatalf("tokens débiles o repetidos")
	}

	var stored []byte
	if err := f.db.QueryRowContext(ctx, `SELECT token_hash FROM sessions WHERE token_hash = ?`,
		digest(first.Value)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(first.Value)) {
		t.Fatal("el token se guarda en claro")
	}

	if _, err := f.auth.Authenticate(ctx, first.Value, models.SessionAPI); err != nil {
		t.Fatal(err)
	}
	if _, err := f.auth.Authenticate(ctx, first.Value, models.SessionWeb); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("un token de API sirve como sesión web")
	}
	if err := f.auth.Logout(ctx, first.Value); err != nil {
		t.Fatal(err)
	}
	if _, err := f.auth.Authenticate(ctx, first.Value, models.SessionAPI); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("el token sigue valiendo tras cerrar sesión")
	}
	if _, err := f.auth.Authenticate(ctx, second.Value, models.SessionAPI); err != nil {
		t.Fatal("cerrar una sesión revocó otra")
	}

	f.advance(time.Hour)
	if _, err := f.auth.Authenticate(ctx, second.Value, models.SessionAPI); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("el token no caducó")
	}
}

func TestRecoveryCodeIsSingleUseAndRevokesSessions(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.register(t)
	token, err := f.login(testPass)
	if err != nil {
		t.Fatal(err)
	}
	code := f.requestCode(t)

	var stored []byte
	if err := f.db.QueryRowContext(ctx, `SELECT code_hash FROM recovery_codes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(code)) || !equalDigest(stored, digest(code)) {
		t.Fatal("el código no se guarda como hash")
	}

	if err := f.reset(code, newPass); err != nil {
		t.Fatal(err)
	}
	if err := f.reset(code, "Tercera-Clave-88"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("el código se pudo reutilizar: %v", err)
	}
	if _, err := f.auth.Authenticate(ctx, token.Value, models.SessionAPI); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("la sesión anterior sigue activa")
	}
	if _, err := f.login(testPass); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("la contraseña antigua sigue valiendo")
	}
	if _, err := f.login(newPass); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryCodeExpires(t *testing.T) {
	f := setup(t)
	f.register(t)
	code := f.requestCode(t)
	f.advance(15 * time.Minute)
	if err := f.reset(code, newPass); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("se aceptó un código caducado: %v", err)
	}
}

func TestNewRecoveryCodeInvalidatesPrevious(t *testing.T) {
	f := setup(t)
	f.register(t)
	old := f.requestCode(t)
	current := f.requestCode(t)
	if err := f.reset(old, newPass); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("el código antiguo sigue valiendo: %v", err)
	}
	if err := f.reset(current, newPass); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryCodeAttemptsAreLimited(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.register(t)
	code := f.requestCode(t)
	// Cada intento llega desde un origen distinto: actúa el límite del código.
	for i := range maxCodeAttempts {
		ip := "198.51.100." + strings.Repeat("1", i+1)
		if err := f.auth.ResetPassword(ctx, ip, testEmail, "AAAAAAAAAAAA", newPass); !errors.Is(err, ErrInvalidCode) {
			t.Fatal(err)
		}
	}
	if err := f.auth.ResetPassword(ctx, "203.0.113.9", testEmail, code, newPass); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("el código sobrevivió a %d intentos fallidos: %v", maxCodeAttempts, err)
	}
}

func TestRecoveryDoesNotRevealAccounts(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.auth.RequestRecovery(ctx, testIP, "nadie@example.com"); err != nil {
		t.Fatal(err)
	}
	if len(f.mail.Messages()) != 0 {
		t.Fatal("se envió correo a una cuenta inexistente")
	}
	err := f.auth.ResetPassword(ctx, testIP, "nadie@example.com", "AAAAAAAAAAAA", newPass)
	if !errors.Is(err, ErrInvalidCode) {
		t.Fatal(err)
	}
}

func TestRecoveryRequestsAreRateLimited(t *testing.T) {
	f := setup(t)
	f.register(t)
	for range 3 {
		f.requestCode(t)
	}
	var limited *RateLimitError
	if err := f.auth.RequestRecovery(context.Background(), testIP, testEmail); !errors.As(err, &limited) {
		t.Fatalf("se esperaba límite: %v", err)
	}
}

func TestResetValidatesNewPassword(t *testing.T) {
	f := setup(t)
	f.register(t)
	code := f.requestCode(t)
	for _, weak := range []string{"corta", "Mi-lucía pérez-9"} {
		var invalid *ValidationError
		if err := f.reset(code, weak); !errors.As(err, &invalid) {
			t.Fatalf("%q: %v", weak, err)
		}
	}
	if err := f.reset(code, newPass); err != nil {
		t.Fatalf("un intento con contraseña débil consumió el código: %v", err)
	}
}
