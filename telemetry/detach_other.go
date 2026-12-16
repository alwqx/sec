//go:build !unix && !windows

package telemetry

import "os/exec"

// detachProcess 在不支持会话/进程组脱离的平台上保持默认行为。
func detachProcess(*exec.Cmd) {}
