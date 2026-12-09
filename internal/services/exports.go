package services

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ticketflow/internal/export"
	"ticketflow/internal/models"
	"ticketflow/internal/repositories"
)

// fileName admite solo letras y números ASCII, guiones y guiones bajos: sin
// puntos, espacios ni separadores de ruta. La extensión la pone el servidor.
var fileName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Formatos de exportación.
const (
	FormatCSV = "csv"
	FormatPDF = "pdf"
	FormatZIP = "zip"
)

var contentTypes = map[string]string{
	FormatCSV: "text/csv; charset=utf-8",
	FormatPDF: "application/pdf",
	FormatZIP: "application/zip",
}

// ExportLimits acota el coste de una exportación.
type ExportLimits struct {
	MaxRows  int
	MaxBytes int // también por cada archivo dentro de un ZIP, sin comprimir
}

// File es una descarga lista para enviar.
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// MonthlyReport es el resumen de un mes natural en UTC.
type MonthlyReport struct {
	Month  string                `json:"month"`
	Agents []models.AgentSummary `json:"agents"`
}

// Exports genera las descargas con los mismos permisos que el módulo de tickets.
type Exports struct {
	repo   *repositories.Tickets
	audit  *Auditor
	limits ExportLimits
	now    func() time.Time
}

// NewExports crea el servicio de exportación; now nil usa time.Now.
func NewExports(repo *repositories.Tickets, audit *Auditor, limits ExportLimits, now func() time.Time) *Exports {
	if now == nil {
		now = time.Now
	}
	return &Exports{repo: repo, audit: audit, limits: limits, now: now}
}

// checkOutput valida formato y nombre antes de consultar nada.
func (s *Exports) checkOutput(format, name, defaultName string) (string, error) {
	if _, ok := contentTypes[format]; !ok {
		return "", &ValidationError{"el formato debe ser csv, pdf o zip"}
	}
	if name == "" {
		return defaultName, nil
	}
	if !fileName.MatchString(name) {
		return "", &ValidationError{"el nombre solo admite letras sin tilde, números, guiones y guiones bajos (máximo 64)"}
	}
	return name, nil
}

// build genera el archivo en el formato pedido.
func (s *Exports) build(format, name string, header []string, rows [][]string, doc export.Document) (File, error) {
	var (
		now  = s.now().UTC()
		data []byte
		err  error
	)
	asCSV := func() ([]byte, error) { return export.CSV(header, rows, s.limits.MaxBytes) }
	asPDF := func() ([]byte, error) { return export.PDF(doc, now, s.limits.MaxBytes) }
	switch format {
	case FormatCSV:
		data, err = asCSV()
	case FormatPDF:
		data, err = asPDF()
	case FormatZIP:
		var table, report []byte
		if table, err = asCSV(); err == nil {
			report, err = asPDF()
		}
		if err == nil {
			data, err = export.ZIP([]export.File{
				{Name: name + "." + FormatCSV, Data: table},
				{Name: name + "." + FormatPDF, Data: report},
			}, now, s.limits.MaxBytes)
		}
	}
	if errors.Is(err, export.ErrTooLarge) {
		return File{}, &ExportTooLargeError{"la exportación supera el tamaño máximo; acota los filtros"}
	}
	if err != nil {
		return File{}, fmt.Errorf("generar la exportación: %w", err)
	}
	return File{Name: name + "." + format, ContentType: contentTypes[format], Data: data}, nil
}

var (
	statusLabels = map[models.Status]string{
		models.StatusOpen: "Abierto", models.StatusInProgress: "En progreso", models.StatusOnHold: "En espera",
		models.StatusResolved: "Resuelto", models.StatusClosed: "Cerrado",
	}
	priorityLabels = map[models.Priority]string{
		models.PriorityLow: "Baja", models.PriorityMedium: "Media",
		models.PriorityHigh: "Alta", models.PriorityUrgent: "Urgente",
	}
)

