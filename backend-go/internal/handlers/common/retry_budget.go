package common

import (
	"context"
	"fmt"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

const retryBudgetContextKey = "ccxRetryBudget"

type RetryBudget struct {
	remaining int
	deadline  time.Time
}

func NewRetryBudget(policy config.ModelFallbackPolicy) *RetryBudget {
	attempts, seconds := policy.MaxAttempts, policy.MaxWaitSeconds
	if attempts <= 0 || attempts > 30 {
		attempts = 6
	}
	if seconds <= 0 || seconds > 300 {
		seconds = 90
	}
	return &RetryBudget{remaining: attempts, deadline: time.Now().Add(time.Duration(seconds) * time.Second)}
}

func (b *RetryBudget) AttemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if b == nil {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, b.deadline)
}

func requestRetryBudget(c *gin.Context) *RetryBudget {
	v, _ := c.Get(retryBudgetContextKey)
	b, _ := v.(*RetryBudget)
	return b
}
func (b *RetryBudget) Consume() error {
	if b == nil {
		return nil
	}
	if b.remaining <= 0 {
		return fmt.Errorf("已达到本次请求的最大上游尝试次数")
	}
	if !time.Now().Before(b.deadline) {
		return fmt.Errorf("本次请求的重试窗口已结束")
	}
	b.remaining--
	return nil
}

func exactTargetFilter(target string, previous scheduler.CandidateFilterFunc) scheduler.CandidateFilterFunc {
	return func(channels []scheduler.ChannelInfo, getUpstream func(scheduler.ChannelInfo) *config.UpstreamConfig, available func(scheduler.ChannelInfo, *config.UpstreamConfig) bool) ([]scheduler.ChannelInfo, error) {
		if previous != nil {
			var err error
			channels, err = previous(channels, getUpstream, available)
			if err != nil {
				return nil, err
			}
		}
		out := make([]scheduler.ChannelInfo, 0, len(channels))
		for _, channel := range channels {
			upstream := getUpstream(channel)
			if upstream == nil {
				continue
			}
			if config.RedirectModel(target, upstream) == target {
				out = append(out, channel)
			}
		}
		return out, nil
	}
}
