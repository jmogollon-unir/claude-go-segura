// Package templates contiene las plantillas y estilos del panel web.
package templates

import (
	"embed"
	"html/template"
	"io"
	"io/fs"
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
}

var pages = parse("home", "login", "register", "recovery", "reset")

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
