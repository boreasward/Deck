package view

import (
	"errors"
	"fmt"
	"path/filepath"

	"deck/internal/settings"
)

// runtimeForm 新增/编辑一套运行时的表单信号。
type runtimeForm struct {
	id, path, models, defaultModel, args *Signal[string]
	open                                 *Signal[bool]
	editing                              string // 空表示新增，否则为被编辑的运行时 ID
}

// initRuntimeForms 建立新增与编辑表单的信号。
func (s *Shell) initRuntimeForms() {
	if s.runtimeNewID == nil {
		s.runtimeNewID = NewSignal("")
		s.runtimeNewPath = NewSignal("")
		s.runtimeFormError = NewSignal("")
	}
}

// AddRuntime 校验并新增一套运行时：标识与绝对路径必填。
func (s *Shell) AddRuntime(id, path string) error {
	if id == "" {
		return errors.New("标识不能为空")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("可执行文件必须是绝对路径：%s", path)
	}
	err := s.updateConfig(func(c *settings.Config) error {
		for _, r := range c.Runtimes {
			if r.ID == id {
				return fmt.Errorf("标识 %s 已存在", id)
			}
		}
		c.Runtimes = append(c.Runtimes, settings.Runtime{ID: id, Executable: path, Enabled: true})
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

// openRuntimeEditor 打开一套运行时的字段编辑表单。
func (s *Shell) openRuntimeEditor(id string) {
	s.initRuntimeForms()
	e := s.runtimes
	e.mu.Lock()
	rv, ok := e.views[id]
	e.mu.Unlock()
	if !ok {
		return
	}
	if s.runtimeEditForm == nil {
		s.runtimeEditForm = &runtimeForm{
			id:           NewSignal(id),
			path:         NewSignal(rv.rt.Executable),
			models:       NewSignal(joinLines(rv.rt.Models)),
			defaultModel: NewSignal(rv.rt.DefaultModel),
			args:         NewSignal(joinArgs(rv.rt.Args)),
			open:         NewSignal(true),
			editing:      id,
		}
	} else {
		f := s.runtimeEditForm
		f.editing = id
		f.id.Set(id)
		f.path.Set(rv.rt.Executable)
		f.models.Set(joinLines(rv.rt.Models))
		f.defaultModel.Set(rv.rt.DefaultModel)
		f.args.Set(joinArgs(rv.rt.Args))
		f.open.Set(true)
	}
	s.redrawRuntimePanel()
}

// SaveRuntimeEditor 保存编辑表单：改名、路径、模型列表、默认模型与启动参数。
func (s *Shell) SaveRuntimeEditor() {
	f := s.runtimeEditForm
	if f == nil {
		return
	}
	id := f.editing
	newID := f.id.Get()
	path := f.path.Get()
	models := splitLines(f.models.Get())
	defaultModel := f.defaultModel.Get()
	args := splitArgs(f.args.Get())
	err := s.updateConfig(func(c *settings.Config) error {
		if newID != id {
			for _, r := range c.Runtimes {
				if r.ID == newID {
					return fmt.Errorf("标识 %s 已存在", newID)
				}
			}
		}
		for i := range c.Runtimes {
			if c.Runtimes[i].ID != id {
				continue
			}
			if defaultModel != "" && !containsString(models, defaultModel) {
				return fmt.Errorf("默认模型 %s 不在候选列表", defaultModel)
			}
			c.Runtimes[i].ID = newID
			c.Runtimes[i].Executable = path
			c.Runtimes[i].Models = models
			c.Runtimes[i].DefaultModel = defaultModel
			c.Runtimes[i].Args = args
			if c.Default == id {
				c.Default = newID
			}
		}
		return nil
	})
	if err != nil {
		s.runtimeFormError.Set(err.Error())
		return
	}
	// 同步展示视图的键。
	s.runtimes.mu.Lock()
	if newID != id {
		if rv, ok := s.runtimes.views[id]; ok {
			delete(s.runtimes.views, id)
			s.runtimes.views[newID] = rv
			for i, oid := range s.runtimes.order {
				if oid == id {
					s.runtimes.order[i] = newID
				}
			}
		}
	}
	s.runtimes.mu.Unlock()
	f.open.Set(false)
	s.runtimeFormError.Set("")
	s.redrawRuntimePanel()
}

// CloseRuntimeEditor 关闭编辑表单。
func (s *Shell) CloseRuntimeEditor() {
	if s.runtimeEditForm != nil {
		s.runtimeEditForm.open.Set(false)
	}
}

// runtimeEditorVisible 报告编辑表单是否打开（测试用）。
func (s *Shell) runtimeEditorVisible() bool {
	return s.runtimeEditForm != nil && s.runtimeEditForm.open.Get()
}

// runtimeEditorForm 返回编辑表单（测试用）。
func (s *Shell) runtimeEditorForm() *runtimeForm { return s.runtimeEditForm }

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func joinLines(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}

func splitLines(v string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(v); i++ {
		if i == len(v) || v[i] == '\n' {
			line := v[start:i]
			if line != "" {
				out = append(out, line)
			}
			start = i + 1
		}
	}
	return out
}

func joinArgs(list []string) string {
	out := ""
	for i, a := range list {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}

func splitArgs(v string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(v); i++ {
		if i == len(v) || v[i] == ' ' {
			a := v[start:i]
			if a != "" {
				out = append(out, a)
			}
			start = i + 1
		}
	}
	return out
}
