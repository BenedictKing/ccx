package common

import (
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/types"
	"github.com/gin-gonic/gin"
)

func TestRequestLogTagMasksSessionAndIncludesRound(t *testing.T) {
	tag := requestLogTag(RequestLogContext{
		SessionID: "c37c2ad4-1119-4eae-b603-db40668a489f",
		Round:     3,
	})

	want := "[session=c37c2ad4***489f round=3]"
	if tag != want {
		t.Fatalf("requestLogTag() = %q, want %q", tag, want)
	}
}

func TestTaggedFormatInsertsAfterComponentTag(t *testing.T) {
	got := taggedFormat("[Messages-Stream] 流式响应完成", "[session=abc round=2]")
	want := "[Messages-Stream] [session=abc round=2] 流式响应完成"
	if got != want {
		t.Fatalf("taggedFormat() = %q, want %q", got, want)
	}
}

// 启发式 subagent 只用于观测：会话上下文按主对话参与亲和与凭证隔离，观测字段保留原始识别结果。
func TestRequestConversationContextUsesRoutingRole(t *testing.T) {
	tests := []struct {
		name string
		ctx  *types.AgentContext
		want string
	}{
		{name: "heuristic subagent", ctx: &types.AgentContext{AgentRole: "subagent", Confidence: "heuristic"}, want: "main"},
		{name: "exact subagent", ctx: &types.AgentContext{AgentRole: "subagent", Confidence: "exact"}, want: "subagent"},
		{name: "main", ctx: &types.AgentContext{AgentRole: "main"}, want: "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			SetRequestLogContextWithAgent(c, "user", 1, tt.ctx)
			_, _, role, ok := RequestConversationContextFromGin(c)
			if !ok || role != tt.want {
				t.Fatalf("role = %q (ok=%v), want %q", role, ok, tt.want)
			}
			observed := AgentContextFromGin(c)
			if observed == nil || observed.AgentRole != tt.ctx.AgentRole || observed.Confidence != tt.ctx.Confidence {
				t.Fatalf("观测上下文被改写: %+v", observed)
			}
		})
	}
}
