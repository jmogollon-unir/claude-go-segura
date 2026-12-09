package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

const (
	maxCodeAttempts = 5
	codeLength      = 12 // caracteres base32: 60 bits de entropía

	// Multiplicadores sobre el límite por correo y origen.
	ipLimitFactor    = 4  // un origen probando muchos correos
	emailLimitFactor = 10 // muchos orígenes probando un correo
)

// Options configura el servicio de autenticación.
type Options struct {
	BcryptCost       int
	TokenTTL         time.Duration
	RecoveryTTL      time.Duration
	MaxLoginAttempts int
	RateWindow       time.Duration
	Now              func() time.Time // nil usa time.Now
}

// Token es una credencial de sesión recién emitida.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Auth implementa registro, sesiones y recuperación de contraseña.
type Auth struct {
	users     *repositories.Users
	sessions  *repositories.Sessions
	codes     *repositories.RecoveryCodes
	mailer    mail.Sender
	audit     *Auditor
	opts      Options
	limits    *limiter
	dummyHash []byte
}

// NewAuth crea el servicio de autenticación.
func NewAuth(users *repositories.Users, sessions *repositories.Sessions,
	codes *repositories.RecoveryCodes, mailer mail.Sender, audit *Auditor, opts Options) (*Auth, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	// Hash señuelo para que un correo inexistente cueste lo mismo que uno real.
	dummy, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), opts.BcryptCost)
	if err != nil {
		return nil, fmt.Errorf("preparar el servicio de autenticación: %w", err)
	}
	return &Auth{
		users: users, sessions: sessions, codes: codes, mailer: mailer, audit: audit, opts: opts,
		limits: newLimiter(opts.RateWindow, opts.Now), dummyHash: dummy,
	}, nil
}

// Register crea una cuenta de cliente. Si el correo ya existe no devuelve error,
// para no revelarlo: avisa a su titular por correo.
func (a *Auth) Register(ctx context.Context, ip, email, name, password string) error {
	if err := a.limits.take("register:"+ip, a.opts.MaxLoginAttempts*ipLimitFactor); err != nil {
		return err
	}
	email, name = normalizeEmail(email), strings.TrimSpace(name)
	if err := validateEmail(email); err != nil {
		return err
	}
	if err := validateName(name); err != nil {
		return err
	}
	if err := ValidatePassword(password, email, name); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), a.opts.BcryptCost)
	if err != nil {
		return fmt.Errorf("calcular el hash: %w", err)
	}
	user := models.User{
		Email: email, Name: name, PasswordHash: string(hash),
		Role: models.RoleClient, CreatedAt: a.opts.Now(),
	}
	err = a.users.Create(ctx, &user)
	if errors.Is(err, repositories.ErrDuplicateEmail) {
		a.send(ctx, mail.Message{
			To:      email,
			Subject: "Intento de registro en TicketFlow",
			Body: "Se ha intentado crear una cuenta con este correo, que ya está registrado.\n" +
				"Si has olvidado tu contraseña, usa la recuperación de contraseña.",
		})
		return nil
	}
	if err != nil {
		return err
	}
	a.audit.record(ctx, entry(user.ID, ActionRegister, entityUser, user.ID, nil, nil))
	return nil
}

// Login verifica las credenciales y emite un token del tipo indicado.
func (a *Auth) Login(ctx context.Context, ip, email, password string, kind models.SessionKind) (Token, error) {
	email = normalizeEmail(email)
	release, err := a.takeAttempt("login", ip, email)
	if err != nil {
		return Token{}, err
	}

	user, err := a.users.ByEmail(ctx, email)
	if err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return Token{}, err
	}
	known := err == nil && user.CanSignIn() && user.PasswordHash != ""
	hash := a.dummyHash
	if known {
		hash = []byte(user.PasswordHash)
	}
	// bcrypt rechaza más de 72 bytes; ninguna contraseña válida los supera.
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !known {
		// Sin actor: quien falla no ha demostrado quién es.
		details := map[string]any{"email": email, "channel": kind}
		if err == nil {
			a.audit.record(ctx, entry(0, ActionLoginFailed, entityUser, user.ID, user.OrganizationID, details))
		} else {
			a.audit.record(ctx, entry(0, ActionLoginFailed, entityUser, 0, nil, details))
		}
		return Token{}, ErrInvalidCredentials
	}

	now := a.opts.Now()
	if err := a.sessions.DeleteExpired(ctx, now); err != nil {
		return Token{}, err
	}
	token := Token{Value: rand.Text() + rand.Text(), ExpiresAt: now.Add(a.opts.TokenTTL).UTC().Truncate(time.Second)}
	err = a.sessions.Create(ctx, digest(token.Value), user, kind, now, token.ExpiresAt)
	if errors.Is(err, repositories.ErrNotFound) {
		return Token{}, ErrInvalidCredentials
	}
	if err != nil {
		return Token{}, err
	}
	release()
	a.audit.record(ctx, entry(user.ID, ActionLogin, entityUser, user.ID, user.OrganizationID,
		map[string]any{"channel": kind}))
	return token, nil
}

// Authenticate devuelve el usuario de un token vigente.
func (a *Auth) Authenticate(ctx context.Context, token string, kind models.SessionKind) (models.User, error) {
	if token == "" {
		return models.User{}, ErrUnauthorized
	}
	user, err := a.sessions.User(ctx, digest(token), kind, a.opts.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return models.User{}, ErrUnauthorized
	}
	return user, err
}

