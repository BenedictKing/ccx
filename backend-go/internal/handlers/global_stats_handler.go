package handlers

import (
	"log"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

// GetGlobalStatsHistory 获取全局统计历史数据
// GET /api/{messages|responses}/global/stats/history?duration={1h|6h|24h|today|7d|30d}
func GetGlobalStatsHistory(metricsManager *metrics.MetricsManager, cfgManager *config.ConfigManager, kind scheduler.ChannelKind) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()
		costTable := newChannelCostTable(channelUpstreamsByKind(cfg, kind), kind, cfg.UpstreamModelCapabilities)
		// 计算器对每个计入 USD 总额的桶/记录恰好调用一次，借此同步累加人民币折算。
		var totalCostCNY float64
		calculateCost := func(metricsKey, model string, input, output, cacheCreate, cacheRead int64) float64 {
			costUSD := costTable.costUSD(metricsKey, model, input, output, cacheCreate, cacheRead)
			totalCostCNY += costTable.costCNY(metricsKey, costUSD)
			return costUSD
		}
		durationStr := c.DefaultQuery("duration", "24h")
		duration, err := parseExtendedDuration(durationStr)
		if err != nil || duration < time.Minute {
			duration = 6 * time.Hour // 回退到默认值
		}
		maxDuration := 366 * 24 * time.Hour
		if duration > maxDuration {
			duration = maxDuration
		}

		interval := selectIntervalForDuration(c.Query("interval"), duration)

		// 24 小时粒度的长期趋势按请求时区分日，与 CSV 报表共用同一套时区口径。
		location := reportLocationOrReject(c)
		if location == nil {
			return
		}

		// >24h 走 SQLite 聚合查询
		if duration > 24*time.Hour {
			store := metricsManager.GetPersistenceStore()
			if store == nil {
				c.JSON(400, gin.H{"error": "长时间范围查询需要启用 SQLite 持久化存储"})
				return
			}
			apiType := metricsManager.GetAPIType()
			since := time.Now().Add(-duration)
			intervalSec := int64(interval.Seconds())

			buckets, err := store.QueryAggregatedHistory(apiType, since, intervalSec, "", "", location)
			if err != nil {
				log.Printf("[GlobalStats-History] SQLite 查询失败: %v", err)
				c.JSON(500, gin.H{"error": "查询历史数据失败"})
				return
			}
			modelBuckets, err := store.QueryModelAggregatedHistory(apiType, since, intervalSec, "", "", location)
			if err != nil {
				log.Printf("[GlobalStats-History] SQLite 模型聚合查询失败: %v", err)
				c.JSON(500, gin.H{"error": "查询模型历史数据失败"})
				return
			}

			// 构建与内存查询兼容的响应格式
			dataPoints := make([]metrics.GlobalHistoryDataPoint, 0, len(buckets))
			pointIndexByUnix := make(map[int64]int, len(buckets))
			var totalReqs, totalSuccess, totalInput, totalOutput, totalCacheCreate, totalCacheRead int64
			var totalCostUSD float64
			for _, b := range buckets {
				var successRate float64
				if b.TotalRequests > 0 {
					successRate = float64(b.SuccessCount) / float64(b.TotalRequests) * 100
				}
				pointIndexByUnix[b.Timestamp.Unix()] = len(dataPoints)
				dataPoints = append(dataPoints, metrics.GlobalHistoryDataPoint{
					Timestamp:           b.Timestamp,
					RequestCount:        b.TotalRequests,
					SuccessCount:        b.SuccessCount,
					FailureCount:        b.TotalRequests - b.SuccessCount,
					SuccessRate:         successRate,
					InputTokens:         b.InputTokens,
					OutputTokens:        b.OutputTokens,
					CacheCreationTokens: b.CacheCreationTokens,
					CacheReadTokens:     b.CacheReadTokens,
				})
				totalReqs += b.TotalRequests
				totalSuccess += b.SuccessCount
				totalInput += b.InputTokens
				totalOutput += b.OutputTokens
				totalCacheCreate += b.CacheCreationTokens
				totalCacheRead += b.CacheReadTokens
			}

			modelDataPoints := buildModelDataPointsFromAggregatedBuckets(modelBuckets, pointIndexByUnix, dataPoints, calculateCost)
			for _, points := range modelDataPoints {
				for i, point := range points {
					dataPoints[i].CostUSD += point.CostUSD
					totalCostUSD += point.CostUSD
				}
			}

			var overallRate float64
			if totalReqs > 0 {
				overallRate = float64(totalSuccess) / float64(totalReqs) * 100
			}

			result := metrics.GlobalStatsHistoryResponse{
				Summary: metrics.GlobalStatsSummary{
					Duration:                 durationStr,
					IntervalSeconds:          intervalSec,
					TotalRequests:            totalReqs,
					TotalSuccess:             totalSuccess,
					TotalFailure:             totalReqs - totalSuccess,
					AvgSuccessRate:           overallRate,
					TotalInputTokens:         totalInput,
					TotalOutputTokens:        totalOutput,
					TotalCacheCreationTokens: totalCacheCreate,
					TotalCacheReadTokens:     totalCacheRead,
					TotalCostUSD:             totalCostUSD,
					TotalCostCNY:             totalCostCNY,
				},
				DataPoints:      dataPoints,
				ModelDataPoints: modelDataPoints,
			}

			c.JSON(200, result)
			return
		}

		// <=24h 走内存
		result := metricsManager.GetGlobalHistoricalStatsWithTokens(duration, interval, func(metricsKey string, record metrics.RequestRecord) float64 {
			return calculateCost(metricsKey, record.Model, record.InputTokens, record.OutputTokens, record.CacheCreationInputTokens, record.CacheReadInputTokens)
		})
		result.Summary.IntervalSeconds = int64(interval.Seconds())
		result.Summary.TotalCostCNY = totalCostCNY
		if durationStr == "today" {
			result.Summary.Duration = "today"
		} else if durationStr == "thisyear" {
			result.Summary.Duration = "thisyear"
		}

		c.JSON(200, result)
	}
}

