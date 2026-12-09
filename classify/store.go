package classify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/alwqx/sec/provider/csindex"
	"github.com/alwqx/sec/provider/eastmoney"
	"github.com/alwqx/sec/provider/swsresearch"
	"github.com/alwqx/sec/utils"
	"github.com/gofrs/flock"
)

const (
	// 申万文件约 1.2 MB、几秒下载完，每天最多取一次。
	swTTL = 24 * time.Hour
	// 中证全量查询要分 5 页、约 1 分钟，每周最多取一次；需要更细的历史时用 --refresh。
	csiTTL = 7 * 24 * time.Hour
	// 可转债/可交换债列表来自东方财富数据中心，约 1700 条、几秒取完，每天最多取一次。
	cbondTTL = 24 * time.Hour
)

// Store 在本地保存各口径的数据集，过期或要求刷新时从上游重新获取。
//
// 申万文件本身带完整历史，刷新时整体替换；中证官网只有当前结果，刷新时并入已有历史（MergeSnapshot），
// 所以中证、证监会的文件不只是缓存，删除后历史要从下一次快照重新开始积累。
type Store struct {
	Dir string
	// Refresh 为 true 时忽略有效期，先从上游获取。
	Refresh bool
	Now     func() time.Time
	// FetchSW、FetchCSI、FetchCBonds 从上游取数，测试时替换。
	FetchSW     func(ctx context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error)
	FetchCSI    func(ctx context.Context) ([]csindex.Classification, error)
	FetchCBonds func(ctx context.Context) ([]eastmoney.ConvertibleBond, error)
	FetchHK     func(ctx context.Context) ([]eastmoney.HKIndustry, error)
	// FetchUS 按股票代码查询美股 SIC（SEC EDGAR），为 nil 时只用本地缓存。需要 SEC 联系邮箱，由命令层设置。
	FetchUS USFetcher
	// FetchTimeout 大于 0 时限制从上游取数的时间，超时后和其他失败一样退回本地旧数据。
	// 行业只是附加信息的命令（sec info）用它避免网络慢时拖住整个命令。
	FetchTimeout time.Duration

	mu sync.Mutex
	// refreshed 是本进程里已经从上游刷新过的口径：Refresh 只对每套口径生效一次。中证一次取数同时更新中证和证监会，
	// 同一条命令先后读两套口径时不会重复取数。
	refreshed       map[Scheme]bool
	refreshedCBonds bool
	refreshedHK     bool
}

// DefaultDir 返回 ~/.sec/classify，不存在时创建。
func DefaultDir() (string, error) {
	return utils.SecDir("classify")
}

// NewStore 返回使用默认目录和官网数据源的 Store。
func NewStore(refresh bool) (*Store, error) {
	dir, err := DefaultDir()
	if err != nil {
		return nil, err
	}
	return &Store{Dir: dir, Refresh: refresh}, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) fetchSW(ctx context.Context) ([]swsresearch.Industry, []swsresearch.Assignment, error) {
	if s.FetchSW != nil {
		return s.FetchSW(ctx)
	}
	client := swsresearch.NewClient()
	industries, err := client.Industries(ctx)
	if err != nil {
		return nil, nil, err
	}
	assignments, err := client.Assignments(ctx)
	if err != nil {
		return nil, nil, err
	}
	return industries, assignments, nil
}

func (s *Store) fetchCSI(ctx context.Context) ([]csindex.Classification, error) {
	if s.FetchCSI != nil {
		return s.FetchCSI(ctx)
	}
	return csindex.NewClient().All(ctx)
}

func (s *Store) fetchCBonds(ctx context.Context) ([]eastmoney.ConvertibleBond, error) {
	if s.FetchCBonds != nil {
		return s.FetchCBonds(ctx)
	}
	return eastmoney.GetConvertibleBonds(ctx)
}

func (s *Store) path(scheme Scheme) string {
	return filepath.Join(s.Dir, string(scheme)+".json")
}

func (s *Store) cbondsPath() string {
	return filepath.Join(s.Dir, "cbonds.json")
}

