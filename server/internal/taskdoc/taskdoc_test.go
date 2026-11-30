package taskdoc

import (
	"errors"
	"strings"
	"testing"
)

// legacyDoc is the shape Orbit wrote before the task sheet existed.
const legacyDoc = `# Tarea: PRJ-101

- **ID Bubble:` + "`demo-prj-101`" + `
- **Rama:** ` + "`feature/PRJ-101`" + `

## Objetivo
Arreglar el cálculo del total.

## Requerimientos
- [ ] El total incluye impuestos
- [x] Hay una prueba
`

func TestParseSection(t *testing.T) {
	for _, ok := range []string{"description", " Criteria ", "NOTES"} {
		if _, err := ParseSection(ok); err != nil {
			t.Errorf("ParseSection(%q) = %v", ok, err)
		}
	}
	if _, err := ParseSection("otra"); !errors.Is(err, ErrUnknownSection) {
		t.Errorf("ParseSection(otra) err = %v", err)
	}
}

func TestSectionBodyUsesAliases(t *testing.T) {
	if got := SectionBody(legacyDoc, SectionDescription); got != "Arreglar el cálculo del total." {
		t.Errorf("description = %q", got)
	}
	if got := SectionBody(legacyDoc, SectionCriteria); got != "- [ ] El total incluye impuestos\n- [x] Hay una prueba" {
		t.Errorf("criteria = %q", got)
	}
	if got := SectionBody(legacyDoc, SectionNotes); got != "" {
		t.Errorf("notes = %q", got)
	}
	accented := "# T\n\n## Descripción de la tarea:\nHola\n\n## Criterios de Aceptación\n- [ ] a\n"
	if got := SectionBody(accented, SectionDescription); got != "Hola" {
		t.Errorf("accented description = %q", got)
	}
	if got := SectionBody(accented, SectionCriteria); got != "- [ ] a" {
		t.Errorf("accented criteria = %q", got)
	}
}

func TestReplaceExistingSectionKeepsHeadingAndTheRest(t *testing.T) {
	got, err := ReplaceSection(legacyDoc, SectionDescription, "Nueva descripción\n\ncon dos párrafos")
	if err != nil {
		t.Fatal(err)
	}
	want := "# Tarea: PRJ-101\n\n- **ID Bubble:`demo-prj-101`\n- **Rama:** `feature/PRJ-101`\n\n" +
		"## Objetivo\n\nNueva descripción\n\ncon dos párrafos\n\n" +
		"## Requerimientos\n- [ ] El total incluye impuestos\n- [x] Hay una prueba\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestReplaceMissingSectionInsertsInOrder(t *testing.T) {
	doc := "# Tarea: X\n\n- meta\n\n## Requerimientos\n- [ ] a\n\n## Otra cosa\ntexto\n"

	got, err := ReplaceSection(doc, SectionDescription, "Desc")
	if err != nil {
		t.Fatal(err)
	}
	want := "# Tarea: X\n\n- meta\n\n## Descripción\n\nDesc\n\n## Requerimientos\n- [ ] a\n\n## Otra cosa\ntexto\n"
	if got != want {
		t.Errorf("description:\n%s\nwant:\n%s", got, want)
	}

	got, err = ReplaceSection(doc, SectionNotes, "Mis notas")
	if err != nil {
		t.Fatal(err)
	}
	want = doc + "\n## Notas de trabajo\n\nMis notas\n"
	if got != want {
		t.Errorf("notes:\n%s\nwant:\n%s", got, want)
	}

	got, err = ReplaceSection("", SectionCriteria, "- [ ] uno")
	if err != nil {
		t.Fatal(err)
	}
	if got != "## Criterios de aceptación\n\n- [ ] uno\n" {
		t.Errorf("empty doc: %q", got)
	}
}

