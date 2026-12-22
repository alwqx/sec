package simulate

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/h2non/gock.v1"
)

var update = flag.Bool("update", false, "重新生成 testdata 里的基准输出")

// TestSimulateTaxNoneGolden 锁定 --tax none 的输出：和阶段 1（没有 --tax 参数时）逐字节一致。
// 基准文件由阶段 1 的代码生成，改动输出格式时用 go test ./cmd/simulate -run Golden -update 重新生成并核对差异。
func TestSimulateTaxNoneGolden(t *testing.T) {
	for _, c := range []struct {
		golden string
		args   []string
	}{
		{"none_table.golden", []string{"600036", "--date", "20260630", "--shares", "1000", "--end", "2026-07-02", "--reinvest", "--commission", "0", "--min-commission", "0"}},
		{"none_json.golden", []string{"600036", "--date", "2026-06-30", "--cash", "20000", "--end", "2026-07-02", "--json"}},
	} {
		for _, extra := range [][]string{nil, {"--tax", "none"}} {
			func() {
				defer gock.Off()
				mockUpstream()
				out, err := execute(t, append(append([]string{}, c.args...), extra...)...)
				require.NoError(t, err)
				path := filepath.Join("testdata", c.golden)
				if *update && extra == nil {
					require.NoError(t, os.WriteFile(path, []byte(out), 0o644))
				}
				want, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, string(want), out, "%s %v", c.golden, extra)
			}()
		}
	}
}
