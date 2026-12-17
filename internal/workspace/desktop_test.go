package workspace

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func legacyPrefsPath(legacyDir, vault, day string) string {
	return filepath.Join(legacyDir, "preferences", fmt.Sprintf("%x", sha256.Sum256([]byte(vault))), day+".json")
}

func vaultPrefsPath(vault, day string) string {
	return filepath.Join(vault, ".tmp-backup", "deck", "preferences", day+".json")
}

func writePrefsFile(t *testing.T, path, content string) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte(content)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), data...)
}

func TestReadLegacyPreferencesOrder(t *testing.T) {
	const day = "2026-12-17"
	legacyPrimary := `{"folded":["p1","p2"],"completedExpanded":true,"ignore":{"2026-12-17":true,"2026-12-16":false}}`
	vaultFallback := `{"folded":["v1"],"completedExpanded":false,"ignore":{"2026-12-17":true}}`

	setup := func(t *testing.T) (legacyDir, vault, primary, fallback string) {
		t.Helper()
		legacyDir = t.TempDir()
		vault = t.TempDir()
		primary = legacyPrefsPath(legacyDir, vault, day)
		fallback = vaultPrefsPath(vault, day)
		return
	}

	t.Run("legacy config dir takes precedence", func(t *testing.T) {
		legacyDir, vault, primary, fallback := setup(t)
		primaryBefore := writePrefsFile(t, primary, legacyPrimary)
		fallbackBefore := writePrefsFile(t, fallback, vaultFallback)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err != nil {
			t.Fatalf("ReadLegacyPreferences: %v", err)
		}
		if p == nil {
			t.Fatal("读取到旧偏好却返回 nil")
		}
		if _, ok := any(p).(*Preferences); ok {
			t.Fatal("ReadLegacyPreferences 不应返回可写的 *Preferences")
		}
		if !slices.Equal(p.Folded(), []string{"p1", "p2"}) || !p.CompletedExpanded() || !p.Ignored(day) {
			t.Fatalf("偏好 = folded=%v expanded=%v ignored=%v", p.Folded(), p.CompletedExpanded(), p.Ignored(day))
		}
		if p.Ignored("2026-12-16") || p.Ignored("2026-12-18") {
			t.Fatal("其他日期的 ignore 不应影响当日")
		}
		primaryAfter, err := os.ReadFile(primary)
		if err != nil {
			t.Fatal(err)
		}
		fallbackAfter, err := os.ReadFile(fallback)
		if err != nil {
			t.Fatal(err)
		}
		if string(primaryAfter) != string(primaryBefore) || string(fallbackAfter) != string(fallbackBefore) {
			t.Fatal("读取旧偏好改动了原文件")
		}
	})

	t.Run("vault fallback when config dir file missing", func(t *testing.T) {
		legacyDir, vault, _, fallback := setup(t)
		writePrefsFile(t, fallback, vaultFallback)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err != nil {
			t.Fatalf("ReadLegacyPreferences: %v", err)
		}
		if p == nil || !slices.Equal(p.Folded(), []string{"v1"}) || p.CompletedExpanded() || !p.Ignored(day) {
			t.Fatalf("库内旧偏好 = %+v err=%v", p, err)
		}
	})

	t.Run("both missing returns nil", func(t *testing.T) {
		legacyDir, vault, _, _ := setup(t)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err != nil || p != nil {
			t.Fatalf("缺失时 = %+v err=%v, want nil,nil", p, err)
		}
	})

	t.Run("corrupt legacy file reports error without fallback", func(t *testing.T) {
		legacyDir, vault, primary, fallback := setup(t)
		writePrefsFile(t, primary, `{"folded":`)
		writePrefsFile(t, fallback, vaultFallback)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err == nil {
			t.Fatal("损坏的旧配置偏好应报告错误")
		}
		if p != nil {
			t.Fatalf("损坏时返回了偏好: %+v", p)
		}
		if _, statErr := os.Stat(fallback); statErr != nil {
			t.Fatalf("兜底文件不应被改动或删除: %v", statErr)
		}
	})

	t.Run("corrupt vault fallback reports error", func(t *testing.T) {
		legacyDir, vault, _, fallback := setup(t)
		writePrefsFile(t, fallback, `{"folded":"not-an-array"}`)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err == nil || p != nil {
			t.Fatalf("损坏的库内偏好 = %+v err=%v", p, err)
		}
	})

	t.Run("trailing garbage and unknown fields rejected", func(t *testing.T) {
		for name, content := range map[string]string{
			"trailing": `{"folded":["a"]} {"folded":["b"]}`,
			"unknown":  `{"folded":["a"],"secret":"x"}`,
			"null":     `null`,
			"array":    `[]`,
		} {
			t.Run(name, func(t *testing.T) {
				legacyDir, vault, primary, _ := setup(t)
				writePrefsFile(t, primary, content)
				p, err := ReadLegacyPreferences(legacyDir, vault, day)
				if err == nil || p != nil {
					t.Fatalf("内容 %q 应被拒绝: p=%+v err=%v", content, p, err)
				}
			})
		}
	})

	t.Run("null folded and ignore accepted", func(t *testing.T) {
		legacyDir, vault, primary, _ := setup(t)
		writePrefsFile(t, primary, `{"folded":null,"completedExpanded":false,"ignore":null}`)
		p, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err != nil || p == nil {
			t.Fatalf("null 字段旧偏好 = %+v err=%v", p, err)
		}
		if len(p.Folded()) != 0 || p.CompletedExpanded() || p.Ignored(day) {
			t.Fatalf("null 字段解析结果 = folded=%v expanded=%v ignored=%v", p.Folded(), p.CompletedExpanded(), p.Ignored(day))
		}
	})
}