// Logout revoca un token.
func (a *Auth) Logout(ctx context.Context, token string) error {
	userID, err := a.sessions.Delete(ctx, digest(token))
	if errors.Is(err, repositories.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	user, err := a.users.ByID(context.WithoutCancel(ctx), userID)
	if err != nil {
		return err
	}
	a.audit.record(ctx, entry(user.ID, ActionLogout, entityUser, user.ID, user.OrganizationID, nil))
	return nil
}

// RequestRecovery envía un código de un solo uso si el correo está registrado.
// El resultado es el mismo en ambos casos.
func (a *Auth) RequestRecovery(ctx context.Context, ip, email string) error {
	email = normalizeEmail(email)
	if _, err := a.takeAttempt("recovery", ip, email); err != nil {
		return err
	}
	if err := validateEmail(email); err != nil {
		return err
	}
	user, err := a.users.ByEmail(ctx, email)
	if errors.Is(err, repositories.ErrNotFound) || (err == nil && !user.CanSignIn()) {
		return nil
	}
	if err != nil {
		return err
	}
	code := rand.Text()[:codeLength]
	if err := a.codes.Replace(ctx, user.ID, digest(code), a.opts.Now().Add(a.opts.RecoveryTTL)); err != nil {
		return err
	}
	a.send(ctx, mail.Message{
		To:      user.Email,
		Subject: "Recuperación de contraseña de TicketFlow",
		Body: fmt.Sprintf("Tu código de recuperación es: %s\nCaduca en %s y solo puede usarse una vez.",
			code, a.opts.RecoveryTTL),
	})
	a.audit.record(ctx, entry(0, ActionRecoveryRequested, entityUser, user.ID, user.OrganizationID, nil))
	return nil
}

// ResetPassword consume un código y fija la nueva contraseña, revocando todas
// las sesiones del usuario.
func (a *Auth) ResetPassword(ctx context.Context, ip, email, code, password string) error {
	email = normalizeEmail(email)
	release, err := a.takeAttempt("reset", ip, email)
	if err != nil {
		return err
	}
	if err := ValidatePassword(password, email, ""); err != nil {
		release()
		return err
	}
	// El hash se calcula siempre, exista o no la cuenta.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), a.opts.BcryptCost)
	if err != nil {
		return fmt.Errorf("calcular el hash: %w", err)
	}
	user, err := a.users.ByEmail(ctx, email)
	if errors.Is(err, repositories.ErrNotFound) || (err == nil && !user.CanSignIn()) {
		return ErrInvalidCode
	}
	if err != nil {
		return err
	}
	stored, err := a.codes.TakeAttempt(ctx, user.ID, maxCodeAttempts, a.opts.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrInvalidCode
	}
	if err != nil {
		return err
	}
	if !equalDigest(stored.CodeHash, digest(strings.ToUpper(strings.TrimSpace(code)))) {
		return ErrInvalidCode
	}
	// El nombre solo se comprueba tras validar el código: hacerlo antes
	// delataría que la cuenta existe.
	if err := ValidatePassword(password, email, user.Name); err != nil {
		release()
		return err
	}
	err = a.codes.Consume(ctx, stored, string(hash), a.opts.Now())
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrInvalidCode
	}
	if err != nil {
		return err
	}
	release()
	a.limits.clear("login:pair:" + ip + "|" + email)
	a.audit.record(ctx, entry(user.ID, ActionPasswordReset, entityUser, user.ID, user.OrganizationID, nil))
	return nil
}

// takeAttempt aplica los límites por origen, por origen y correo, y por correo.
// La función devuelta descuenta el intento cuando resulta legítimo.
func (a *Auth) takeAttempt(action, ip, email string) (func(), error) {
	if len(email) > maxEmailBytes {
		email = email[:maxEmailBytes]
	}
	var (
		limit    = a.opts.MaxLoginAttempts
		ipKey    = action + ":ip:" + ip
		pairKey  = action + ":pair:" + ip + "|" + email
		emailKey = action + ":email:" + email
	)
	// El origen va primero: bloqueado, no crea entradas nuevas por cada correo.
	if err := a.limits.take(ipKey, limit*ipLimitFactor); err != nil {
		return nil, err
	}
	if err := a.limits.take(pairKey, limit); err != nil {
		return nil, err
	}
	if err := a.limits.take(emailKey, limit*emailLimitFactor); err != nil {
		return nil, err
	}
	return func() {
		a.limits.release(ipKey)
		a.limits.clear(pairKey)
		a.limits.release(emailKey)
	}, nil
}

// send registra los fallos de envío sin el contenido del mensaje.
func (a *Auth) send(ctx context.Context, msg mail.Message) {
	if err := a.mailer.Send(ctx, msg); err != nil {
		slog.ErrorContext(ctx, "no se pudo enviar el correo", "error", err)
	}
}

// digest es el hash con el que se almacenan tokens y códigos. SHA-256 basta
// porque son secretos aleatorios, no contraseñas elegidas por personas.
func digest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// equalDigest compara en tiempo constante.
func equalDigest(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}

// UpdateProfile cambia los datos que un usuario puede editar de sí mismo. Solo
// el nombre: rol, organización, correo y estado quedan fuera por construcción.
func (a *Auth) UpdateProfile(ctx context.Context, user models.User, name string) (models.User, error) {
	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return models.User{}, err
	}
	if err := a.users.UpdateName(ctx, user.ID, name); err != nil {
		return models.User{}, err
	}
	user.Name = name
	a.audit.record(ctx, entry(user.ID, ActionProfileUpdate, entityUser, user.ID, user.OrganizationID,
		map[string]any{"fields": []string{"name"}}))
	return user, nil
}
