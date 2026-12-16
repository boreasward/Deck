// Package probe 限时检查本机程序与数据库：每类检查可独立发起，结果带请求
// 编号返回，检查期间先清空旧结果。
package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// 检查失败分类。
var (
	ErrMissing        = errors.New("文件不存在")
	ErrNotExecutable  = errors.New("不可执行")
	ErrExitFailed     = errors.New("版本查询失败")
	ErrEmptyResult    = errors.New("无版本输出")
	ErrTimeout        = errors.New("检查超时")
	ErrProbeNotAbs    = errors.New("路径必须是绝对路径")
	ErrLimitExceeded  = errors.New("输出过长")
)

// checkTimeout 是一次版本检查的总时限。
const checkTimeout = 3 * time.Second

// maxOutput 限制版本输出的长度。
const maxOutput = 8 * 1024

// Version 是程序检查结果。
type Version struct {
	Path    string
	Version string
}

// CheckProgram 检查 path 指向的程序并查询版本：先检查普通文件与执行权限，
// 显式检查版本时直接执行指定文件的 --version，限时 3 秒，限制输出长度。
func CheckProgram(ctx context.Context, path string) (Version, error) {
	if !strings.HasPrefix(path, "/") {
		return Version{}, fmt.Errorf("%w: %s", ErrProbeNotAbs, path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Version{}, fmt.Errorf("%w: %s", ErrMissing, path)
		}
		return Version{}, fmt.Errorf("检查 %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// 允许软链，但以链接目标为准重新检查存在性由执行阶段处理。
		info, err = os.Stat(path)
		if err != nil {
			return Version{}, fmt.Errorf("%w: %s（软链目标缺失）", ErrMissing, path)
		}
	}
	if info.IsDir() {
		return Version{}, fmt.Errorf("%w: %s 是目录", ErrNotExecutable, path)
	}
	if info.Mode()&0o111 == 0 {
		return Version{}, fmt.Errorf("%w: %s", ErrNotExecutable, path)
	}

	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if cctx.Err() != nil {
			return Version{}, fmt.Errorf("%w: %s", ErrTimeout, path)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return Version{}, fmt.Errorf("%w（退出码 %d）", ErrExitFailed, exitErr.ExitCode())
		}
		return Version{}, fmt.Errorf("执行 %s: %w", path, err)
	}
	if cctx.Err() != nil {
		return Version{}, fmt.Errorf("%w: %s", ErrTimeout, path)
	}
	text := strings.TrimSpace(out.String())
	if len(out.String()) > maxOutput {
		return Version{}, fmt.Errorf("%w: %s", ErrLimitExceeded, path)
	}
	if text == "" {
		return Version{}, fmt.Errorf("%w: %s --version 无输出", ErrEmptyResult, path)
	}
	// 取第一行，再从其中提取版本片段：优先取最后一个含数字的字段。
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	version := text
	if fields := strings.Fields(text); len(fields) > 1 {
		for j := len(fields) - 1; j >= 0; j-- {
			if strings.ContainsAny(fields[j], "0123456789") {
				version = fields[j]
				break
			}
		}
	}
	return Version{Path: path, Version: version}, nil
}

// IsMissing 报告 err 是否为文件不存在。
func IsMissing(err error) bool { return errors.Is(err, ErrMissing) }

// IsNotExecutable 报告 err 是否为不可执行。
func IsNotExecutable(err error) bool { return errors.Is(err, ErrNotExecutable) }

// IsExitError 报告 err 是否为非零退出。
func IsExitError(err error) bool { return errors.Is(err, ErrExitFailed) }

// IsTimeout 报告 err 是否为超时。
func IsTimeout(err error) bool { return errors.Is(err, ErrTimeout) }
