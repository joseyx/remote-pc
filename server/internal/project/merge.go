package project

import (
	"reflect"
	"strings"
	"time"
)

// buildProject validates def and turns it into a project. With old (a replace), the tasks whose key
// already existed keep their wait and notes unless def carries them, their status (and tracker
// label) when def leaves the status empty, and their updatedAt when nothing changed.
func buildProject(def Definition, old *Project, now time.Time) (Project, error) {
	p := Project{ID: strings.TrimSpace(def.ID)}
	if !slugRe.MatchString(p.ID) {
		return Project{}, invalid("ID de proyecto inválido %q: usa minúsculas, números y '-' (máx. 64)", p.ID)
	}
	p.Workspace = strings.TrimSpace(def.Workspace)
	if p.Workspace == "" {
		return Project{}, invalid("falta 'workspace': el ID de un workspace registrado en Orbit")
	}
	var err error
	if p.Name, err = checkText("name", def.Name, maxShortText); err != nil {
		return Project{}, err
	}
	if p.Name == "" {
		return Project{}, invalid("falta 'name' del proyecto")
	}
	if p.ShortName, err = checkText("shortName", def.ShortName, maxShortName); err != nil {
		return Project{}, err
	}
	if p.Color, err = checkColor(def.Color); err != nil {
		return Project{}, err
	}
	if p.Description, err = checkText("description", def.Description, maxLongText); err != nil {
		return Project{}, err
	}
	if p.URL, err = checkURL("url", def.URL); err != nil {
		return Project{}, err
	}

	p.Phases = make([]Phase, 0, len(def.Phases))
	phaseIDs := map[string]string{} // lowercase -> canonical
	for i, ph := range def.Phases {
		ph, err := normalizePhase(ph)
		if err != nil {
			return Project{}, err
		}
		if ph.Order == 0 {
			ph.Order = i + 1
		}
		phaseIDs[strings.ToLower(ph.ID)] = ph.ID
		p.Phases = append(p.Phases, ph)
	}

	var prev map[string]Task
	if old != nil {
		prev = make(map[string]Task, len(old.Tasks))
		for _, t := range old.Tasks {
			prev[strings.ToLower(t.Key)] = t
		}
	}
	p.Tasks = make([]Task, 0, len(def.Tasks))
	for _, in := range def.Tasks {
		t := in.Task
		before, existed := prev[strings.ToLower(strings.TrimSpace(t.Key))]
		if existed {
			if !in.HasWait {
				t.Wait = before.Wait
			}
			if !in.HasNotes {
				t.Notes = before.Notes
			}
			if !in.HasStatus {
				t.Status = before.Status
				if t.ExternalStatus == "" {
					t.ExternalStatus = before.ExternalStatus
				}
			}
		}
		t, err := normalizeTask(t)
		if err != nil {
			return Project{}, err
		}
		if canon, ok := phaseIDs[strings.ToLower(t.PhaseID)]; ok {
			t.PhaseID = canon
		}
		t.UpdatedAt = now
		if existed && t.sameContent(before) {
			t.UpdatedAt = before.UpdatedAt
		}
		p.Tasks = append(p.Tasks, t)
	}
	if err := checkProject(p); err != nil {
		return Project{}, err
	}

	p.CreatedAt, p.UpdatedAt = now, now
	if old != nil {
		p.CreatedAt = old.CreatedAt
		p.LastSyncAt = old.LastSyncAt
		if !def.HasColor {
			p.Color = old.Color
		}
		if !def.HasShortName {
			p.ShortName = old.ShortName
		}
	}
	return p, nil
}

// applyPatch returns t with the patch applied and validated.
func applyPatch(t Task, patch TaskPatch) (Task, error) {
	if patch.Status != nil {
		st, ok := ValidStatus(string(*patch.Status))
		if !ok {
			return t, invalid("estado inválido %q (válidos: pending, in_progress, review, done, blocked)", *patch.Status)
		}
		t.Status = st
	}
	if patch.ExternalStatus != nil {
		t.ExternalStatus = *patch.ExternalStatus
	}
	if patch.Title != nil {
		t.Title = *patch.Title
	}
	if patch.Summary != nil {
		t.Summary = *patch.Summary
	}
	if patch.URL != nil {
		t.URL = *patch.URL
	}
	if patch.Priority != nil {
		t.Priority = *patch.Priority
	}
	if patch.Notes != nil {
		t.Notes = *patch.Notes
	}
	if patch.DependsOn != nil {
		t.DependsOn = append([]string(nil), (*patch.DependsOn)...)
	}
	if patch.ClearWait {
		t.Wait = nil
	} else if patch.Wait != nil {
		w := *patch.Wait
		t.Wait = &w
	}
	return normalizeTask(t)
}

