// Package export genera los archivos de descarga a partir de tablas de texto.
// No sabe nada de usuarios ni de permisos: recibe solo los datos ya filtrados.
package export

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"
)

// ErrTooLarge indica que el archivo supera el tamaño máximo.
var ErrTooLarge = errors.New("la exportación supera el tamaño máximo")

// buffer acumula como máximo limit bytes.
type buffer struct {
	bytes.Buffer
	limit int
}

func (b *buffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, ErrTooLarge
	}
	return b.Buffer.Write(p)
}

// formulaTriggers son los caracteres con los que una hoja de cálculo puede
// interpretar una celda como fórmula, incluidas las variantes de ancho completo.
const formulaTriggers = "=+-@\t＝＋－＠"

var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ")

// SafeCell neutraliza la inyección de fórmulas anteponiendo un apóstrofo. No
// basta con mirar el inicio: una hoja configurada con ";" o tabulador como
// separador partiría la celda, así que se protege también cada fragmento, y los
// saltos de línea se sustituyen por espacios para que no inicien filas nuevas.
func SafeCell(s string) string {
	startsWithBreak := strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n")
	s = lineBreaks.Replace(s)
	var out strings.Builder
	if startsWithBreak {
		out.WriteByte('\'')
	}
	atStart := true
	for _, r := range s {
		if atStart && strings.ContainsRune(formulaTriggers, r) {
			out.WriteByte('\'')
		}
		out.WriteRune(r)
		switch r {
		case ';', '\t':
			atStart = true
		case ' ':
		default:
			atStart = false
		}
	}
	return out.String()
}

// CSV genera un CSV UTF-8 (con BOM, para Excel) con todas las celdas
// neutralizadas.
func CSV(header []string, rows [][]string, limit int) ([]byte, error) {
	out := &buffer{limit: limit}
	if _, err := io.WriteString(out, "\uFEFF"); err != nil {
		return nil, err
	}
	w := csv.NewWriter(out)
	w.UseCRLF = true
	write := func(record []string) error {
		safe := make([]string, len(record))
		for i, cell := range record {
			safe[i] = SafeCell(cell)
		}
		return w.Write(safe)
	}
	if err := write(header); err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Column es una columna de la tabla del PDF; Width está en milímetros.
type Column struct {
	Title string
	Width float64
}

// Document es un informe tabular.
type Document struct {
	Title    string
	Subtitle string
	Columns  []Column
	Rows     [][]string
}

const rowHeight = 6

// PDF genera el informe en A4 apaisado. Las fuentes estándar cubren cp1252
// (incluye el español); otros caracteres se muestran como un punto.
func PDF(doc Document, created time.Time, limit int) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetCreationDate(created)
	pdf.SetModificationDate(created)
	translate := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetTitle(doc.Title, true)
	pdf.SetAutoPageBreak(false, 10)

	header := func() {
		pdf.AddPage()
		pdf.SetFont("Helvetica", "B", 14)
		pdf.CellFormat(0, 8, translate(doc.Title), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 9)
		pdf.CellFormat(0, 6, translate(doc.Subtitle), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "B", 10)
		for _, c := range doc.Columns {
			pdf.CellFormat(c.Width, rowHeight, translate(c.Title), "B", 0, "L", false, 0, "")
		}
		pdf.Ln(rowHeight)
		pdf.SetFont("Helvetica", "", 10)
	}

	header()
	_, pageHeight := pdf.GetPageSize()
	for _, row := range doc.Rows {
		if pdf.GetY()+rowHeight > pageHeight-10 {
			header()
		}
		for i, c := range doc.Columns {
			pdf.CellFormat(c.Width, rowHeight, fit(pdf, translate(row[i]), c.Width-2), "", 0, "L", false, 0, "")
		}
		pdf.Ln(rowHeight)
	}

	out := &buffer{limit: limit}
	if err := pdf.Output(out); err != nil {
		if errors.Is(err, ErrTooLarge) {
			return nil, ErrTooLarge
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// fit recorta el texto, ya en cp1252 (un byte por carácter), al ancho dado.
func fit(pdf *fpdf.Fpdf, text string, width float64) string {
	if pdf.GetStringWidth(text) <= width {
		return text
	}
	for len(text) > 0 && pdf.GetStringWidth(text+"...") > width {
		text = text[:len(text)-1]
	}
	return text + "..."
}

// File es una entrada de un ZIP. Name lo decide siempre el servidor.
type File struct {
	Name string
	Data []byte
}

// ZIP empaqueta los archivos.
func ZIP(files []File, modified time.Time, limit int) ([]byte, error) {
	out := &buffer{limit: limit}
	w := zip.NewWriter(out)
	for _, f := range files {
		entry, err := w.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: modified})
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
