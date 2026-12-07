package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

// TestReportLocationParsing 校验三个报表入口共用的时区解析规则。
func TestReportLocationParsing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name     string
		query    string
		wantZone string // 为空表示应返回服务进程 time.Local
		wantErr  bool
	}{
		{name: "未传时区用进程本地时区", query: "", wantZone: ""},
		{name: "空时区等同未传", query: "?timezone=", wantZone: ""},
		{name: "显式 UTC 不回落本地时区", query: "?timezone=UTC", wantZone: "UTC"},
		{name: "显式 IANA 时区", query: "?timezone=Asia%2FShanghai", wantZone: "Asia/Shanghai"},
		{name: "非整点时区", query: "?timezone=Australia%2FEucla", wantZone: "Australia/Eucla"},
		{name: "非法时区", query: "?timezone=Not%2FAZone", wantErr: true},
		{name: "时区名不允许路径穿越", query: "?timezone=..%2F..%2Fetc%2Flocaltime", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/report"+test.query, nil)
			location, err := reportLocation(c)
			if test.wantErr {
				if !errors.Is(err, errInvalidTimezone) {
					t.Fatalf("err = %v, want errInvalidTimezone", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("reportLocation() error = %v", err)
			}
			if test.wantZone == "" {
				if location != time.Local {
					t.Fatalf("location = %v, want 服务进程 time.Local %v", location, time.Local)
				}
				return
			}
			if location.String() != test.wantZone {
				t.Fatalf("location = %v, want %s", location, test.wantZone)
			}
		})
	}
}

// newTimezoneTestConfig 构造只含一个 chat 渠道的配置，供渠道/Key 趋势入口使用。
func newTimezoneTestConfig(t *testing.T) *config.ConfigManager {
	t.Helper()
	upstream := config.UpstreamConfig{Name: "tz", BaseURL: "https://relay.example", APIKeys: []string{"sk-tz"}, ServiceType: "openai"}
	data, err := json.Marshal(config.Config{ChatUpstream: []config.UpstreamConfig{upstream}})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgManager, err := config.NewConfigManager(configPath, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })
	return cfgManager
}

// TestTrendAndReportHandlersRejectInvalidTimezone 覆盖全局趋势、渠道趋势、Key 趋势和 CSV 四个入口的非法时区 400。
func TestTrendAndReportHandlersRejectInvalidTimezone(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := newTimezoneTestConfig(t)
	store := &fakePersistenceStore{}
	mm := metrics.NewMetricsManagerWithPersistence(50, 0.5, store, string(scheduler.ChannelKindChat))
	t.Cleanup(mm.Stop)
	router := gin.New()
	router.GET("/global", GetGlobalStatsHistory(mm, cfgManager, scheduler.ChannelKindChat))
	router.GET("/channels/metrics/history", channelMetricsHistory(mm, cfgManager, scheduler.ChannelKindChat))
	router.GET("/channels/:id/keys/metrics/history", channelKeyMetricsHistory(mm, cfgManager, scheduler.ChannelKindChat))
	router.GET("/csv", GetUsageReportCSV(&metrics.SQLiteStore{}, cfgManager))

	for _, path := range []string{
		"/global?duration=110d&interval=24h&timezone=Not%2FAZone",
		"/channels/metrics/history?duration=110d&interval=24h&timezone=Not%2FAZone",
		"/channels/0/keys/metrics/history?duration=110d&interval=24h&timezone=Not%2FAZone",
		"/csv?month=2026-10&granularity=day&timezone=Not%2FAZone",
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400; body = %s", path, response.Code, response.Body.String())
		}
		if !strings.Contains(response.Body.String(), "无效的时区") {
			t.Fatalf("%s body = %s, want 无效的时区", path, response.Body.String())
		}
	}
}

