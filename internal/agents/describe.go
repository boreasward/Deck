package agents

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Describe 把连接 hc 的失败转成界面显示的原因：路径无效、文件不存在、
// 不可执行、超时、响应无效或 hc 自身退出失败。原生界面的 errText 文案不变。
func Describe(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errHCPath):
		return "hc 路径无效"
	case errors.Is(err, errHCOutput):
		return "hc 响应无效：" + strings.TrimPrefix(err.Error(), errHCOutput.Error()+": ")
	case errors.Is(err, context.DeadlineExceeded):
		return "连接 Herdr 超时"
	case errors.Is(err, os.ErrNotExist):
		return "hc 文件不存在"
	case errors.Is(err, os.ErrPermission):
		return "hc 文件不可执行"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return "hc 运行失败（退出码 " + strconv.Itoa(exit.ExitCode()) + "）"
	}
	return "Herdr 不可达：" + err.Error()
}
