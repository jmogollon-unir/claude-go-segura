package services

import (
	"context"
	"errors"
	"strings"

	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Organizations gestiona las organizaciones. Todas sus operaciones están
// reservadas al administrador global.
type Organizations struct{ repo *repositories.Organizations }

// NewOrganizations crea el servicio de organizaciones.
func NewOrganizations(repo *repositories.Organizations) *Organizations {
	return &Organizations{repo: repo}
}

func requireGlobalAdmin(actor models.User) error {
	if actor.Role != models.RoleGlobalAdmin {
		return ErrForbidden
	}
	return nil
}

// Create da de alta una organización.
func (s *Organizations) Create(ctx context.Context, actor models.User, name string) (models.Organization, error) {
	if err := requireGlobalAdmin(actor); err != nil {
		return models.Organization{}, err
	}
	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return models.Organization{}, err
	}
	org, err := s.repo.Create(ctx, name)
	if errors.Is(err, repositories.ErrDuplicateName) {
		return models.Organization{}, &ConflictError{"ya existe una organización con ese nombre"}
	}
	return org, err
}

// List devuelve todas las organizaciones.
func (s *Organizations) List(ctx context.Context, actor models.User) ([]models.Organization, error) {
	if err := requireGlobalAdmin(actor); err != nil {
		return nil, err
	}
	return s.repo.List(ctx)
}

// Get devuelve una organización.
func (s *Organizations) Get(ctx context.Context, actor models.User, id int64) (models.Organization, error) {
	if err := requireGlobalAdmin(actor); err != nil {
		return models.Organization{}, err
	}
	org, err := s.repo.ByID(ctx, id)
	return org, notFound(err)
}

// Deactivate desactiva una organización y expulsa a sus usuarios.
func (s *Organizations) Deactivate(ctx context.Context, actor models.User, id int64) error {
	if err := requireGlobalAdmin(actor); err != nil {
		return err
	}
	return notFound(s.repo.Deactivate(ctx, id))
}

// notFound traduce el error del repositorio al del servicio.
func notFound(err error) error {
	if errors.Is(err, repositories.ErrNotFound) {
		return ErrNotFound
	}
	return err
}
