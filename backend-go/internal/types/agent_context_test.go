package types

import "testing"

func TestAgentContextRoutingRole(t *testing.T) {
	tests := []struct {
		name string
		ctx  *AgentContext
		want string
	}{
		{name: "nil", ctx: nil, want: ""},
		{name: "unknown", ctx: &AgentContext{}, want: ""},
		{name: "main", ctx: &AgentContext{AgentRole: "main"}, want: "main"},
		{name: "exact subagent", ctx: &AgentContext{AgentRole: "subagent", Confidence: "exact"}, want: "subagent"},
		{name: "heuristic subagent", ctx: &AgentContext{AgentRole: "subagent", Confidence: "heuristic"}, want: "main"},
		{name: "subagent without confidence", ctx: &AgentContext{AgentRole: "subagent"}, want: "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ctx.RoutingRole(); got != tt.want {
				t.Fatalf("RoutingRole() = %q, want %q", got, tt.want)
			}
		})
	}
}
