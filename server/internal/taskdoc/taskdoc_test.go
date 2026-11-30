package taskdoc

import (
	"errors"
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
