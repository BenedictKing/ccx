package handlers

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/gin-gonic/gin"
)

// ============== 取消与重测 ==============

// CancelCapabilityTestJob 取消正在进行的能力测试
func CancelCapabilityTestJob(cfgManager *config.ConfigManager, channelKind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := parseCapabilityChannelID(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		jobID := c.Param("jobId")
		job, ok := capabilityJobs.get(jobID)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "Capability test job not found"})
			return
		}

		channel, chErr := getCapabilityTestChannel(cfgManager, channelKind, id)
		if chErr != nil {
			if !capabilityJobMatchesChannel(job, nil, channelKind, id) {
				c.JSON(http.StatusNotFound, gin.H{"error": "Capability test job not found"})
				return
			}
		} else if !capabilityJobMatchesChannel(job, channel, channelKind, id) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Capability test job not found"})
			return
		}

		if !capabilityJobs.cancel(jobID, func(job *CapabilityTestJob) {
			job.Status = CapabilityJobStatusCancelled
			job.Lifecycle = CapabilityLifecycleCancelled
			job.Outcome = CapabilityOutcomeCancelled
			job.FinishedAt = time.Now().Format(time.RFC3339Nano)
			for i := range job.Tests {
				for j := range job.Tests[i].ModelResults {
					switch job.Tests[i].ModelResults[j].Status {
					case CapabilityModelStatusQueued:
						job.Tests[i].ModelResults[j].Status = CapabilityModelStatusSkipped
						job.Tests[i].ModelResults[j].Lifecycle = CapabilityLifecycleDone
						job.Tests[i].ModelResults[j].Outcome = CapabilityOutcomeUnknown
						reason := "not_run"
						job.Tests[i].ModelResults[j].Reason = &reason
					case CapabilityModelStatusRunning:
						job.Tests[i].ModelResults[j].Status = CapabilityModelStatusSkipped
						job.Tests[i].ModelResults[j].Lifecycle = CapabilityLifecycleCancelled
						job.Tests[i].ModelResults[j].Outcome = CapabilityOutcomeCancelled
						reason := "cancelled"
						job.Tests[i].ModelResults[j].Reason = &reason
						job.Tests[i].ModelResults[j].Error = &reason
					}
				}
				job.Tests[i].Lifecycle = CapabilityLifecycleCancelled
				job.Tests[i].Outcome = CapabilityOutcomeCancelled
				job.Tests[i].Status = deriveCapabilityProtocolStatus(job.Tests[i].Lifecycle, job.Tests[i].Outcome)
				reason := "cancelled"
				job.Tests[i].Reason = &reason
			}
		}) {
			c.JSON(http.StatusConflict, gin.H{"error": "Job is not running"})
			return
		}

		log.Printf("[CapabilityTest-Cancel] 能力测试任务 %s 已取消", jobID)
		c.JSON(http.StatusOK, gin.H{"status": "cancelled"})
	}
}

