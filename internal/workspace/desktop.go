package workspace

import (
	"crypto/sha256"
	"deck/internal/journal"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SetClock is for controlled desktop sessions. Configure it before opening a day.
func (s *Session) SetClock(clock func() time.Time) { s.mu.Lock(); defer s.mu.Unlock(); s.clock = clock }
func (s *Session) ResolvePreview(rec journal.Recovery, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil || !s.Authorized {
		return errors.New("尚未授权当前笔记库")
	}
	g := journal.Guard{Authorized: true, VaultID: s.root.VaultID, BatchID: rec.Manifest.ID, Now: s.Now}
	if err := s.root.Resolve(g.BatchID, action, &rec, g); err != nil {
		return err
	}
	s.bumpEpoch()
	s.undo = nil
	return nil
}

// Desktop preferences live beside settings, so folding rows never writes to a read-only vault.
func DesktopPreferences(configDir, vault, day string) (*Preferences, error) {
	path := filepath.Join(configDir, "preferences", fmt.Sprintf("%x", sha256.Sum256([]byte(vault))), day+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		p, err := LoadPreferences(vault, day)
		if err != nil {
			return nil, err
		}
		p.path = path
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	p := &Preferences{path: path, vault: vault, day: day}
	if err := json.Unmarshal(data, &p.data); err != nil {
		return nil, err
	}
	return p, nil
}
func (p *Preferences) Store(folded []string, expanded, ignored bool) error {
	next := *p
	next.data = preferences{Folded: folded, CompletedExpanded: expanded, Ignore: map[string]bool{p.day: ignored}}
	if err := next.save(); err != nil {
		return err
	}
	p.data = next.data
	return nil
}
