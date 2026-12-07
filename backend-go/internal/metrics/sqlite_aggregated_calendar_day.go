package metrics

import (
	"sort"
	"time"
)

// CalendarDayStart 返回 timestamp 在 location 所在日历日的第一个有效时刻；location 为 nil 时取服务进程 time.Local。
// 长期趋势的 24 小时粒度与补零都必须用它对齐日桶，不能按固定 86400 秒步进：
// 日历日可能不是 24 小时（夏令时），零点也不一定落在 UTC 整秒边界（非整点时区）。
func CalendarDayStart(timestamp time.Time, location *time.Location) time.Time {
	if location == nil {
		location = time.Local
	}
	local := timestamp.In(location)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	if start.Day() != local.Day() {
		// 当午夜被跳过，time.Date 可能返回前一天。下一次偏移切换才是当天的起点。
		_, boundary := start.ZoneBounds()
		return boundary.In(location)
	}
	return start
}

// aggregateBucketsByCalendarDay 把固定时间桶合并为指定时区的日历日，保留完整的细粒度归属。
// location 为 nil 时取服务进程 time.Local。
func aggregateBucketsByCalendarDay(partial []AggregatedBucket, location *time.Location) []AggregatedBucket {
	grouped := make(map[int64]int)
	result := make([]AggregatedBucket, 0, len(partial))
	for _, bucket := range partial {
		day := CalendarDayStart(bucket.Timestamp, location)
		index, exists := grouped[day.Unix()]
		if !exists {
			index = len(result)
			grouped[day.Unix()] = index
			bucket.Timestamp = day
			result = append(result, bucket)
			continue
		}
		total := &result[index]
		total.TotalRequests += bucket.TotalRequests
		total.SuccessCount += bucket.SuccessCount
		total.InputTokens += bucket.InputTokens
		total.OutputTokens += bucket.OutputTokens
		total.CacheCreationTokens += bucket.CacheCreationTokens
		total.CacheReadTokens += bucket.CacheReadTokens
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Timestamp.Before(result[j].Timestamp) })
	return result
}

// aggregateModelBucketsByCalendarDay 是按模型聚合版本的 aggregateBucketsByCalendarDay。
// location 为 nil 时取服务进程 time.Local。
func aggregateModelBucketsByCalendarDay(partial []ModelAggregatedBucket, location *time.Location) []ModelAggregatedBucket {
	type bucketKey struct {
		day        int64
		metricsKey string
		model      string
	}
	grouped := make(map[bucketKey]int)
	result := make([]ModelAggregatedBucket, 0, len(partial))
	for _, bucket := range partial {
		day := CalendarDayStart(bucket.Timestamp, location)
		key := bucketKey{day: day.Unix(), metricsKey: bucket.MetricsKey, model: bucket.Model}
		index, exists := grouped[key]
		if !exists {
			index = len(result)
			grouped[key] = index
			bucket.Timestamp = day
			result = append(result, bucket)
			continue
		}
		total := &result[index]
		total.TotalRequests += bucket.TotalRequests
		total.SuccessCount += bucket.SuccessCount
		total.InputTokens += bucket.InputTokens
		total.OutputTokens += bucket.OutputTokens
		total.CacheCreationTokens += bucket.CacheCreationTokens
		total.CacheCreation1hTokens += bucket.CacheCreation1hTokens
		total.CacheReadTokens += bucket.CacheReadTokens
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if !a.Timestamp.Equal(b.Timestamp) {
			return a.Timestamp.Before(b.Timestamp)
		}
		if a.MetricsKey != b.MetricsKey {
			return a.MetricsKey < b.MetricsKey
		}
		return a.Model < b.Model
	})
	return result
}
