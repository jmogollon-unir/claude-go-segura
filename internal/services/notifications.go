package services

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"ticketflow/internal/mail"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// Tipos de notificación.
const (
	NotifyAssigned = "ticket.assigned"
	NotifyStatus   = "ticket.status_changed"
	NotifyInvited  = "user.invited"
)

// Notifier avisa a los usuarios por correo y guarda cada aviso. Los textos solo
// llevan el número de ticket y valores fijos: nunca títulos, descripciones,
// nombres ni otros datos escritos por usuarios.
type Notifier struct {
	repo    *repositories.Notifications
	users   *repositories.Users
	mailer  mail.Sender
	baseURL string
	now     func() time.Time
}

// NewNotifier crea el servicio de notificaciones; now nil usa time.Now.
func NewNotifier(repo *repositories.Notifications, users *repositories.Users, mailer mail.Sender,
	baseURL string, now func() time.Time) *Notifier {
	if now == nil {
		now = time.Now
	}
	return &Notifier{repo: repo, users: users, mailer: mailer, baseURL: baseURL, now: now}
}

// ticketAssigned avisa al agente asignado.
func (n *Notifier) ticketAssigned(ctx context.Context, actorID int64, t models.Ticket) {
	if t.AssigneeID == nil {
		return
	}
	n.ticket(ctx, actorID, *t.AssigneeID, t.ID, NotifyAssigned,
		fmt.Sprintf("Se te ha asignado el ticket #%d.", t.ID))
}

// statusChanged avisa al creador y al agente asignado.
func (n *Notifier) statusChanged(ctx context.Context, actorID int64, t models.Ticket) {
	message := fmt.Sprintf("El ticket #%d ha cambiado de estado a %s.", t.ID, statusLabels[t.Status])
	n.ticket(ctx, actorID, t.CreatorID, t.ID, NotifyStatus, message)
	if t.AssigneeID != nil && *t.AssigneeID != t.CreatorID {
		n.ticket(ctx, actorID, *t.AssigneeID, t.ID, NotifyStatus, message)
	}
}

// ticket notifica un cambio salvo a quien lo hizo y a las cuentas inactivas.
func (n *Notifier) ticket(ctx context.Context, actorID, userID, ticketID int64, kind, message string) {
	if userID == actorID {
		return
	}
	ctx = context.WithoutCancel(ctx)
	user, err := n.users.ByID(ctx, userID)
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo notificar", "user_id", userID, "error", err)
		return
	}
	if !user.CanSignIn() {
		return
	}
	n.save(ctx, models.Notification{UserID: userID, Type: kind, TicketID: &ticketID, Message: message})
	if err := n.mailer.Send(ctx, mail.Message{
		To:      user.Email,
		Subject: fmt.Sprintf("TicketFlow: novedades en el ticket #%d", ticketID),
		Body: fmt.Sprintf("%s\nInicia sesión para ver los detalles: %s/app/tickets/%d",
			message, n.baseURL, ticketID),
	}); err != nil {
		slog.ErrorContext(ctx, "no se pudo enviar el correo", "user_id", userID, "error", err)
	}
}

func (n *Notifier) save(ctx context.Context, notification models.Notification) {
	notification.CreatedAt = n.now()
	if err := n.repo.Add(context.WithoutCancel(ctx), notification); err != nil {
		slog.ErrorContext(ctx, "no se pudo guardar la notificación", "user_id", notification.UserID, "error", err)
	}
}

// NotificationPage es una página de notificaciones.
type NotificationPage struct {
	Notifications []models.Notification `json:"notifications"`
	Page          int                   `json:"page"`
	PageSize      int                   `json:"page_size"`
	Total         int                   `json:"total"`
}

// List devuelve las notificaciones del propio actor; no hay forma de pedir las
// de otro usuario.
func (n *Notifier) List(ctx context.Context, actor models.User, page, size string) (NotificationPage, error) {
	out := NotificationPage{Notifications: []models.Notification{}}
	var err error
	if out.Page, out.PageSize, err = parsePage(page, size); err != nil {
		return out, err
	}
	out.Notifications, out.Total, err = n.repo.ByUser(ctx, actor.ID, out.PageSize, (out.Page-1)*out.PageSize)
	return out, err
}