// applySyncItem updates one task from the tracker. It never touches local-only fields.
func (p *Project) applySyncItem(it SyncItem, now time.Time) SyncResult {
	ref := strings.TrimSpace(it.Key)
	if ref == "" {
		ref = strings.TrimSpace(it.ExternalID)
	}
	res := SyncResult{Ref: ref}
	if ref == "" {
		res.Result, res.Error = SyncInvalid, "falta 'key' o 'externalId'"
		return res
	}
	ti := p.taskIndex(ref)
	if ti < 0 && it.Key != "" && it.ExternalID != "" {
		ti = p.taskIndex(it.ExternalID)
	}
	if ti < 0 {
		res.Result = SyncNotFound
		return res
	}
	before := p.Tasks[ti]
	res.Key = before.Key

	t := before
	if it.Status != "" {
		st, ok := ValidStatus(string(it.Status))
		if !ok {
			res.Result, res.Error = SyncInvalid, "estado inválido "+string(it.Status)+" (válidos: pending, in_progress, review, done, blocked)"
			return res
		}
		t.Status = st
	}
	if it.ExternalStatus != nil {
		t.ExternalStatus = *it.ExternalStatus
	}
	if it.Title != nil && strings.TrimSpace(*it.Title) != "" {
		t.Title = *it.Title
	}
	if it.URL != nil {
		t.URL = *it.URL
	}
	t, err := normalizeTask(t)
	if err != nil {
		res.Result, res.Error = SyncInvalid, err.Error()
		return res
	}
	if !t.sameContent(before) {
		t.UpdatedAt = now
		p.Tasks[ti] = t
		p.UpdatedAt = now
	}
	res.Result = SyncUpdated
	return res
}

// taskIndex finds a task by key or external ID (case-insensitive). Keys win over external IDs.
func (p *Project) taskIndex(ref string) int {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1
	}
	for i, t := range p.Tasks {
		if strings.EqualFold(t.Key, ref) {
			return i
		}
	}
	for i, t := range p.Tasks {
		if t.ExternalID != "" && strings.EqualFold(t.ExternalID, ref) {
			return i
		}
	}
	return -1
}

// FindTask returns a copy of the task with that key or external ID.
func (p Project) FindTask(ref string) (Task, bool) {
	if i := p.taskIndex(ref); i >= 0 {
		return p.Tasks[i], true
	}
	return Task{}, false
}

// FindPhase returns the phase with that ID.
func (p Project) FindPhase(id string) (Phase, bool) {
	for _, ph := range p.Phases {
		if strings.EqualFold(ph.ID, id) {
			return ph, true
		}
	}
	return Phase{}, false
}

// sameContent compares two tasks ignoring updatedAt.
func (t Task) sameContent(o Task) bool {
	t.UpdatedAt, o.UpdatedAt = time.Time{}, time.Time{}
	if len(t.DependsOn) == 0 && len(o.DependsOn) == 0 {
		t.DependsOn, o.DependsOn = nil, nil
	}
	return reflect.DeepEqual(t, o)
}

func (t Task) clone() Task {
	t.DependsOn = append([]string(nil), t.DependsOn...)
	if len(t.DependsOn) == 0 {
		t.DependsOn = nil
	}
	if t.Wait != nil {
		w := *t.Wait
		t.Wait = &w
	}
	return t
}

func (p Project) clone() Project {
	phases := make([]Phase, len(p.Phases))
	for i, ph := range p.Phases {
		ph.ExitCriteria = append([]string(nil), ph.ExitCriteria...)
		if len(ph.ExitCriteria) == 0 {
			ph.ExitCriteria = nil
		}
		phases[i] = ph
	}
	tasks := make([]Task, len(p.Tasks))
	for i, t := range p.Tasks {
		tasks[i] = t.clone()
	}
	p.Phases, p.Tasks = phases, tasks
	if p.LastSyncAt != nil {
		t := *p.LastSyncAt
		p.LastSyncAt = &t
	}
	return p
}
