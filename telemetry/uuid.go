package telemetry

import (
	"crypto/rand"
	"fmt"
	"regexp"
)

var uuidv4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// newUUIDv4 生成随机 RFC 4122 UUID v4，不含任何主机或硬件信息。
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("生成随机标识失败: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// isValidUUIDv4 校验标准小写 UUID v4 字符串格式。
func isValidUUIDv4(s string) bool {
	return uuidv4Pattern.MatchString(s)
}
