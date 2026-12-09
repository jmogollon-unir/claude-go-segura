// Package templates contiene las plantillas y estilos del panel web.
package templates

import (
	"embed"
	"html/template"
	"io"
	"io/fs"

	"ticketflow/internal/models"
)

//go:embed *.html static
var files embed.FS

// Page son los datos que recibe una plantilla. Nunca incluye contraseñas.
type Page struct {
	Error    string
	Notice   string
	Email    string
	Name     string
	RoleName string

	CSRF          string // token de los formularios autenticados
	Token         string // token de invitación
	ShowUsers     bool   // solo decide qué enlaces se muestran, no autoriza
	Organization  models.Organization
	Organizations []models.Organization
	Users         []UserRow
	Tickets       *Tickets // datos de las páginas de tickets
	Export        *Export  // datos de la página de exportación
	Audit         *Audit   // datos de la página de auditoría
}

// Audit son los datos de la página de auditoría.
type Audit struct {
	Actions              []Option
	Rows                 []AuditRow
	Total, Number, Pages int
	PrevURL, NextURL     string
}

// AuditRow es una entrada de la auditoría.
type AuditRow struct {
	When    string
	Actor   string
	Action  string
	Entity  string
	Details string
}

// Export son los datos de los formularios de exportación.
type Export struct {
	Text, Category, Tag          string
	CreatedFrom, CreatedTo       string
	Name, Month                  string
	Statuses, Priorities, Agents []Option
	Formats                      []Option
	CanReport                    bool // personal de soporte
}

// Option es una opción de un desplegable.
type Option struct {
	Value    string
	Label    string
	Selected bool
}

// TicketRow es una fila del listado.
type TicketRow struct {
	ID        int64
	Title     string
	Priority  string
	Status    string
	Category  string
	Tags      string
	Assignee  string
	CreatedAt string
}

// Tickets reúne los datos del listado y del formulario de tickets.
type Tickets struct {
	// Listado y filtros.
	Rows                      []TicketRow
	Counts                    []Option // Label: estado; Value: número
	Total, Number, Pages      int
	PrevURL, NextURL          string
	Text, Category, Tag       string
	CreatedFrom, CreatedTo    string
	Statuses, Priorities      []Option
	Agents, Sorts, Directions []Option
	CanFilterByAgent          bool

	// Formulario; ID cero significa alta.
	ID            int64
	Title         string
	Description   string
	TagList       string
	Organizations []Option // solo para el administrador global en el alta
	CurrentStatus string
	CanAssign     bool
}

// UserRow es una fila de la lista de usuarios.
type UserRow struct {
	Name     string
	Email    string
	RoleName string
	Active   bool
}

var pages = parse("home", "login", "register", "recovery", "reset",
	"organizations", "users", "accept", "error", "tickets", "ticket_form", "export", "audit")

func parse(names ...string) map[string]*template.Template {
	out := make(map[string]*template.Template, len(names))
	for _, n := range names {
		out[n] = template.Must(template.ParseFS(files, "layout.html", n+".html"))
	}
	return out
}

// Render escribe la página indicada.
func Render(w io.Writer, name string, data Page) error {
	return pages[name].ExecuteTemplate(w, "layout", data)
}

// Static devuelve los archivos estáticos.
func Static() fs.FS {
	sub, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // imposible: el directorio está embebido
	}
	return sub
}
