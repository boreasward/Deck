package main

import (
	"deck/internal/settings"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newVault(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"01-journal/daily", "templates", ".obsidian"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeSample(t, root+"/.obsidian/daily-notes.json", `{"folder":"01-journal/daily","format":"YYYY-MM-DD","template":"templates/day"}`)
	writeSample(t, root+"/templates/day.md", "# {{date:YYYY-MM-DD}} {{date:GGGG-[W]WW}}\n## Herdr Todos\n")
	return root
}
func writeSample(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func readSample(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func newDesk(t *testing.T) (*Deck, string, string) {
	t.Helper()
	vault := newVault(t)
	dir := t.TempDir()
	store, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *settings.Config) error { c.Vault = vault; return nil }); err != nil {
		t.Fatal(err)
	}
	b := newDeck(dir)
	t.Cleanup(b.close)
	return b, vault, vault + "/01-journal/daily/"
}
func getDay(t *testing.T, b *Deck) Day {
	t.Helper()
	day, err := b.Today(true)
	if err != nil {
		t.Fatal(err)
	}
	return day
}
func submit(t *testing.T, b *Deck, d Day, c Command) Outcome {
	t.Helper()
	result, err := b.Execute(d.Scope, d.Version, c)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func permit(t *testing.T, b *Deck, vault string) {
	t.Helper()
	cfg, err := b.Save(Change{Type: "authorize", Vault: vault, Value: true})
	if err != nil || !cfg.Authorized {
		t.Fatalf("授权 %v %v", cfg, err)
	}
}
func TestBridgeScopeAndMutation(t *testing.T) {
	b, vault, dir := newDesk(t)
	d := getDay(t, b)
	path := dir + d.Date + ".md"
	if d.ReadOnly == "" {
		t.Fatal("未经许可可写")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("只读状态建档")
	}
	permit(t, b, vault)
	d = getDay(t, b)
	if !strings.Contains(readSample(t, path), d.Date) {
		t.Fatal("模板未展开")
	}
	a := submit(t, b, d, Command{Type: "add", Title: "测试分组", Group: true})
	if len(a.Day.Rows) != 1 || a.Day.Rows[0].Done != nil {
		t.Fatal(a)
	}
	child := submit(t, b, a.Day, Command{Type: "add", Parent: a.Day.Rows[0].ID, Title: "原始子项"})
	if len(child.Day.Rows) != 2 || child.Day.Rows[1].Parent != a.Day.Rows[0].ID {
		t.Fatal(child)
	}
	renamed := submit(t, b, child.Day, Command{Type: "rename", ID: child.Day.Rows[1].ID, Title: "修改子项"})
	if !strings.Contains(readSample(t, path), "修改子项") {
		t.Fatal(renamed)
	}
	toggled := submit(t, b, renamed.Day, Command{Type: "toggle", ID: renamed.Day.Rows[1].ID, Done: true})
	if !strings.Contains(readSample(t, path), "[x] 修改子项") {
		t.Fatal(toggled)
	}
	deleted := submit(t, b, toggled.Day, Command{Type: "clear"})
	if deleted.Day.Undo == nil || len(deleted.Day.Rows) != 1 {
		t.Fatal(deleted)
	}
	restored := submit(t, b, deleted.Day, Command{Type: "undo"})
	if len(restored.Day.Rows) != 2 {
		t.Fatal(restored)
	}
	writeSample(t, path, "## Herdr Todos\n- [ ] 外部\n")
	bad := submit(t, b, restored.Day, Command{Type: "delete", IDs: []string{restored.Day.Rows[0].ID}})
	if bad.Problem != "conflict" || !strings.Contains(readSample(t, path), "外部") {
		t.Fatal(bad)
	}
	other := newVault(t)
	if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Save(Change{Type: "authorize", Value: true, Vault: vault}); err == nil {
		t.Fatal("旧许可套到新库")
	}
	if d2 := getDay(t, b); d2.Scope == d.Scope || d2.ReadOnly == "" {
		t.Fatal(d2)
	}
}
func TestBridgeMigrationConflictsAndRecovery(t *testing.T) {
	for _, mode := range []string{"migrate", "clean", "manual", "cancel", "finish"} {
		t.Run(mode, func(t *testing.T) {
			b, vault, dir := newDesk(t)
			permit(t, b, vault)
			d := getDay(t, b)
			yp := dir + d.Yesterday + ".md"
			tp := dir + d.Date + ".md"
			writeSample(t, yp, "## Herdr Todos\n- [ ] 旧\n")
			d = getDay(t, b)
			writeSample(t, yp, "## Herdr Todos\n- [ ] 最新\n- [x] 保留\n")
			conflict := submit(t, b, d, Command{Type: "migrate"})
			if conflict.Problem != "conflict" || strings.Contains(readSample(t, tp), "最新") {
				t.Fatal(conflict)
			}
			if mode != "migrate" {
				b.session.PoisonTransfer()
			}
			result := submit(t, b, conflict.Day, Command{Type: "migrate"})
			if mode == "migrate" {
				if result.Problem != "" || !strings.Contains(readSample(t, result.Backup+"/yesterday.before"), "最新") {
					t.Fatal(result)
				}
			} else {
				b.session.ClearTransferHook()
				if result.Day.Recovery == nil || result.Day.ReadOnly == "" {
					t.Fatal(result)
				}
				if mode == "manual" {
					writeSample(t, yp, "## Herdr Todos\n新外部原文\n")
				}
				if mode == "cancel" {
					writeSample(t, tp, readSample(t, result.Day.Recovery.Files[1].Backup))
				}
				if mode == "finish" {
					writeSample(t, yp, readSample(t, strings.TrimSuffix(result.Day.Recovery.Files[0].Backup, "before")+"after"))
				}
				d = getDay(t, b)
				if d.Recovery == nil || d.Recovery.Action != mode {
					t.Fatalf("%+v", d.Recovery)
				}
				r := submit(t, b, d, Command{Type: "recover", ID: d.Recovery.ID, Action: mode})
				if r.Problem != "" || r.Day.Recovery != nil {
					t.Fatal(r)
				}
				if mode == "manual" {
					if !strings.Contains(readSample(t, yp), "新外部原文") {
						t.Fatal("人工核对覆盖用户内容")
					}
					return
				}
				if mode == "cancel" {
					if strings.Contains(readSample(t, tp), "最新") {
						t.Fatal("取消后改写")
					}
					return
				}
			}
			if strings.Count(readSample(t, tp), "最新") != 1 || strings.Contains(readSample(t, yp), "最新") || !strings.Contains(readSample(t, yp), "保留") {
				t.Fatal("迁移丢失或重复")
			}
		})
	}
}
func TestBridgePendingDetailsSurviveParseError(t *testing.T) {
	for _, mode := range []string{"notes", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			b, vault, dir := newDesk(t)
			clock := func() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local) }
			b.session.SetClock(clock)
			permit(t, b, vault)
			tp, yp := dir+"2026-12-16.md", dir+"2026-12-15.md"
			writeSample(t, tp, "## Herdr Todos\n- [ ] 今天\n")
			const yesterday = "## Herdr Todos\n- [ ] 迁移\n  原始说明\n- [x] 昨天\n"
			writeSample(t, yp, yesterday)
			b.session.PoisonTransfer()
			out := submit(t, b, getDay(t, b), Command{Type: "migrate"})
			if out.Problem != "partial" || out.Day.Recovery == nil {
				t.Fatal(out)
			}
			b.close()
			current := strings.Replace(readSample(t, tp), "原始说明", "外部说明", 1)
			if mode == "invalid" {
				current += "```\n"
			}
			writeSample(t, tp, current)
			re := newDeck(b.dir)
			defer re.close()
			re.session.SetClock(clock)
			d := getDay(t, re)
			if d.Recovery == nil || d.Recovery.Action != "manual" || len(d.Recovery.Files) != 2 || d.ReadOnly == "" {
				t.Fatal(d)
			}
			if mode == "invalid" && !strings.Contains(d.ReadOnly, "第 5 行") {
				t.Fatal(d.ReadOnly)
			}
			f := d.Recovery.Files[1]
			if !strings.Contains(f.Current, "  外部说明") || !strings.Contains(f.Expected, "  原始说明") || f.Backup != out.Day.Recovery.Files[1].Backup {
				t.Fatal(f)
			}
			cmd := Command{Type: "recover", Action: "manual", ID: d.Recovery.ID}
			if submit(t, re, d, cmd).Problem == "" {
				t.Fatal("未经授权结案")
			}
			permit(t, re, vault)
			d = getDay(t, re)
			if submit(t, re, d, Command{Type: "add", Title: "不可写"}).Problem == "" {
				t.Fatal("未决期间写入")
			}
			resolved := submit(t, re, d, cmd)
			if resolved.Problem != "" || resolved.Day.Recovery != nil || readSample(t, tp) != current || readSample(t, yp) != yesterday || readSample(t, f.Backup) != "## Herdr Todos\n- [ ] 今天\n" {
				t.Fatal(resolved)
			}
		})
	}
}

