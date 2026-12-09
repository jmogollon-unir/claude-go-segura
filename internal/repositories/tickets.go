package repositories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"ticketflow/internal/models"
)

var (
	// ErrInvalidAssignee indica que el usuario no puede atender el ticket.
	ErrInvalidAssignee = errors.New("agente no válido")
	errUnknownSort     = errors.New("columna de ordenación desconocida")
)

// TicketScope delimita los tickets que alguien puede ver. Se aplica a todas
// las consultas; el valor cero no restringe nada.
type TicketScope struct {
	OrganizationID *int64
	CreatorID      *int64
}

// TicketFilter son los filtros del listado, ya validados.
type TicketFilter struct {
	Text          string // en minúsculas
	Status        models.Status
	Priority      models.Priority
	Category      string
	Tag           string
	AssigneeID    *int64
	Unassigned    bool
	CreatedFrom   *time.Time // incluido
	CreatedBefore *time.Time // excluido
}

// sortColumns es la lista blanca de ordenación: el cliente elige una clave y
// solo la expresión constante asociada llega al SQL.
var sortColumns = map[string]string{
	"id":              "t.id",
	"organization_id": "t.organization_id",
	"title":           "t.title COLLATE NOCASE",
	"description":     "t.description COLLATE NOCASE",
	"priority":        "CASE t.priority WHEN 'low' THEN 1 WHEN 'medium' THEN 2 WHEN 'high' THEN 3 ELSE 4 END",
	"status": "CASE t.status WHEN 'open' THEN 1 WHEN 'in_progress' THEN 2 WHEN 'on_hold' THEN 3 " +
		"WHEN 'resolved' THEN 4 ELSE 5 END",
	"category":    "t.category",
	"creator_id":  "t.creator_id",
	"assignee_id": "t.assignee_id",
	"created_at":  "t.created_at",
	"updated_at":  "t.updated_at",
}

// IsSortColumn indica si se puede ordenar por la clave.
func IsSortColumn(key string) bool {
	_, ok := sortColumns[key]
	return ok
}

// where reúne condiciones constantes y sus argumentos.
type where struct {
	conditions []string
	args       []any
}

func (w *where) add(condition string, args ...any) {
	w.conditions = append(w.conditions, condition)
	w.args = append(w.args, args...)
}

func (w *where) sql() string {
	if len(w.conditions) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conditions, " AND ")
}

func scoped(scope TicketScope) *where {
	w := &where{}
	if scope.OrganizationID != nil {
		w.add("t.organization_id = ?", *scope.OrganizationID)
	}
	if scope.CreatorID != nil {
		w.add("t.creator_id = ?", *scope.CreatorID)
	}
	return w
}

// Tickets accede a las tablas tickets y ticket_tags.
type Tickets struct{ db *sql.DB }

// NewTickets crea el repositorio de tickets.
func NewTickets(db *sql.DB) *Tickets { return &Tickets{db: db} }

const ticketSelect = `SELECT t.id, t.organization_id, t.title, t.description, t.priority, t.status,
	t.category, t.creator_id, t.assignee_id, t.created_at, t.updated_at, t.closed_at,
	(SELECT group_concat(g.tag, ',' ORDER BY g.tag) FROM ticket_tags g WHERE g.ticket_id = t.id)
	FROM tickets t`

func scanTicket(row rowScanner) (models.Ticket, error) {
	var (
		t                models.Ticket
		assignee         sql.NullInt64
		tags             sql.NullString
		created, updated int64
		closed           sql.NullInt64
	)
	err := row.Scan(&t.ID, &t.OrganizationID, &t.Title, &t.Description, &t.Priority, &t.Status,
		&t.Category, &t.CreatorID, &assignee, &created, &updated, &closed, &tags)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Ticket{}, ErrNotFound
	}
	if err != nil {
		return models.Ticket{}, err
	}
	if assignee.Valid {
		t.AssigneeID = &assignee.Int64
	}
	t.Tags = []string{}
	if tags.Valid {
		t.Tags = strings.Split(tags.String, ",")
	}
	t.CreatedAt = time.Unix(created, 0).UTC()
	t.UpdatedAt = time.Unix(updated, 0).UTC()
	if closed.Valid {
		at := time.Unix(closed.Int64, 0).UTC()
		t.ClosedAt = &at
	}
	return t, nil
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func ticketByID(ctx context.Context, q queryer, scope TicketScope, id int64) (models.Ticket, error) {
	w := scoped(scope)
	w.add("t.id = ?", id)
	return scanTicket(q.QueryRowContext(ctx, ticketSelect+w.sql(), w.args...))
}

