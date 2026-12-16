package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const dailyDir = "01-journal/daily"

// DailyConfig is the validated daily-notes configuration of a vault.
type DailyConfig struct {
	Dir      string // vault-relative journal directory
	Template string // vault-relative template path, .md omitted allowed
	Raw      string
}

// TemplateFile locates the template bytes inside the vault.
func (c DailyConfig) TemplateFile() string { return c.Template }

// allowedVars matches the two date variables the plan permits.
var (
	allowedDateVar = regexp.MustCompile(`\{\{date:YYYY-MM-DD\}\}`)
	allowedWeekVar = regexp.MustCompile(`\{\{date:GGGG-\[W\]WW\}\}`)
	anyVarRe       = regexp.MustCompile(`\{\{[^}]*\}\}`)
)

// Validate reads .obsidian/daily-notes.json through the root handle and
// checks folder, format and template. It never writes.
func (r *Root) Validate() (DailyConfig, error) {
	obs, _, err := resolveInside(r.dir, ".obsidian/daily-notes.json")
	if err != nil {
		return DailyConfig{}, fmt.Errorf("读取日记配置: %w", err)
	}
	defer obs.Close()
	data, err := io.ReadAll(obs)
	if err != nil {
		return DailyConfig{}, err
	}
	var doc struct{ Folder, Format, Template *string }
	if err := json.Unmarshal(data, &doc); err != nil {
		return DailyConfig{}, fmt.Errorf("日记配置无效: %w", err)
	}
	if doc.Folder == nil || *doc.Folder != dailyDir {
		got := ""
		if doc.Folder != nil {
			got = *doc.Folder
		}
		return DailyConfig{}, fmt.Errorf("日记目录 %q 不符，需要 %s", got, dailyDir)
	}
	if doc.Format != nil && *doc.Format != "" && *doc.Format != "YYYY-MM-DD" {
		return DailyConfig{}, fmt.Errorf("日期格式 %q 不受支持", *doc.Format)
	}
	if doc.Template == nil || strings.TrimSpace(*doc.Template) == "" {
		return DailyConfig{}, errors.New("模板路径为空")
	}
	template := *doc.Template
	templateFile := template
	if !strings.HasSuffix(template, ".md") {
		templateFile += ".md"
	}
	for _, candidate := range []string{template, templateFile} {
		cfg, err := r.checkTemplate(candidate)
		if err == nil {
			return cfg, nil
		}
		if candidate == templateFile {
			return DailyConfig{}, err
		}
	}
	return DailyConfig{}, errors.New("模板不可用")
}

func (r *Root) checkTemplate(rel string) (DailyConfig, error) {
	relFile := filepath.ToSlash(rel)
	if strings.HasPrefix(relFile, "/") || strings.Contains(relFile, "..") {
		return DailyConfig{}, fmt.Errorf("模板路径越出笔记库: %s", rel)
	}
	f, _, err := resolveInside(r.dir, relFile)
	if err != nil {
		return DailyConfig{}, fmt.Errorf("模板 %s: %w", rel, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return DailyConfig{}, err
	}
	if info.IsDir() {
		return DailyConfig{}, fmt.Errorf("模板 %s 是目录", rel)
	}
	if strings.Contains(relFile, dailyDir+"/") && looksLikeDatedJournal(filepath.Base(relFile)) {
		return DailyConfig{}, fmt.Errorf("模板与日记重合: %s", rel)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return DailyConfig{}, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return DailyConfig{}, fmt.Errorf("模板 %s 是空白文件", rel)
	}
	for _, m := range anyVarRe.FindAllString(string(data), -1) {
		if !allowedDateVar.MatchString(m) && !allowedWeekVar.MatchString(m) {
			return DailyConfig{}, fmt.Errorf("模板 %s 含未知变量 %s", rel, m)
		}
	}
	return DailyConfig{Dir: dailyDir, Template: relFile, Raw: string(data)}, nil
}

var datedJournalRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.md$`)

func looksLikeDatedJournal(name string) bool { return datedJournalRe.MatchString(name) }

// Render expands the two date variables with the local date and ISO week.
func (c DailyConfig) Render(day time.Time) []byte {
	out := allowedDateVar.ReplaceAllString(c.Raw, day.Format("2006-01-02"))
	year, week := day.ISOWeek()
	weekText := fmt.Sprintf("%d-W%02d", year, week)
	out = allowedWeekVar.ReplaceAllString(out, weekText)
	return []byte(out)
}
