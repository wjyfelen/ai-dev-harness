// Package sysexec 是钩子 / 门 / 工具执行外部命令的唯一入口。
//
// 为什么要有这一层：外部命令（git、go、lint …）必须来自配置，且测试要能把「会外发的命令」
// 拦下来记账（见 internal/testkit 的 TrapRunner）。钩子包里直接 import "os/exec" 会绕过拦截，
// 由 registry-check 门机械禁止。
package sysexec

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"time"
)

// Cmd 是一次外部命令调用。Path 必须来自配置（config.Cmd），不许写死。
type Cmd struct {
	Path    string        // 可执行文件（配置给的命令名或路径）
	Args    []string      // 参数，不含 Path 本身
	Dir     string        // 工作目录；空 = 继承
	Stdin   []byte        // 喂给 stdin 的内容；nil = 空输入
	Env     []string      // nil = 继承当前进程环境
	Timeout time.Duration // 0 = 不额外设超时（仍受 ctx 约束）
}

// Result 是命令的输出。ExitCode 在命令起不来时为 -1。
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Runner 执行外部命令。非零退出码返回 *ExitError（与 Node 的 execFileSync 抛错语义一致），
// 起不来（找不到可执行文件等）返回其他 error。
type Runner interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// ExitError 表示命令跑起来了但退出码非零。
type ExitError struct {
	Code   int
	Stderr []byte
}

func (e *ExitError) Error() string { return "exit status " + strconv.Itoa(e.Code) }

// ErrEmptyPath 表示调用方没给可执行文件（配置为空 = 能力关闭，调用方应提前判掉）。
var ErrEmptyPath = errors.New("sysexec: 命令路径为空（未配置）")

// OS 是真实执行的 Runner。
type OS struct{}

// Run 执行命令并收集 stdout / stderr。
func (OS) Run(ctx context.Context, c Cmd) (Result, error) {
	if c.Path == "" {
		return Result{ExitCode: -1}, ErrEmptyPath
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = bytes.NewReader(c.Stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes(), ExitCode: 0}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		return res, &ExitError{Code: res.ExitCode, Stderr: res.Stderr}
	}
	if err != nil {
		res.ExitCode = -1
		return res, err
	}
	return res, nil
}
