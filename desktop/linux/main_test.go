//go:build linux

package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHasDisplay(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	require.False(t, hasDisplay(env(nil)))
	require.True(t, hasDisplay(env(map[string]string{"DISPLAY": ":0"})))
	require.True(t, hasDisplay(env(map[string]string{"WAYLAND_DISPLAY": "wayland-0"})))
}