// RetryCapabilityTestModel 重测单个模型
func RetryCapabilityTestModel(cfgManager *config.ConfigManager, channelLogStore *metrics.ChannelLogStore, channelKind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := parseCapabilityChannelID(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		jobID := c.Param("jobId")
		job, ok := capabilityJobs.get(jobID)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "Capability test job not found"})
			return
		}

		channel, chErr := getCapabilityTestChannel(cfgManager, channelKind, id)
		if chErr != nil || !capabilityJobMatchesChannel(job, channel, channelKind, id) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Capability test job not found"})
			return
		}

		var req struct {
			Protocol string `json:"protocol"`
			Model    string `json:"model"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || req.Protocol == "" || req.Model == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "protocol and model are required"})
			return
		}

		timeout := 30 * time.Second
		if job.TimeoutMilliseconds > 0 {
			timeout = time.Duration(job.TimeoutMilliseconds) * time.Millisecond
		}
		claim := func(current *CapabilityTestJob) (int, string) {
			return claimCapabilityModelRetry(current, channel, req.Protocol, req.Model)
		}
		if status, message := capabilityJobs.start(jobID, claim, func(retryCtx context.Context) {
			apiKey := ""
			if len(channel.APIKeys) > 0 {
				apiKey = channel.APIKeys[0]
			} else if len(channel.DisabledAPIKeys) > 0 {
				apiKey = channel.DisabledAPIKeys[0].Key
			}

			baseURL := ""
			if len(channel.GetAllBaseURLs()) > 0 {
				baseURL = channel.GetAllBaseURLs()[0]
			}
			identityKey := metrics.GenerateMetricsIdentityKey(baseURL, apiKey, channel.ServiceType)
			retryRPM := job.EffectiveRPM
			if retryRPM <= 0 {
				retryRPM = defaultCapabilityTestRPM
			}
			if retryRPM > 60 {
				retryRPM = 60
			}
			interval := time.Minute / time.Duration(retryRPM)

			if err := GetCapabilityTestDispatcher(identityKey).AcquirePrioritySendSlot(retryCtx, interval); err != nil {
				log.Printf("[CapabilityTest-Retry] 获取优先发送槽位失败: job=%s, protocol=%s, model=%s, err=%v",
					jobID, req.Protocol, req.Model, err)
				capabilityJobs.update(jobID, func(j *CapabilityTestJob) {
					errMsg := fmt.Sprintf("retry_queue_cancelled: %v", err)
					updateCapabilityRetryModelResult(j, channel, req.Protocol, req.Model, CapabilityModelStatusFailed, ModelTestResult{
						Model:    req.Model,
						Error:    &errMsg,
						TestedAt: time.Now().Format(time.RFC3339Nano),
					})
				})
				return
			}

			modelResult := executeRetryModelTest(retryCtx, channel, req.Protocol, req.Model, timeout, jobID, cfgManager, id, channelKind, apiKey, channelLogStore, job.ReasoningEffort)

			// 更新协议测试时间戳；协议/任务整体状态由统一重算逻辑维护
			capabilityJobs.update(jobID, func(j *CapabilityTestJob) {
				for i := range j.Tests {
					if j.Tests[i].Protocol != req.Protocol {
						continue
					}
					j.Tests[i].TestedAt = time.Now().Format(time.RFC3339Nano)
					break
				}
			})

			log.Printf("[CapabilityTest-Retry] 单模型重测完成: job=%s, protocol=%s, model=%s, success=%v",
				jobID, req.Protocol, req.Model, modelResult.Success)
		}); status != http.StatusOK {
			c.JSON(status, gin.H{"error": message})
			return
		}

		c.JSON(http.StatusOK, gin.H{"status": "accepted"})
	}
}

func claimCapabilityModelRetry(job *CapabilityTestJob, channel *config.UpstreamConfig, protocol, model string) (int, string) {
	if job.Lifecycle == CapabilityLifecyclePending || job.Lifecycle == CapabilityLifecycleActive ||
		job.Status == CapabilityJobStatusQueued || job.Status == CapabilityJobStatusRunning {
		return http.StatusConflict, "Capability test job is still running"
	}
	for i := range job.Tests {
		test := &job.Tests[i]
		if test.Protocol != protocol {
			continue
		}
		target := -1
		for j, result := range test.ModelResults {
			if result.Model != model {
				continue
			}
			target = j
			if result.Status != CapabilityModelStatusFailed && result.Status != CapabilityModelStatusSkipped &&
				result.Status != CapabilityModelStatusIdle && result.Outcome != CapabilityOutcomeCancelled &&
				result.Lifecycle != CapabilityLifecycleCancelled {
				return http.StatusConflict, "Model is not retryable"
			}
			break
		}
		isVirtual := strings.Contains(protocol, "->")
		if target < 0 {
			if !isVirtual {
				break
			}
			// 新出现在虚拟协议快照中的探测模型可以单独测试。
			test.ModelResults = append(test.ModelResults, CapabilityModelJobResult{Model: model})
			target = len(test.ModelResults) - 1
		}
		if isVirtual {
			// 虚拟协议按实际模型分组回写结果，须先记录当前映射，否则本条目匹配不到分组而停留在空状态。
			test.ModelResults[target].ActualModel = config.RedirectModel(model, channel)
		}
		test.Lifecycle = CapabilityLifecycleActive
		test.Outcome = CapabilityOutcomeUnknown
		test.Status = CapabilityProtocolStatusRunning
		test.Reason = nil
		test.Error = nil
		updateCapabilityRetryModelResult(job, channel, protocol, model, CapabilityModelStatusRunning, ModelTestResult{
			Model: model, StartedAt: time.Now().Format(time.RFC3339Nano),
		})
		job.Lifecycle = CapabilityLifecycleActive
		job.Outcome = CapabilityOutcomeUnknown
		job.Status = CapabilityJobStatusRunning
		job.FinishedAt = ""
		return http.StatusOK, ""
	}
	return http.StatusNotFound, "Model not found in job"
}

func executeRetryModelTest(ctx context.Context, channel *config.UpstreamConfig, protocol, model string, timeout time.Duration, jobID string, cfgManager *config.ConfigManager, channelID int, channelKind, apiKey string, channelLogStore *metrics.ChannelLogStore, reasoningEffort string) ModelTestResult {
	if !strings.Contains(protocol, "->") {
		return executeModelTestWithReasoningEffort(ctx, channel, protocol, model, timeout, jobID, cfgManager, channelID, channelKind, apiKey, channelLogStore, reasoningEffort)
	}

	parts := strings.SplitN(protocol, "->", 2)
	if len(parts) != 2 || parts[1] == "" {
		errMsg := fmt.Sprintf("invalid_virtual_protocol: %s", protocol)
		result := ModelTestResult{
			Model:    model,
			Error:    &errMsg,
			TestedAt: time.Now().Format(time.RFC3339Nano),
		}
		capabilityJobs.update(jobID, func(job *CapabilityTestJob) {
			updateCapabilityJobModelResult(job, protocol, model, CapabilityModelStatusFailed, result)
		})
		return result
	}

	actualModel := config.RedirectModel(model, channel)
	redirectResult := executeRedirectModelTest(ctx, channel, parts[1], model, actualModel, timeout, jobID, cfgManager, channelID, apiKey, channelLogStore)
	modelStatus := CapabilityModelStatusFailed
	if redirectResult.Success {
		modelStatus = CapabilityModelStatusSuccess
	}
	result := ModelTestResult{
		Model:              model,
		ActualModel:        redirectResult.ActualModel,
		Success:            redirectResult.Success,
		Latency:            redirectResult.Latency,
		StreamingSupported: redirectResult.StreamingSupported,
		Error:              redirectResult.Error,
		StartedAt:          redirectResult.StartedAt,
		TestedAt:           redirectResult.TestedAt,
	}
	capabilityJobs.update(jobID, func(job *CapabilityTestJob) {
		updateCapabilityRetryModelResult(job, channel, protocol, model, modelStatus, result)
	})
	return result
}

func updateCapabilityRetryModelResult(job *CapabilityTestJob, channel *config.UpstreamConfig, protocol, model string, status CapabilityModelStatus, result ModelTestResult) {
	if channel != nil && strings.Contains(protocol, "->") {
		actualModel := result.ActualModel
		if actualModel == "" {
			actualModel = config.RedirectModel(model, channel)
		}
		groupResult := result
		groupResult.ActualModel = actualModel
		if updateCapabilityJobModelResultsByActualModel(job, protocol, actualModel, status, groupResult) > 0 {
			return
		}
	}

	updateCapabilityJobModelResult(job, protocol, model, status, result)
}
