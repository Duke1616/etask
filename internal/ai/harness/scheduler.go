package harness

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Duke1616/etask/internal/ai"
)

// ErrFatalTool 包装表示不可恢复的系统级错误，调度器遇到后会中止整个 AgentLoop。
type ErrFatalTool struct {
	Err error
}

func (e ErrFatalTool) Error() string { return e.Err.Error() }
func (e ErrFatalTool) Unwrap() error { return e.Err }

// ToolResult 表示单个工具调用的执行结果。
type ToolResult struct {
	Call           ai.ToolCall
	Output         string
	Denied         bool
	Cancelled      bool
	ReturnDirectly bool
	Err            error
	FatalErr       error
}

// SchedulerOption 配置 ToolScheduler 的扩展选项。
type SchedulerOption func(*ToolScheduler)

// WithSchedulerMiddlewares 为工具调度器挂载外层洋葱中间件（位于 Hook 校验与 Panic 恢复外层）。
func WithSchedulerMiddlewares(mws ...ToolMiddleware) SchedulerOption {
	return func(s *ToolScheduler) {
		for _, mw := range mws {
			if mw != nil {
				s.middlewares = append(s.middlewares, mw)
			}
		}
	}
}

// ToolScheduler 负责按“只读并行、写操作串行”策略调度一批工具调用，
// 并严格按模型原始调用顺序返回结果。
type ToolScheduler struct {
	registry    *ToolRegistry
	hooks       *HookChain
	middlewares []ToolMiddleware
	pipeline    ToolHandleFunc
}

// NewToolScheduler 创建工具调度器。
func NewToolScheduler(registry *ToolRegistry, hooks *HookChain, opts ...SchedulerOption) *ToolScheduler {
	s := &ToolScheduler{
		registry: registry,
		hooks:    hooks,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	chain := make([]ToolMiddleware, 0, len(s.middlewares)+2)
	chain = append(chain, s.middlewares...)
	chain = append(chain, RecoveryMiddleware(), PreExecuteMiddleware(hooks))
	s.pipeline = ChainToolMiddlewares(executeToolFinal, chain...)
	return s
}

// Execute 执行一轮工具调用，保证结果切片与 calls 一一对应且顺序一致。
func (s *ToolScheduler) Execute(ctx context.Context, calls []ai.ToolCall) []ToolResult {
	results := make([]ToolResult, len(calls))
	i := 0
	for i < len(calls) {
		if ctx.Err() != nil {
			break
		}
		if s.isConcurrencySafe(calls[i].Name) {
			// 将连续的只读工具攒成一批并发执行，遇到写操作前等待整批完成，兼顾吞吐与写顺序确定性。
			j := i
			for j < len(calls) && s.isConcurrencySafe(calls[j].Name) {
				j++
			}
			var wg sync.WaitGroup
			for k := i; k < j; k++ {
				idx := k
				wg.Add(1)
				go func() {
					defer wg.Done()
					results[idx] = s.runOne(ctx, calls[idx])
				}()
			}
			wg.Wait()
			i = j
		} else {
			results[i] = s.runOne(ctx, calls[i])
			i++
		}
		// 若本批中有致命系统错误，停止后续派发，剩余调用标记为已取消。
		hasFatal := false
		for k := 0; k < i; k++ {
			if results[k].FatalErr != nil {
				hasFatal = true
				break
			}
		}
		if hasFatal {
			break
		}
	}

	// 即使中途被取消，也必须为剩余 tool_call 补齐对应的取消结果；
	// 否则历史记录会出现悬空的 tool_calls，导致下一轮请求触发模型协议校验失败。
	for k := range results {
		if results[k].Call.ID == "" && results[k].Call.Name == "" {
			results[k] = ToolResult{
				Call:      calls[k],
				Output:    "操作已取消，工具未执行。",
				Cancelled: true,
			}
		}
	}
	return results
}

func (s *ToolScheduler) isConcurrencySafe(name string) bool {
	t, ok := s.registry.Find(name)
	return ok && t.IsConcurrencySafe()
}

// runOne 执行单个工具调用：未知工具直接回填给模型自我修正，其余均通过中间件链执行。
func (s *ToolScheduler) runOne(ctx context.Context, call ai.ToolCall) ToolResult {
	tool, ok := s.registry.Find(call.Name)
	if !ok {
		return ToolResult{
			Call:   call,
			Output: fmt.Sprintf("未知工具：%s", call.Name),
			Err:    fmt.Errorf("unknown tool: %s", call.Name),
		}
	}
	return s.pipeline(ctx, &ToolContext{
		Call: call,
		Tool: tool,
	})
}

func executeToolFinal(ctx context.Context, tc *ToolContext) ToolResult {
	res := ToolResult{Call: tc.Call}
	output, err := tc.Tool.Execute(ctx, tc.Call.Arguments)
	if err != nil {
		res.Err = err
		var fatal ErrFatalTool
		if errors.As(err, &fatal) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			res.FatalErr = err
			return res
		}
		res.Output = fmt.Sprintf("工具执行失败：%s", err.Error())
		return res
	}
	res.Output = output
	res.ReturnDirectly = tc.Tool.ReturnDirectly()
	return res
}
