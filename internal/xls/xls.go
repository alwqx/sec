// Package xls 读取 Excel 97-2003（BIFF8）工作簿第一个工作表里的单元格值。
//
// 只实现上游数据文件用得到的部分：复合文档（CFB）容器、共享字符串表（SST，含跨 CONTINUE 记录的字符串）、
// 字符串单元格（LABELSST、LABEL）、数值单元格（NUMBER、RK、MULRK）和公式的缓存结果。
// 不读取格式：日期是 Excel 序列号，由调用方按列的含义转换（见 DateFromSerial）。
package xls

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
	"unicode/utf16"
)

// Kind 是单元格的值类型。
type Kind int

const (
	Empty Kind = iota
	String
	Number
)

// Cell 是一个单元格的值。
type Cell struct {
	Kind Kind
	Str  string
	Num  float64
}

// Text 返回单元格的文本：字符串原样返回，数值按最短形式格式化（整数不带小数点），空单元格是空字符串。
func (c Cell) Text() string {
	switch c.Kind {
	case String:
		return c.Str
	case Number:
		return strconv.FormatFloat(c.Num, 'f', -1, 64)
	}
	return ""
}

// excelEpoch 是 1900 日期系统的零点。Excel 把 1900 年当成闰年，从 1900-03-01 起这样换算是对的。
var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// DateFromSerial 把 Excel 日期序列号转换成日期，舍去时间部分。
func DateFromSerial(serial float64) time.Time {
	return excelEpoch.AddDate(0, 0, int(math.Floor(serial)))
}

const (
	maxRows = 1 << 20
	maxCols = 1 << 14
)

var (
	cfbSignature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	errTruncated = errors.New("xls: 文件不完整")
)

// FirstSheet 解析工作簿，返回第一个工作表的单元格，按行、列编号排列，缺失的单元格是 Empty。
func FirstSheet(data []byte) ([][]Cell, error) {
	workbook, err := workbookStream(data)
	if err != nil {
		return nil, err
	}
	return parseFirstSheet(workbook)
}

// ---- 复合文档（CFB）----

type cfb struct {
	data       []byte
	sectorSize int
	fat        []uint32
}

const (
	endOfChain = 0xFFFFFFFE
	freeSect   = 0xFFFFFFFF
)

func (c *cfb) sector(id uint32) ([]byte, error) {
	start := (int64(id) + 1) * int64(c.sectorSize)
	end := start + int64(c.sectorSize)
	if id >= 0xFFFFFFFA || end > int64(len(c.data)) {
		return nil, errTruncated
	}
	return c.data[start:end], nil
}

// chain 读取从 start 开始的扇区链。table 是 FAT 或 MiniFAT，read 读取一个扇区。
func chain(start uint32, table []uint32, read func(uint32) ([]byte, error)) ([]byte, error) {
	var out []byte
	for id, steps := start, 0; id != endOfChain; steps++ {
		if int(id) >= len(table) || steps > len(table) {
			return nil, fmt.Errorf("xls: 扇区链损坏")
		}
		sec, err := read(id)
		if err != nil {
			return nil, err
		}
		out = append(out, sec...)
		id = table[id]
	}
	return out, nil
}

func u32s(b []byte) []uint32 {
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[i*4:])
	}
	return out
}

