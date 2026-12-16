package mcp

import (
	"os"
	"testing"
)

// TestMain 为整个包隔离 HOME / USERPROFILE：handler 会记录 mcp_tool 埋点，
// 避免开发者本机已开启统计时跑单测把假事件写进真实的 ~/.sec/telemetry/queue.jsonl。
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "sec-mcp-test-home-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
