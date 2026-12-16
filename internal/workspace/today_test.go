package workspace

import (
	"os"
	"testing"
	"time"

	"deck/internal/journal"
)

func TestOpenToday(t *testing.T) {
	for _, scenario := range []string{"fresh", "missing-title", "obsidian-first", "midnight", "stale-write", "existing", "template-iso-week"} {
		t.Run(scenario, func(t *testing.T) {
			vaults := fixtureVaults(t, 1)
			dir := vaults[0]
			s := NewSession()
			if err := s.Switch(dir); err != nil {
				t.Fatal(err)
			}
			s.Authorize()
			template := "# {{date:YYYY-MM-DD}} {{date:GGGG-[W]WW}}\n\n## Herdr Todos\n"
			if scenario == "template-iso-week" {
				fixtureWrite(t, dir, ".obsidian/daily-notes.json", `{"folder":"01-journal/daily","template":"templates/daily"}`)
				fixtureWrite(t, dir, "templates/daily.md", template)
				s.clock = func() time.Time { return time.Date(2021, 1, 1, 12, 0, 0, 0, time.Local) }
			}
			if scenario == "existing" {
				fixtureWrite(t, dir, "01-journal/daily/"+s.Today()+".md", "## Herdr Todos\n- [ ] 既有\n")
			}
			if scenario == "missing-title" {
				fixtureWrite(t, dir, "01-journal/daily/"+s.Today()+".md", "前言\n")
			}
			if scenario == "obsidian-first" {
				fixtureWrite(t, dir, "01-journal/daily/"+s.Today()+".md", "## Herdr Todos\n- [ ] Obsidian\n")
			}
			state, err := s.OpenToday()
			if err != nil {
				t.Fatalf("OpenToday: %v", err)
			}
			name := "01-journal/daily/" + s.Today() + ".md"
			got, err := os.ReadFile(dir + "/" + name)
			if err != nil && scenario != "stale-write" {
				t.Fatal(err)
			}
			switch scenario {
			case "fresh":
				if string(got) != "## Herdr Todos\n" {
					t.Errorf("建档 %q", got)
				}
				if state.Today.Exists != true || string(state.Today.Raw) != "## Herdr Todos\n" {
					t.Errorf("快照 %+v", state.Today)
				}
			case "missing-title":
				if string(got) != "前言\n\n## Herdr Todos\n" {
					t.Errorf("补标题 %q", got)
				}
			case "obsidian-first":
				if string(got) != "## Herdr Todos\n- [ ] Obsidian\n" {
					t.Errorf("Obsidian 内容被改 %q", got)
				}
			case "existing":
				if string(state.Today.Raw) != "## Herdr Todos\n- [ ] 既有\n" {
					t.Errorf("已有内容 %q", state.Today.Raw)
				}
			case "template-iso-week":
				if s.Today() != "2021-01-01" {
					t.Fatalf("今天 %q", s.Today())
				}
				if string(got) != "# 2021-01-01 2020-W53\n\n## Herdr Todos\n" {
					t.Errorf("模板 %q", got)
				}
				yd := state.Yesterday
				if yd.Exists {
					t.Errorf("昨天不应建档 %+v", yd)
				}
				if _, err := os.Stat(dir + "/01-journal/daily/2020-12-31.md"); !os.IsNotExist(err) {
					t.Errorf("昨天被建档 %v", err)
				}
			case "midnight":
				before := state
				s.clock = func() time.Time { return time.Date(2026, 1, 3, 0, 0, 30, 0, time.Local) }
				after, err := s.OpenToday()
				if err != nil {
					t.Fatal(err)
				}
				if after.Epoch == before.Epoch {
					t.Error("换日未推进会话代号")
				}
				if after.Today.Day != s.Today() {
					t.Errorf("新日期 %+v", after.Today)
				}
				if _, err := os.Stat(dir + "/01-journal/daily/2026-01-03.md"); err != nil {
					t.Errorf("新一天未建档 %v", err)
				}
			case "stale-write":
				s2 := NewSession()
				if err := s2.Switch(dir); err != nil {
					t.Fatal(err)
				}
				s2.Authorize()
				before, _ := s2.OpenToday()
				s.clock = func() time.Time { return time.Date(2026, 1, 4, 1, 0, 0, 0, time.Local) }
				after, err := s.OpenToday()
				if err != nil {
					t.Fatal(err)
				}
				if after.Epoch == before.Epoch {
					t.Error("旧会话代号未被取代")
				}
				var _ journal.Root
			}
		})
	}
}