// workbookStream 从复合文档里取出 Workbook 流。
func workbookStream(data []byte) ([]byte, error) {
	if len(data) < 512 || string(data[:8]) != string(cfbSignature) {
		return nil, errors.New("xls: 不是 Excel 97-2003 文件")
	}
	shift := binary.LittleEndian.Uint16(data[0x1E:])
	miniShift := binary.LittleEndian.Uint16(data[0x20:])
	if shift != 9 && shift != 12 || miniShift != 6 {
		return nil, errors.New("xls: 不支持的扇区大小")
	}
	c := &cfb{data: data, sectorSize: 1 << shift}
	numFAT := binary.LittleEndian.Uint32(data[0x2C:])
	firstDir := binary.LittleEndian.Uint32(data[0x30:])
	cutoff := binary.LittleEndian.Uint32(data[0x38:])
	firstMiniFAT := binary.LittleEndian.Uint32(data[0x3C:])
	nextDIFAT := binary.LittleEndian.Uint32(data[0x44:])

	// DIFAT：头部 109 项，之后在 DIFAT 扇区里，每个扇区最后一项指向下一个 DIFAT 扇区。
	difat := u32s(data[0x4C:0x200])
	for steps := 0; nextDIFAT != endOfChain && nextDIFAT != freeSect; steps++ {
		if steps > len(data)/c.sectorSize {
			return nil, fmt.Errorf("xls: DIFAT 损坏")
		}
		sec, err := c.sector(nextDIFAT)
		if err != nil {
			return nil, err
		}
		ids := u32s(sec)
		difat = append(difat, ids[:len(ids)-1]...)
		nextDIFAT = ids[len(ids)-1]
	}
	if uint64(numFAT) > uint64(len(difat)) {
		return nil, errTruncated
	}
	for _, id := range difat[:numFAT] {
		sec, err := c.sector(id)
		if err != nil {
			return nil, err
		}
		c.fat = append(c.fat, u32s(sec)...)
	}

	dir, err := chain(firstDir, c.fat, c.sector)
	if err != nil {
		return nil, err
	}
	type entry struct {
		name  string
		kind  byte
		start uint32
		size  uint64
	}
	var entries []entry
	for off := 0; off+128 <= len(dir); off += 128 {
		e := dir[off : off+128]
		nameLen := int(binary.LittleEndian.Uint16(e[64:]))
		if nameLen > 64 {
			nameLen = 64
		}
		units := make([]uint16, 0, 32)
		for i := 0; i+1 < nameLen; i += 2 {
			if u := binary.LittleEndian.Uint16(e[i:]); u != 0 {
				units = append(units, u)
			}
		}
		size := binary.LittleEndian.Uint64(e[120:])
		if shift == 9 {
			size &= 0xFFFFFFFF // 版本 3 的高 32 位没有意义
		}
		entries = append(entries, entry{string(utf16.Decode(units)), e[66], binary.LittleEndian.Uint32(e[116:]), size})
	}
	if len(entries) == 0 || entries[0].kind != 5 {
		return nil, errors.New("xls: 缺少根目录")
	}
	for _, e := range entries {
		if e.kind != 2 || e.name != "Workbook" {
			continue
		}
		var stream []byte
		if e.size < uint64(cutoff) {
			stream, err = c.miniStream(entries[0].start, firstMiniFAT, e.start)
		} else {
			stream, err = chain(e.start, c.fat, c.sector)
		}
		if err != nil {
			return nil, err
		}
		if uint64(len(stream)) < e.size {
			return nil, errTruncated
		}
		return stream[:e.size], nil
	}
	return nil, errors.New("xls: 没有 Workbook 流（可能是 Excel 5.0 或更早的格式）")
}

// miniStream 读取保存在迷你流里的小流（小于 4096 字节）。
func (c *cfb) miniStream(rootStart, firstMiniFAT, start uint32) ([]byte, error) {
	container, err := chain(rootStart, c.fat, c.sector)
	if err != nil {
		return nil, err
	}
	miniFATBytes, err := chain(firstMiniFAT, c.fat, c.sector)
	if err != nil {
		return nil, err
	}
	const miniSize = 64
	return chain(start, u32s(miniFATBytes), func(id uint32) ([]byte, error) {
		off := int64(id) * miniSize
		if off+miniSize > int64(len(container)) {
			return nil, errTruncated
		}
		return container[off : off+miniSize], nil
	})
}

// ---- BIFF8 记录 ----

const (
	recBOF        = 0x0809
	recEOF        = 0x000A
	recBoundSheet = 0x0085
	recSST        = 0x00FC
	recContinue   = 0x003C
	recLabelSST   = 0x00FD
	recLabel      = 0x0204
	recNumber     = 0x0203
	recRK         = 0x027E
	recMulRK      = 0x00BD
	recFormula    = 0x0006
	recString     = 0x0207
)

type record struct {
	id   uint16
	data []byte
}

// readRecord 读取 off 处的一条记录，返回记录和下一条记录的位置。
func readRecord(stream []byte, off int) (record, int, error) {
	if off+4 > len(stream) {
		return record{}, 0, errTruncated
	}
	id := binary.LittleEndian.Uint16(stream[off:])
	size := int(binary.LittleEndian.Uint16(stream[off+2:]))
	if off+4+size > len(stream) {
		return record{}, 0, errTruncated
	}
	return record{id, stream[off+4 : off+4+size]}, off + 4 + size, nil
}

// segments 是一条记录及其后 CONTINUE 记录的数据，字符串跨记录时下一段以一个选项字节开头。
type segments struct {
	parts [][]byte
	i     int
	off   int
}

