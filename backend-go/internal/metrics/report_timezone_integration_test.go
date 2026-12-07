package metrics_test

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

type reportDailyTotal struct {
	requests    int64
	inputTokens int64
}

// reportTrendFixture 同时挂载长期趋势与 CSV 两个 HTTP 入口，并写入两个相邻本地日的固定数据。
type reportTrendFixture struct {
	router   *gin.Engine
	dayStart time.Time
	month    string
}

func newReportTrendFixture(t *testing.T, location *time.Location) *reportTrendFixture {
	t.Helper()
	store, err := metrics.NewSQLiteStore(&metrics.SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 366})
	if err != nil {
		t.Fatal(err)
	}
	manager := metrics.NewMetricsManagerWithPersistence(50, 0.5, store, string(scheduler.ChannelKindChat))
	cfgManager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		manager.Stop()
		_ = cfgManager.Close()
		_ = store.Close()
	})

	// 固定取三个月前的 10 日和 11 日，保证两天同月且都在趋势查询窗口内。
	now := time.Now().In(location)
	dayStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, location).AddDate(0, -3, 9)
	for _, item := range []struct {
		at      time.Time
		records int
	}{
		{dayStart.Add(30 * time.Minute), 2},                  // UTC 仍属前一日
		{dayStart.Add(9 * time.Hour), 1},                     // 同一本地日的另一时段
		{dayStart.AddDate(0, 0, 1).Add(30 * time.Minute), 1}, // 下一本地日
	} {
		for range item.records {
			store.AddRecord(metrics.PersistentRecord{MetricsKey: "report-key", BaseURL: "https://example.com", APIType: "chat",
				Timestamp: item.at.UTC(), Success: true, InputTokens: 10, Model: "report-model"})
		}
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/trend", handlers.GetGlobalStatsHistory(manager, cfgManager, scheduler.ChannelKindChat))
	router.GET("/csv", handlers.GetUsageReportCSV(store, cfgManager))
	return &reportTrendFixture{router: router, dayStart: dayStart, month: dayStart.Format("2006-01")}
}

// trendDailyTotals 请求 24 小时粒度的长期趋势，校验日桶起点是 location 当日零点。
func (f *reportTrendFixture) trendDailyTotals(t *testing.T, query string, location *time.Location) map[string]reportDailyTotal {
	t.Helper()
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/trend?duration=110d&interval=24h&"+query, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("trend status=%d body=%s", response.Code, response.Body.String())
	}
	var trend metrics.GlobalStatsHistoryResponse
	if err := json.Unmarshal(response.Body.Bytes(), &trend); err != nil {
		t.Fatal(err)
	}
	if trend.Summary.IntervalSeconds != 86400 || trend.Summary.TotalRequests != 4 {
		t.Fatalf("trend summary = %+v, want intervalSeconds 86400 且 totalRequests 4", trend.Summary)
	}
	totals := map[string]reportDailyTotal{}
	for _, point := range trend.DataPoints {
		local := point.Timestamp.In(location)
		if local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
			t.Fatalf("趋势日桶起点不是 %s 当日零点: %s", location, point.Timestamp)
		}
		day := local.Format(time.DateOnly)
		total := totals[day]
		total.requests += point.RequestCount
		total.inputTokens += point.InputTokens
		totals[day] = total
	}
	if len(totals) != 2 {
		t.Fatalf("趋势日桶 = %v, want 两个本地日", totals)
	}
	return totals
}

