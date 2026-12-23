// Package render provides terminal-based candlestick chart rendering for OHLCV data.
package render

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/term"
)

// ANSI color codes.
const (
	ansiReset   = "\033[0m"
	ansiBold    = "\033[1m"
	ansiDim     = "\033[2m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiBlue    = "\033[34m"
	ansiCyan    = "\033[36m"
	ansiWhite   = "\033[37;1m"
	ansiBoldRed = "\033[1;31m"
	ansiBoldGrn = "\033[1;32m"
	ansiBoldYel = "\033[1;33m"

	// Exported color aliases for external packages.
	AnsiYellow = ansiYellow
	AnsiCyan   = ansiCyan
	AnsiBlue   = ansiBlue
	AnsiWhite  = ansiWhite
)

type cell struct {
	r    rune
	fg   string
	bg   string
	skip bool // second column occupied by a wide (2-col) rune
}

type canvas struct {
	rows int
	cols int
	grid [][]cell
}

func newCanvas(rows, cols int) *canvas {
	g := make([][]cell, rows)
	for i := range g {
		g[i] = make([]cell, cols)
		for j := range g[i] {
			g[i][j] = cell{r: ' '}
		}
	}
	return &canvas{rows: rows, cols: cols, grid: g}
}

func (c *canvas) set(row, col int, r rune, fg string) {
	if row < 0 || row >= c.rows || col < 0 || col >= c.cols {
		return
	}
	w := runeWidth(r)
	if w == 2 && col+1 >= c.cols {
		return
	}
	c.grid[row][col] = cell{r: r, fg: fg}
	if w == 2 {
		c.grid[row][col+1] = cell{r: ' ', skip: true}
	}
}

func (c *canvas) setString(row, col int, s, fg string) {
	if row < 0 || row >= c.rows {
		return
	}
	cur := col
	for _, r := range s {
		w := runeWidth(r)
		if cur >= 0 && cur+w <= c.cols {
			c.grid[row][cur] = cell{r: r, fg: fg}
			if w == 2 {
				c.grid[row][cur+1] = cell{r: ' ', skip: true}
			}
		}
		cur += w
	}
}

func (c *canvas) writeTo(w io.Writer) {
	var sb strings.Builder
	for _, row := range c.grid {
		// Find last non-empty visible column to avoid trailing spaces and redundant ANSI resets.
		lastCol := -1
		for j := len(row) - 1; j >= 0; j-- {
			if row[j].skip || row[j].r != ' ' || row[j].bg != "" {
				lastCol = j
				break
			}
		}
		sb.Reset()
		var curFG, curBG string
		for j := 0; j <= lastCol; j++ {
			cl := row[j]
			if cl.skip {
				continue
			}
			if cl.fg != curFG || cl.bg != curBG {
				if curFG != "" || curBG != "" {
					sb.WriteString(ansiReset)
				}
				curFG = cl.fg
				curBG = cl.bg
				if curFG != "" {
					sb.WriteString(curFG)
				}
				if curBG != "" {
					sb.WriteString(curBG)
				}
			}
			sb.WriteRune(cl.r)
		}
		if curFG != "" || curBG != "" {
			sb.WriteString(ansiReset)
		}
		fmt.Fprintln(w, sb.String())
	}
}

// TerminalWidth 返回 w 对应终端的列数，规则同 detectWidth：TTY 实际宽度 > $COLUMNS > 默认 100。
// 调用方可以在宽度不够时不画图，改为输出提示。
func TerminalWidth(w io.Writer) int {
	return detectWidth(w, 0)
}

// detectWidth determines the target terminal width in columns.
// Priority: explicit cfgWidth > live TTY size on w > $COLUMNS > default 100.
func detectWidth(w io.Writer, cfgWidth int) int {
	if cfgWidth > 0 {
		return cfgWidth
	}
	if f, ok := w.(interface{ Fd() uintptr }); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			if cols, _, err := term.GetSize(fd); err == nil && cols > 0 {
				return cols
			}
		}
	}
	if ws := os.Getenv("COLUMNS"); ws != "" {
		if cols, err := strconv.Atoi(ws); err == nil && cols > 0 {
			return cols
		}
	}
	return 100
}

// runeWidth returns the terminal column width of a rune (2 for CJK/fullwidth, 1 otherwise).
func runeWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hangul, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x3000 && r <= 0x303F) {
		return 2
	}
	return 1
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}
