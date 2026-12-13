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
	FatalErr       error
}

// ToolScheduler 负责按“只读并行、写操作串行”策略调度一批工具调用，
// 并严格按模型原始调用顺序返回结果。
type ToolScheduler struct {
	registry *ToolRegistry
	hooks    *HookChain
}

// NewToolScheduler 创建工具调度器。
func NewToolScheduler(registry *ToolRegistry, hooks *HookChain) *ToolScheduler {
	return &ToolScheduler{
		registry: registry,
		hooks:    hooks,
	}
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

// runOne 执行单个工具调用：未知工具、钩子拒绝及普通业务错误均回填给模型自我修正，
// 仅 ErrFatalTool 与上下文取消会上抛中止控制循环。
func (s *ToolScheduler) runOne(ctx context.Context, call ai.ToolCall) (res ToolResult) {
	res = ToolResult{Call: call}
	tool, ok := s.registry.Find(call.Name)
	if !ok {
		res.Output = fmt.Sprintf("未知工具：%s", call.Name)
		return res
	}
	if decision := s.hooks.BeforeExecute(ctx, call, tool); !decision.Allowed {
		res.Denied = true
		res.Output = fmt.Sprintf("操作被拦截：%s", decision.Reason)
		return res
	}

	defer func() {
		if r := recover(); r != nil {
			res.Output = fmt.Sprintf("工具执行异常：%v", r)
		}
	}()

	output, err := tool.Execute(ctx, call.Arguments)
	if err != nil {
		var fatal ErrFatalTool
		if errors.As(err, &fatal) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			res.FatalErr = err
			return res
		}
		res.Output = fmt.Sprintf("工具执行失败：%s", err.Error())
		return res
	}
	res.Output = output
	res.ReturnDirectly = tool.ReturnDirectly()
	return res
}