func buildModelDataPointsFromAggregatedBuckets(buckets []metrics.ModelAggregatedBucket, pointIndexByUnix map[int64]int, dataPoints []metrics.GlobalHistoryDataPoint, calculateCost func(string, string, int64, int64, int64, int64) float64) map[string][]metrics.ModelHistoryDataPoint {
	if len(buckets) == 0 || len(dataPoints) == 0 {
		return nil
	}

	modelDataPoints := make(map[string][]metrics.ModelHistoryDataPoint)
	for _, bucket := range buckets {
		idx, ok := pointIndexByUnix[bucket.Timestamp.Unix()]
		if !ok || idx < 0 || idx >= len(dataPoints) {
			continue
		}
		points, ok := modelDataPoints[bucket.Model]
		if !ok {
			points = make([]metrics.ModelHistoryDataPoint, len(dataPoints))
			for i, dp := range dataPoints {
				points[i].Timestamp = dp.Timestamp
			}
			modelDataPoints[bucket.Model] = points
		}
		point := &points[idx]
		point.RequestCount += bucket.TotalRequests
		point.SuccessCount += bucket.SuccessCount
		point.FailureCount += bucket.TotalRequests - bucket.SuccessCount
		point.InputTokens += bucket.InputTokens
		point.OutputTokens += bucket.OutputTokens
		point.CacheCreationTokens += bucket.CacheCreationTokens
		point.CacheReadTokens += bucket.CacheReadTokens
		point.CostUSD += calculateCost(bucket.MetricsKey, bucket.Model, bucket.InputTokens, bucket.OutputTokens, bucket.CacheCreationTokens, bucket.CacheReadTokens)
	}

	return modelDataPoints
}

type tokenCostCalculator func(string, string, int64, int64, int64, int64) float64

func globalCostCalculator(cfg config.Config, kind scheduler.ChannelKind) tokenCostCalculator {
	return costCalculatorForUpstreams(channelUpstreamsByKind(cfg, kind), kind, cfg.UpstreamModelCapabilities)
}

func costCalculatorForUpstreams(upstreams []config.UpstreamConfig, kind scheduler.ChannelKind, global map[string]config.UpstreamModelCapability) tokenCostCalculator {
	return newChannelCostTable(upstreams, kind, global).costUSD
}

type keyCostConfig struct {
	upstream     *config.UpstreamConfig
	multiplier   float64
	rechargeRate float64
}

// channelCostTable 按指标身份归属渠道价格、倍率与充值汇率。
type channelCostTable struct {
	byMetricsKey map[string]keyCostConfig
	global       map[string]config.UpstreamModelCapability
}

func newChannelCostTable(upstreams []config.UpstreamConfig, kind scheduler.ChannelKind, global map[string]config.UpstreamModelCapability) channelCostTable {
	byMetricsKey := make(map[string]keyCostConfig)
	for i := range upstreams {
		upstream := &upstreams[i]
		multiplier := upstream.BillingMultiplier()
		rechargeRate := upstream.EffectiveRechargeRate()
		serviceType := scheduler.NormalizedMetricsServiceType(kind, upstream.ServiceType)
		for _, baseURL := range upstream.GetAllBaseURLs() {
			for _, key := range channelStatsAPIKeys(*upstream) {
				for _, identity := range metrics.GenerateMetricsLookupKeys(baseURL, key, serviceType) {
					if previous, exists := byMetricsKey[identity]; exists && previous.upstream != upstream {
						previous.upstream = nil // 同一指标身份无法区分两个渠道价格。
						if previous.multiplier != multiplier {
							previous.multiplier = 1 // 倍率冲突时沿用未知倍率的默认值。
						}
						if previous.rechargeRate != rechargeRate {
							previous.rechargeRate = config.DefaultUSDToCNYRate // 汇率冲突时按默认汇率折算。
						}
						byMetricsKey[identity] = previous
					} else if !exists {
						byMetricsKey[identity] = keyCostConfig{upstream: upstream, multiplier: multiplier, rechargeRate: rechargeRate}
					}
				}
			}
		}
	}
	return channelCostTable{byMetricsKey: byMetricsKey, global: global}
}

func (t channelCostTable) costUSD(metricsKey, model string, input, output, cacheCreate, cacheRead int64) float64 {
	keyConfig, exists := t.byMetricsKey[metricsKey]
	if !exists {
		keyConfig.multiplier = 1
	}
	if keyConfig.multiplier == 0 {
		return 0
	}
	return keyConfig.multiplier * metrics.CalculateTokenCostUSDWithConfig(model, keyConfig.upstream, t.global, input, output, cacheCreate, cacheRead)
}

// costCNY 按指标身份所属渠道的充值汇率折算人民币，未知身份按默认汇率。
func (t channelCostTable) costCNY(metricsKey string, costUSD float64) float64 {
	if keyConfig, exists := t.byMetricsKey[metricsKey]; exists {
		return costUSD * keyConfig.rechargeRate
	}
	return costUSD * config.DefaultUSDToCNYRate
}
