package notes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(filepath.Join(t.TempDir(), "notes"))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	return m
}

func TestCreateGetAndRoundTrip(t *testing.T) {
	m := newTestManager(t)
	changes := 0
	m.SetOnChange(func() { changes++ })

	n, err := m.Create(Input{Title: "  Ahorro de cuota:\n «Pro» ", Body: "- Una conversación por tarea\n", Tags: []string{"#Agentes", "cuota", "agentes", "Modelo IA"}})
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != "ahorro-de-cuota-pro" || n.Title != "Ahorro de cuota: «Pro»" {
		t.Errorf("id/title = %q / %q", n.ID, n.Title)
	}
	if strings.Join(n.Tags, ",") != "agentes,cuota,modelo-ia" {
		t.Errorf("tags = %v", n.Tags)
	}
	if n.Hash == "" || changes != 1 {
		t.Errorf("hash = %q, changes = %d", n.Hash, changes)
	}

	got, err := m.Get(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != n.Title || got.Body != "- Una conversación por tarea\n" || got.Hash != n.Hash || !got.Created.Equal(n.Created) {
		t.Errorf("round trip changed the note: %+v vs %+v", got, n)
	}

	// Same title: a new id, never an overwrite.
	dup, err := m.Create(Input{Title: "Ahorro de cuota «Pro»"})
	if err != nil || dup.ID != "ahorro-de-cuota-pro-2" {
		t.Errorf("duplicate id = %q, err = %v", dup.ID, err)
	}
}

func TestCreateValidates(t *testing.T) {
	m := newTestManager(t)
	cases := []Input{
		{Title: "   "},
		{Title: strings.Repeat("a", MaxTitle+1)},
		{Title: "ok", Body: strings.Repeat("x", MaxBody+1)},
		{Title: "ok", Tags: []string{"con espacio;"}},
		{Title: "ok", Tags: []string{strings.Repeat("t", maxTag+1)}},
	}
	for i, in := range cases {
		_, err := m.Create(in)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("case %d: err = %v, want a ValidationError", i, err)
		}
	}
}

