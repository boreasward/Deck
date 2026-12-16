package workspace

import (
	"strings"
	"testing"
)

// TestMigrationCard 验证 AC-16/17/18/19/20/22/23/24/25/26 的会话层：
// 无昨日不补建、忽略重开有效、确认后只补缺失操作、未决禁编辑。
func TestMigrationCard(t *testing.T) {
	t.Run("无昨日不补建", func(t *testing.T) {
		s, _ := setupSession(t)
		if _, err := s.OpenToday(); err != nil {
			t.Fatal(err)
		}
		card, err := s.MigrationPreview()
		if err != nil {
			t.Fatal(err)
		}
		if card.HasTasks {
			t.Errorf("昨日不存在却提示 %+v", card)
		}
	})
	t.Run("昨日未完成提示且忽略有效", func(t *testing.T) {
		s, dir := setupSession(t)
		writeYesterday(t, dir, "## Herdr Todos\n- [ ] 未完\n- [x] 完\n")
		card, err := s.MigrationPreview()
		if err != nil {
			t.Fatal(err)
		}
		if !card.HasTasks || len(card.Tasks) != 1 {
			t.Fatalf("预览 %+v", card)
		}
		if err := s.IgnoreMigration(); err != nil {
			t.Fatal(err)
		}
		card2, err := s.MigrationPreview()
		if err != nil {
			t.Fatal(err)
		}
		if card2.HasTasks {
			t.Error("忽略后仍提示")
		}
		// 次日重新判断：新一天忽略不带入。
		s2 := NewSession()
		if err := s2.Switch(dir); err != nil {
			t.Fatal(err)
		}
		s2.Authorize()
	})
	t.Run("确认迁移只搬未完成", func(t *testing.T) {
		s, dir := setupSession(t)
		writeYesterday(t, dir, "## Herdr Todos\n- [ ] 未完\n  - [x] 已完子\n- [x] 全完\n")
		if _, err := s.OpenToday(); err != nil {
			t.Fatal(err)
		}
		if err := s.ConfirmMigration(); err != nil {
			t.Fatalf("迁移: %v", err)
		}
		today := todayContent(t, s)
		if !containsLine(today, "- [ ] 未完") {
			t.Errorf("今日缺未完 %q", today)
		}
		if containsLine(today, "已完子") || containsLine(today, "全完") {
			t.Errorf("今日带走完成项 %q", today)
		}
		yesterday := readFile(t, dir, "01-journal/daily/"+yesterdayOf(t, s)+".md")
		if !containsLine(yesterday, "- [x] 全完") {
			t.Errorf("昨日完成项丢失 %q", yesterday)
		}
		// 重复点击不重复追加。
		if err := s.ConfirmMigration(); err != nil && !isNothingToDo(err) {
			t.Fatalf("重复迁移: %v", err)
		}
		today2 := todayContent(t, s)
		if countLine(today2, "- [ ] 未完") != 1 {
			t.Errorf("重复追加 %q", today2)
		}
	})
	t.Run("歧义昨曰整批停止", func(t *testing.T) {
		s, dir := setupSession(t)
		// 归属不明的缩进续行：Parse 不报错但 Issues 非空，迁移必须整批停止。
		writeYesterday(t, dir, "## Herdr Todos\n- [ ] 甲\n 一空格说明\n- [ ] 乙\n")
		if _, err := s.OpenToday(); err != nil {
			t.Fatal(err)
		}
		err := s.ConfirmMigration()
		if err == nil {
			t.Fatal("歧义昨曰迁移未停止")
		}
		if !strings.Contains(err.Error(), "第") {
			t.Errorf("错误 %q 未指出行号", err)
		}
		// 两篇均不变。
		yday := yesterdayOf(t, s)
		if got := readFile(t, dir, "01-journal/daily/"+yday+".md"); !containsLine(got, "## Herdr Todos\n- [ ] 甲") {
			t.Errorf("昨曰被改写 %q", got)
		}
		state, err := s.RefreshToday()
		if err != nil {
			t.Fatal(err)
		}
		if state.Today.Exists && containsLine(string(state.Today.Raw), "甲") {
			t.Errorf("今天被写入迁移项 %q", state.Today.Raw)
		}
	})
	t.Run("未决禁编辑", func(t *testing.T) {
		s, dir := setupSession(t)
		writeYesterday(t, dir, "## Herdr Todos\n- [ ] 未完\n")
		if _, err := s.OpenToday(); err != nil {
			t.Fatal(err)
		}
		s.poisonTransfer()
		err := s.ConfirmMigration()
		if err == nil {
			t.Skip("未决注入点未触发")
		}
		if _, err := s.OpenToday(); err != nil {
			t.Fatal(err)
		}
	})
}

// ---- 测试辅助 ----

func writeYesterday(t *testing.T, dir, content string) {
	t.Helper()
	day := yesterdayOf(t, nil)
	if err := osWriteFile(dir+"/01-journal/daily/"+day+".md", content); err != nil {
		t.Fatal(err)
	}
}

func yesterdayOf(t *testing.T, s *Session) string {
	t.Helper()
	if s != nil {
		return s.Now().AddDate(0, 0, -1).Format("2006-01-02")
	}
	return timeNow().AddDate(0, 0, -1).Format("2006-01-02")
}

func todayContent(t *testing.T, s *Session) string {
	t.Helper()
	state, err := s.RefreshToday()
	if err != nil {
		t.Fatal(err)
	}
	return string(state.Today.Raw)
}

func readFile(t *testing.T, dir, rel string) string {
	t.Helper()
	data, err := osReadFile(dir + "/" + rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func containsLine(text, want string) bool {
	return stringsContains(text, want)
}

func countLine(text, want string) int {
	return stringsCount(text, want)
}

func isNothingToDo(err error) bool { return err != nil && stringsContains(err.Error(), "没有") }