// csvDailyTotals 请求 day 粒度 CSV，校验 timezone 列与桶起点都报告实际使用的时区。
func (f *reportTrendFixture) csvDailyTotals(t *testing.T, query string, location *time.Location, wantZone string) map[string]reportDailyTotal {
	t.Helper()
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/csv?month="+f.month+"&granularity=day&"+query, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("csv status=%d body=%s", response.Code, response.Body.String())
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(response.Body.String(), "\xef\xbb\xbf"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("csv rows=%d, want 表头加两个本地日: %v", len(rows), rows)
	}
	columns := map[string]int{}
	for i, name := range rows[0] {
		columns[name] = i
	}
	totals := map[string]reportDailyTotal{}
	for _, row := range rows[1:] {
		if row[columns["timezone"]] != wantZone {
			t.Fatalf("csv timezone = %q, want %q", row[columns["timezone"]], wantZone)
		}
		bucket, err := time.Parse(time.RFC3339, row[columns["bucket_start"]])
		if err != nil {
			t.Fatal(err)
		}
		local := bucket.In(location)
		if local.Hour() != 0 || local.Minute() != 0 || local.Second() != 0 {
			t.Fatalf("csv 日桶起点不是 %s 当日零点: %s", location, row[columns["bucket_start"]])
		}
		requests, err := strconv.ParseInt(row[columns["requests"]], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		inputTokens, err := strconv.ParseInt(row[columns["input_tokens"]], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		day := local.Format(time.DateOnly)
		total := totals[day]
		total.requests += requests
		total.inputTokens += inputTokens
		totals[day] = total
	}
	return totals
}

// TestUsageTrendAndCSVHTTPUseSameRequestedTimezoneDays 趋势与 CSV 都显式带 timezone 时，日合计与日边界必须一致。
// 进程时区固定为 UTC，与请求时区不同：若实现忽略 timezone 而退回进程时区，本用例会失败。
// 不能 t.Parallel：本用例需要临时改写进程级 time.Local，并在结束后恢复。
func TestUsageTrendAndCSVHTTPUseSameRequestedTimezoneDays(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	previousLocal := time.Local
	time.Local = time.UTC
	// 先注册恢复，再注册 fixture 的关闭逻辑，保证 store/manager 先关闭再还原 time.Local。
	t.Cleanup(func() { time.Local = previousLocal })

	fixture := newReportTrendFixture(t, location)
	const query = "timezone=Asia%2FShanghai"
	trend := fixture.trendDailyTotals(t, query, location)
	usage := fixture.csvDailyTotals(t, query, location, "Asia/Shanghai")
	if !reflect.DeepEqual(trend, usage) {
		t.Fatalf("趋势与 CSV 日合计不一致: trend=%v csv=%v", trend, usage)
	}
	want := map[string]reportDailyTotal{
		fixture.dayStart.Format(time.DateOnly):                  {requests: 3, inputTokens: 30},
		fixture.dayStart.AddDate(0, 0, 1).Format(time.DateOnly): {requests: 1, inputTokens: 10},
	}
	if !reflect.DeepEqual(trend, want) {
		t.Fatalf("日合计 = %v, want %v", trend, want)
	}
}

// TestUsageTrendAndCSVHTTPDefaultToProcessLocalTimezone 不传 timezone 时，趋势与 CSV 都退回服务进程 time.Local。
// 不能 t.Parallel：本用例需要临时改写进程级 time.Local，并在结束后恢复。
func TestUsageTrendAndCSVHTTPDefaultToProcessLocalTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	previousLocal := time.Local
	time.Local = location
	// 先注册恢复，再注册 fixture 的关闭逻辑，保证 store/manager 先关闭再还原 time.Local。
	t.Cleanup(func() { time.Local = previousLocal })

	fixture := newReportTrendFixture(t, location)
	trend := fixture.trendDailyTotals(t, "", location)
	usage := fixture.csvDailyTotals(t, "", location, time.Local.String())
	if !reflect.DeepEqual(trend, usage) {
		t.Fatalf("缺省时区下趋势与 CSV 日合计不一致: trend=%v csv=%v", trend, usage)
	}
	if _, ok := trend[fixture.dayStart.Format(time.DateOnly)]; !ok {
		t.Fatalf("缺省时区未按服务进程本地日分桶: %v, want 包含 %s", trend, fixture.dayStart.Format(time.DateOnly))
	}
}
