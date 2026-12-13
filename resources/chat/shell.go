package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func mobileHost() bool { return runtime.GOOS == "ios" || runtime.GOOS == "android" }

func shellAvailable() bool {
	switch runtime.GOOS {
	case "ios", "js", "wasip1":
		return false
	default:
		return true
	}
}

type boundedOutput struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedOutput) Write(data []byte) (int, error) {
	n := min(len(data), b.limit-b.buffer.Len())
	b.buffer.Write(data[:n])
	if n < len(data) {
		b.truncated = true
	}
	return len(data), nil
}

func (b *boundedOutput) String() string { return b.buffer.String() }

type shellRequest struct {
	Command   string `json:"command"`
	Cwd       string `json:"cwd,omitempty"`
	TimeoutMs int    `json:"timeoutMs,omitempty"`
}

func (s shellRequest) run(ctx context.Context, roots []string) (string, error) {
	command := s.Command
	if !shellAvailable() {
		return "", fmt.Errorf("当前平台不支持本机 shell")
	}
	if strings.TrimSpace(command) == "" {
		return "", fmt.Errorf("缺少 shell 命令")
	}
	timeout := 30 * time.Second
	if s.TimeoutMs < 0 || s.TimeoutMs > 120000 {
		return "", fmt.Errorf("timeoutMs 必须介于 0 和 120000 之间")
	}
	if s.TimeoutMs > 0 {
		timeout = time.Duration(s.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	exe, flag := "/bin/sh", "-c"
	if runtime.GOOS == "android" {
		exe = "/system/bin/sh"
	}
	if runtime.GOOS == "windows" {
		exe, flag = "cmd.exe", "/C"
	}
	cmd := exec.CommandContext(ctx, exe, flag, command)
	cmd.Dir = s.Cwd
	if !filepath.IsAbs(cmd.Dir) {
		if len(roots) == 0 {
			return "", appError("workspace.invalid")
		}
		cmd.Dir = filepath.Join(roots[0], cmd.Dir)
	}
	configureCommand(cmd)
	cmd.WaitDelay = time.Second
	stdout, stderr := boundedOutput{limit: maxResourceBytes / 2}, boundedOutput{limit: maxResourceBytes / 2}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	exit := -1
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	}
	result, _ := json.Marshal(map[string]any{"stdout": stdout.String(), "stderr": stderr.String(), "exitCode": exit, "durationMs": time.Since(start).Milliseconds(), "truncated": stdout.truncated || stderr.truncated, "timedOut": ctx.Err() == context.DeadlineExceeded})
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(result), err
}
