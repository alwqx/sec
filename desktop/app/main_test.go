package app

import (
	"os"
	"testing"
)

// TestMain 为整个包隔离 HOME / USERPROFILE：埋点默认开启（Opt-out），工作台中间件会记录 api_request，
// 避免未单独隔离目录的测试把假事件与 state.json 写进开发者真实的 ~/.sec/telemetry。
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "sec-desktop-app-test-home-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
