package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"deck/internal/agents"
	"deck/internal/journal"
	"deck/internal/localdb"
	"deck/internal/outline"
	"deck/internal/probe"
	"deck/internal/settings"
	"deck/internal/workspace"
	"github.com/egoist/mygo"
)

// Deck is the only service exposed to the WebView. Files, paths used for
// mutations, session clocks and authorization remain owned by Go.
type Deck struct {
	mu                sync.Mutex
	dir               string
	store             *settings.Store
	session           *workspace.Session
	startup, vaultErr error
	generation        uint64
	lastDay           string
	cache             Frame
	hcEpoch           uint64
	hcQueries         context.Context
	cancelQueries     context.CancelFunc
	ctx               context.Context
	cancel            context.CancelFunc
	report            func(string)
	legacyDir         string
	host              probe.Host
	auto              bool
	workers           sync.WaitGroup
	vaultMu           sync.Mutex
	notifySettings    func()
	storage           preferenceStore
	catalogs          map[string]discovery
	hcPath            string
	hcCancel          context.CancelFunc
	hcStarting        bool
	hcError           string
	hcRequest         uint64
}

type Config struct {
	DatabaseError string             `json:"databaseError"`
	HCManual      bool               `json:"hcManual"`
	Discovered    []RuntimeInfo      `json:"discovered"`
	Vault         string             `json:"vaultPath"`
	HCPath        string             `json:"hcPath"`
	SQLite        string             `json:"sqlitePath"`
	Authorized    bool               `json:"authorized"`
	DefaultID     string             `json:"defaultID"`
	Runtimes      []settings.Runtime `json:"runtimes"`
}
type Change struct {
	RuntimeKey string             `json:"runtimeKey,omitempty"`
	Override   string             `json:"override,omitempty"`
	Type       string             `json:"type"`
	Vault      string             `json:"vault,omitempty"`
	Value      bool               `json:"value,omitempty"`
	Key        string             `json:"key,omitempty"`
	Path       string             `json:"path,omitempty"`
	Runtimes   []settings.Runtime `json:"runtimes,omitempty"`
	DefaultID  string             `json:"defaultID,omitempty"`
}

