package harness

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/gotomicro/ego/core/elog"
)

const defaultSlowStepThreshold = 2 * time.Second

// StepDescriber 是工具可选实现的能力接口（隐式接口），
// 用于向观测器提供人类可读的步骤分类（如 "skill" / "tool"）与中文标题，避免外层硬编码 switch-case。
type StepDescriber interface {
	DescribeStep(arguments string) (kind string, title string)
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

func (NoopObserver) OnModelStart(context.Context, int, string) error         { return nil }
func (NoopObserver) OnModelEnd(context.Context, ModelStepResult) error       { return nil }
func (NoopObserver) OnToolStart(context.Context, ai.ToolCall, Tool) error    { return nil }
func (NoopObserver) OnToolEnd(context.Context, ToolStepResult, Tool) error   { return nil }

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

// LoggingOption 配置通用 elog 观测器行为。
type LoggingOption func(*LoggingObserver)

// WithSlowThreshold 设置慢调用告警阈值（默认 2 秒）。
func WithSlowThreshold(threshold time.Duration) LoggingOption {
	return func(o *LoggingObserver) {
		if threshold > 0 {
			o.slowThreshold = threshold
		}
	}
}

// WithBaseFields 为每条观测日志附加固定上下文字段（如 conversation_id、message_id）。
func WithBaseFields(fields ...elog.Field) LoggingOption {
	return func(o *LoggingObserver) {
		o.baseFields = append(o.baseFields, fields...)
	}
}

// LoggingObserver 是基于 elog 的通用观测器，按执行结果与耗时自动分级输出 Debug / Warn 日志。
type LoggingObserver struct {
	NoopObserver
	logger        *elog.Component
	slowThreshold time.Duration
	baseFields    []elog.Field
}

// NewLoggingObserver 创建通用日志观测器。
func NewLoggingObserver(logger *elog.Component, opts ...LoggingOption) *LoggingObserver {
	if logger == nil {
		logger = elog.DefaultLogger.With(elog.FieldComponentName("ai.harness"))
	}
	obs := &LoggingObserver{
		logger:        logger,
		slowThreshold: defaultSlowStepThreshold,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(obs)
		}
	}
	return obs
}

func (o *LoggingObserver) OnModelEnd(_ context.Context, res ModelStepResult) error {
	fields := o.buildFields(
		elog.String("kind", "thinking"),
		elog.Int("step", res.Step),
		elog.String("model", res.Model),
		elog.Int64("duration_ms", res.DurationMs),
		elog.Int64("ttft_ms", res.TTFTMs),
		elog.Int64("input_tokens", res.Usage.InputTokens),
		elog.Int64("output_tokens", res.Usage.OutputTokens),
	)
	switch {
	case res.Err != nil:
		o.logger.Warn("AI 模型推理异常", append(fields, elog.FieldErr(res.Err))...)
	case res.DurationMs >= o.slowThreshold.Milliseconds():
		o.logger.Warn("AI 模型推理耗时较长", fields...)
	default:
		o.logger.Debug("AI 模型推理完成", fields...)
	}
	return nil
}

func (o *LoggingObserver) OnToolEnd(_ context.Context, res ToolStepResult, tool Tool) error {
	kind := "tool"
	if describer, ok := tool.(StepDescriber); ok {
		if k, _ := describer.DescribeStep(res.Call.Arguments); k != "" {
			kind = k
		}
	}

	errMsg := extractToolErrorSummary(res)
	status := "completed"
	switch {
	case res.Denied:
		status = "denied"
	case errMsg != "":
		status = "failed"
	}

	fields := o.buildFields(
		elog.String("kind", kind),
		elog.String("tool", res.Call.Name),
		elog.String("call_id", res.Call.ID),
		elog.String("status", status),
		elog.Int64("duration_ms", res.DurationMs),
	)

	switch {
	case status != "completed":
		if res.Err != nil {
			fields = append(fields, elog.FieldErr(res.Err))
		}
		if errMsg != "" {
			fields = append(fields, elog.String("reason", errMsg))
		}
		o.logger.Warn("AI 工具执行异常", fields...)
	case res.DurationMs >= o.slowThreshold.Milliseconds():
		o.logger.Warn("AI 工具执行耗时较长", fields...)
	default:
		o.logger.Debug("AI 工具执行完成", fields...)
	}
	return nil
}

func (o *LoggingObserver) buildFields(extra ...elog.Field) []elog.Field {
	fields := make([]elog.Field, 0, len(o.baseFields)+len(extra))
	fields = append(fields, o.baseFields...)
	fields = append(fields, extra...)
	return fields
}

func extractToolErrorSummary(res ToolStepResult) string {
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