func (s *segments) advance() bool {
	for s.i < len(s.parts) && s.off >= len(s.parts[s.i]) {
		s.i++
		s.off = 0
	}
	return s.i < len(s.parts)
}

// bytes 读取 n 个字节，可以跨段。
func (s *segments) bytes(n int) ([]byte, error) {
	out := make([]byte, 0, n)
	for len(out) < n {
		if !s.advance() {
			return nil, errTruncated
		}
		part := s.parts[s.i][s.off:]
		k := min(n-len(out), len(part))
		out = append(out, part[:k]...)
		s.off += k
	}
	return out, nil
}

func (s *segments) u8() (byte, error) {
	b, err := s.bytes(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (s *segments) u16() (uint16, error) {
	b, err := s.bytes(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

func (s *segments) u32() (uint32, error) {
	b, err := s.bytes(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

// chars 读取 n 个字符。字符跨段时，新段的第一个字节是选项，最低位决定后面的字符是一字节还是两字节。
func (s *segments) chars(n int, wide bool) (string, error) {
	units := make([]uint16, 0, n)
	for len(units) < n {
		if s.i < len(s.parts) && s.off >= len(s.parts[s.i]) {
			s.i++
			s.off = 0
			if s.i >= len(s.parts) {
				return "", errTruncated
			}
			flag := s.parts[s.i][0]
			s.off = 1
			wide = flag&1 != 0
			continue
		}
		if s.i >= len(s.parts) {
			return "", errTruncated
		}
		part := s.parts[s.i][s.off:]
		width := 1
		if wide {
			width = 2
		}
		k := min(n-len(units), len(part)/width)
		if k == 0 {
			return "", errTruncated
		}
		for j := 0; j < k; j++ {
			if wide {
				units = append(units, binary.LittleEndian.Uint16(part[j*2:]))
			} else {
				units = append(units, uint16(part[j]))
			}
		}
		s.off += k * width
	}
	return string(utf16.Decode(units)), nil
}

// unicodeString 读取 XLUnicodeRichExtendedString（SST 里的字符串）。
func (s *segments) unicodeString() (string, error) {
	n, err := s.u16()
	if err != nil {
		return "", err
	}
	flags, err := s.u8()
	if err != nil {
		return "", err
	}
	var runs, ext int
	if flags&0x08 != 0 {
		r, err := s.u16()
		if err != nil {
			return "", err
		}
		runs = int(r)
	}
	if flags&0x04 != 0 {
		e, err := s.u32()
		if err != nil {
			return "", err
		}
		ext = int(e)
	}
	text, err := s.chars(int(n), flags&0x01 != 0)
	if err != nil {
		return "", err
	}
	if _, err := s.bytes(runs*4 + ext); err != nil {
		return "", err
	}
	return text, nil
}

func parseSST(parts [][]byte) ([]string, error) {
	s := &segments{parts: parts}
	if _, err := s.u32(); err != nil { // 总引用数
		return nil, err
	}
	unique, err := s.u32()
	if err != nil {
		return nil, err
	}
	if int64(unique) > int64(len(parts))*8224 {
		return nil, errors.New("xls: 共享字符串表损坏")
	}
	out := make([]string, 0, unique)
	for range unique {
		text, err := s.unicodeString()
		if err != nil {
			return nil, err
		}
		out = append(out, text)
	}
	return out, nil
}

func rkValue(rk uint32) float64 {
	var v float64
	if rk&0x02 != 0 {
		v = float64(int32(rk) >> 2)
	} else {
		v = math.Float64frombits(uint64(rk&0xFFFFFFFC) << 32)
	}
	if rk&0x01 != 0 {
		v /= 100
	}
	return v
}

type sheetBuilder struct {
	rows [][]Cell
}

func (b *sheetBuilder) set(row, col int, cell Cell) error {
	if row >= maxRows || col >= maxCols {
		return errors.New("xls: 单元格位置超出范围")
	}
	for len(b.rows) <= row {
		b.rows = append(b.rows, nil)
	}
	for len(b.rows[row]) <= col {
		b.rows[row] = append(b.rows[row], Cell{})
	}
	b.rows[row][col] = cell
	return nil
}

func parseFirstSheet(stream []byte) ([][]Cell, error) {
	// 工作簿全局部分：共享字符串表和工作表位置。
	var sst []string
	sheetOffset := -1
	for off := 0; off < len(stream); {
		rec, next, err := readRecord(stream, off)
		if err != nil {
			return nil, err
		}
		if off == 0 && (rec.id != recBOF || len(rec.data) < 2 || binary.LittleEndian.Uint16(rec.data) != 0x0600) {
			return nil, errors.New("xls: 只支持 BIFF8（Excel 97-2003）")
		}
		switch rec.id {
		case recBoundSheet:
			// 第 5 个字节是工作表类型，0 是普通工作表。
			if sheetOffset < 0 && len(rec.data) >= 6 && rec.data[5] == 0 {
				sheetOffset = int(binary.LittleEndian.Uint32(rec.data))
			}
		case recSST:
			parts := [][]byte{rec.data}
			for next < len(stream) {
				cont, after, err := readRecord(stream, next)
				if err != nil || cont.id != recContinue {
					break
				}
				parts = append(parts, cont.data)
				next = after
			}
			if sst, err = parseSST(parts); err != nil {
				return nil, err
			}
		}
		off = next
		if rec.id == recEOF {
			break
		}
	}
	if sheetOffset < 0 || sheetOffset >= len(stream) {
		return nil, errors.New("xls: 没有工作表")
	}

	b := &sheetBuilder{}
	formulaRow, formulaCol := -1, -1
	for off := sheetOffset; off < len(stream); {
		rec, next, err := readRecord(stream, off)
		if err != nil {
			return nil, err
		}
		off = next
		d := rec.data
		cellAt := func(min int) (int, int, bool) {
			if len(d) < min {
				return 0, 0, false
			}
			return int(binary.LittleEndian.Uint16(d)), int(binary.LittleEndian.Uint16(d[2:])), true
		}
		switch rec.id {
		case recEOF:
			return b.rows, nil
		case recLabelSST:
			row, col, ok := cellAt(10)
			if !ok {
				return nil, errTruncated
			}
			idx := int(binary.LittleEndian.Uint32(d[6:]))
			if idx >= len(sst) {
				return nil, errors.New("xls: 共享字符串编号越界")
			}
			err = b.set(row, col, Cell{Kind: String, Str: sst[idx]})
		case recLabel:
			row, col, ok := cellAt(9)
			if !ok {
				return nil, errTruncated
			}
			s := &segments{parts: [][]byte{d[6:]}}
			n, _ := s.u16()
			flags, _ := s.u8()
			text, e := s.chars(int(n), flags&0x01 != 0)
			if e != nil {
				return nil, e
			}
			err = b.set(row, col, Cell{Kind: String, Str: text})
		case recNumber:
			row, col, ok := cellAt(14)
			if !ok {
				return nil, errTruncated
			}
			err = b.set(row, col, Cell{Kind: Number, Num: math.Float64frombits(binary.LittleEndian.Uint64(d[6:]))})
		case recRK:
			row, col, ok := cellAt(10)
			if !ok {
				return nil, errTruncated
			}
			err = b.set(row, col, Cell{Kind: Number, Num: rkValue(binary.LittleEndian.Uint32(d[6:]))})
		case recMulRK:
			row, first, ok := cellAt(6)
			if !ok || (len(d)-6)%6 != 0 {
				return nil, errTruncated
			}
			for i := 0; 4+i*6+6 <= len(d)-2; i++ {
				if err = b.set(row, first+i, Cell{Kind: Number, Num: rkValue(binary.LittleEndian.Uint32(d[4+i*6+2:]))}); err != nil {
					break
				}
			}
		case recFormula:
			row, col, ok := cellAt(14)
			if !ok {
				return nil, errTruncated
			}
			result := d[6:14]
			if binary.LittleEndian.Uint16(result[6:]) != 0xFFFF {
				err = b.set(row, col, Cell{Kind: Number, Num: math.Float64frombits(binary.LittleEndian.Uint64(result))})
			} else if result[0] == 0 { // 字符串结果在随后的 STRING 记录里
				formulaRow, formulaCol = row, col
			}
		case recString:
			if formulaRow >= 0 {
				s := &segments{parts: [][]byte{d}}
				n, _ := s.u16()
				flags, _ := s.u8()
				text, e := s.chars(int(n), flags&0x01 != 0)
				if e != nil {
					return nil, e
				}
				err = b.set(formulaRow, formulaCol, Cell{Kind: String, Str: text})
				formulaRow, formulaCol = -1, -1
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, errTruncated
}
