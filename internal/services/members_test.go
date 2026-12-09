package services

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// invite prepara una organización con su administrador y devuelve el servicio,
// el administrador y una función que invita y devuelve el token del correo.
func invite(t *testing.T) (*fixture, *Members, models.User, func(email string) string) {
	t.Helper()
	f := setup(t)
	ctx := context.Background()
	if _, err := f.db.ExecContext(ctx, `INSERT INTO organizations (id, name) VALUES (1, 'Acme');
		INSERT INTO users (id, organization_id, email, name, role, created_at)
		VALUES (1, 1, 'jefa@acme.example', 'Jefa', 'org_admin', 0)`); err != nil {
		t.Fatal(err)
	}
	members := NewMembers(repositories.NewUsers(f.db.DB), repositories.NewOrganizations(f.db.DB),
		repositories.NewInvitations(f.db.DB), f.mail, f.auth.audit,
		NewNotifier(repositories.NewNotifications(f.db.DB), repositories.NewUsers(f.db.DB), f.mail,
			"https://tickets.example", f.clock), MembersOptions{
			BcryptCost: bcrypt.MinCost, InvitationTTL: time.Hour, AcceptLimit: 100,
			RateWindow: 15 * time.Minute, BaseURL: "https://tickets.example", Now: f.clock,
		})
	org := int64(1)
	actor := models.User{ID: 1, OrganizationID: &org, Role: models.RoleOrgAdmin}

	return f, members, actor, func(email string) string {
		t.Helper()
		if _, err := members.Invite(ctx, actor, 1, email, models.RoleAgent); err != nil {
			t.Fatal(err)
		}
		messages := f.mail.Messages()
		return regexp.MustCompile(`token=([A-Z2-7]+)`).FindStringSubmatch(messages[len(messages)-1].Body)[1]
	}
}

func TestInvitationExpires(t *testing.T) {
	f, members, _, send := invite(t)
	token := send(testEmail)
	f.advance(time.Hour)
	_, err := members.Accept(context.Background(), testIP, token, "Lucía", testPass)
	if !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("se aceptó una invitación caducada: %v", err)
	}
}

func TestNewInvitationReplacesPrevious(t *testing.T) {
	_, members, _, send := invite(t)
	old, current := send(testEmail), send(testEmail)
	ctx := context.Background()
	if _, err := members.Accept(ctx, testIP, old, "Lucía", testPass); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatalf("la invitación anterior sigue activa: %v", err)
	}
	if _, err := members.Accept(ctx, testIP, current, "Lucía", testPass); err != nil {
		t.Fatal(err)
	}
}

func TestWeakPasswordDoesNotConsumeInvitation(t *testing.T) {
	_, members, _, send := invite(t)
	token := send(testEmail)
	ctx := context.Background()
	var invalid *ValidationError
	if _, err := members.Accept(ctx, testIP, token, "Lucía", "corta"); !errors.As(err, &invalid) {
		t.Fatal(err)
	}
	if _, err := members.Accept(ctx, testIP, token, "Lucía", testPass); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationIsSingleUseUnderConcurrency(t *testing.T) {
	_, members, _, send := invite(t)
	token := send(testEmail)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		accepted int
	)
	for range 10 {
		wg.Go(func() {
			if _, err := members.Accept(context.Background(), testIP, token, "Lucía", testPass); err == nil {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if accepted != 1 {
		t.Fatalf("la invitación se aceptó %d veces", accepted)
	}
}

func TestDeactivatingInviterRevokesInvitations(t *testing.T) {
	f, members, actor, send := invite(t)
	token := send(testEmail)
	ctx := context.Background()
	if err := repositories.NewUsers(f.db.DB).SetActive(ctx, 1, actor.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := members.Accept(ctx, testIP, token, "Lucía", testPass); !errors.Is(err, ErrInvalidInvitation) {
		t.Fatal(err)
	}
}

func TestInvitationsAreRateLimited(t *testing.T) {
	_, members, actor, send := invite(t)
	for range invitationsPerWindow {
		send(testEmail)
	}
	var limited *RateLimitError
	if _, err := members.Invite(context.Background(), actor, 1, testEmail, models.RoleAgent); !errors.As(err, &limited) {
		t.Fatalf("se esperaba límite: %v", err)
	}
}
