package utils

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFileLockExcludesUntilUnlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "data.json")
	unlock, err := FileLock(context.Background(), path)
	require.NoError(t, err)
	require.FileExists(t, path+".lock")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, err = FileLock(ctx, path)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	unlock()
	unlock2, err := FileLock(context.Background(), path)
	require.NoError(t, err)
	unlock2()
	require.FileExists(t, path+".lock", "锁文件不删除，避免不同进程锁住不同 inode")
}

func TestAtomicWriteReplacesWithoutLeftovers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	path := filepath.Join(dir, "data.json")
	require.NoError(t, AtomicWrite(path, []byte("v1")))
	require.NoError(t, AtomicWrite(path, []byte("v2")))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "v2", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "临时文件应在重命名后消失")
}