// Tickets exporta todos los tickets visibles que cumplen los filtros. La
// paginación se ignora; si hay demasiados se rechaza en lugar de truncar.
func (s *Exports) Tickets(ctx context.Context, actor models.User, q TicketQuery, format, name string) (File, error) {
	name, err := s.checkOutput(format, name, "tickets-"+s.now().UTC().Format("20060102"))
	if err != nil {
		return File{}, err
	}
	filter, sort, desc, err := parseCriteria(q)
	if err != nil {
		return File{}, err
	}

	var tickets []models.Ticket
	if scope, ok := scopeFor(actor); ok {
		var total int
		tickets, total, err = s.repo.List(ctx, scope, filter, sort, desc, s.limits.MaxRows, 0)
		if err != nil {
			return File{}, err
		}
		if total > s.limits.MaxRows {
			return File{}, &ExportTooLargeError{fmt.Sprintf(
				"hay %d tickets y el máximo por exportación es %d; acota los filtros", total, s.limits.MaxRows)}
		}
	}

	header := []string{"id", "organization_id", "title", "description", "priority", "status", "category",
		"tags", "creator_id", "assignee_id", "created_at", "updated_at", "closed_at"}
	doc := export.Document{
		Title:    "Resumen de tickets",
		Subtitle: fmt.Sprintf("%d tickets · generado el %s", len(tickets), s.now().UTC().Format("02/01/2006 15:04 UTC")),
		Columns:  []export.Column{{Title: "Título", Width: 175}, {Title: "Estado", Width: 35}, {Title: "Prioridad", Width: 30}, {Title: "Fecha", Width: 30}},
	}
	rows := make([][]string, 0, len(tickets))
	for _, t := range tickets {
		assignee, closed := "", ""
		if t.AssigneeID != nil {
			assignee = strconv.FormatInt(*t.AssigneeID, 10)
		}
		if t.ClosedAt != nil {
			closed = t.ClosedAt.Format(time.RFC3339)
		}
		rows = append(rows, []string{
			strconv.FormatInt(t.ID, 10), strconv.FormatInt(t.OrganizationID, 10), t.Title, t.Description,
			string(t.Priority), string(t.Status), t.Category, strings.Join(t.Tags, ","),
			strconv.FormatInt(t.CreatorID, 10), assignee,
			t.CreatedAt.Format(time.RFC3339), t.UpdatedAt.Format(time.RFC3339), closed,
		})
		doc.Rows = append(doc.Rows, []string{
			t.Title, statusLabels[t.Status], priorityLabels[t.Priority], t.CreatedAt.Format("02/01/2006"),
		})
	}
	file, err := s.build(format, name, header, rows, doc)
	if err != nil {
		return File{}, err
	}
	return s.audited(ctx, actor, ActionExportTickets, file, map[string]any{
		"format": format, "file": file.Name, "rows": len(rows), "filters": q.filters(),
	})
}

// audited entrega el archivo solo si la descarga ha quedado registrada.
func (s *Exports) audited(ctx context.Context, actor models.User, action string, file File,
	details map[string]any) (File, error) {
	if err := s.audit.Record(ctx, entry(actor.ID, action, entityExport, 0, actor.OrganizationID, details)); err != nil {
		return File{}, err
	}
	return file, nil
}

// filters devuelve los filtros usados, para la auditoría.
func (q TicketQuery) filters() map[string]string {
	out := map[string]string{}
	for key, value := range map[string]string{
		"q": q.Text, "status": q.Status, "priority": q.Priority, "category": q.Category, "tag": q.Tag,
		"assignee": q.Assignee, "created_from": q.CreatedFrom, "created_to": q.CreatedTo,
	} {
		if value != "" {
			out[key] = value
		}
	}
	return out
}

// Monthly resume por agente los tickets creados y cerrados en un mes (AAAA-MM;
// vacío es el actual). Es información de gestión: solo para el personal de
// soporte, y limitada a los tickets que cada uno puede ver.
func (s *Exports) Monthly(ctx context.Context, actor models.User, month string) (MonthlyReport, error) {
	scope, ok := scopeFor(actor)
	if !ok || !IsStaff(actor) {
		return MonthlyReport{}, ErrForbidden
	}
	if month == "" {
		month = s.now().UTC().Format("2006-01")
	}
	from, err := time.Parse("2006-01", month)
	if err != nil {
		return MonthlyReport{}, &ValidationError{"el mes debe tener el formato AAAA-MM"}
	}
	agents, err := s.repo.SummaryByAgent(ctx, scope, from, from.AddDate(0, 1, 0), s.limits.MaxRows+1)
	if err != nil {
		return MonthlyReport{}, err
	}
	if len(agents) > s.limits.MaxRows {
		return MonthlyReport{}, &ExportTooLargeError{"el informe supera el número máximo de filas"}
	}
	return MonthlyReport{Month: month, Agents: agents}, nil
}

// MonthlyFile exporta el informe mensual.
func (s *Exports) MonthlyFile(ctx context.Context, actor models.User, month, format, name string) (File, error) {
	// El rol se comprueba antes que los parámetros.
	report, err := s.Monthly(ctx, actor, month)
	if err != nil {
		return File{}, err
	}
	name, err = s.checkOutput(format, name, "informe-"+report.Month)
	if err != nil {
		return File{}, err
	}
	header := []string{"agent_id", "agent", "opened", "closed"}
	doc := export.Document{
		Title:    "Resumen mensual por agente",
		Subtitle: "Mes " + report.Month + " (UTC)",
		Columns: []export.Column{
			{Title: "Agente", Width: 150}, {Title: "Abiertos", Width: 40}, {Title: "Cerrados", Width: 40},
		},
	}
	rows := make([][]string, 0, len(report.Agents))
	for _, a := range report.Agents {
		id := ""
		if a.AgentID != nil {
			id = strconv.FormatInt(*a.AgentID, 10)
		}
		opened, closed := strconv.Itoa(a.Opened), strconv.Itoa(a.Closed)
		rows = append(rows, []string{id, a.Agent, opened, closed})
		doc.Rows = append(doc.Rows, []string{a.Agent, opened, closed})
	}
	file, err := s.build(format, name, header, rows, doc)
	if err != nil {
		return File{}, err
	}
	return s.audited(ctx, actor, ActionExportReport, file, map[string]any{
		"format": format, "file": file.Name, "month": report.Month,
	})
}