// read 读取本地数据集，文件不存在时返回 nil, nil。
func (s *Store) read(scheme Scheme) (*Dataset, error) {
	data, err := os.ReadFile(s.path(scheme))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d Dataset
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("本地%s行业数据损坏（%s）: %w", scheme.Label(), s.path(scheme), err)
	}
	if d.Scheme != scheme {
		return nil, fmt.Errorf("本地%s行业数据的口径是 %q", scheme.Label(), d.Scheme)
	}
	d.reindex()
	return &d, nil
}

// write 先写临时文件再改名，其他进程不会读到写了一半的文件。
func (s *Store) write(d *Dataset) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, "."+string(d.Scheme)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	// 改名前落盘：中证、证监会的文件是积累的历史，掉电后不能留下空文件。
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(d.Scheme))
}

func (s *Store) markRefreshed(schemes ...Scheme) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refreshed == nil {
		s.refreshed = map[Scheme]bool{}
	}
	for _, scheme := range schemes {
		s.refreshed[scheme] = true
	}
}

func (s *Store) wasRefreshed(scheme Scheme) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshed[scheme]
}

func (s *Store) fresh(d *Dataset, scheme Scheme, ttl time.Duration) bool {
	if d == nil {
		return false
	}
	// Refresh 对每套口径只生效一次：本进程已经刷新过的口径按有效期正常判断。
	if s.Refresh && !s.wasRefreshed(scheme) {
		return false
	}
	at, err := time.Parse(time.RFC3339, d.FetchedAt)
	return err == nil && s.now().Sub(at) < ttl && !at.After(s.now().Add(time.Hour))
}

// Load 返回一套口径的数据集：本地数据在有效期内直接用，否则从上游获取；获取失败时退回本地旧数据并记录警告。
func (s *Store) Load(ctx context.Context, scheme Scheme) (*Dataset, error) {
	switch scheme {
	case SW2021, CSI, CSRC:
	default:
		return nil, fmt.Errorf("不支持的分类口径 %q", scheme)
	}
	ttl := swTTL
	if scheme != SW2021 {
		ttl = csiTTL
	}
	cached, err := s.read(scheme)
	if err != nil {
		slog.WarnContext(ctx, "读取本地行业数据失败，重新获取", "scheme", scheme, "error", err)
		cached = nil
	}
	if s.fresh(cached, scheme, ttl) {
		return cached, nil
	}

	// 中证刷新要和已有历史合并，多个进程同时刷新会丢记录，所以加锁；申万整体替换，也一并加锁避免重复下载。
	lock := flock.New(filepath.Join(s.Dir, ".lock"))
	if _, err := lock.TryLockContext(ctx, 100*time.Millisecond); err != nil {
		return nil, fmt.Errorf("等待行业数据锁失败: %w", err)
	}
	defer lock.Unlock()
	// 等锁期间其他进程可能已经刷新完。
	if latest, err := s.read(scheme); err == nil && latest != nil {
		if s.fresh(latest, scheme, ttl) {
			return latest, nil
		}
		cached = latest
	}

	fetchCtx := ctx
	if s.FetchTimeout > 0 {
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(ctx, s.FetchTimeout)
		defer cancel()
	}
	var fetched *Dataset
	if scheme == SW2021 {
		fetched, err = s.refreshSW(fetchCtx)
	} else {
		fetched, err = s.refreshCSI(fetchCtx, scheme)
	}
	if err == nil {
		return fetched, nil
	}
	if cached != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "更新行业数据失败，使用本地数据", "scheme", scheme, "fetched_at", cached.FetchedAt, "error", err)
		return cached, nil
	}
	return nil, err
}

func (s *Store) refreshSW(ctx context.Context) (*Dataset, error) {
	industries, assignments, err := s.fetchSW(ctx)
	if err != nil {
		return nil, err
	}
	d, err := BuildSW(industries, assignments, s.now())
	if err != nil {
		return nil, err
	}
	if err := s.write(d); err != nil {
		return nil, fmt.Errorf("保存申万行业数据失败: %w", err)
	}
	s.markRefreshed(SW2021)
	return d, nil
}