func (b *Deck) config() Config {
	c := b.store.Get()
	_, allow := b.session.Vault()
	if c.Runtimes == nil {
		c.Runtimes = []settings.Runtime{}
	}
	return Config{Vault: c.Vault, HCPath: b.effectiveHC(c.HCPath), HCManual: c.HCPath != "", SQLite: localdb.Path(b.dir), DatabaseError: b.storage.problem(), Authorized: allow, DefaultID: c.Default, Runtimes: c.Runtimes, Discovered: b.runtimeInfo(c)}
}
func (b *Deck) Settings() (Config, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startup != nil {
		return Config{}, b.startup
	}
	return b.config(), nil
}
func (b *Deck) Choose(key string) (string, error) {
	title, ok := map[string]string{"vaultPath": "选择笔记库", "hcPath": "选择 hc", "executable": "选择可执行文件"}[key]
	if !ok {
		return "", errors.New("未知路径类型")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: key == "vaultPath", ShowHiddenFiles: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}
func (b *Deck) Check(key, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("请使用绝对路径")
	}
	ctx, cancel := context.WithTimeout(b.ctx, 3*time.Second)
	defer cancel()
	switch key {
	case "vaultPath":
		r, err := journal.OpenRoot(path)
		if err != nil {
			return "", err
		}
		defer r.Close()
		cfg, err := r.Validate()
		if err != nil {
			return "", err
		}
		return cfg.Dir + " · YYYY-MM-DD · " + cfg.TemplateFile(), nil
	case "hcPath":
		s, err := b.hcSnapshot(ctx, path)
		if agents.IsSocketNotRunning(err) {
			return "hc 路径有效，服务未运行。保存后会尝试启动。", nil
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			return "", errors.New(agents.Describe(err))
		}
		return fmt.Sprintf("已连接 · %d 个 Agent", len(s.Agents)), nil
	case "executable":
		v, err := b.host.Version(ctx, path)
		if err != nil {
			return "", err
		}
		return v.Path + " · " + v.Version, nil
	default:
		return "", errors.New("未知路径类型")
	}
}
func (b *Deck) Save(c Change) (Config, error) {
	if c.Type == "path" && c.Key == "vaultPath" {
		return b.switchVault(c.Path)
	}
	if c.Type == "path" {
		if c.Key != "hcPath" {
			return Config{}, errors.New("未知路径")
		}
		if !filepath.IsAbs(c.Path) {
			return Config{}, errors.New("请使用绝对路径")
		}
		if _, err := b.host.Resolve("hc", c.Path); err != nil {
			return Config{}, err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startup != nil {
		return Config{}, b.startup
	}
	if err := b.ctx.Err(); err != nil {
		return Config{}, err
	}
	cfg := b.store.Get()
	switch c.Type {
	case "authorize":
		path, _ := b.session.Vault()
		if c.Vault == "" || c.Vault != path {
			return Config{}, errors.New("笔记库已切换，请重新授权")
		}
		if c.Value {
			b.session.Authorize()
		} else {
			b.session.Revoke()
		}
		b.generation++
		return b.config(), nil
	case "path":
		cfg.HCPath = c.Path
	case "autoHC":
		cfg.HCPath = ""
	default:
		if err := b.changeRuntime(&cfg, c); err != nil {
			return Config{}, err
		}
	}
	if err := b.store.Replace(cfg); err != nil {
		return Config{}, err
	}
	if c.Type == "path" || c.Type == "autoHC" {
		b.resetHCLocked()
		if b.auto {
			b.ensureHCLocked()
		}
	}
	return b.config(), nil
}

func (b *Deck) switchVault(path string) (Config, error) {
	if !filepath.IsAbs(path) {
		return Config{}, errors.New("请使用绝对路径")
	}
	b.vaultMu.Lock()
	defer b.vaultMu.Unlock()
	b.mu.Lock()
	old := b.session
	startup := b.startup
	b.mu.Unlock()
	if startup != nil {
		return Config{}, startup
	}
	candidate, err := old.Candidate(path)
	if err != nil {
		return Config{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ctx.Err(); err != nil {
		candidate.Close()
		return Config{}, err
	}
	id, _ := candidate.VaultIdentity()
	if current, ok := b.session.VaultIdentity(); ok && current == id {
		candidate.Close()
		return b.config(), nil
	}
	if err := b.store.Update(func(cfg *settings.Config) error { cfg.Vault = id.Path; return nil }); err != nil {
		candidate.Close()
		return Config{}, err
	}
	b.session.Close()
	b.session = candidate
	b.generation++
	b.lastDay = ""
	b.vaultErr = nil
	return b.config(), nil
}

type AgentRow struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Cwd     string `json:"cwd"`
	Runtime string `json:"runtime"`
	Status  string `json:"status"`
	Life    string `json:"life"`
	Stale   bool   `json:"stale"`
}
type Frame struct {
	Updated string     `json:"updated"`
	Agents  []AgentRow `json:"agents"`
	Error   string     `json:"error"`
}

func (b *Deck) Agents() Frame {
	b.mu.Lock()
	empty := Frame{Agents: []AgentRow{}, Error: "尚未选择 hc"}
	if b.startup != nil {
		b.mu.Unlock()
		empty.Error = b.startup.Error()
		return empty
	}
	path, epoch := b.effectiveHC(b.store.Get().HCPath), b.hcEpoch
	b.hcRequest++
	request := b.hcRequest
	queries := b.hcQueries
	reason := b.hcError
	if reason != "" {
		empty.Error = reason
	}
	b.mu.Unlock()
	if path == "" {
		return empty
	}
	if !filepath.IsAbs(path) {
		empty.Error = "hc 路径必须为绝对路径"
		return empty
	}
	ctx, cancel := context.WithTimeout(queries, 1500*time.Millisecond)
	defer cancel()
	snapshot, err := b.hcSnapshot(ctx, path)
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.hcEpoch || request != b.hcRequest {
		return empty
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		f := b.cache
		f.Error = agents.Describe(err)
		if reason != "" && reason != f.Error {
			f.Error = reason + " · " + f.Error
		}
		f.Agents = append([]AgentRow{}, f.Agents...)
		for i := range f.Agents {
			f.Agents[i].Stale = true
		}
		return f
	}
	f := Frame{Updated: time.Now().Format("15:04:05"), Agents: []AgentRow{}}
	for _, a := range snapshot.Agents {
		f.Agents = append(f.Agents, AgentRow{a.Name, a.Address, a.Cwd, a.Runtime, a.StatusText, a.LifeText, false})
	}
	b.hcError = ""
	b.cache = f
	return f
}

type TaskRow struct {
	ID     string `json:"id"`
	Parent string `json:"parent"`
	Title  string `json:"title"`
	Done   *bool  `json:"done,omitempty"`
}
type UndoInfo struct {
	Trees int   `json:"trees"`
	Until int64 `json:"until"`
}
type Comparison struct {
	Day      string `json:"day"`
	Original string `json:"original"`
	Expected string `json:"expected"`
	Current  string `json:"current"`
	Backup   string `json:"backup"`
}
type RecoveryView struct {
	ID     string       `json:"id"`
	Action string       `json:"action"`
	Reason string       `json:"reason"`
	Files  []Comparison `json:"files"`
}
type Day struct {
	Scope             string        `json:"scope"`
	Version           string        `json:"version"`
	TodayVersion      string        `json:"todayVersion"`
	MigrationError    string        `json:"migrationError,omitempty"`
	PreferenceWarning string        `json:"preferenceWarning,omitempty"`
	Date              string        `json:"date"`
	Yesterday         string        `json:"yesterday"`
	Vault             string        `json:"vault"`
	ReadOnly          string        `json:"readOnly"`
	Rows              []TaskRow     `json:"rows"`
	Candidates        []string      `json:"candidates"`
	Folded            []string      `json:"folded"`
	Expanded          bool          `json:"expanded"`
	Undo              *UndoInfo     `json:"undo,omitempty"`
	Recovery          *RecoveryView `json:"recovery,omitempty"`
}
type snapshot struct {
	day     Day
	base    workspace.TodayState
	doc     *outline.Document
	ids     map[string]int
	prefs   localdb.Prefs
	pending *journal.Recovery
}

func (b *Deck) Today(initialize bool) (Day, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.snapshot(initialize)
	return s.day, err
}
func (b *Deck) snapshot(init bool) (snapshot, error) {
	var s snapshot
	if b.startup != nil {
		return s, b.startup
	}
	if b.vaultErr != nil {
		if err := b.session.Switch(b.store.Get().Vault); err != nil {
			return s, err
		}
		b.vaultErr = nil
		b.generation++
	}
	if err := b.ctx.Err(); err != nil {
		return s, err
	}
	var err error
	if init || b.lastDay != b.session.Today() {
		s.base, err = b.session.OpenToday()
	} else {
		s.base, err = b.session.RefreshToday()
	}
	if err != nil {
		return s, err
	}
	a, y := s.base.Today, s.base.Yesterday
	b.lastDay = a.Day
	d := Day{Date: a.Day, Yesterday: y.Day, Vault: s.base.Scope.VaultPath, Scope: fmt.Sprintf("%d/%s", b.generation, a.Day), ReadOnly: s.base.ReadOnly, Rows: []TaskRow{}, Candidates: []string{}, Folded: []string{}}
	h := sha256.New()
	hashFile := func(file journal.Snapshot) {
		fmt.Fprintf(h, "%s/%t/%d/%d/%x;", file.Day, file.Exists, file.Dev, file.Inode, file.Digest)
	}
	hashFile(a)
	// 仅用于判断今日草稿是否过期。提交仍校验包含两篇日记和未决批次的 Version。
	d.TodayVersion = fmt.Sprintf("%x", h.Sum(nil))
	hashFile(y)
	s.prefs = b.readPrefs(d.Vault, d.Date)
	if malformedPreference(b.storage.days[keyFor(d.Vault, d.Date)].err) {
		d.PreferenceWarning = "当天的偏好记录损坏。下次更改偏好时会保存新记录，日记内容不受影响。"
	}
	d.Folded = append(d.Folded, s.prefs.Folded...)
	d.Expanded = s.prefs.Expanded
	fmt.Fprint(h, s.prefs.Ignored)
	// 解析错误只能阻止普通编辑，不能遮住未决记录或阻止人工结案。
	s.doc, err = outline.Parse(a.Raw)
	if err != nil {
		d.ReadOnly = fmt.Sprintf("%s · %v", a.Rel, err)
	} else {
		if len(s.doc.Issues) > 0 {
			issue := s.doc.Issues[0]
			d.ReadOnly = fmt.Sprintf("%s · 第 %d 行，%s", a.Rel, issue.Line, issue.Reason)
		} else if !s.doc.HasSection && d.ReadOnly == "" {
			d.ReadOnly = "缺少任务小节，请检查写入权限后重新打开 Today"
		}
		s.populateRows(&d, b.session)
	}
	pending, err := b.session.PendingBatches()
	if err != nil {
		return s, err
	}
	if len(pending) > 0 {
		rec := &pending[0]
		s.pending = rec
		m := rec.Manifest
		if m.Today != d.Date {
			rec.Action = "manual"
			rec.Reason = "批次已跨日，请人工核对"
		}
		fmt.Fprintf(h, "%v/%x/%x/%s", m, rec.Today.Digest, rec.Yesterday.Digest, rec.Action)
		view := &RecoveryView{ID: m.ID, Action: rec.Action, Reason: rec.Reason}
		for _, i := range []int{1, 0} {
			current, name := rec.Today, "today.before"
			if i == 1 {
				current, name = rec.Yesterday, "yesterday.before"
			}
			view.Files = append(view.Files, compareJournal(rec.Original[i], rec.Expected[i], current, filepath.Join(b.session.BatchBackupPath(m.ID), name)))
		}
		d.Recovery = view
	} else if y.Exists && !s.prefs.Ignored {
		// 原文已读到，语法问题只影响候选清单，不能丢掉今天的快照或人工结案回执。
		yd, parseErr := outline.Parse(y.Raw)
		switch {
		case parseErr != nil:
			d.MigrationError = fmt.Sprintf("%s · %v", y.Rel, parseErr)
		case len(yd.Issues) > 0:
			issue := yd.Issues[0]
			d.MigrationError = fmt.Sprintf("%s · 第 %d 行：%s", y.Rel, issue.Line, issue.Reason)
		default:
			for _, item := range outline.Preview(yd) {
				d.Candidates = append(d.Candidates, strings.Join(append(item.Path, item.Title), " › "))
			}
		}
	}
	d.Version = fmt.Sprintf("%x", h.Sum(nil))
	s.day = d
	return s, nil
}

func (s *snapshot) populateRows(d *Day, session *workspace.Session) {
	keys := outline.Project(s.doc).Keys
	s.ids = make(map[string]int)
	var visit func(*outline.Node)
	visit = func(n *outline.Node) {
		row := TaskRow{ID: keys[n.ID], Parent: keys[n.Parent], Title: n.Title}
		if n.Kind == outline.KindTask {
			done := n.State == outline.CheckChecked
			row.Done = &done
		}
		s.ids[row.ID] = n.ID
		d.Rows = append(d.Rows, row)
		for _, child := range n.Children {
			visit(child)
		}
	}
	for _, n := range s.doc.Roots {
		visit(n)
	}
	if n := session.UndoTrees(s.base); n > 0 {
		d.Undo = &UndoInfo{n, session.UndoDeadline(s.base).UnixMilli()}
	}
}

// 三个版本共用同一段上下文。按原始行比较，保留任务缩进、说明、链接和围栏。
func compareJournal(original, expected []byte, current journal.Snapshot, backup string) Comparison {
	versions := [3][]byte{original, expected, current.Raw}
	var lines [3][]string
	for i, data := range versions {
		lines[i] = strings.SplitAfter(string(data), "\n")
	}
	a, b, c := lines[0], lines[1], lines[2]
	n := min(len(a), len(b), len(c))
	start, end := 0, 0
	for start < n && a[start] == b[start] && b[start] == c[start] {
		start++
	}
	for end < n-start && a[len(a)-1-end] == b[len(b)-1-end] && b[len(b)-1-end] == c[len(c)-1-end] {
		end++
	}
	// 上下各留一行，便于定位新增或移除发生的位置。
	start, end = max(0, start-1), max(0, end-1)
	text := func(i int) string {
		if versions[i] == nil {
			return "无法读取或核验"
		}
		return fmt.Sprintf("第 %d 行起\n%s", start+1, strings.Join(lines[i][start:len(lines[i])-end], ""))
	}
	view := Comparison{Day: current.Day, Backup: backup, Original: text(0), Expected: text(1), Current: text(2)}
	if original != nil && expected != nil {
		if len(b) > len(a) {
			view.Expected = "新增 · " + view.Expected
		} else if len(b) < len(a) {
			view.Expected = "移除 · " + view.Expected
		}
	}
	if !current.Exists {
		view.Current = "文件不存在"
	} else {
		if expected != nil && current.Digest != sha256.Sum256(expected) {
			view.Current = "与预期不符 · " + view.Current
		}
		if _, err := outline.Parse(current.Raw); err != nil {
			view.Current = err.Error() + "\n" + view.Current
		}
	}
	return view
}

func (b *Deck) Preferences(scope string, folded []string, expanded bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.snapshot(false)
	if err != nil {
		return err
	}
	if s.day.Scope != scope {
		return workspace.ErrConflict
	}
	var patch localdb.Patch
	if !slices.Equal(folded, s.prefs.Folded) {
		patch.Folded = &folded
	}
	if expanded != s.prefs.Expanded {
		patch.Expanded = &expanded
	}
	b.patchPrefs(s.day, patch)
	return nil
}

type Command struct {
	Type   string   `json:"type"`
	Title  string   `json:"title,omitempty"`
	Parent string   `json:"parent,omitempty"`
	Group  bool     `json:"group,omitempty"`
	Done   bool     `json:"done,omitempty"`
	ID     string   `json:"id,omitempty"`
	IDs    []string `json:"ids,omitempty"`
	Action string   `json:"action,omitempty"`
}
type Outcome struct {
	Day     Day    `json:"day"`
	Message string `json:"message"`
	Problem string `json:"problem"`
	Backup  string `json:"backup"`
}

func (b *Deck) Execute(scope, version string, c Command) (Outcome, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.snapshot(false)
	if err != nil {
		return Outcome{}, err
	}
	conflict := func(day Day) Outcome {
		return Outcome{Day: day, Problem: "conflict", Message: "日记已更新，本次修改未保存，请核对最新内容"}
	}
	if s.day.Scope != scope || s.day.Version != version {
		return conflict(s.day), nil
	}
	if (c.Type == "migrate" || c.Type == "ignore") && s.day.MigrationError != "" {
		return Outcome{Day: s.day, Problem: "conflict", Message: s.day.MigrationError}, nil
	}
	if c.Type != "recover" && c.Type != "ignore" && s.day.ReadOnly != "" {
		return Outcome{Day: s.day, Problem: "review", Message: s.day.ReadOnly}, nil
	}
	result := Outcome{Message: "已保存"}
	session := b.session
	switch c.Type {
	case "add", "rename", "toggle":
		id := s.ids[c.ID]
		if c.Type == "add" {
			id = s.ids[c.Parent]
		}
		if id == 0 && (c.Type != "add" || c.Parent != "") {
			return conflict(s.day), nil
		}
		op := outline.Op{ID: id, Type: outline.Action(c.Type), Title: c.Title, Kind: outline.KindTask, Version: s.doc.Version}
		if c.Group {
			op.Kind = outline.KindGroup
		}
		if c.Type == "toggle" {
			op.Type = outline.OpSetDone
			op.Done = &c.Done
		}
		err = session.Apply(op, s.base)
	case "delete", "complete", "clear":
		ids := make([]int, 0, len(c.IDs))
		for _, key := range c.IDs {
			if s.ids[key] == 0 {
				return conflict(s.day), nil
			}
			ids = append(ids, s.ids[key])
		}
		if c.Type == "complete" {
			err = session.Complete(ids, s.base)
		} else {
			err = session.Delete(ids, c.Type == "clear", s.base)
			result.Message = ""
		}
	case "undo":
		err = session.Undo()
		result.Message = "已恢复删除的任务"
	case "ignore":
		ignored := true
		b.patchPrefs(s.day, localdb.Patch{Ignored: &ignored})
		result.Message = "今天已忽略"
	case "migrate":
		if len(s.day.Candidates) == 0 || s.pending != nil {
			return conflict(s.day), nil
		}
		err = session.ConfirmPreview(s.base, func(stage, path string) {
			if path != "" {
				result.Backup = path
			}
			if b.report != nil {
				b.report(stage)
			}
		})
		result.Message = "已迁移 " + strconv.Itoa(len(s.day.Candidates)) + " 项到 " + s.day.Date
	case "recover":
		if s.pending == nil || s.pending.Manifest.ID != c.ID || s.pending.Action != c.Action || c.Action == "" {
			return conflict(s.day), nil
		}
		err = session.ResolvePreview(*s.pending, c.Action)
		result.Message = "已完成核对"
		if c.Action == "manual" {
			result.Message = "已记录人工处理结果，备份仍保留"
		}
	default:
		return Outcome{}, errors.New("未知操作")
	}
	next, readErr := b.snapshot(false)
	if readErr != nil {
		return Outcome{}, readErr
	}
	result.Day = next.day
	if err != nil {
		result.Message = "未能保存：" + saveReason(err)
		result.Problem = "retry"
		switch {
		case next.pending != nil:
			result.Problem = "partial"
		case c.Type == "complete" && next.day.Version != version:
			result.Problem = "partial"
		case errors.Is(err, workspace.ErrConflict) || next.day.Version != version:
			return conflict(next.day), nil
		case c.Type == "undo" || c.Type == "recover":
			result.Problem = "review"
		case c.Type == "migrate":
			result.Message = "迁移未写入，请检查备份和原文。" + saveReason(err)
		}
	}
	return result, nil
}

// saveReason 把保存失败的原因转成用户读得懂的说明，不外露内部临时文件名和
// 系统调用名；其余错误沿用原有文案。
func saveReason(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "没有写入权限，请检查日记及其目录的权限"
	case errors.Is(err, os.ErrNotExist):
		return "日记或所在目录已不存在，请重新读取"
	}
	return err.Error()
}
