// Command ticketflow arranca el servidor de TicketFlow.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"ticketflow/internal/config"
	"ticketflow/internal/database"
	"ticketflow/internal/handlers"
	"ticketflow/internal/logging"
	"ticketflow/internal/mail"
	"ticketflow/internal/repositories"
	"ticketflow/internal/services"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Log estructurado y saneado desde el primer mensaje.
	slog.SetDefault(logging.New(os.Stderr, slog.LevelInfo))
	if err := run(ctx); err != nil {
		slog.Error("ticketflow", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuración: %w", err)
	}

	slog.SetDefault(logging.New(os.Stderr, cfg.LogLevel))

	db, err := database.Open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	seedHash := ""
	if cfg.SeedPassword != "" {
		if err := services.ValidatePassword(cfg.SeedPassword, "", ""); err != nil {
			return fmt.Errorf("TICKETFLOW_SEED_PASSWORD: %w", err)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(cfg.SeedPassword), cfg.BcryptCost)
		if err != nil {
			return fmt.Errorf("TICKETFLOW_SEED_PASSWORD: %w", err)
		}
		seedHash = string(hash)
	} else {
		slog.Warn("sin TICKETFLOW_SEED_PASSWORD: las cuentas de prueba no pueden iniciar sesión")
	}
	if err := database.LoadFixtures(ctx, db, os.DirFS(cfg.FixturesDir), seedHash); err != nil {
		return fmt.Errorf("cargar fixtures: %w", err)
	}

	var (
		users   = repositories.NewUsers(db.DB)
		orgs    = repositories.NewOrganizations(db.DB)
		mailbox = &mail.Memory{}
		auditor = services.NewAuditor(repositories.NewAudit(db.DB), nil)
	)
	notifier := services.NewNotifier(repositories.NewNotifications(db.DB), users, mailbox, cfg.BaseURL, nil)
	auth, err := services.NewAuth(
		users, repositories.NewSessions(db.DB),
		repositories.NewRecoveryCodes(db.DB), mailbox, auditor,
		services.Options{
			BcryptCost:       cfg.BcryptCost,
			TokenTTL:         cfg.TokenTTL,
			RecoveryTTL:      cfg.RecoveryTTL,
			MaxLoginAttempts: cfg.MaxLoginAttempts,
			RateWindow:       cfg.RateWindow,
		})
	if err != nil {
		return err
	}

	members := services.NewMembers(users, orgs, repositories.NewInvitations(db.DB), mailbox,
		auditor, notifier,
		services.MembersOptions{
			BcryptCost:    cfg.BcryptCost,
			InvitationTTL: cfg.InvitationTTL,
			AcceptLimit:   cfg.MaxLoginAttempts * 4,
			RateWindow:    cfg.RateWindow,
			BaseURL:       cfg.BaseURL,
		})

	ticketRepo := repositories.NewTickets(db.DB)
	exports := services.NewExports(ticketRepo, auditor,
		services.ExportLimits{MaxRows: cfg.ExportMaxRows, MaxBytes: cfg.ExportMaxBytes}, nil)

	server := &http.Server{
		Addr: cfg.Addr,
		Handler: handlers.New(handlers.Services{
			Auth: auth, Organizations: services.NewOrganizations(orgs, auditor), Members: members,
			Tickets: services.NewTickets(ticketRepo, users, auditor, notifier, nil),
			Exports: exports, Audit: auditor, Notifications: notifier,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("escuchando", "addr", cfg.Addr, "tls", cfg.TLSCertFile != "")
		if cfg.TLSCertFile != "" {
			errCh <- server.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			errCh <- server.ListenAndServe()
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
