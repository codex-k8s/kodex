// Package automation models immutable rules, their typed decisions and local dependencies.
// Package automation описывает неизменяемые правила, их типизированные решения и местные зависимости.
package automation

import (
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"
)

// Definition binds each branch to one independently authorized destination.
// Definition связывает каждую ветку с отдельной проверяемой целью.
type Definition struct {
	Name          string   `json:"name"`
	Source        Source   `json:"source"`
	Routing       Routing  `json:"routing"`
	Targets       []Target `json:"targets"`
	MaxConcurrent int32    `json:"maxConcurrent"`
	MaxAttempts   int32    `json:"maxAttempts"`
}

// Source distinguishes authenticated external events from an exact published run target.
// Source разделяет проверенные внешние события и точную опубликованную цель запуска.
type Source struct {
	Kind          string   `json:"kind"`
	EventTypes    []string `json:"eventTypes,omitempty"`
	Outcomes      []string `json:"outcomes,omitempty"`
	TargetType    string   `json:"targetType,omitempty"`
	TargetRef     string   `json:"targetRef,omitempty"`
	TargetVersion int64    `json:"targetVersion,omitempty"`
}

// Target describes either local execution or one pinned external receiver, never both.
// Target описывает либо местное исполнение, либо одного закреплённого внешнего получателя.
type Target struct {
	Key               string `json:"key"`
	Kind              string `json:"kind"`
	TargetRef         string `json:"targetRef,omitempty"`
	TargetVersion     int64  `json:"targetVersion,omitempty"`
	AutomationText    string `json:"automationText,omitempty"`
	ConnectionRef     string `json:"connectionRef,omitempty"`
	ConnectionVersion int64  `json:"connectionVersion,omitempty"`
	Files             []File `json:"files,omitempty"`
}

// File selects a named published output. It does not authorize reading a workspace path.
// File указывает опубликованный результат по имени и не разрешает читать путь в рабочей папке.
type File struct {
	Path     string `json:"path"`
	Mode     string `json:"mode"`
	Required bool   `json:"required"`
}

// ValidName checks the database character bound before taking any lock.
// ValidName проверяет ограничение имени в символах до захвата блокировок.
func ValidName(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 160 && !strings.ContainsAny(s, "\x00\r\n")
}

// valid rejects a partial target pin and mixed event selectors.
// valid исключает незакреплённую цель и смешанные источники.
func (s Source) valid() bool {
	kinds := s.EventTypes
	switch s.Kind {
	case "WEBHOOK":
		if len(s.Outcomes) > 0 || s.TargetType != "" || s.TargetRef != "" || s.TargetVersion != 0 {
			return false
		}
	case "RUN_FINISHED":
		if len(s.EventTypes) > 0 || (s.TargetType != "AGENT" && s.TargetType != "WORKFLOW") || s.TargetRef == "" || s.TargetVersion < 1 {
			return false
		}
		kinds = s.Outcomes
	default:
		return false
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		if len(k) > 128 || !ValidName(k) || seen[k] || s.Kind == "RUN_FINISHED" && k != "FAILED" && k != "SUCCEEDED" && k != "CANCELLED" {
			return false
		}
		seen[k] = true
	}
	return len(kinds) > 0 && len(kinds) <= 32
}

// valid checks unambiguous routing, paths and local instructions before target lookup.
// valid проверяет однозначность маршрута, пути и задание до поиска цели.
func (t Target) valid(source string) bool {
	if len(t.Files) > 200 || len(t.Files) > 0 && source != "RUN_FINISHED" {
		return false
	}
	seen := map[string]bool{}
	for _, f := range t.Files {
		if f.Path == "" || len(f.Path) > 1024 || path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || f.Path == "." || f.Path == ".." || strings.HasPrefix(f.Path, "../") || strings.ContainsAny(f.Path, "\\\x00\r\n") || seen[f.Path] || f.Mode != "LINK" && f.Mode != "INLINE" {
			return false
		}
		seen[f.Path] = true
	}
	switch t.Kind {
	case "AGENT", "WORKFLOW":
		return t.TargetRef != "" && t.TargetVersion > 0 && t.ConnectionRef == "" && t.ConnectionVersion == 0 && (t.Kind == "WORKFLOW" && t.AutomationText == "" || t.Kind == "AGENT" && strings.TrimSpace(t.AutomationText) != "") && utf8.RuneCountInString(t.AutomationText) <= 20000
	case "WEBHOOK":
		return source == "RUN_FINISHED" && t.ConnectionRef != "" && t.ConnectionVersion > 0 && t.TargetRef == "" && t.TargetVersion == 0 && t.AutomationText == ""
	}
	return false
}

// Validate checks a complete definition before preview, publication or routing. Order is defined by the branches.
// Validate проверяет полное правило до просмотра, публикации или выбора. Порядок задаётся ветками.
func (d Definition) Validate() error {
	if !ValidName(d.Name) || !d.Source.valid() || d.MaxConcurrent < 1 || d.MaxConcurrent > 32 || d.MaxAttempts < 1 || d.MaxAttempts > 10 || d.Routing.Validate() != nil || len(d.Targets) != len(d.Routing.Branches) {
		return ErrRouting
	}
	remaining := map[string]bool{}
	for _, b := range d.Routing.Branches {
		remaining[b.Key] = true
	}
	for _, t := range d.Targets {
		if !remaining[t.Key] || !t.valid(d.Source.Kind) {
			return ErrRouting
		}
		delete(remaining, t.Key)
	}
	if raw, err := json.Marshal(d); err != nil || len(raw) > 384<<10 {
		return ErrRouting
	}
	return nil
}
