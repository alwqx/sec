package telemetry

import (
	"os"
	"os/exec"
)

// startDetached 以脱离进程组的方式启动子进程并立即返回，不等待其结束；stdin/stdout/stderr 均不继承，
// 保证主命令（尤其是 sec mcp 的 stdout 协议流）零输出污染。测试可替换此变量避免真实拉起进程。
var startDetached = func(exe string, args []string) error {
	command := exec.Command(exe, args...)
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	command.Env = os.Environ()
	detachProcess(command)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
