package fxservice

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alwqx/sec/provider/forex"
	"github.com/stretchr/testify/require"
)

func TestExportQuery(t *testing.T) {
	d := func(text string) *time.Duration {
		value, err := time.ParseDuration(text)
		require.NoError(t, err)
		return &value
	}
	for name, test := range map[string]struct {
		query ExportQuery
		want  exportPlan
	}{
		"quote ignores dates":     {ExportQuery{Command: "quote", Begin: "20260101", Refresh: true}, exportPlan{rates: &RatesQuery{Common: Common{Refresh: true}, Kind: "quote"}}},
		"history hkma":            {ExportQuery{Command: "history", Source: "hkma", Pair: "USD/HKD", Begin: "20260101"}, exportPlan{rates: &RatesQuery{Kind: "history", Source: "hkma", Begin: "20260101"}}},
		"history hkma from start": {ExportQuery{Command: "history", Source: "hkma", Begin: "19810102"}, exportPlan{rates: &RatesQuery{Kind: "history", Source: "hkma", Begin: "19810102"}}},
		"history default source":  {ExportQuery{Command: "history", Begin: "20260101", End: "20260131"}, exportPlan{rates: &RatesQuery{Kind: "history", Source: "sina", Begin: "20260101", End: "20260131"}}},
		"fixing ignores source":   {ExportQuery{Command: "fixing", Source: "fred", At: "16:00"}, exportPlan{rates: &RatesQuery{Kind: "fixing"}}},
		"reference at":            {ExportQuery{Command: "reference", At: "10:00"}, exportPlan{rates: &RatesQuery{Kind: "reference", At: "10:00"}}},
		"cross fred ignores at":   {ExportQuery{Command: "cross", Source: "fred", Pair: "HKD/CNY", At: "10:00", MaxAge: "1h"}, exportPlan{cross: &CrossQuery{Source: "fred", Pairs: []string{"HKD/CNY"}}}},
		"cross cfets at":          {ExportQuery{Command: "cross", Source: "cfets", Pair: "USD/HKD", At: "10:00"}, exportPlan{cross: &CrossQuery{Source: "cfets", Pairs: []string{"USD/HKD"}, At: "10:00"}}},
		"cross sina ignores date": {ExportQuery{Command: "cross", Source: "sina", Pair: "HKD/CNH", Begin: "20260101", MaxSkew: "60s", MaxAge: "1h"}, exportPlan{cross: &CrossQuery{QuotePolicy: QuotePolicy{MaxSkew: d("60s"), MaxAge: d("1h")}, Source: "sina", Pairs: []string{"HKD/CNH"}}}},
		"spread policy":           {ExportQuery{Command: "spread", Begin: "20260101", MaxSkew: "60s", MaxAge: "24h"}, exportPlan{spread: &SpreadQuery{QuotePolicy: QuotePolicy{MaxSkew: d("60s"), MaxAge: d("24h")}}}},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := exportQuery(test.query)
			require.NoError(t, err)
			require.Equal(t, test.want, plan)
		})
	}
}

func TestExportRejectsInvalidQuery(t *testing.T) {
	for name, query := range map[string]ExportQuery{
		"command":          {Command: "nope"},
		"flag":             {Command: "--json"},
		"source":           {Command: "history", Source: "cfets"},
		"date":             {Command: "fixing", Begin: "2026"},
		"calendar":         {Command: "fixing", End: "20260230"},
		"reversed":         {Command: "fixing", Begin: "20260201", End: "20260101"},
		"pair":             {Command: "cross", Pair: "--json"},
		"no pair":          {Command: "cross", Source: "fred", Pair: "CNH/USD"},
		"at":               {Command: "reference", At: "16:30"},
		"max skew":         {Command: "spread", MaxSkew: "1h"},
		"max age":          {Command: "spread", MaxAge: "48h"},
		"sina skew":        {Command: "cross", Source: "sina", MaxSkew: "5s"},
		"before hkma":      {Command: "history", Source: "hkma", Begin: "19801231"},
		"before fixing":    {Command: "fixing", Begin: "20000101", End: "20000201"},
		"before reference": {Command: "reference", End: "20150101"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Export(context.Background(), query)
			require.ErrorIs(t, err, ErrInvalidQuery)
		})
	}
}

func TestExportReturnsCommandErrors(t *testing.T) {
	// 截至日期晚于今天由服务层（与命令相同）校验，不属于参数格式错误。
	_, err := Export(context.Background(), ExportQuery{Command: "fixing", Begin: "29990101", End: "29990201"})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrInvalidQuery)
}

func TestRatesRequestDefaults(t *testing.T) {
	now := time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)
	for _, kind := range []string{"quote", "history", "fixing", "reference"} {
		req, source, err := ratesRequest(RatesQuery{Common: Common{Now: now}, Kind: kind})
		require.NoError(t, err)
		require.NotEmpty(t, source)
		require.NotEmpty(t, req.Pairs)
		if kind != "quote" {
			require.Equal(t, "20250101", req.Begin)
			require.Equal(t, "20260101", req.End)
		}
		if kind == "reference" {
			require.Equal(t, "16:00", req.At)
		}
	}
	req, source, err := ratesRequest(RatesQuery{Common: Common{Now: now}, Kind: "history", Source: "fred"})
	require.NoError(t, err)
	require.Equal(t, "fred", source)
	require.Equal(t, forex.FREDPairs, req.Pairs)

	// 默认开始日期早于来源起点时改用起点；显式指定的早期日期仍报错。
	req, _, err = ratesRequest(RatesQuery{Common: Common{Now: now}, Kind: "history", Source: "hkma", End: "19810601"})
	require.NoError(t, err)
	require.Equal(t, "19810102", req.Begin)
	require.Equal(t, []string{"USD/HKD"}, req.Pairs)
	_, _, err = ratesRequest(RatesQuery{Common: Common{Now: now}, Kind: "history", Source: "hkma", Begin: "19801231", End: "19810601"})
	require.Error(t, err)
}

func TestCrossRequestDefaults(t *testing.T) {
	now := time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)
	req, targets, source, err := crossRequest(CrossQuery{Common: Common{Now: now}})
	require.NoError(t, err)
	require.Equal(t, "fred", source)
	require.Equal(t, []string{"HKD/CNY"}, targets)
	require.Equal(t, "20250101", req.Begin)
	require.Equal(t, "20260101", req.End)
	req, _, _, err = crossRequest(CrossQuery{Common: Common{Now: now}, Source: "cfets"})
	require.NoError(t, err)
	require.Equal(t, "16:00", req.At)
}

func TestCacheDirAllowlist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dir, err := (Common{NoCache: true}).cacheDir("../escape")
	require.NoError(t, err)
	require.Empty(t, dir)

	for _, source := range []string{"sina", "fred", "hkma", "chinamoney"} {
		dir, err := (Common{}).cacheDir(source)
		require.NoError(t, err, source)
		require.Equal(t, filepath.Join(home, ".sec", "cache", "fx", source), dir)
		info, statErr := os.Stat(dir)
		require.NoError(t, statErr)
		require.True(t, info.IsDir())
	}

	for _, bad := range []string{"", "cfets", "../escape", "fred/../escape", `a\b`, "unknown"} {
		dir, err := (Common{}).cacheDir(bad)
		require.Error(t, err, bad)
		require.Empty(t, dir, bad)
	}
	_, err = os.Stat(filepath.Join(home, ".sec", "cache", "escape"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
