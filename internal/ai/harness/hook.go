package harness

import (
	"context"

	"github.com/Duke1616/etask/internal/ai"
)

// Decision 表示执行前钩子的裁决结果。
type Decision struct {
	Allowed bool
	Reason  string
}

// Allow 放行本次工具调用。
func Allow() Decision {
	return Decision{Allowed: true}
}

// Deny 拒绝本次工具调用，并向模型返回拒绝原因。
func Deny(reason string) Decision {
	return Decision{Allowed: false, Reason: reason}
}

// PreExecuteHook 在工具实际执行前进行拦截或校验（如只读模式、权限/配额检查）。
type PreExecuteHook interface {
	BeforeExecute(ctx context.Context, call ai.ToolCall, tool Tool) Decision
}

// HookChain 按注册顺序依次执行钩子，任一钩子拒绝即短路返回。
type HookChain struct {
	hooks []PreExecuteHook
}

// NewHookChain 创建执行前钩子链。
func NewHookChain(hooks ...PreExecuteHook) *HookChain {
	return &HookChain{hooks: hooks}
}

// BeforeExecute 依次询问所有钩子。
func (c *HookChain) BeforeExecute(ctx context.Context, call ai.ToolCall, tool Tool) Decision {
	if c == nil {
		return Allow()
	}
	for _, h := range c.hooks {
		if h == nil {
			continue
		}
		decision := h.BeforeExecute(ctx, call, tool)
		if !decision.Allowed {
			return decision
		}
	}
	return Allow()
}
