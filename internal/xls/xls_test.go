package xls

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/require"
)

// testdata 里的 xls 由 xlwt 生成，json 是 xlrd 读出的期望值：字符串原样，数值是 Python repr。
func loadFixture(t *testing.T, name string) ([][]Cell, [][]string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".xls")
	require.NoError(t, err)
	rows, err := FirstSheet(data)
	require.NoError(t, err)
	raw, err := os.ReadFile("testdata/" + name + ".json")
	require.NoError(t, err)
	var want [][]string
	require.NoError(t, json.Unmarshal(raw, &want))
	return rows, want
}

func requireSameCells(t *testing.T, rows [][]Cell, want [][]string) {
	t.Helper()
	require.Len(t, rows, len(want))
	for r, wantRow := range want {
		for c, wantText := range wantRow {
			var cell Cell
			if c < len(rows[r]) {
				cell = rows[r][c]
			}
			if cell.Kind == Number {
				wantNum, err := strconv.ParseFloat(wantText, 64)
				require.NoError(t, err, "行 %d 列 %d", r, c)
				require.Equal(t, wantNum, cell.Num, "行 %d 列 %d", r, c)
				continue
			}
			require.Equal(t, wantText, cell.Text(), "行 %d 列 %d", r, c)
		}
	}
}

func TestFirstSheetLargeSST(t *testing.T) {
	rows, want := loadFixture(t, "large")
	requireSameCells(t, rows, want)
	require.Equal(t, "行业名称0001", rows[1][1].Str)
	require.Equal(t, "100002", rows[2][0].Text())
	require.Equal(t, 3.25, rows[3][2].Num)
	require.Equal(t, -12.5, rows[1201][5].Num)
	require.Equal(t, "2021-07-31", DateFromSerial(rows[1][3].Num).Format(time.DateOnly))
}

func TestFirstSheetSmall(t *testing.T) {
	rows, want := loadFixture(t, "small")
	requireSameCells(t, rows, want)
	require.Equal(t, "42", rows[0][1].Text())
	require.Empty(t, rows[1])
}

func TestCellText(t *testing.T) {
	require.Equal(t, "", Cell{}.Text())
	require.Equal(t, "1.5", Cell{Kind: Number, Num: 1.5}.Text())
	require.Equal(t, "440101", Cell{Kind: Number, Num: 440101}.Text())
	require.Equal(t, "银行", Cell{Kind: String, Str: "银行"}.Text())
}

func TestDateFromSerial(t *testing.T) {
	require.Equal(t, "2021-07-30", DateFromSerial(44407).Format(time.DateOnly))
	require.Equal(t, "2026-12-04", DateFromSerial(46360.53).Format(time.DateOnly))
}

func TestRKValue(t *testing.T) {
	require.Equal(t, 42.0, rkValue(42<<2|0x02))
	require.Equal(t, 0.42, rkValue(42<<2|0x03))
	require.Equal(t, -3.0, rkValue(negRK(-3)))
	bits := uint32(binaryFloatHigh(1.5))
	require.Equal(t, 1.5, rkValue(bits))
}

func binaryFloatHigh(v float64) uint32 {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
	return binary.LittleEndian.Uint32(buf[4:])
}

// ---- 手工构造的工作簿：覆盖迷你流、跨 CONTINUE 时字符宽度切换、MULRK、公式结果 ----

func rec(id uint16, data []byte) []byte {
	out := binary.LittleEndian.AppendUint16(nil, id)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(data)))
	return append(out, data...)
}

func cellHeader(row, col int) []byte {
	out := binary.LittleEndian.AppendUint16(nil, uint16(row))
	out = binary.LittleEndian.AppendUint16(out, uint16(col))
	return binary.LittleEndian.AppendUint16(out, 0)
}

