package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"time"

	"deck/internal/journal"
	"deck/internal/outline"
)

// TodayState 是 Today 页的一次快照：会话代号与今昨两篇的实况。
type TodayState struct {
	Epoch     int
	Scope     Scope
	Today     journal.Snapshot
	Yesterday journal.Snapshot
	ReadOnly  string // 非空时只读的原因
}

// Scope 标识当前会话：库、日期与代号。旧结果按代号丢弃。
type Scope struct {
	VaultPath string
	Day       string
	Epoch     int
}

const sectionHeading = "## Herdr Todos"

// bumpEpoch 在换日或切库时推进会话代号：所有旧请求、草稿与撤销随即失效。
func (s *Session) bumpEpoch() {
	s.epoch++
}

// OpenToday 按当前本地日期返回两篇快照。今天不存在时按模板建档；缺任务
// 小节时只在文末补空行与标题。昨天只读，不补建。未决批次先于建档拒绝。
func (s *Session) OpenToday() (TodayState, error)    { return s.readToday(true) }
func (s *Session) RefreshToday() (TodayState, error) { return s.readToday(false) }
func (s *Session) readToday(initialize bool) (TodayState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root == nil {
		return TodayState{}, fmt.Errorf("尚未选择笔记库")
	}
	day := s.Today()
	yesterdayDate := s.Now().AddDate(0, 0, -1).Format("2006-01-02")

	// 换日推进代号。
	if s.day != day {
		s.day = day
		s.bumpEpoch()
		s.undo = nil
	}

	// 未决批次先于建档检查：相关日期禁止初始化或写入。
	pending, err := s.root.Inspect()
	if err != nil {
		return TodayState{}, err
	}
	readOnly := ""
	for _, rec := range pending {
		if rec.Manifest.Today == day || rec.Manifest.Yesterday == day {
			readOnly = "有未决迁移批次 " + rec.Manifest.ID + "，相关日期禁止写入"
		}
	}

	// 读配置与模板（不写盘）。
	config, err := s.root.Validate()
	if err != nil {
		return TodayState{}, fmt.Errorf("日记配置无效: %w", err)
	}

	// 今天：不存在则建档。
	today, err := s.root.Read(day)
	if err != nil {
		return TodayState{}, err
	}
	if initialize && s.Authorized && !today.Exists && readOnly == "" {
		next, err := initDaily(config, day)
		if err != nil {
			return TodayState{}, err
		}
		g := s.guard(today)
		g.Authorized = s.Authorized
		g.Expected = nil
		if commitErr := s.root.Commit(g, next); commitErr != nil {
			// Obsidian 抢先建档：重读并保留对方内容。
			today, err = s.root.Read(day)
			if err != nil {
				return TodayState{}, err
			}
			if !today.Exists {
				return TodayState{}, fmt.Errorf("建档失败: %w", commitErr)
			}
		} else {
			today, err = s.root.Read(day)
			if err != nil {
				return TodayState{}, err
			}
		}
	}
	// 已有文件但缺任务小节：补分隔空行和标题（仅一次）。
	if initialize && today.Exists && readOnly == "" && s.Authorized {
		doc, err := outline.Parse(today.Raw)
		if err == nil && !doc.HasSection {
			next := appendMissingSection(today.Raw, doc.EOL)
			if err := s.root.Commit(s.guard(today), next); err != nil {
				if errors.Is(err, os.ErrPermission) {
					return TodayState{}, fmt.Errorf("无法补全任务小节，请检查日记及其目录的写入权限：%w", os.ErrPermission)
				}
				return TodayState{}, fmt.Errorf("无法补全任务小节：%w", err)
			}
			today, err = s.root.Read(day)
			if err != nil {
				return TodayState{}, err
			}
		}
	}

	// 昨天：只读，不补建。
	yesterday, err := s.root.Read(yesterdayDate)
	if err != nil {
		return TodayState{}, err
	}

	if !s.Authorized && readOnly == "" {
		readOnly = "尚未授权 Deck 写入当前库"
	}
	return TodayState{
		Epoch:     s.epoch,
		Scope:     Scope{VaultPath: s.root.Path, Day: day, Epoch: s.epoch},
		Today:     today,
		Yesterday: yesterday,
		ReadOnly:  readOnly,
	}, nil
}

// initDaily 从模板生成今天的日记：展开日期变量，缺任务小节时在文末补标题。
func initDaily(config journal.DailyConfig, day string) ([]byte, error) {
	dayTime, err := parseDay(day)
	if err != nil {
		return nil, err
	}
	// 模板含标题但以空白行开头时，初始化从首个实体行开始。
	body := bytes.TrimLeft(config.Render(dayTime), "\n\r")
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte(sectionHeading + "\n")
	}
	doc, err := outline.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("模板解析失败: %w", err)
	}
	if !doc.HasSection {
		body = appendMissingSection(body, doc.EOL)
	}
	return body, nil
}

// appendMissingSection 在已有日记文末补分隔空行和任务小节标题，沿用原换行。
func appendMissingSection(raw []byte, eol string) []byte {
	next := bytes.Clone(raw)
	if len(next) > 0 && !endsWithNewline(next) {
		next = append(next, eol...)
	}
	if len(next) > 0 && !bytes.HasSuffix(next, []byte(eol+eol)) {
		next = append(next, eol...)
	}
	next = append(next, sectionHeading+eol...)
	return next
}

func parseDay(day string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", day, time.Local)
}