func TestBridgeManualReceiptWithInvalidYesterday(t *testing.T) {
	for _, crossDay := range []bool{false, true} {
		name := "same-day"
		if crossDay {
			name = "next-day"
		}
		t.Run(name, func(t *testing.T) {
			b, vault, dir := newDesk(t)
			now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)
			clock := func() time.Time { return now }
			b.session.SetClock(clock)
			permit(t, b, vault)
			tp, yp := dir+"2026-12-16.md", dir+"2026-12-15.md"
			writeSample(t, tp, "## Herdr Todos\n- [ ] 今天\n")
			writeSample(t, yp, "## Herdr Todos\n- [ ] 迁移\n  原始说明\n- [x] 昨天\n")
			b.session.PoisonTransfer()
			out := submit(t, b, getDay(t, b), Command{Type: "migrate"})
			if out.Problem != "partial" || out.Day.Recovery == nil {
				t.Fatal(out)
			}
			b.close()
			broken := yp
			if crossDay {
				now = now.AddDate(0, 0, 1)
				broken = tp
			}
			valid := readSample(t, broken)
			writeSample(t, broken, valid+"```\n")
			beforeT, beforeY := readSample(t, tp), readSample(t, yp)
			re := newDeck(b.dir)
			defer re.close()
			re.session.SetClock(clock)
			permit(t, re, vault)
			cur := getDay(t, re)
			r := cur.Recovery
			if r == nil || r.Action != "manual" || !strings.Contains(r.Files[0].Current+r.Files[1].Current, "代码围栏未闭合") {
				t.Fatal(cur)
			}
			attempt := submit(t, re, cur, Command{Type: "add", Title: "新日独立任务"})
			if crossDay {
				if attempt.Problem != "" || len(attempt.Day.Rows) != 1 {
					t.Fatal(attempt)
				}
				cur = attempt.Day
			} else if attempt.Problem == "" {
				t.Fatal("未决日期可写")
			}
			res := submit(t, re, cur, Command{Type: "recover", Action: "manual", ID: r.ID})
			if res.Problem != "" || !strings.Contains(res.Message, "已记录人工处理") || res.Day.Recovery != nil {
				t.Fatal(res)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(r.Files[0].Backup), "manual.json")); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(res.Day.MigrationError, filepath.Base(broken)) || !strings.Contains(res.Day.MigrationError, "第 5 行：代码围栏未闭合") {
				t.Fatal(res.Day.MigrationError)
			}
			if readSample(t, tp) != beforeT || readSample(t, yp) != beforeY {
				t.Fatal("结案修改两篇原文")
			}
			for _, init := range []bool{true, false} {
				d, err := re.Today(init)
				if err != nil || d.Date != cur.Date || d.ReadOnly != "" || len(d.Rows) != len(cur.Rows) || len(d.Candidates) != 0 || d.Recovery != nil {
					t.Fatal(d, err)
				}
			}
			if submit(t, re, res.Day, Command{Type: "migrate"}).Problem == "" {
				t.Fatal("错误昨日仍可迁移")
			}
			added := submit(t, re, res.Day, Command{Type: "add", Title: "结案后任务"})
			if added.Problem != "" || len(added.Day.Rows) != len(cur.Rows)+1 || readSample(t, broken) != valid+"```\n" {
				t.Fatal(added)
			}
			writeSample(t, broken, valid)
			repaired, err := re.Today(false)
			if err != nil || len(repaired.Candidates) == 0 || repaired.ReadOnly != "" || repaired.Version == added.Day.Version {
				t.Fatal(repaired, err)
			}
			if repaired.MigrationError != "" || repaired.TodayVersion == "" || repaired.TodayVersion != added.Day.TodayVersion {
				t.Fatal("修复昨日未正确区分两篇版本", repaired)
			}
			if submit(t, re, added.Day, Command{Type: "migrate"}).Problem != "conflict" {
				t.Fatal("旧版本未被拦截")
			}
		})
	}
}