func TestUpdateDetectsConflicts(t *testing.T) {
	m := newTestManager(t)
	n, _ := m.Create(Input{Title: "Comandos", Body: "uno"})

	body := "dos"
	upd, err := m.Update(n.ID, n.Hash, Patch{Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Body != "dos\n" || upd.Hash == n.Hash || !upd.Updated.After(n.Updated) || upd.ID != n.ID {
		t.Errorf("update = %+v", upd)
	}

	stale := "tres"
	cur, err := m.Update(n.ID, n.Hash, Patch{Body: &stale})
	if !errors.Is(err, ErrConflict) || cur.Hash != upd.Hash {
		t.Errorf("stale baseHash: err = %v, current hash = %q", err, cur.Hash)
	}

	// Renaming keeps the id (and the file).
	title := "Comandos útiles"
	renamed, err := m.Update(n.ID, "", Patch{Title: &title})
	if err != nil || renamed.ID != n.ID || renamed.Title != title || renamed.Body != "dos\n" {
		t.Errorf("rename = %+v, err = %v", renamed, err)
	}
	if _, err := m.Update("no-existe", "", Patch{Title: &title}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing note: err = %v", err)
	}
}

func TestAppendKeepsContentAndMergesTags(t *testing.T) {
	m := newTestManager(t)
	n, _ := m.Create(Input{Title: "Tips", Body: "- primero\n\n", Tags: []string{"a"}})
	got, err := m.Append(n.ID, "\r\n- segundo\r\n", []string{"b", "A"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "- primero\n\n- segundo\n" {
		t.Errorf("body = %q", got.Body)
	}
	if strings.Join(got.Tags, ",") != "a,b" {
		t.Errorf("tags = %v", got.Tags)
	}
	if _, err := m.Append(n.ID, "   ", nil); err == nil {
		t.Error("appending nothing must fail")
	}
}

func TestListSearchTagsAndOrder(t *testing.T) {
	m := newTestManager(t)
	a, _ := m.Create(Input{Title: "Caché del modelo", Body: "Responder rápido mantiene la caché.", Tags: []string{"cuota"}})
	b, _ := m.Create(Input{Title: "Git", Body: "```\ngit log\n```\nUsar `--stat`.", Tags: []string{"git", "cuota"}})

	all, tags, err := m.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != b.ID || all[1].ID != a.ID {
		t.Errorf("order = %v", all)
	}
	if all[0].Excerpt != "Usar --stat." {
		t.Errorf("excerpt = %q", all[0].Excerpt)
	}
	if len(tags) != 2 || tags[0] != (TagCount{Name: "cuota", Count: 2}) || tags[1] != (TagCount{Name: "git", Count: 1}) {
		t.Errorf("tags = %v", tags)
	}

	if got, _, _ := m.List("CACHE rapido", ""); len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("accent/case-insensitive search = %v", got)
	}
	if got, _, _ := m.List("", "#Git"); len(got) != 1 || got[0].ID != b.ID {
		t.Errorf("tag filter = %v", got)
	}
	if got, _, _ := m.List("caché inexistente", ""); len(got) != 0 {
		t.Errorf("every word must match: %v", got)
	}

	found, ok, err := m.FindByTitle("  cache DEL modelo ")
	if err != nil || !ok || found.ID != a.ID {
		t.Errorf("FindByTitle = %v %v %v", found.ID, ok, err)
	}
}

func TestHandWrittenFilesLoad(t *testing.T) {
	m := newTestManager(t)
	files := map[string]string{
		"sin-front-matter.md": "# Título del encabezado\r\n\r\nTexto.\r\n",
		"obsidian.md":         "---\ntitle: 'It''s fine'\ntags:\n  - uno\n  - Dos\naliases: [x]\n---\nCuerpo\n",
		"solo-texto.md":       "Nada más\n",
		"Mayusculas.md":       "se ignora: el nombre no es un id válido\n",
		"notas.txt":           "se ignora\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(m.Dir(), name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	list, _, err := m.List("", "")
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, s := range list {
		titles[s.ID] = s.Title
	}
	want := map[string]string{"sin-front-matter": "Título del encabezado", "obsidian": "It's fine", "solo-texto": "solo-texto"}
	if len(titles) != len(want) {
		t.Errorf("loaded = %v", titles)
	}
	for id, title := range want {
		if titles[id] != title {
			t.Errorf("%s title = %q, want %q", id, titles[id], title)
		}
	}
	obs, _ := m.Get("obsidian")
	if strings.Join(obs.Tags, ",") != "uno,dos" || obs.Body != "Cuerpo\n" {
		t.Errorf("obsidian note = %+v", obs)
	}
}

func TestInvalidIDsNeverTouchTheDisk(t *testing.T) {
	m := newTestManager(t)
	for _, id := range []string{"../secreto", "..", "a/b", `a\b`, "", "A"} {
		if _, err := m.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) err = %v", id, err)
		}
		if err := m.Delete(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Delete(%q) err = %v", id, err)
		}
	}
}

func TestDeleteMovesToTrash(t *testing.T) {
	m := newTestManager(t)
	n, _ := m.Create(Input{Title: "Borrar", Body: "x"})
	if err := m.Delete(n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(n.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted note still readable: %v", err)
	}
	trashed, _ := filepath.Glob(filepath.Join(m.Dir(), trashDir, "borrar-*.md"))
	if len(trashed) != 1 {
		t.Errorf("trash = %v", trashed)
	}
	if list, _, _ := m.List("", ""); len(list) != 0 {
		t.Errorf("trash must not be listed: %v", list)
	}
}

func TestRenderEscapesTheTitle(t *testing.T) {
	n := Note{ID: "x", Title: `Comillas "dobles" y: dos puntos <b>`, Tags: []string{}, Created: time.Unix(0, 0).UTC(), Updated: time.Unix(0, 0).UTC()}
	back := parse("x", render(n), time.Now())
	if back.Title != n.Title {
		t.Errorf("title round trip = %q", back.Title)
	}
}