// buildWorkbook 构造 BIFF8 Workbook 流。SST 有两个字符串：第一个是 "ab申万"，在 "ab" 之后跨进 CONTINUE，
// 新段的选项字节切换为双字节；第二个带富文本格式和扩展数据。
func buildWorkbook() []byte {
	bof := rec(recBOF, []byte{0x00, 0x06, 0x05, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	sst := binary.LittleEndian.AppendUint32(nil, 2)
	sst = binary.LittleEndian.AppendUint32(sst, 2)
	sst = append(sst, 4, 0, 0x00, 'a', 'b') // cch=4，单字节，只放下前两个字符
	cont := []byte{0x01}                    // 新段：双字节
	for _, u := range utf16.Encode([]rune("申万")) {
		cont = binary.LittleEndian.AppendUint16(cont, u)
	}
	// 第二个字符串 "中证"：富文本 1 段，扩展数据 3 字节。
	cont = append(cont, 2, 0, 0x0D, 1, 0, 3, 0, 0, 0)
	for _, u := range utf16.Encode([]rune("中证")) {
		cont = binary.LittleEndian.AppendUint16(cont, u)
	}
	cont = append(cont, 0, 0, 0, 0, 9, 9, 9)

	var global []byte
	global = append(global, bof...)
	boundsheetAt := len(global)
	global = append(global, rec(recBoundSheet, make([]byte, 8))...)
	global = append(global, rec(recSST, sst)...)
	global = append(global, rec(recContinue, cont)...)
	global = append(global, rec(recEOF, nil)...)

	var sheet []byte
	sheet = append(sheet, bof...)
	sheet = append(sheet, rec(recLabelSST, binary.LittleEndian.AppendUint32(cellHeader(0, 0), 0))...)
	sheet = append(sheet, rec(recLabelSST, binary.LittleEndian.AppendUint32(cellHeader(0, 1), 1))...)
	label := append(cellHeader(1, 0), 2, 0, 0x00, 'o', 'k')
	sheet = append(sheet, rec(recLabel, label)...)
	mulrk := binary.LittleEndian.AppendUint16(nil, 2)
	mulrk = binary.LittleEndian.AppendUint16(mulrk, 1)
	for _, v := range []uint32{7<<2 | 2, 150<<2 | 3} {
		mulrk = binary.LittleEndian.AppendUint16(mulrk, 0)
		mulrk = binary.LittleEndian.AppendUint32(mulrk, v)
	}
	mulrk = binary.LittleEndian.AppendUint16(mulrk, 2)
	sheet = append(sheet, rec(recMulRK, mulrk)...)
	formula := append(cellHeader(3, 0), 0, 0, 0, 0, 0, 0, 0xFF, 0xFF) // 字符串结果
	formula = append(formula, make([]byte, 8)...)
	sheet = append(sheet, rec(recFormula, formula)...)
	sheet = append(sheet, rec(recString, []byte{3, 0, 0, 'x', 'y', 'z'})...)
	num := cellHeader(3, 1)
	num = binary.LittleEndian.AppendUint64(num, math.Float64bits(2.5))
	formula = append(num, make([]byte, 6)...)
	sheet = append(sheet, rec(recFormula, formula)...)
	sheet = append(sheet, rec(recEOF, nil)...)

	binary.LittleEndian.PutUint32(global[boundsheetAt+4:], uint32(len(global)))
	return append(global, sheet...)
}

// buildCFB 把 stream 作为 Workbook 放进版本 3 的复合文档。stream 小于 4096 字节，放在迷你流里。
func buildCFB(stream []byte) []byte {
	const sector = 512
	pad := func(b []byte, n int) []byte {
		for len(b)%n != 0 {
			b = append(b, 0)
		}
		return b
	}
	mini := pad(append([]byte{}, stream...), sector)
	miniSectors := (len(stream) + 63) / 64
	miniFAT := make([]byte, 0, sector)
	for i := 0; i < miniSectors; i++ {
		next := uint32(i + 1)
		if i == miniSectors-1 {
			next = endOfChain
		}
		miniFAT = binary.LittleEndian.AppendUint32(miniFAT, next)
	}
	for len(miniFAT) < sector {
		miniFAT = binary.LittleEndian.AppendUint32(miniFAT, freeSect)
	}
	dirEntry := func(name string, kind byte, start uint32, size uint32) []byte {
		e := make([]byte, 128)
		units := utf16.Encode([]rune(name))
		for i, u := range units {
			binary.LittleEndian.PutUint16(e[i*2:], u)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16(len(units)*2+2))
		e[66] = kind
		binary.LittleEndian.PutUint32(e[68:], freeSect)
		binary.LittleEndian.PutUint32(e[72:], freeSect)
		binary.LittleEndian.PutUint32(e[76:], freeSect)
		binary.LittleEndian.PutUint32(e[116:], start)
		binary.LittleEndian.PutUint32(e[120:], size)
		return e
	}
	// 扇区：0 FAT，1 目录，2 MiniFAT，3.. 迷你流容器。
	containerSectors := len(mini) / sector
	dir := append(dirEntry("Root Entry", 5, 3, uint32(len(mini))), dirEntry("Workbook", 2, 0, uint32(len(stream)))...)
	dir = pad(dir, sector)
	fat := []uint32{0xFFFFFFFD, endOfChain, endOfChain}
	for i := 0; i < containerSectors; i++ {
		next := uint32(3 + i + 1)
		if i == containerSectors-1 {
			next = endOfChain
		}
		fat = append(fat, next)
	}
	fatBytes := make([]byte, 0, sector)
	for _, v := range fat {
		fatBytes = binary.LittleEndian.AppendUint32(fatBytes, v)
	}
	for len(fatBytes) < sector {
		fatBytes = binary.LittleEndian.AppendUint32(fatBytes, freeSect)
	}

	header := make([]byte, 512)
	copy(header, cfbSignature)
	binary.LittleEndian.PutUint16(header[0x1A:], 3)
	binary.LittleEndian.PutUint16(header[0x1C:], 0xFFFE)
	binary.LittleEndian.PutUint16(header[0x1E:], 9)
	binary.LittleEndian.PutUint16(header[0x20:], 6)
	binary.LittleEndian.PutUint32(header[0x2C:], 1)
	binary.LittleEndian.PutUint32(header[0x30:], 1)
	binary.LittleEndian.PutUint32(header[0x38:], 4096)
	binary.LittleEndian.PutUint32(header[0x3C:], 2)
	binary.LittleEndian.PutUint32(header[0x40:], 1)
	binary.LittleEndian.PutUint32(header[0x44:], endOfChain)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(header[0x4C+i*4:], freeSect)
	}
	binary.LittleEndian.PutUint32(header[0x4C:], 0)

	var out bytes.Buffer
	out.Write(header)
	out.Write(fatBytes)
	out.Write(dir)
	out.Write(miniFAT)
	out.Write(mini)
	return out.Bytes()
}

func TestFirstSheetMiniStreamAndContinue(t *testing.T) {
	rows, err := FirstSheet(buildCFB(buildWorkbook()))
	require.NoError(t, err)
	require.Equal(t, "ab申万", rows[0][0].Str)
	require.Equal(t, "中证", rows[0][1].Str)
	require.Equal(t, "ok", rows[1][0].Str)
	require.Equal(t, Empty, rows[2][0].Kind)
	require.Equal(t, 7.0, rows[2][1].Num)
	require.Equal(t, 1.5, rows[2][2].Num)
	require.Equal(t, "xyz", rows[3][0].Str)
	require.Equal(t, 2.5, rows[3][1].Num)
}

func TestFirstSheetErrors(t *testing.T) {
	_, err := FirstSheet([]byte("PK\x03\x04 not an xls"))
	require.ErrorContains(t, err, "不是 Excel 97-2003 文件")

	good := buildCFB(buildWorkbook())
	_, err = FirstSheet(good[:1100])
	require.Error(t, err)

	// 共享字符串编号越界。
	stream := buildWorkbook()
	idx := bytes.Index(stream, rec(recLabelSST, binary.LittleEndian.AppendUint32(cellHeader(0, 1), 1)))
	require.Positive(t, idx)
	binary.LittleEndian.PutUint32(stream[idx+4+6:], 99)
	_, err = FirstSheet(buildCFB(stream))
	require.ErrorContains(t, err, "越界")

	// 不是 BIFF8。
	stream = buildWorkbook()
	stream[5] = 0x05
	_, err = FirstSheet(buildCFB(stream))
	require.ErrorContains(t, err, "BIFF8")
}

func negRK(v int32) uint32 {
	return uint32(v<<2) | 0x02
}
