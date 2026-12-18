package app

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSystemOpenCommand(t *testing.T) {
	const link = "https://www.cninfo.com.cn/x.pdf"
	cases := map[string][]string{
		"darwin":  {"open", link},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", link},
		"linux":   {"xdg-open", link},
		"freebsd": {"xdg-open", link},
	}
	for goos, want := range cases {
		require.Equal(t, want, systemOpenCommand(goos, link).Args, goos)
	}
}

func TestSystemOpenFolderCommand(t *testing.T) {
	const dir = "/home/u/Downloads/sec"
	require.Equal(t, []string{"explorer", dir}, systemOpenFolderCommand("windows", dir).Args)
	require.Equal(t, []string{"open", dir}, systemOpenFolderCommand("darwin", dir).Args)
	require.Equal(t, []string{"xdg-open", dir}, systemOpenFolderCommand("linux", dir).Args)
}
