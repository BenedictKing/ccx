package metrics

import (
	"path/filepath"
	"testing"
	"time"
)

func newCalendarDayTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	store, err := NewSQLiteStore(&SQLiteStoreConfig{DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 366})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// TestDailyTrendAlignsNonWholeHourTimezone 校验 24 小时粒度按请求时区的日历日分桶。
// 两条记录落在同一个 UTC 日，但分属请求时区的相邻两天，可区分"按 UTC 分日"与"按请求时区分日"。
func TestDailyTrendAlignsNonWholeHourTimezone(t *testing.T) {
	for _, zone := range []string{"Asia/Kolkata", "Australia/Eucla", "Asia/Kathmandu"} {
		t.Run(zone, func(t *testing.T) {
			location, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			store := newCalendarDayTestStore(t)
			now := time.Now().In(location)
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location).AddDate(0, 0, -2)
			for _, timestamp := range []time.Time{dayStart.Add(-30 * time.Minute), dayStart.Add(30 * time.Minute)} {
				store.AddRecord(PersistentRecord{MetricsKey: "key", APIType: "chat", Timestamp: timestamp.UTC(), Success: true, Model: "model"})
			}
			buckets, err := store.QueryAggregatedHistory("chat", dayStart.Add(-time.Hour), 24*60*60, "", "", location)
			if err != nil {
				t.Fatal(err)
			}
			if len(buckets) != 2 {
				t.Fatalf("日桶数量 = %d, want 2（同一 UTC 日应拆成两个本地日）: %+v", len(buckets), buckets)
			}
			for i, bucket := range buckets {
				want := dayStart.AddDate(0, 0, i-1)
				if !bucket.Timestamp.Equal(want) {
					t.Fatalf("日桶起点 = %s, want %s（%s 当日零点）", bucket.Timestamp, want, zone)
				}
				if bucket.TotalRequests != 1 {
					t.Fatalf("本地日请求量 = %d, want 1: %+v", bucket.TotalRequests, buckets)
				}
			}
			models, err := store.QueryModelAggregatedHistory("chat", dayStart.Add(-time.Hour), 24*60*60, "", "", location)
			if err != nil {
				t.Fatal(err)
			}
			if len(models) != 2 {
				t.Fatalf("模型日桶数量 = %d, want 2: %+v", len(models), models)
			}
			for _, bucket := range models {
				local := bucket.Timestamp.In(location)
				if local.Hour() != 0 || local.Minute() != 0 {
					t.Fatalf("模型趋势未按 %s 日历日对齐: %+v", zone, models)
				}
			}
		})
	}
}

// TestDailyTrendNilLocationUsesProcessLocal 校验 location 为 nil 时退回服务进程 time.Local。
// 不能 t.Parallel：本用例需要临时改写进程级 time.Local。
func TestDailyTrendNilLocationUsesProcessLocal(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	previousLocal := time.Local
	time.Local = location
	t.Cleanup(func() { time.Local = previousLocal })

	store := newCalendarDayTestStore(t)
	now := time.Now().In(location)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location).AddDate(0, 0, -2)
	// 该记录在 UTC 仍属前一日，在服务进程本地时区已属当日。
	store.AddRecord(PersistentRecord{MetricsKey: "key", APIType: "chat", Timestamp: dayStart.Add(30 * time.Minute).UTC(), Success: true, Model: "model"})
	buckets, err := store.QueryAggregatedHistory("chat", dayStart.Add(-time.Hour), 24*60*60, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 1 || !buckets[0].Timestamp.Equal(dayStart) {
		t.Fatalf("nil location 未按 time.Local 分日: %+v, want 单个日桶起点 %s", buckets, dayStart)
	}
}

// findRecentDSTDay 在 location 最近 withinDays 天内找一个长度不等于 24 小时的日历日。
func findRecentDSTDay(t *testing.T, location *time.Location, withinDays int) (time.Time, time.Time) {
	t.Helper()
	now := time.Now().In(location)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location).AddDate(0, 0, -2)
	for range withinDays {
		next := day.AddDate(0, 0, 1)
		if next.Sub(day) != 24*time.Hour {
			return day, next
		}
		day = day.AddDate(0, 0, -1)
	}
	t.Skipf("最近 %d 天内在 %s 未找到夏令时切换日", withinDays, location)
	return time.Time{}, time.Time{}
}

// TestDailyTrendHandlesDaylightSavingTransition 校验夏令时切换日（23/25 小时）仍按日历日分桶，而不是按 86400 秒切分。
func TestDailyTrendHandlesDaylightSavingTransition(t *testing.T) {
	for _, zone := range []string{"America/Los_Angeles", "Australia/Lord_Howe"} {
		t.Run(zone, func(t *testing.T) {
			location, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatal(err)
			}
			dayStart, nextDay := findRecentDSTDay(t, location, 330)
			store := newCalendarDayTestStore(t)
			for _, timestamp := range []time.Time{
				dayStart.Add(-30 * time.Minute), // 前一日
				dayStart.Add(30 * time.Minute),  // 切换日
				nextDay.Add(-30 * time.Minute),  // 切换日
				nextDay.Add(30 * time.Minute),   // 后一日
			} {
				store.AddRecord(PersistentRecord{MetricsKey: "key", APIType: "chat", Timestamp: timestamp.UTC(), Success: true, Model: "model"})
			}
			buckets, err := store.QueryAggregatedHistory("chat", dayStart.Add(-24*time.Hour), 24*60*60, "", "", location)
			if err != nil {
				t.Fatal(err)
			}
			if len(buckets) != 3 {
				t.Fatalf("夏令时切换附近日桶数量 = %d, want 3: %+v", len(buckets), buckets)
			}
			if !buckets[1].Timestamp.Equal(dayStart) || buckets[1].TotalRequests != 2 {
				t.Fatalf("切换日桶 = %+v, want 起点 %s 且 2 个请求；全天 %s", buckets[1], dayStart, nextDay.Sub(dayStart))
			}
			for i, want := range []time.Time{dayStart.AddDate(0, 0, -1), dayStart, nextDay} {
				if !buckets[i].Timestamp.Equal(want) {
					t.Fatalf("第 %d 个日桶起点 = %s, want %s", i, buckets[i].Timestamp, want)
				}
			}
		})
	}
}
