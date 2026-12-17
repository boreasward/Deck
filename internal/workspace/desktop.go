package workspace

import (
	"bytes"
	"crypto/sha256"
	"deck/internal/journal"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// LegacyPreferences 是旧偏好文件的只读视图：只暴露读取访问器，不携带路径，
// 不提供保存能力，避免导入流程回写旧源文件。
type LegacyPreferences struct {
	folded            []string
	completedExpanded bool
	ignore            map[string]bool
}

func (p *LegacyPreferences) Folded() []string {
	if p == nil {
		return nil
	}
	return append([]string(nil), p.folded...)
}

func (p *LegacyPreferences) CompletedExpanded() bool {
	return p != nil && p.completedExpanded
}

func (p *LegacyPreferences) Ignored(day string) bool {
	return p != nil && p.ignore[day]
}

// ReadLegacyPreferences 只读导入旧偏好：优先旧配置目录
// preferences/<库路径 SHA-256>/<日期>.json，缺失时才尝试库内
// .tmp-backup/deck/preferences/<日期>.json。两处都不存在时返回 nil, nil；
// JSON 损坏时报告错误，不静默当作空偏好。
func ReadLegacyPreferences(legacyDir, vault, day string) (*LegacyPreferences, error) {
	if legacyDir != "" {
		path := filepath.Join(legacyDir, "preferences", fmt.Sprintf("%x", sha256.Sum256([]byte(vault))), day+".json")
		p, found, err := readPreferencesFile(path, day)
		if err != nil {
			return nil, err
		}
		if found {
			return p, nil
		}
	}
	path := preferencePath(vault, day)
	p, found, err := readPreferencesFile(path, day)
	if err != nil {
		return nil, err
	}
	if found {
		return p, nil
	}
	return nil, nil
}

var ErrInvalidPreference = errors.New("旧偏好记录损坏")

func readPreferencesFile(path, day string) (*LegacyPreferences, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("读取偏好 %s: %w", path, err)
	}
	var data preferences
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false, fmt.Errorf("%w %s: 不是 JSON 对象", ErrInvalidPreference, path)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&data); err != nil {
		return nil, false, fmt.Errorf("%w %s: %w", ErrInvalidPreference, path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("包含多余内容")
		}
		return nil, false, fmt.Errorf("%w %s: %w", ErrInvalidPreference, path, err)
	}
	return &LegacyPreferences{
		folded:            data.Folded,
		completedExpanded: data.CompletedExpanded,
		ignore:            data.Ignore,
	}, true, nil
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
