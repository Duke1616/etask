package harness

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/Duke1616/etask/internal/ai"
)

// StepDescriber 是工具可选实现的能力接口（隐式接口），
// 用于向观测器提供人类可读的步骤分类（如 "skill" / "tool"）与中文标题，避免外层硬编码 switch-case。
type StepDescriber interface {
	DescribeStep(arguments string) (kind string, title string)
}

// ResultSummarizer 是工具可选实现的能力接口（隐式接口），
// 用于将工具原始输出提炼成适合前端展示与落库的简短预览，避免外层观测器耦合各工具私有输出结构。
type ResultSummarizer interface {
	SummarizeResult(output string) string
}

// ModelStepResult 表示单轮模型推理的耗时与消耗统计。
type ModelStepResult struct {
	Step       int
	Model      string
	DurationMs int64
	TTFTMs     int64
	Usage      ai.Usage
	Err        error
}

// ToolStepResult 表示单次工具调用的观测结果与耗时。
type ToolStepResult struct {
	Call       ai.ToolCall
	Output     string
	DurationMs int64
	Denied     bool
	Err        error
}

// LoopObserver 定义模型推理与工具执行生命周期的通用观测接口。
// 遵循小接口与组合原则，可用于正交挂载日志、监控指标与业务执行轨迹收集器。
type LoopObserver interface {
	OnModelStart(ctx context.Context, step int, model string) error
	OnModelEnd(ctx context.Context, result ModelStepResult) error
	OnToolStart(ctx context.Context, call ai.ToolCall, tool Tool) error
	OnToolEnd(ctx context.Context, result ToolStepResult, tool Tool) error
}

// NoopObserver 提供 LoopObserver 的空实现，便于扩展方按需内嵌并仅覆写关心的方法。
type NoopObserver struct{}

func (NoopObserver) OnModelStart(context.Context, int, string) error       { return nil }
func (NoopObserver) OnModelEnd(context.Context, ModelStepResult) error     { return nil }
func (NoopObserver) OnToolStart(context.Context, ai.ToolCall, Tool) error  { return nil }
func (NoopObserver) OnToolEnd(context.Context, ToolStepResult, Tool) error { return nil }

// CompositeObserver 按注册顺序组合多个 LoopObserver，实现日志、监控与业务轨迹的正交解耦。
type CompositeObserver struct {
	mu        sync.Mutex
	observers []LoopObserver
}

// NewCompositeObserver 创建并发安全的组合观测器，自动忽略 nil 项。
func NewCompositeObserver(observers ...LoopObserver) *CompositeObserver {
	valid := make([]LoopObserver, 0, len(observers))
	for _, obs := range observers {
		if obs != nil {
			valid = append(valid, obs)
		}
	}
	return &CompositeObserver{observers: valid}
}

func (c *CompositeObserver) OnModelStart(ctx context.Context, step int, model string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, obs := range c.observers {
		if err := obs.OnModelStart(ctx, step, model); err != nil {
			return err
		}
	}
	return nil
}

func (c *CompositeObserver) OnModelEnd(ctx context.Context, result ModelStepResult) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, obs := range c.observers {
		if err := obs.OnModelEnd(ctx, result); err != nil {
			return err
		}
	}
	return nil
}

func (c *CompositeObserver) OnToolStart(ctx context.Context, call ai.ToolCall, tool Tool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, obs := range c.observers {
		if err := obs.OnToolStart(ctx, call, tool); err != nil {
			return err
		}
	}
	return nil
}

func (c *CompositeObserver) OnToolEnd(ctx context.Context, result ToolStepResult, tool Tool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, obs := range c.observers {
		if err := obs.OnToolEnd(ctx, result, tool); err != nil {
			return err
		}
	}
	return nil
}

// ExtractToolErrorSummary 从工具执行结果中提取硬错误或 JSON 软错误摘要，供各观测插件复用。
func ExtractToolErrorSummary(res ToolStepResult) string {
	if res.Err != nil {
		return res.Err.Error()
	}
	var payload struct {
		Error string `json:"error"`
	}
	if strings.HasPrefix(strings.TrimSpace(res.Output), "{") &&
		json.Unmarshal([]byte(res.Output), &payload) == nil && payload.Error != "" {
		return payload.Error
	}
	return ""
}