func TestDesktopPreferencesHistoricalWriteTarget(t *testing.T) {
	const day = "2026-12-17"

	t.Run("missing writes only to specified configDir", func(t *testing.T) {
		legacyDir := t.TempDir()
		vault := t.TempDir()
		p, err := DesktopPreferences(legacyDir, vault, day)
		if err != nil || p == nil {
			t.Fatalf("缺失时 DesktopPreferences = %+v err=%v", p, err)
		}
		if len(p.Folded()) != 0 || p.CompletedExpanded() || p.Ignored(day) {
			t.Fatalf("缺失时偏好 = %+v", p)
		}
		if err := p.Store([]string{"saved"}, true, true); err != nil {
			t.Fatalf("Store: %v", err)
		}
		if _, err := os.Stat(legacyPrefsPath(legacyDir, vault, day)); err != nil {
			t.Fatalf("历史 API 未写入 configDir 偏好文件: %v", err)
		}
		if _, err := os.Stat(vaultPrefsPath(vault, day)); !os.IsNotExist(err) {
			t.Fatalf("历史 API 不应写回库内偏好: %v", err)
		}
		got, err := ReadLegacyPreferences(legacyDir, vault, day)
		if err != nil || got == nil {
			t.Fatalf("写后读取 = %+v err=%v", got, err)
		}
		if !slices.Equal(got.Folded(), []string{"saved"}) || !got.CompletedExpanded() || !got.Ignored(day) {
			t.Fatalf("写后读回 = %+v", got)
		}
	})

	t.Run("vault fallback read never writes back", func(t *testing.T) {
		legacyDir := t.TempDir()
		vault := t.TempDir()
		fallbackBefore := writePrefsFile(t, vaultPrefsPath(vault, day),
			`{"folded":["v"],"completedExpanded":true,"ignore":{"2026-12-17":true}}`)
		p, err := DesktopPreferences(legacyDir, vault, day)
		if err != nil || p == nil {
			t.Fatalf("DesktopPreferences = %+v err=%v", p, err)
		}
		if !slices.Equal(p.Folded(), []string{"v"}) || !p.CompletedExpanded() || !p.Ignored(day) {
			t.Fatalf("旧偏好读回 = folded=%v expanded=%v ignored=%v", p.Folded(), p.CompletedExpanded(), p.Ignored(day))
		}
		if err := p.Store([]string{"saved"}, false, false); err != nil {
			t.Fatalf("Store: %v", err)
		}
		if _, err := os.Stat(legacyPrefsPath(legacyDir, vault, day)); err != nil {
			t.Fatalf("历史 API 未写入 configDir 偏好文件: %v", err)
		}
		fallbackAfter, err := os.ReadFile(vaultPrefsPath(vault, day))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(fallbackBefore, fallbackAfter) {
			t.Fatal("历史 API 改写了库内旧偏好文件")
		}
	})

	t.Run("corrupt configDir file reports error", func(t *testing.T) {
		legacyDir := t.TempDir()
		vault := t.TempDir()
		writePrefsFile(t, legacyPrefsPath(legacyDir, vault, day), `{"folded":`)
		if _, err := DesktopPreferences(legacyDir, vault, day); err == nil {
			t.Fatal("损坏的 configDir 偏好应报告错误")
		}
	})
}
