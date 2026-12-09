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
}

// UserRow es una fila de la lista de usuarios.
type UserRow struct {
	Name     string
	Email    string
	RoleName string
	Active   bool
}

var pages = parse("home", "login", "register", "recovery", "reset",
	"organizations", "users", "accept", "error")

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
