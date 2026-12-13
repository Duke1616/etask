package harness

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Duke1616/etask/internal/ai"
)

// WrapProvider 使用观测器装饰 ai.Provider，无侵入地统计每轮模型调用耗时、TTFT 与 Token 消耗。
func WrapProvider(inner ai.Provider, observers ...LoopObserver) ai.Provider {
	obs := NewCompositeObserver(observers...)
	if inner == nil || len(obs.observers) == 0 {
		return inner
	}
	return &observedProvider{
		Provider: inner,
		observer: obs,
	}
}

type observedProvider struct {
	ai.Provider // 匿名内嵌接口，非增强方法（Name/Model）自动透传
	observer    LoopObserver
	round       atomic.Int64
}

func (p *observedProvider) Stream(ctx context.Context, request ai.Request) (ai.Stream, error) {
	step := int(p.round.Add(1))
	model := p.Model()
	if err := p.observer.OnModelStart(ctx, step, model); err != nil {
		return nil, err
	}

	startedAt := time.Now()
	stream, err := p.Provider.Stream(ctx, request)
	if err != nil {
		_ = p.observer.OnModelEnd(ctx, ModelStepResult{
			Step:       step,
			Model:      model,
			DurationMs: time.Since(startedAt).Milliseconds(),
			Err:        err,
		})
		return nil, err
	}
	return &observedStream{
		Stream:    stream,
		ctx:       ctx,
		observer:  p.observer,
		step:      step,
		model:     model,
		startedAt: startedAt,
	}, nil
}

type observedStream struct {
	ai.Stream // 匿名内嵌接口，Current/Err 自动透传
	ctx       context.Context
	observer  LoopObserver
	step      int
	model     string
	startedAt time.Time

	ttftMs    int64
	usage     ai.Usage
	streamErr error
	once      sync.Once
}

func (s *observedStream) Next() bool {
	if s.Stream.Next() {
		ev := s.Current()
		if s.ttftMs == 0 && ((ev.Type == ai.EventTypeTextDelta && ev.Text != "") ||
			(ev.Type == ai.EventTypeReasoningDelta && ev.Reasoning != "")) {
			s.ttftMs = time.Since(s.startedAt).Milliseconds()
		}
		if ev.Type == ai.EventTypeCompleted {
			s.usage = ev.Usage
			s.finish(nil)
		} else if ev.Type == ai.EventTypeFailed {
			s.streamErr = ev.Err
			s.finish(ev.Err)
		}
		return true
	}
	if err := s.Err(); err != nil {
		s.streamErr = err
		s.finish(err)
	} else {
		s.finish(nil)
	}
	return false
}

func (s *observedStream) Close() error {
	s.finish(s.streamErr)
	return s.Stream.Close()
}

func (s *observedStream) finish(err error) {
	s.once.Do(func() {
		_ = s.observer.OnModelEnd(s.ctx, ModelStepResult{
			Step:       s.step,
			Model:      s.model,
			DurationMs: time.Since(s.startedAt).Milliseconds(),
			TTFTMs:     s.ttftMs,
			Usage:      s.usage,
			Err:        err,
		})
	})
}

// WrapTool 使用观测器装饰单个 harness.Tool，无侵入地统计执行耗时与结果状态。
func WrapTool(inner Tool, observers ...LoopObserver) Tool {
	obs := NewCompositeObserver(observers...)
	if inner == nil || len(obs.observers) == 0 {
		return inner
	}
	return &observedTool{
		Tool:     inner,
		observer: obs,
	}
}

// WrapRegistry 返回一个新 ToolRegistry，其中的所有工具均已自动套上观测装饰器。
func WrapRegistry(registry *ToolRegistry, observers ...LoopObserver) *ToolRegistry {
	obs := NewCompositeObserver(observers...)
	if registry == nil || len(obs.observers) == 0 {
		return registry
	}
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	wrapped := NewToolRegistry()
	for _, name := range registry.order {
		wrapped.Register(&observedTool{
			Tool:     registry.tools[name],
			observer: obs,
		})
	}
	return wrapped
}

type observedTool struct {
	Tool     // 匿名内嵌接口，元信息与只读/并发属性自动透传
	observer LoopObserver
	seq      atomic.Int64
}

func (t *observedTool) DescribeStep(arguments string) (string, string) {
	if describer, ok := t.Tool.(StepDescriber); ok {
		return describer.DescribeStep(arguments)
	}
	return "tool", "正在执行工具：" + t.Name()
}

func (t *observedTool) Execute(ctx context.Context, arguments string) (string, error) {
	call := ai.ToolCall{
		ID:        fmt.Sprintf("%s-%d", t.Name(), t.seq.Add(1)),
		Name:      t.Name(),
		Arguments: arguments,
	}
	if err := t.observer.OnToolStart(ctx, call, t.Tool); err != nil {
		return "", ErrFatalTool{Err: err}
	}

	startedAt := time.Now()
	output, err := t.Tool.Execute(ctx, arguments)
	_ = t.observer.OnToolEnd(ctx, ToolStepResult{
		Call:       call,
		Output:     output,
		DurationMs: time.Since(startedAt).Milliseconds(),
		Err:        err,
	}, t.Tool)
	return output, err
}

// WrapHook 使用观测器装饰 PreExecuteHook，当工具被拒绝拦截时自动记录 denied 观测事件。
func WrapHook(inner PreExecuteHook, observers ...LoopObserver) PreExecuteHook {
	obs := NewCompositeObserver(observers...)
	if inner == nil || len(obs.observers) == 0 {
		return inner
	}
	return &observedHook{
		PreExecuteHook: inner,
		observer:       obs,
	}
}

type observedHook struct {
	PreExecuteHook
	observer LoopObserver
}

func (h *observedHook) BeforeExecute(ctx context.Context, call ai.ToolCall, tool Tool) Decision {
	decision := h.PreExecuteHook.BeforeExecute(ctx, call, tool)
	if !decision.Allowed {
		_ = h.observer.OnToolStart(ctx, call, tool)
		_ = h.observer.OnToolEnd(ctx, ToolStepResult{
			Call:   call,
			Output: decision.Reason,
			Denied: true,
		}, tool)
	}
	return decision
}

var (
	_ ai.Provider    = (*observedProvider)(nil)
	_ ai.Stream      = (*observedStream)(nil)
	_ Tool           = (*observedTool)(nil)
	_ StepDescriber  = (*observedTool)(nil)
	_ PreExecuteHook = (*observedHook)(nil)
)
