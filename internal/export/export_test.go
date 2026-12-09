package export

import (
	"encoding/csv"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSafeCell(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		"texto normal":           "texto normal",
		"a=b, 2+2 y x@y.es":      "a=b, 2+2 y x@y.es",
		"=1+1":                   "'=1+1",
		"+34 600":                "'+34 600",
		"-2":                     "'-2",
		"@SUM(A1)":               "'@SUM(A1)",
		"\t=1":                   "'\t'=1",
		"  =1":                   "  '=1",
		"＝1":                     "'＝1",
		"\r=1":                   "' '=1",
		"\n@x":                   "' '@x",
		"nota\n=HYPERLINK(\"\")": "nota =HYPERLINK(\"\")",
		"a;=cmd|' /C calc'!A0":   "a;'=cmd|' /C calc'!A0",
		"a; ;-1":                 "a; ;'-1",
		"a\t+1":                  "a\t'+1",
	}
	for in, want := range cases {
		if got := SafeCell(in); got != want {
			t.Errorf("SafeCell(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}

func TestCSVNeutralizesEveryCell(t *testing.T) {
	data, err := CSV([]string{"=cabecera"}, [][]string{{"=1"}, {"con \"comillas\", y coma"}}, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\uFEFF"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if records[0][0] != "'=cabecera" || records[1][0] != "'=1" || records[2][0] != `con "comillas", y coma` {
		t.Fatalf("%q", records)
	}
}

func TestSizeLimit(t *testing.T) {
	big := [][]string{{strings.Repeat("a", 5000)}}
	if _, err := CSV([]string{"x"}, big, 1000); !errors.Is(err, ErrTooLarge) {
		t.Errorf("CSV: %v", err)
	}
	doc := Document{Title: "t", Columns: []Column{{Title: "c", Width: 100}}, Rows: big}
	if _, err := PDF(doc, time.Now(), 100); !errors.Is(err, ErrTooLarge) {
		t.Errorf("PDF: %v", err)
	}
	if _, err := ZIP([]File{{Name: "a.csv", Data: []byte("abc")}}, time.Now(), 10); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ZIP: %v", err)
	}
}