// Get devuelve un ticket visible dentro del ámbito.
func (r *Tickets) Get(ctx context.Context, scope TicketScope, id int64) (models.Ticket, error) {
	return ticketByID(ctx, r.db, scope, id)
}

// List devuelve una página de tickets y el total que cumple los filtros.
func (r *Tickets) List(ctx context.Context, scope TicketScope, f TicketFilter,
	sort string, desc bool, limit, offset int) ([]models.Ticket, int, error) {
	column, ok := sortColumns[sort]
	if !ok {
		return nil, 0, errUnknownSort
	}
	direction := " ASC"
	if desc {
		direction = " DESC"
	}

	w := scoped(scope)
	if f.Text != "" {
		// instr compara literalmente: no hay comodines que escapar.
		w.add("instr(t.search_text, ?) > 0", f.Text)
	}
	if f.Status != "" {
		w.add("t.status = ?", f.Status)
	}
	if f.Priority != "" {
		w.add("t.priority = ?", f.Priority)
	}
	if f.Category != "" {
		w.add("t.category = ?", f.Category)
	}
	if f.Tag != "" {
		w.add("EXISTS (SELECT 1 FROM ticket_tags g WHERE g.ticket_id = t.id AND g.tag = ?)", f.Tag)
	}
	if f.AssigneeID != nil {
		w.add("t.assignee_id = ?", *f.AssigneeID)
	}
	if f.Unassigned {
		w.add("t.assignee_id IS NULL")
	}
	if f.CreatedFrom != nil {
		w.add("t.created_at >= ?", f.CreatedFrom.Unix())
	}
	if f.CreatedBefore != nil {
		w.add("t.created_at < ?", f.CreatedBefore.Unix())
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tickets t`+w.sql(), w.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := ticketSelect + w.sql() + " ORDER BY " + column + direction + ", t.id" + direction + " LIMIT ? OFFSET ?"
	rows, err := r.db.QueryContext(ctx, query, append(w.args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	tickets := []models.Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, 0, err
		}
		tickets = append(tickets, t)
	}
	return tickets, total, rows.Err()
}

// CountByStatus cuenta los tickets del ámbito por estado.
func (r *Tickets) CountByStatus(ctx context.Context, scope TicketScope) (map[models.Status]int, error) {
	w := scoped(scope)
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.status, COUNT(*) FROM tickets t`+w.sql()+` GROUP BY t.status`, w.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[models.Status]int{}
	for _, s := range models.Statuses {
		counts[s] = 0
	}
	for rows.Next() {
		var (
			status models.Status
			n      int
		)
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		counts[status] = n
	}
	return counts, rows.Err()
}

// Create inserta un ticket con sus etiquetas, solo si la organización está activa.
func (r *Tickets) Create(ctx context.Context, t *models.Ticket) error {
	return inTx(ctx, r.db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO tickets (organization_id, title, description, search_text, priority, status,
			 category, creator_id, created_at, updated_at)
			 SELECT o.id, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM organizations o WHERE o.id = ? AND o.active = 1`,
			t.Title, t.Description, t.SearchText(), t.Priority, t.Status, t.Category, t.CreatorID,
			t.CreatedAt.Unix(), t.UpdatedAt.Unix(), t.OrganizationID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if t.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		return setTags(ctx, tx, t.ID, t.Tags)
	})
}

func setTags(ctx context.Context, tx *sql.Tx, ticketID int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM ticket_tags WHERE ticket_id = ?`, ticketID); err != nil {
		return err
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ticket_tags (ticket_id, tag) VALUES (?, ?)`, ticketID, tag); err != nil {
			return err
		}
	}
	return nil
}

// Update lee el ticket, aplica change y lo guarda en una sola transacción. Solo
// persiste los campos editables y el estado: nunca organización ni creador.
// change no debe consultar la base de datos.
func (r *Tickets) Update(ctx context.Context, scope TicketScope, id int64, now time.Time,
	change func(*models.Ticket) error) (models.Ticket, error) {
	var out models.Ticket
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		t, err := ticketByID(ctx, tx, scope, id)
		if err != nil {
			return err
		}
		if err := change(&t); err != nil {
			return err
		}
		t.UpdatedAt = time.Unix(now.Unix(), 0).UTC()
		// La fecha de cierre se fija al cerrar y se borra al reabrir.
		switch {
		case t.Status != models.StatusClosed:
			t.ClosedAt = nil
		case t.ClosedAt == nil:
			at := t.UpdatedAt
			t.ClosedAt = &at
		}
		var closedAt any
		if t.ClosedAt != nil {
			closedAt = t.ClosedAt.Unix()
		}
		if err := execOne(ctx, tx,
			`UPDATE tickets SET title = ?, description = ?, search_text = ?, priority = ?, status = ?,
			 category = ?, updated_at = ?, closed_at = ? WHERE id = ?`,
			t.Title, t.Description, t.SearchText(), t.Priority, t.Status, t.Category,
			t.UpdatedAt.Unix(), closedAt, id); err != nil {
			return err
		}
		if err := setTags(ctx, tx, id, t.Tags); err != nil {
			return err
		}
		out = t
		return nil
	})
	return out, err
}

// Assign asigna o libera el ticket y devuelve además el agente anterior. El agente debe ser un agente o
// administrador activo de la organización del ticket.
func (r *Tickets) Assign(ctx context.Context, scope TicketScope, id int64, assigneeID *int64,
	now time.Time) (models.Ticket, *int64, error) {
	var (
		out      models.Ticket
		previous *int64
	)
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		t, err := ticketByID(ctx, tx, scope, id)
		if err != nil {
			return err
		}
		previous = t.AssigneeID
		if assigneeID != nil {
			var valid bool
			if err := tx.QueryRowContext(ctx,
				`SELECT EXISTS (SELECT 1 FROM users WHERE id = ? AND organization_id = ? AND active = 1
				 AND role IN ('agent', 'org_admin'))`, *assigneeID, t.OrganizationID).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return ErrInvalidAssignee
			}
		}
		t.AssigneeID = assigneeID
		t.UpdatedAt = time.Unix(now.Unix(), 0).UTC()
		out = t
		return execOne(ctx, tx, `UPDATE tickets SET assignee_id = ?, updated_at = ? WHERE id = ?`,
			assigneeID, t.UpdatedAt.Unix(), id)
	})
	return out, previous, err
}

// Delete elimina un ticket del ámbito y lo devuelve tal como estaba.
func (r *Tickets) Delete(ctx context.Context, scope TicketScope, id int64) (models.Ticket, error) {
	var deleted models.Ticket
	err := inTx(ctx, r.db, func(tx *sql.Tx) error {
		var err error
		if deleted, err = ticketByID(ctx, tx, scope, id); err != nil {
			return err
		}
		return execOne(ctx, tx, `DELETE FROM tickets WHERE id = ?`, id)
	})
	return deleted, err
}

// SummaryByAgent cuenta, por agente asignado, los tickets del ámbito creados y
// cerrados en el periodo [from, before).
func (r *Tickets) SummaryByAgent(ctx context.Context, scope TicketScope, from, before time.Time,
	limit int) ([]models.AgentSummary, error) {
	w := scoped(scope)
	w.add("((t.created_at >= ? AND t.created_at < ?) OR (t.closed_at >= ? AND t.closed_at < ?))",
		from.Unix(), before.Unix(), from.Unix(), before.Unix())
	args := append([]any{from.Unix(), before.Unix(), from.Unix(), before.Unix()}, w.args...)
	rows, err := r.db.QueryContext(ctx,
		`SELECT t.assignee_id, COALESCE(u.name, ''),
		 SUM(CASE WHEN t.created_at >= ? AND t.created_at < ? THEN 1 ELSE 0 END),
		 SUM(CASE WHEN t.closed_at >= ? AND t.closed_at < ? THEN 1 ELSE 0 END)
		 FROM tickets t LEFT JOIN users u ON u.id = t.assignee_id`+w.sql()+`
		 GROUP BY t.assignee_id, u.name ORDER BY t.assignee_id IS NULL, u.name, t.assignee_id LIMIT ?`,
		append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AgentSummary{}
	for rows.Next() {
		var (
			s  models.AgentSummary
			id sql.NullInt64
		)
		if err := rows.Scan(&id, &s.Agent, &s.Opened, &s.Closed); err != nil {
			return nil, err
		}
		if id.Valid {
			s.AgentID = &id.Int64
		} else {
			s.Agent = "Sin asignar"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
