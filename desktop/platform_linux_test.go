package main

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHasGraphicalSession(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	require.False(t, hasGraphicalSession(env(nil)))
	require.True(t, hasGraphicalSession(env(map[string]string{"DISPLAY": ":0"})))
	require.True(t, hasGraphicalSession(env(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})))
}

func TestDetachProcessStartsNewSession(t *testing.T) {
	command := exec.Command("true")
	detachProcess(command)
	require.NotNil(t, command.SysProcAttr)
	require.True(t, command.SysProcAttr.Setsid)
}