// refreshCSI 取一次中证快照，同时更新中证和证监会两套口径，返回 scheme 对应的数据集。
func (s *Store) refreshCSI(ctx context.Context, scheme Scheme) (*Dataset, error) {
	rows, err := s.fetchCSI(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	snap := NewCSISnapshot(rows, now.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly))
	var result *Dataset
	for _, sc := range []Scheme{CSI, CSRC} {
		prev, err := s.read(sc)
		if err != nil {
			return nil, err // 不能在损坏的历史上合并，否则会丢掉历史
		}
		merged, err := MergeSnapshot(prev, sc, snap, now)
		if err != nil {
			return nil, err
		}
		if err := s.write(merged); err != nil {
			return nil, fmt.Errorf("保存%s行业数据失败: %w", sc.Label(), err)
		}
		if sc == scheme {
			result = merged
		}
	}
	s.markRefreshed(CSI, CSRC)
	return result, nil
}

func (s *Store) readCBonds() (*CBondList, error) {
	data, err := os.ReadFile(s.cbondsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list CBondList
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("本地可转债列表损坏（%s）: %w", s.cbondsPath(), err)
	}
	if len(list.Bonds) == 0 {
		return nil, fmt.Errorf("本地可转债列表为空（%s）", s.cbondsPath())
	}
	list.reindex()
	return &list, nil
}

func (s *Store) writeCBonds(list *CBondList) error {
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, ".cbonds-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.cbondsPath())
}

func (s *Store) freshCBonds(list *CBondList) bool {
	if list == nil || len(list.Bonds) == 0 {
		return false
	}
	s.mu.Lock()
	refreshed := s.refreshedCBonds
	s.mu.Unlock()
	if s.Refresh && !refreshed {
		return false
	}
	at, err := time.Parse(time.RFC3339, list.FetchedAt)
	return err == nil && s.now().Sub(at) < cbondTTL && !at.After(s.now().Add(time.Hour))
}

// LoadCBonds 返回可转债与可交换债列表：本地数据在有效期内直接用，否则从东方财富获取；获取失败时退回本地旧数据并记录警告。
func (s *Store) LoadCBonds(ctx context.Context) (*CBondList, error) {
	cached, err := s.readCBonds()
	if err != nil {
		slog.WarnContext(ctx, "读取本地可转债列表失败，重新获取", "error", err)
		cached = nil
	}
	if s.freshCBonds(cached) {
		return cached, nil
	}

	fetchCtx := ctx
	if s.FetchTimeout > 0 {
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(ctx, s.FetchTimeout)
		defer cancel()
	}

	// 可转债使用独立锁文件，避免并发执行中证刷新（约 1 分钟）时阻塞 sec info；
	// 锁等待也纳入 fetchCtx，确保 FetchTimeout 对等锁与网络请求同时生效。
	lock := flock.New(filepath.Join(s.Dir, ".cbonds.lock"))
	if _, err := lock.TryLockContext(fetchCtx, 100*time.Millisecond); err != nil {
		if cached != nil && len(cached.Bonds) > 0 && ctx.Err() == nil {
			slog.WarnContext(ctx, "等待可转债列表锁超时，使用本地数据", "fetched_at", cached.FetchedAt, "error", err)
			return cached, nil
		}
		return nil, fmt.Errorf("等待可转债数据锁失败: %w", err)
	}
	defer lock.Unlock()
	if latest, err := s.readCBonds(); err == nil && latest != nil {
		if s.freshCBonds(latest) {
			return latest, nil
		}
		cached = latest
	}

	bonds, err := s.fetchCBonds(fetchCtx)
	if err == nil {
		var list *CBondList
		list, err = BuildCBonds(bonds, s.now())
		if err == nil {
			if writeErr := s.writeCBonds(list); writeErr != nil {
				return nil, fmt.Errorf("保存可转债列表失败: %w", writeErr)
			}
			s.mu.Lock()
			s.refreshedCBonds = true
			s.mu.Unlock()
			return list, nil
		}
	}
	if cached != nil && len(cached.Bonds) > 0 && ctx.Err() == nil {
		slog.WarnContext(ctx, "更新可转债列表失败，使用本地数据", "fetched_at", cached.FetchedAt, "error", err)
		return cached, nil
	}
	return nil, err
}