func TestReplaceSectionWithEmptyBodyKeepsHeading(t *testing.T) {
	got, err := ReplaceSection("# T\n\n## Notas de trabajo\n\nviejo\n", SectionNotes, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if got != "# T\n\n## Notas de trabajo\n" {
		t.Errorf("got %q", got)
	}
}

func TestHeadingsInsideCodeFencesAreIgnored(t *testing.T) {
	doc := "# T\n\n## Notas\n\n```md\n## Descripción\n- [ ] no es casilla\n```\n- [ ] sí es casilla\n"
	if got := SectionBody(doc, SectionDescription); got != "" {
		t.Errorf("description inside a fence was found: %q", got)
	}
	if n := CheckboxCount(doc); n != 1 {
		t.Errorf("CheckboxCount = %d, want 1", n)
	}
}

func TestToggleCheckbox(t *testing.T) {
	doc := "# T\n\n- [ ] uno\n  - [X] dos anidada\n1. [ ] tres\n* [x] cuatro\n- [ ]no es casilla\n"
	if n := CheckboxCount(doc); n != 4 {
		t.Fatalf("CheckboxCount = %d, want 4", n)
	}
	if total, checked := CheckboxStats(doc); total != 4 || checked != 2 {
		t.Fatalf("CheckboxStats = %d, %d; want 4, 2", total, checked)
	}
	got, err := ToggleCheckbox(doc, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err = ToggleCheckbox(got, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err = ToggleCheckbox(got, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "# T\n\n- [x] uno\n  - [ ] dos anidada\n1. [x] tres\n* [x] cuatro\n- [ ]no es casilla\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if _, err := ToggleCheckbox(doc, 4, true); !errors.Is(err, ErrCheckboxNotFound) {
		t.Errorf("index out of range err = %v", err)
	}
	if _, err := ToggleCheckbox(doc, -1, true); !errors.Is(err, ErrCheckboxNotFound) {
		t.Errorf("negative index err = %v", err)
	}
}

func TestToggleCheckboxKeepsCRLF(t *testing.T) {
	got, err := ToggleCheckbox("- [ ] a\r\n- [ ] b\r\n", 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if got != "- [ ] a\r\n- [x] b\r\n" {
		t.Errorf("got %q", got)
	}
}

func TestCriteriaBodyKeepsCheckedItems(t *testing.T) {
	got := CriteriaBody([]string{"Hay una prueba", "- [ ] Nuevo criterio", "  ", "El total incluye impuestos"}, legacyDoc)
	want := "- [x] Hay una prueba\n- [ ] Nuevo criterio\n- [ ] El total incluye impuestos\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestHash(t *testing.T) {
	if Hash("a") == Hash("b") || Hash("a") != Hash("a") || len(Hash("")) != 16 {
		t.Error("Hash must be stable, distinct and 16 hex chars")
	}
}

// A ticket pasted as the description often has its own "##" headings: they must not end the
// section, duplicate text on the next save, or pass for another section.
func TestReplaceSectionDemotesHeadingsInTheBody(t *testing.T) {
	doc := "# Tarea: X\n\n- meta\n"
	var err error
	for _, body := range []string{"## Contexto\nA", "## Contexto\nB"} {
		if doc, err = ReplaceSection(doc, SectionDescription, body); err != nil {
			t.Fatal(err)
		}
	}
	if want := "# Tarea: X\n\n- meta\n\n## Descripción\n\n### Contexto\nB\n"; doc != want {
		t.Errorf("re-import:\n%s\nwant:\n%s", doc, want)
	}

	doc, _ = ReplaceSection("# T\n", SectionDescription, "# Ticket\n## Criterios de aceptación\n- [ ] del ticket\n```\n## en código\n```")
	if want := "# T\n\n## Descripción\n\n### Ticket\n#### Criterios de aceptación\n- [ ] del ticket\n```\n## en código\n```\n"; doc != want {
		t.Errorf("demoted:\n%s\nwant:\n%s", doc, want)
	}
	doc, _ = ReplaceSection(doc, SectionCriteria, "- [ ] real")
	if !strings.Contains(doc, "- [ ] del ticket\n```\n## en código\n```\n\n## Criterios de aceptación\n\n- [ ] real\n") {
		t.Errorf("criteria must get its own section after the description:\n%s", doc)
	}

	if got := demoteHeadings("### Ya bajo\ntexto"); got != "### Ya bajo\ntexto" {
		t.Errorf("headings already at level 3 must stay: %q", got)
	}
	if got := demoteHeadings("## A\n###### B"); got != "### A\n###### B" {
		t.Errorf("levels are capped at 6: %q", got)
	}
}

func TestFencesFollowCommonMark(t *testing.T) {
	// A shorter or different fence does not close the block.
	doc := "# T\n\n````\n```\n## Notas\n- [ ] no\n````\n~~~\n```\n## Notas\n~~~\n## Notas de trabajo\nsí\n- [ ] sí\n"
	if got := SectionBody(doc, SectionNotes); got != "sí\n- [ ] sí" {
		t.Errorf("notes = %q", got)
	}
	if n := CheckboxCount(doc); n != 1 {
		t.Errorf("CheckboxCount = %d, want 1", n)
	}
}

func TestBlockquoteCheckboxesCount(t *testing.T) {
	doc := "> - [ ] citada\n> > 1. [x] anidada\n- [ ] normal\n"
	if total, checked := CheckboxStats(doc); total != 3 || checked != 1 {
		t.Fatalf("CheckboxStats = %d, %d; want 3, 1", total, checked)
	}
	got, err := ToggleCheckbox(doc, 0, true)
	if err != nil || got != "> - [x] citada\n> > 1. [x] anidada\n- [ ] normal\n" {
		t.Errorf("toggle in a blockquote = %q, %v", got, err)
	}
}

func TestToggleCheckboxText(t *testing.T) {
	doc := "- [ ] Usar **la librería** de [Excel](https://example.com/x)\n- [ ] Otro\n  con más texto\n"
	if _, err := ToggleCheckboxText(doc, 0, true, "Usar la librería de Excel"); err != nil {
		t.Errorf("rendered text must match the markup: %v", err)
	}
	if _, err := ToggleCheckboxText(doc, 1, true, "Otro con más texto"); err != nil {
		t.Errorf("a multi-line item must match its first line: %v", err)
	}
	if _, err := ToggleCheckboxText(doc, 0, true, "Otro"); !errors.Is(err, ErrCheckboxMismatch) {
		t.Errorf("another box's text must be rejected, err = %v", err)
	}
	if _, err := ToggleCheckboxText(doc, 5, true, "x"); !errors.Is(err, ErrCheckboxNotFound) {
		t.Errorf("missing index err = %v", err)
	}
	if got, err := ToggleCheckboxText(doc, 1, true, ""); err != nil || !strings.Contains(got, "- [x] Otro") {
		t.Errorf("without text it toggles by index: %q, %v", got, err)
	}
}