func TestBridgeYesterdayReadFailure(t *testing.T) {
	b, vault, dir := newDesk(t)
	permit(t, b, vault)
	d := getDay(t, b)
	path := dir + d.Yesterday + ".md"
	writeSample(t, path, "## Herdr Todos\n- [ ] 昨日\n")
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	if _, err := b.Today(false); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("真实读取错误被吞掉 %v", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if got := getDay(t, b); len(got.Candidates) != 1 {
		t.Fatal(got)
	}
}

func TestBridgeMissingSection(t *testing.T) {
	for _, mode := range []string{"crlf", "permission"} {
		t.Run(mode, func(t *testing.T) {
			b, vault, dir := newDesk(t)
			permit(t, b, vault)
			path := dir + getDay(t, b).Date + ".md"
			writeSample(t, path, "# 原文\r\n")
			if mode == "permission" {
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
				for _, init := range []bool{true, false} {
					d, err := b.Today(init)
					if err == nil && d.ReadOnly == "" || readSample(t, path) != "# 原文\r\n" {
						t.Fatalf("补标题失败后可写 %+v %v", d, err)
					}
					if init && !errors.Is(err, os.ErrPermission) && !strings.Contains(d.ReadOnly, "权限") {
						t.Fatal("缺权限原因", err, d.ReadOnly)
					}
				}
				if err := os.Chmod(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			getDay(t, b)
			getDay(t, b)
			if got := readSample(t, path); got != "# 原文\r\n\r\n## Herdr Todos\r\n" {
				t.Fatalf("换行或重复补标题 %q", got)
			}
		})
	}
}

func TestBridgeIndependentChecks(t *testing.T) {
	b, _, _ := newDesk(t)
	path := t.TempDir() + "/hc"
	writeSample(t, path, "#!/bin/sh\nprintf '%s' '{\"terminals\":[{\"address\":\"test:t42\",\"agent\":\"custom\",\"status\":\"working\",\"name\":\"实机唯一\"}]}'\n")
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Save(Change{Type: "path", Key: "hcPath", Path: path}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Save(Change{Type: "path", Key: "vaultPath", Path: "/nonexistent"}); err == nil {
		t.Fatal("无效路径生效")
	}
	f := b.Agents()
	if len(f.Agents) != 1 || f.Agents[0].Address != "test:t42" {
		t.Fatal(f)
	}
	writeSample(t, path, "#!/bin/sh\nexit 1\n")
	f = b.Agents()
	if f.Error == "" || len(f.Agents) != 1 || !f.Agents[0].Stale {
		t.Fatal(f)
	}
	if _, err := b.Check("sqlitePath", t.TempDir()+"/deck.db"); err == nil {
		t.Fatal("不允许选择外部数据库")
	}
	if _, err := b.Save(Change{Type: "runtimes", Runtimes: []settings.Runtime{{ID: "a", Executable: path, Enabled: true}}, DefaultID: "a"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := b.Settings()
	if err != nil || cfg.DefaultID != "a" || cfg.HCPath != path {
		t.Fatal(cfg, err)
	}
}
func TestBridgeDayRollover(t *testing.T) {
	b, vault, dir := newDesk(t)
	now := time.Date(2026, 12, 16, 23, 59, 59, 0, time.Local)
	b.session.SetClock(func() time.Time { return now })
	permit(t, b, vault)
	d := getDay(t, b)
	now = now.Add(time.Second)
	r := submit(t, b, d, Command{Type: "add", Title: "旧日输入"})
	if r.Problem != "conflict" || r.Day.Date != "2026-12-17" || strings.Contains(readSample(t, dir+d.Date+".md"), "旧日输入") {
		t.Fatal(r)
	}
}

func TestBridgeCheckReasons(t *testing.T) {
	b, _, _ := newDesk(t)
	dir := t.TempDir()
	program := func(name, body string, mode os.FileMode) string {
		path := dir + "/" + name
		writeSample(t, path, body)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, item := range []struct{ path, want string }{
		{dir + "/missing", "不存在"},
		{program("locked", "#!/bin/sh\nexit 0\n", 0o600), "不可执行"},
		{program("bad", "#!/bin/sh\nprintf 'not json'\n", 0o700), "响应无效"},
		{program("failing", "#!/bin/sh\nexit 3\n", 0o700), "运行失败"},
	} {
		if got, err := b.Check("hcPath", item.path); err == nil || !strings.Contains(err.Error(), item.want) {
			t.Errorf("Check(%s) = %q, %v，应说明%s", item.path, got, err, item.want)
		}
	}
	slow := program("slow", "#!/bin/sh\nexec /bin/sleep 5\n", 0o700)
	if err := b.store.Update(func(c *settings.Config) error { c.HCPath = slow; return nil }); err != nil {
		t.Fatal(err)
	}
	if frame := b.Agents(); !strings.Contains(frame.Error, "超时") {
		t.Errorf("超时原因 = %q", frame.Error)
	}
}

// 只读原因不妨碍忽略：忽略只保存 Deck 自己的偏好，昨天原文保持不变。
func TestBridgeIgnoreWhileReadOnly(t *testing.T) {
	b, _, dir := newDesk(t)
	b.session.SetClock(func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.Local) })
	d := getDay(t, b)
	yp := dir + d.Yesterday + ".md"
	writeSample(t, yp, "## Herdr Todos\n- [ ] 旧\n")
	d = getDay(t, b)
	if d.ReadOnly == "" || len(d.Candidates) == 0 {
		t.Fatalf("应只读且有迁移候选：%q %v", d.ReadOnly, d.Candidates)
	}
	result := submit(t, b, d, Command{Type: "ignore"})
	if result.Problem != "" || len(result.Day.Candidates) != 0 {
		t.Fatal(result.Problem, result.Message, result.Day.Candidates)
	}
	if readSample(t, yp) != "## Herdr Todos\n- [ ] 旧\n" {
		t.Fatal("忽略改动了昨天原文")
	}
}

// 保存失败归为可重试并说明未能保存；恢复后同一条输入只写入一次。
func TestBridgeSaveFailureIsRetryable(t *testing.T) {
	b, vault, dir := newDesk(t)
	permit(t, b, vault)
	d := getDay(t, b)
	path := dir + d.Date + ".md"
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	command := Command{Type: "add", Title: "失败输入"}
	result, err := b.Execute(d.Scope, d.Version, command)
	if err != nil || result.Problem != "retry" {
		t.Fatalf("%+v %v", result, err)
	}
	// 原因要能读懂，不外露内部临时文件名和系统调用名。
	if result.Message != "未能保存：没有写入权限，请检查日记及其目录的权限" {
		t.Fatalf("失败原因 = %q", result.Message)
	}
	if len(result.Day.Rows) != 0 || strings.Contains(readSample(t, path), "失败输入") {
		t.Fatal("失败的输入被写入", result.Day.Rows)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if result = submit(t, b, result.Day, command); result.Problem != "" || strings.Count(readSample(t, path), "失败输入") != 1 {
		t.Fatalf("重试结果 %+v", result)
	}
}
