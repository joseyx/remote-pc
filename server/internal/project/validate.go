package project

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ValidationError is returned for a definition, patch or sync item that cannot be accepted. The API
// answers it with 400.
type ValidationError struct{ msg string }

func (e *ValidationError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &ValidationError{msg: fmt.Sprintf(format, args...)}
}

const (
	maxPhases       = 50
	maxTasks        = 1000
	maxDeps         = 50
	maxExitCriteria = 30
	maxShortText    = 200 // names, priority, tracker labels
	maxTitle        = 300
	maxLongText     = 8000 // descriptions, summaries, notes
	maxURL          = 2000
	minBranchKey    = 3 // shortest key that may name a branch (tasks without an external ID)
	dateLayout      = "2006-01-02"
)

var (
	// slugRe: project IDs (they go in URLs).
	slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	// refRe: phase IDs, task keys and external IDs. Keys and external IDs can become branch names, so
	// no spaces, slashes or dots, and never a leading "-".
	refRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	// branchRe: base branches, passed to git as an argument (never through a shell).
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
)

var slugFolder = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

// Slugify turns a project name into an ID: lowercase, accents folded, other characters as "-".
func Slugify(name string) string {
	s := slugFolder.Replace(strings.ToLower(strings.TrimSpace(name)))
	var b strings.Builder
	dash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	return out
}

// ValidStatus parses a status name (case-insensitive, "-" or " " accepted for "_").
func ValidStatus(s string) (Status, bool) {
	st := Status(strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_"), " ", "_"))
	return st, st.Valid()
}

func checkText(field, s string, max int) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		return "", invalid("'%s' supera los %d caracteres", field, max)
	}
	return s, nil
}

// checkURL accepts an empty value or an absolute http(s) URL: tasks' links open in the browser.
func checkURL(field, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > maxURL {
		return "", invalid("'%s' es demasiado largo", field)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", invalid("'%s' debe ser una URL http(s) completa", field)
	}
	return raw, nil
}

func checkBranchPrefix(p string) (string, error) {
	p = strings.ToLower(strings.TrimSpace(p))
	switch p {
	case "", BranchPrefixFeature, BranchPrefixHotfix:
		return p, nil
	}
	return "", invalid("'branchPrefix' debe ser \"hotfix\", \"feature\" o vacío (recibí %q)", p)
}

func checkBaseBranch(b string) (string, error) {
	b = strings.TrimPrefix(strings.TrimSpace(b), "origin/")
	if b == "" {
		return "", nil
	}
	if !branchRe.MatchString(b) || strings.Contains(b, "..") || strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".lock") {
		return "", invalid("'baseBranch' no es un nombre de rama válido: %q", b)
	}
	return b, nil
}

// normalizeWait trims a wait; one with neither reason nor date is no wait at all.
func normalizeWait(w *Wait) (*Wait, error) {
	if w == nil {
		return nil, nil
	}
	reason, err := checkText("wait.reason", w.Reason, maxShortText)
	if err != nil {
		return nil, err
	}
	until := strings.TrimSpace(w.Until)
	if until != "" {
		if _, err := time.Parse(dateLayout, until); err != nil {
			return nil, invalid("'wait.until' debe tener el formato YYYY-MM-DD (recibí %q)", until)
		}
	}
	if reason == "" && until == "" {
		return nil, nil
	}
	return &Wait{Reason: reason, Until: until}, nil
}