// TestTrendHandlersPassRequestedTimezoneToStore 校验三个趋势入口把请求时区与 24 小时粒度透传到存储层。
func TestTrendHandlersPassRequestedTimezoneToStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := newTimezoneTestConfig(t)
	for _, test := range []struct {
		name           string
		path           string
		wantModelQuery bool
	}{
		{name: "全局趋势", path: "/global?duration=110d&interval=24h&timezone=Asia%2FKolkata", wantModelQuery: true},
		{name: "渠道趋势", path: "/channels/metrics/history?duration=110d&interval=24h&timezone=Asia%2FKolkata"},
		{name: "Key 趋势", path: "/channels/0/keys/metrics/history?duration=110d&interval=24h&timezone=Asia%2FKolkata", wantModelQuery: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &fakePersistenceStore{}
			mm := metrics.NewMetricsManagerWithPersistence(50, 0.5, store, string(scheduler.ChannelKindChat))
			t.Cleanup(mm.Stop)
			router := gin.New()
			router.GET("/global", GetGlobalStatsHistory(mm, cfgManager, scheduler.ChannelKindChat))
			router.GET("/channels/metrics/history", channelMetricsHistory(mm, cfgManager, scheduler.ChannelKindChat))
			router.GET("/channels/:id/keys/metrics/history", channelKeyMetricsHistory(mm, cfgManager, scheduler.ChannelKindChat))

			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
			}
			if len(store.historyLocations) == 0 {
				t.Fatal("存储层未收到聚合历史查询")
			}
			for _, location := range store.historyLocations {
				if location == nil || location.String() != "Asia/Kolkata" {
					t.Fatalf("聚合查询收到时区 = %v, want Asia/Kolkata", location)
				}
			}
			for _, interval := range store.historyIntervals {
				if interval != 24*60*60 {
					t.Fatalf("聚合查询收到粒度 = %d, want 86400", interval)
				}
			}
			if test.wantModelQuery && len(store.modelHistoryLocations) == 0 {
				t.Fatal("存储层未收到模型聚合历史查询")
			}
			for _, location := range store.modelHistoryLocations {
				if location == nil || location.String() != "Asia/Kolkata" {
					t.Fatalf("模型聚合查询收到时区 = %v, want Asia/Kolkata", location)
				}
			}
		})
	}
}

// TestFillEmptyDayBucketsAlignsRequestedTimezone 校验 24 小时粒度的补零序列与日桶同为请求时区日历日。
// 若补零仍按 86400 秒 UTC 对齐，真实日桶会被全部丢弃，趋势图只剩零值。
func TestFillEmptyDayBucketsAlignsRequestedTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	baseURL, apiKey, serviceType := "https://relay.example", "sk-tz", "openai"
	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	dataDay := today.AddDate(0, 0, -2)
	identity := metrics.GenerateMetricsIdentityKey(baseURL, apiKey, serviceType)
	store := &fakePersistenceStore{bucketsByMetricsKey: map[string][]metrics.AggregatedBucket{
		identity: {{Timestamp: dataDay, TotalRequests: 3, SuccessCount: 2}},
	}}
	since := today.AddDate(0, 0, -4).Add(2 * time.Hour)
	buckets := filterBucketsByURLs(store, "chat", since, 24*60*60, []string{baseURL}, []string{apiKey}, serviceType, location)
	if len(buckets) != 5 {
		t.Fatalf("日桶数量 = %d, want 5（含今天）: %+v", len(buckets), buckets)
	}
	for i, bucket := range buckets {
		want := today.AddDate(0, 0, i-4)
		if !bucket.Timestamp.Equal(want) {
			t.Fatalf("第 %d 个日桶 = %s, want %s", i, bucket.Timestamp, want)
		}
	}
	hit := findBucketWithRequests(buckets)
	if hit == nil || hit.TotalRequests != 3 || !hit.Timestamp.Equal(dataDay) {
		t.Fatalf("真实日桶在补零后丢失或错位: %+v", buckets)
	}
}

func TestFillEmptyDayBucketsWhenDSTSkipsMidnight(t *testing.T) {
	location, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	since := time.Date(2026, time.September, 5, 12, 0, 0, 0, location)
	startDST := time.Date(2026, time.September, 6, 1, 0, 0, 0, location)
	nextDay := time.Date(2026, time.September, 7, 0, 0, 0, 0, location)
	buckets := fillEmptyDayBuckets(map[int64]*metrics.AggregatedBucket{
		startDST.Unix(): {Timestamp: startDST, TotalRequests: 3},
		nextDay.Unix():  {Timestamp: nextDay, TotalRequests: 5},
	}, since, nextDay.Add(time.Hour), location)
	if len(buckets) != 3 || !buckets[1].Timestamp.Equal(startDST) || buckets[1].TotalRequests != 3 ||
		!buckets[2].Timestamp.Equal(nextDay) || buckets[2].TotalRequests != 5 {
		t.Fatalf("午夜跳过后日桶丢失或错位: %+v", buckets)
	}
}
