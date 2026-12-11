package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/alwqx/sec/provider/edgar"
	"github.com/alwqx/sec/provider/sina"
	"github.com/alwqx/sec/watchlist"
	"github.com/alwqx/sec/watchlist/qualityref"
)

// watchEntry 是 Desktop / sec web 接口返回的自选记录，在 BasicSecurity 基础上附带共享存储中的投资逻辑、标签和检查清单。
type watchEntry struct {
	sina.BasicSecurity
	AddedAt          string                     `json:"added_at,omitempty"`
	UpdatedAt        string                     `json:"updated_at,omitempty"`
	Note             string                     `json:"note,omitempty"`
	Thesis           string                     `json:"thesis,omitempty"`
	Tags             []string                   `json:"tags,omitempty"`
	Checklist        []watchlist.ChecklistState `json:"checklist,omitempty"`
	ChecklistChecked *int                       `json:"checklist_checked,omitempty"`
	ChecklistTotal   *int                       `json:"checklist_total,omitempty"`
	Shares           *float64                   `json:"shares,omitempty"` // 持仓股数快照，未填时只是观察
}

func (s *desktopServer) sharedWatchlist() (watchlist.Store, error) {
	if s.workspace.path != "" {
		return watchlist.Store{Path: filepath.Join(filepath.Dir(s.workspace.path), "watchlist.json"), WorkspacePath: s.workspace.path}, nil
	}
	return watchlist.Default()
}

func watchEntries(items []watchlist.Item) []watchEntry {
	results := make([]watchEntry, 0, len(items))
	total := watchlist.ChecklistTotal()
	for _, item := range items {
		entry := watchEntry{
			BasicSecurity: item.Security(),
			AddedAt:       item.AddedAt,
			UpdatedAt:     item.UpdatedAt,
			Note:          item.Note,
			Thesis:        item.Thesis,
			Tags:          item.Tags,
			Checklist:     item.Checklist,
			Shares:        item.Shares,
		}
		if checked := item.CheckedCount(); checked > 0 || len(item.Checklist) > 0 {
			entry.ChecklistChecked, entry.ChecklistTotal = &checked, &total
		}
		results = append(results, entry)
	}
	return results
}

func (s *desktopServer) loadSharedWorkspace(ctx context.Context) (workspaceState, error) {
	store, err := s.sharedWatchlist()
	if err != nil {
		return workspaceState{}, err
	}
	items, err := store.List(ctx)
	if err != nil {
		return workspaceState{}, err
	}
	state, err := s.workspace.load()
	state.Watchlist = watchEntries(items)
	if err != nil {
		return state, err
	}
	cfg, err := s.loadConfig(ctx)
	state.Settings.SECEmail = cfg.SECEmail
	return state, err
}

func (s *desktopServer) readWatchlistRequest(w http.ResponseWriter, r *http.Request, value any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "请使用 JSON 格式")
		return false
	}
	if !s.dev && r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
		writeError(w, http.StatusForbidden, "不允许跨站修改自选")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeError(w, http.StatusBadRequest, "自选参数格式无效")
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "请求必须包含单个 JSON 对象")
		return false
	}
	return true
}

func (s *desktopServer) handleWatchlist(w http.ResponseWriter, r *http.Request) {
	store, err := s.sharedWatchlist()
	if err != nil {
		writeError(w, 500, "读取共享自选失败")
		return
	}
	var items []watchlist.Item
	if r.Method == http.MethodGet {
		items, err = store.List(r.Context())
	} else {
		var request struct {
			Action     string                      `json:"action"`
			Security   sina.BasicSecurity          `json:"security"`
			Code       string                      `json:"code"`
			Note       *string                     `json:"note,omitempty"`
			Thesis     *string                     `json:"thesis,omitempty"`
			Tags       *[]string                   `json:"tags,omitempty"`
			AddTags    []string                    `json:"add_tags,omitempty"`
			RemoveTags []string                    `json:"remove_tags,omitempty"`
			Checklist  *[]watchlist.ChecklistState `json:"checklist,omitempty"`
			Check      *watchlist.ChecklistPatch   `json:"check,omitempty"`
			// Shares 设置持仓股数（正数，可为小数），ClearShares 清除；同时指定时报错，与 sec watch position 一致。
			Shares      *float64 `json:"shares,omitempty"`
			ClearShares bool     `json:"clear_shares,omitempty"`
		}
		if !s.readWatchlistRequest(w, r, &request) {
			return
		}
		switch request.Action {
		case "add":
			items, _, err = store.Add(r.Context(), request.Security)
		case "remove":
			if !workspaceCode.MatchString(request.Code) {
				writeError(w, 400, "证券标识无效")
				return
			}
			items, _, err = store.Remove(r.Context(), request.Code)
		case "update":
			if !workspaceCode.MatchString(request.Code) {
				writeError(w, 400, "证券标识无效")
				return
			}
			patch := watchlist.Patch{
				Note:         request.Note,
				Thesis:       request.Thesis,
				SetTags:      request.Tags,
				AddTags:      request.AddTags,
				RemoveTags:   request.RemoveTags,
				SetChecklist: request.Checklist,
				Shares:       request.Shares,
				ClearShares:  request.ClearShares,
			}
			if request.Check != nil {
				patch.PatchChecklist = []watchlist.ChecklistPatch{*request.Check}
			}
			_, items, err = store.Update(r.Context(), request.Code, patch)
		default:
			writeError(w, 400, "自选操作必须为 add、remove 或 update")
			return
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, watchlist.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, watchlist.ErrInvalid), errors.Is(err, watchlist.ErrLimit), errors.Is(err, watchlist.ErrAmbiguous):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "共享自选操作失败："+err.Error())
		}
		return
	}
	writeJSON(w, map[string]any{"results": watchEntries(items)})
}

// handleWatchlistChecklist 返回检查清单模板或单只自选证券的检查清单视图；quality=1 时附带 sec quality 事实参考指标。
func (s *desktopServer) handleWatchlistChecklist(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeJSON(w, map[string]any{
			"categories": watchlist.ChecklistCategories(),
			"items":      watchlist.DefaultChecklistTemplate(),
			"disclaimer": watchlist.ChecklistDisclaimer,
		})
		return
	}
	if !workspaceCode.MatchString(code) {
		writeError(w, http.StatusBadRequest, "证券标识无效")
		return
	}
	store, err := s.sharedWatchlist()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取共享自选失败")
		return
	}
	items, err := store.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取共享自选失败："+err.Error())
		return
	}
	index, err := watchlist.FindItem(items, code)
	if err != nil {
		if errors.Is(err, watchlist.ErrNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	item := items[index]
	view := watchlist.BuildChecklistView(item)

	wantQuality := r.URL.Query().Get("quality")
	if wantQuality == "1" || strings.EqualFold(wantQuality, "true") {
		if ok, _ := qualityref.CanAnalyze(item); !ok {
			qualityref.Attach(view, item, nil, nil)
		} else {
			timeout := 30 * time.Second
			if strings.HasPrefix(item.ExCode, "$") {
				timeout = 40 * time.Second
			}
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			res, qErr := analyzeQuality(ctx, item.ExCode, func(ctx context.Context) (*edgar.Client, func(context.Context, int) (*edgar.Facts, error), error) {
				client, err := s.edgarClient(ctx)
				if err != nil {
					return nil, nil, err
				}
				return client, usFactsCache.Loader(client), nil
			})
			if r.Context().Err() != nil {
				return
			}
			qualityref.Attach(view, item, res, qErr)
		}
	}
	writeJSON(w, view)
}