func normalizeDeps(key string, deps []string) ([]string, error) {
	if len(deps) > maxDeps {
		return nil, invalid("la tarea %s tiene más de %d dependencias", key, maxDeps)
	}
	out := make([]string, 0, len(deps))
	seen := map[string]bool{}
	for _, d := range deps {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !refRe.MatchString(d) {
			return nil, invalid("la tarea %s tiene una dependencia inválida: %q", key, d)
		}
		if strings.EqualFold(d, key) {
			return nil, invalid("la tarea %s no puede depender de sí misma", key)
		}
		if seen[strings.ToLower(d)] {
			continue
		}
		seen[strings.ToLower(d)] = true
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// normalizeTask trims and checks the fields of a task on its own (cross-task rules are in
// checkProject). An empty status becomes pending.
func normalizeTask(t Task) (Task, error) {
	t.Key = strings.TrimSpace(t.Key)
	if !refRe.MatchString(t.Key) {
		return t, invalid("clave de tarea inválida %q: usa letras, números, '-' o '_' (máx. 64)", t.Key)
	}
	t.ExternalID = strings.TrimSpace(t.ExternalID)
	if t.ExternalID != "" && !refRe.MatchString(t.ExternalID) {
		return t, invalid("la tarea %s tiene un externalId inválido %q: usa letras, números, '-' o '_'", t.Key, t.ExternalID)
	}
	// Without an external ID the key names the branch ("hotfix/<key>") and finds the bubble by the
	// branch's last segment: a one- or two-character key would collide with unrelated branches.
	if !t.External && t.ExternalID == "" && len(t.Key) < minBranchKey {
		return t, invalid("la tarea %s no tiene externalId y su clave es demasiado corta para nombrar su rama "+
			"(mínimo %d caracteres): agrega el externalId del ticket o usa una clave más larga", t.Key, minBranchKey)
	}
	var err error
	if t.Title, err = checkText("title", t.Title, maxTitle); err != nil {
		return t, err
	}
	if t.Title == "" {
		return t, invalid("la tarea %s no tiene título", t.Key)
	}
	if t.Summary, err = checkText("summary", t.Summary, maxLongText); err != nil {
		return t, err
	}
	if t.Notes, err = checkText("notes", t.Notes, maxLongText); err != nil {
		return t, err
	}
	if t.ExternalStatus, err = checkText("externalStatus", t.ExternalStatus, maxShortText); err != nil {
		return t, err
	}
	if t.Priority, err = checkText("priority", t.Priority, maxShortText); err != nil {
		return t, err
	}
	if t.URL, err = checkURL("url", t.URL); err != nil {
		return t, err
	}
	t.PhaseID = strings.TrimSpace(t.PhaseID)
	if t.Status == "" {
		t.Status = StatusPending
	} else if st, ok := ValidStatus(string(t.Status)); ok {
		t.Status = st
	} else {
		return t, invalid("la tarea %s tiene un estado inválido %q (válidos: pending, in_progress, review, done, blocked)", t.Key, t.Status)
	}
	if t.Complexity < 0 {
		return t, invalid("la tarea %s tiene una complejidad negativa", t.Key)
	}
	if t.DependsOn, err = normalizeDeps(t.Key, t.DependsOn); err != nil {
		return t, err
	}
	if t.Wait, err = normalizeWait(t.Wait); err != nil {
		return t, err
	}
	return t, nil
}

func normalizePhase(ph Phase) (Phase, error) {
	ph.ID = strings.TrimSpace(ph.ID)
	if !refRe.MatchString(ph.ID) {
		return ph, invalid("ID de fase inválido %q: usa letras, números, '-' o '_'", ph.ID)
	}
	var err error
	if ph.Name, err = checkText("phases.name", ph.Name, maxShortText); err != nil {
		return ph, err
	}
	if ph.Name == "" {
		ph.Name = ph.ID
	}
	if ph.BranchPrefix, err = checkBranchPrefix(ph.BranchPrefix); err != nil {
		return ph, err
	}
	if ph.BaseBranch, err = checkBaseBranch(ph.BaseBranch); err != nil {
		return ph, err
	}
	// The workspace default base is the development branch: a hotfix cut from it would carry
	// unreleased work. The phase has to name the production branch explicitly.
	if ph.BranchPrefix == BranchPrefixHotfix && ph.BaseBranch == "" {
		return ph, invalid("la fase %s usa ramas hotfix pero no indica 'baseBranch': un hotfix debe partir de la rama "+
			"de producción (por ejemplo \"main\" o \"production\"), no de la rama de desarrollo del workspace", ph.ID)
	}
	if len(ph.ExitCriteria) > maxExitCriteria {
		return ph, invalid("la fase %s tiene más de %d criterios de salida", ph.ID, maxExitCriteria)
	}
	criteria := make([]string, 0, len(ph.ExitCriteria))
	for _, c := range ph.ExitCriteria {
		c, err := checkText("exitCriteria", c, maxTitle)
		if err != nil {
			return ph, err
		}
		if c != "" {
			criteria = append(criteria, c)
		}
	}
	ph.ExitCriteria = nil
	if len(criteria) > 0 {
		ph.ExitCriteria = criteria
	}
	return ph, nil
}

// checkProject validates the rules that involve several tasks: unique keys and external IDs (a
// task's key may not be another task's external ID either, so dependencies are unambiguous) and
// phases that exist.
func checkProject(p Project) error {
	if len(p.Phases) > maxPhases {
		return invalid("el proyecto tiene más de %d fases", maxPhases)
	}
	if len(p.Tasks) > maxTasks {
		return invalid("el proyecto tiene más de %d tareas", maxTasks)
	}
	phases := map[string]bool{}
	for _, ph := range p.Phases {
		id := strings.ToLower(ph.ID)
		if phases[id] {
			return invalid("la fase %s está repetida", ph.ID)
		}
		phases[id] = true
	}
	refs := map[string]int{} // lowercase key or externalId -> task index
	claim := func(ref string, i int, what string) error {
		k := strings.ToLower(ref)
		if j, ok := refs[k]; ok && j != i {
			return invalid("%s %s está repetido (tareas %s y %s)", what, ref, p.Tasks[j].Key, p.Tasks[i].Key)
		}
		refs[k] = i
		return nil
	}
	for i, t := range p.Tasks {
		if err := claim(t.Key, i, "la clave"); err != nil {
			return err
		}
	}
	for i, t := range p.Tasks {
		if t.ExternalID != "" {
			if err := claim(t.ExternalID, i, "el externalId"); err != nil {
				return err
			}
		}
		if t.External {
			if t.PhaseID != "" {
				return invalid("la tarea externa %s no debe tener phaseId", t.Key)
			}
			continue
		}
		if t.PhaseID == "" {
			return invalid("la tarea %s no tiene phaseId (o márcala external)", t.Key)
		}
		if !phases[strings.ToLower(t.PhaseID)] {
			return invalid("la tarea %s usa la fase %s, que no existe", t.Key, t.PhaseID)
		}
	}
	return checkDependencyCycles(p, refs)
}

// checkDependencyCycles rejects dependencies that loop back (A -> B -> A): none of those tasks
// could ever become ready. refs maps every lowercase key and external ID to its task; unknown
// dependencies are skipped (they are reported in the view, not here).
func checkDependencyCycles(p Project, refs map[string]int) error {
	const (
		unvisited = iota
		visiting
		done
	)
	state := make([]int, len(p.Tasks))
	var path []int
	var visit func(i int) error
	visit = func(i int) error {
		state[i] = visiting
		path = append(path, i)
		for _, dep := range p.Tasks[i].DependsOn {
			j, ok := refs[strings.ToLower(dep)]
			if !ok {
				continue
			}
			switch state[j] {
			case visiting:
				return cycleError(p, path, j)
			case unvisited:
				if err := visit(j); err != nil {
					return err
				}
			}
		}
		path = path[:len(path)-1]
		state[i] = done
		return nil
	}
	for i := range p.Tasks {
		if state[i] == unvisited {
			if err := visit(i); err != nil {
				return err
			}
		}
	}
	return nil
}

// cycleError names the tasks of the cycle that starts at task start on the current DFS path.
func cycleError(p Project, path []int, start int) error {
	var keys []string
	for k := len(path) - 1; k >= 0; k-- {
		keys = append([]string{p.Tasks[path[k]].Key}, keys...)
		if path[k] == start {
			break
		}
	}
	keys = append(keys, p.Tasks[start].Key)
	return invalid("las dependencias forman un ciclo: %s (ninguna de esas tareas podría quedar lista)", strings.Join(keys, " → "))
}
