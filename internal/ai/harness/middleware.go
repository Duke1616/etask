package harness

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Duke1616/etask/internal/ai"
)

// ToolContext 封装单次工具调用的执行上下文（对照经典洋葱模型 Context 设计），
// 允许中间件在不破坏函数签名的前提下读取或调整调用参数与元信息。
type ToolContext struct {
	Call ai.ToolCall
	Tool Tool
}

// ToolHandleFunc 定义工具执行链上的单个处理节点。
type ToolHandleFunc func(ctx context.Context, tc *ToolContext) ToolResult

// ToolMiddleware 定义工具执行的洋葱模型中间件（对照 orm.Middleware）。
// 先注册的中间件在最外层：最先进入，最后退出。
type ToolMiddleware func(next ToolHandleFunc) ToolHandleFunc

// ChainToolMiddlewares 按注册顺序将多个 ToolMiddleware 编织到最终执行节点上。
func ChainToolMiddlewares(final ToolHandleFunc, mws ...ToolMiddleware) ToolHandleFunc {
	wrapped := final
	for _, mw := range slices.Backward(mws) {
		if mw != nil {
			wrapped = mw(wrapped)
		}
	}
	return wrapped
}

// RecoveryMiddleware 捕获工具执行过程中的 Panic 并转为可回填模型的 ToolResult，
// 防止并行批次中单个工具异常崩溃导致整个 AgentLoop 中断。
func RecoveryMiddleware() ToolMiddleware {
	return func(next ToolHandleFunc) ToolHandleFunc {
		return func(ctx context.Context, tc *ToolContext) (res ToolResult) {
			defer func() {
				if r := recover(); r != nil {
					err := fmt.Errorf("panic: %v", r)
					res = ToolResult{
						Call:   tc.Call,
						Output: fmt.Sprintf("工具执行异常：%v", r),
						Err:    err,
					}
				}
			}()
			return next(ctx, tc)
		}
	}
}

// PreExecuteMiddleware 将执行前钩子链（HookChain）适配为标准的洋葱中间件。
func PreExecuteMiddleware(hooks *HookChain) ToolMiddleware {
	return func(next ToolHandleFunc) ToolHandleFunc {
		return func(ctx context.Context, tc *ToolContext) ToolResult {
			if hooks != nil {
				if decision := hooks.BeforeExecute(ctx, tc.Call, tc.Tool); !decision.Allowed {
					return ToolResult{
						Call:   tc.Call,
						Denied: true,
						Output: fmt.Sprintf("操作被拦截：%s", decision.Reason),
					}
				}
			}
			return next(ctx, tc)
		}
	}
}

// ObserverMiddleware 将 LoopObserver 适配为工具执行洋葱中间件，
// 放在最外层时可统一观测正常执行、业务报错、被内层 Hook 拦截（Denied）及 Panic 恢复。
func ObserverMiddleware(observers ...LoopObserver) ToolMiddleware {
	obs := NewCompositeObserver(observers...)
	return func(next ToolHandleFunc) ToolHandleFunc {
		return func(ctx context.Context, tc *ToolContext) ToolResult {
			if len(obs.observers) == 0 {
				return next(ctx, tc)
			}
			if err := obs.OnToolStart(ctx, tc.Call, tc.Tool); err != nil {
				return ToolResult{
					Call:     tc.Call,
					FatalErr: err,
				}
			}

			startedAt := time.Now()
			res := next(ctx, tc)
			err := res.Err
			if err == nil && res.FatalErr != nil {
				err = res.FatalErr
			}
			_ = obs.OnToolEnd(ctx, ToolStepResult{
				Call:       tc.Call,
				Output:     res.Output,
				DurationMs: time.Since(startedAt).Milliseconds(),
				Denied:     res.Denied,
				Err:        err,
			}, tc.Tool)
			return res
		}
	}
}
