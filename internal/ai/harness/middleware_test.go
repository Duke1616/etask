package harness

import (
	"context"
	"testing"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type panicTool struct{}

func (panicTool) Name() string               { return "panic_tool" }
func (panicTool) Description() string        { return "panic" }
func (panicTool) Parameters() map[string]any { return nil }
func (panicTool) IsReadOnly() bool           { return true }
func (panicTool) IsConcurrencySafe() bool    { return false }
func (panicTool) ReturnDirectly() bool       { return false }
func (panicTool) Execute(context.Context, string) (string, error) {
	panic("boom")
}

type recordObserver struct {
	NoopObserver
	starts []ai.ToolCall
	ends   []ToolStepResult
}

func (r *recordObserver) OnToolStart(_ context.Context, call ai.ToolCall, _ Tool) error {
	r.starts = append(r.starts, call)
	return nil
}

func (r *recordObserver) OnToolEnd(_ context.Context, res ToolStepResult, _ Tool) error {
	r.ends = append(r.ends, res)
	return nil
}

func TestToolMiddlewareOnionOrderAndPanicRecovery(t *testing.T) {
	var order []string
	mw1 := func(next ToolHandleFunc) ToolHandleFunc {
		return func(ctx context.Context, tc *ToolContext) ToolResult {
			order = append(order, "mw1:before")
			res := next(ctx, tc)
			order = append(order, "mw1:after")
			return res
		}
	}
	mw2 := func(next ToolHandleFunc) ToolHandleFunc {
		return func(ctx context.Context, tc *ToolContext) ToolResult {
			order = append(order, "mw2:before")
			res := next(ctx, tc)
			order = append(order, "mw2:after")
			return res
		}
	}

	obs := &recordObserver{}
	registry := NewToolRegistry(panicTool{})
	scheduler := NewToolScheduler(registry, nil,
		WithSchedulerMiddlewares(ObserverMiddleware(obs), mw1, mw2))

	results := scheduler.Execute(context.Background(), []ai.ToolCall{
		{ID: "call_panic_1", Name: "panic_tool", Arguments: `{}`},
	})
	require.Len(t, results, 1)
	assert.Contains(t, results[0].Output, "boom")
	assert.Equal(t, []string{"mw1:before", "mw2:before", "mw2:after", "mw1:after"}, order)

	// 验证最外层 ObserverMiddleware 捕获了 Panic 与原始 call_id
	require.Len(t, obs.starts, 1)
	require.Len(t, obs.ends, 1)
	assert.Equal(t, "call_panic_1", obs.ends[0].Call.ID)
	assert.ErrorContains(t, obs.ends[0].Err, "panic: boom")
}

func TestWithCustomCompactor(t *testing.T) {
	called := false
	custom := CompactorFunc(func(_ context.Context, msgs []ai.Message) []ai.Message {
		called = true
		return msgs
	})
	loop := NewAgentLoop(nil, nil, NewToolRegistry(), nil, LoopConfig{ContextTokenLimit: 100}, WithCompactor(custom))
	assert.NotNil(t, loop.compactor)
	_ = loop.compactor.Compact(context.Background(), nil)
	assert.True(t, called)
}
