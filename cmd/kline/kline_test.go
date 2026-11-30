package kline

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// 复权方式写错时在联网查询之前报错，不再悄悄当成不复权。
func TestKLineRejectsUnknownFQ(t *testing.T) {
	cmd := NewKLineCLI()
	cmd.SetArgs([]string{"600036", "-f", "xyz"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.ErrorContains(t, cmd.Execute(), "不支持的复权方式 xyz")
}
