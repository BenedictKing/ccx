package config

import (
	"maps"
	"testing"
)

func TestWithAutoReviewMapping(t *testing.T) {
	const requestModel = "claude-sonnet-5"
	for _, tc := range []struct {
		name           string
		modelMapping   map[string]string
		reasoning      map[string]string
		wantModel      string
		wantEffort     string
		wantRedirected bool
		wantSame       bool
	}{
		{
			name:         "模型与强度都使用专用条目",
			modelMapping: map[string]string{"sonnet": "big", AutoReviewSourceModel: "small"},
			reasoning:    map[string]string{"sonnet": "max", AutoReviewSourceModel: "low"},
			wantModel:    "small", wantEffort: "low", wantRedirected: true,
		},
		{
			name:         "只配置模型时强度沿用请求模型规则",
			modelMapping: map[string]string{"sonnet": "big", AutoReviewSourceModel: "small"},
			reasoning:    map[string]string{"sonnet": "max"},
			wantModel:    "small", wantEffort: "max", wantRedirected: true,
		},
		{
			name:         "只配置强度时模型沿用请求模型规则",
			modelMapping: map[string]string{"sonnet": "big"},
			reasoning:    map[string]string{"sonnet": "max", AutoReviewSourceModel: "none"},
			wantModel:    "big", wantEffort: "none",
		},
		{
			name:         "优先于请求模型的精确映射",
			modelMapping: map[string]string{requestModel: "exact", AutoReviewSourceModel: "small"},
			wantModel:    "small", wantRedirected: true,
		},
		{
			name:         "未配置专用条目时原样返回",
			modelMapping: map[string]string{"sonnet": "big"},
			reasoning:    map[string]string{"sonnet": "max"},
			wantModel:    "big", wantEffort: "max", wantSame: true,
		},
		{name: "渠道没有任何映射", wantModel: requestModel, wantSame: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := &UpstreamConfig{ServiceType: "claude", ModelMapping: maps.Clone(tc.modelMapping), ReasoningMapping: maps.Clone(tc.reasoning)}
			mapped, redirected := upstream.WithAutoReviewMapping(requestModel)

			if redirected != tc.wantRedirected {
				t.Fatalf("redirected=%v，期望 %v", redirected, tc.wantRedirected)
			}
			if (mapped == upstream) != tc.wantSame {
				t.Fatalf("返回原渠道=%v，期望 %v", mapped == upstream, tc.wantSame)
			}
			if got := RedirectModel(requestModel, mapped); got != tc.wantModel {
				t.Fatalf("实际模型=%q，期望 %q", got, tc.wantModel)
			}
			if got := ResolveReasoningEffort(requestModel, mapped); got != tc.wantEffort {
				t.Fatalf("思考强度=%q，期望 %q", got, tc.wantEffort)
			}
			if !maps.Equal(upstream.ModelMapping, tc.modelMapping) || !maps.Equal(upstream.ReasoningMapping, tc.reasoning) {
				t.Fatalf("原渠道被改写: %v %v", upstream.ModelMapping, upstream.ReasoningMapping)
			}
		})
	}

	var missing *UpstreamConfig
	if mapped, redirected := missing.WithAutoReviewMapping(requestModel); mapped != nil || redirected {
		t.Fatal("空渠道应原样返回")
	}
}
