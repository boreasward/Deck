package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

type preferences struct {
	Folded            []string        `json:"folded"`
	CompletedExpanded bool            `json:"completedExpanded"`
	Ignore            map[string]bool `json:"ignore"`
}

type Preferences struct {
	data  preferences
	path  string
	day   string
	vault string
}

func LoadPreferences(vault, day string) (*Preferences, error) {
	p := &Preferences{path: preferencePath(vault, day), day: day, vault: vault, data: preferences{Ignore: map[string]bool{}}}
	raw, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &p.data); err != nil {
		return p, nil
	}
	if p.data.Ignore == nil {
		p.data.Ignore = map[string]bool{}
	}
	return p, nil
}

func preferencePath(vault, day string) string {
	return filepath.Join(vault, ".tmp-backup", "deck", "preferences", day+".json")
}

func (p *Preferences) save() error {
	if err := os.MkdirAll(filepath.Dir(p.path), 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(p.data)
	if err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

func (p *Preferences) Folded() []string            { return p.data.Folded }
func (p *Preferences) SetFolded(keys []string)     { p.data.Folded = keys; _ = p.save() }
func (p *Preferences) CompletedExpanded() bool     { return p.data.CompletedExpanded }
func (p *Preferences) SetCompletedExpanded(v bool) { p.data.CompletedExpanded = v; _ = p.save() }
func (p *Preferences) Ignored(day string) bool     { return p.data.Ignore[day] }
func (p *Preferences) IgnoreDay(day string)        { p.data.Ignore[day] = true; _ = p.save() }
func (p *Preferences) Prune(today string) {
	for day := range p.data.Ignore {
		if day != today {
			delete(p.data.Ignore, day)
		}
	}
	_ = p.save()
}

var _ = time.Now
