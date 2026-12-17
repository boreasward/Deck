package agents

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"deck/internal/probe"
)

// Describe 把连接 hc 的失败转成界面显示的原因：路径无效、文件不存在、
// 不可执行、超时、响应无效或 hc 自身退出失败。原生界面的 errText 文案不变。
func Describe(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errHCPath):
		return "hc 路径无效"
	case errors.Is(err, errHCUnknown):
		return "Herdr 服务状态未知"
	case errors.Is(err, errHCSocketNotRunning):
		return "Herdr 服务未运行"
	case errors.Is(err, errHCSocketPermission):
		return "Herdr 服务不可访问"
	case errors.Is(err, errHCService):
		return "Herdr 服务返回错误"
	case errors.Is(err, errHCSocket):
		return "Herdr 连接异常"
	case errors.Is(err, errHCOutput):
		return "hc 响应无效：" + strings.TrimPrefix(err.Error(), errHCOutput.Error()+": ")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, probe.ErrTimeout):
		return "连接 Herdr 超时"
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.Is(err, os.ErrNotExist), errors.Is(err, probe.ErrMissing):
		return "hc 文件不存在"
	case errors.Is(err, os.ErrPermission), errors.Is(err, probe.ErrNotExecutable):
		return "hc 文件不可执行"
	}
	if code := probe.ExitCode(err); code >= 0 {
		return "hc 运行失败（退出码 " + strconv.Itoa(code) + "）"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return "hc 运行失败（退出码 " + strconv.Itoa(exit.ExitCode()) + "）"
	}
	if errors.Is(err, probe.ErrLimitExceeded) {
		return "hc 输出过长"
	}
	return "Herdr 不可达：" + err.Error()
}
