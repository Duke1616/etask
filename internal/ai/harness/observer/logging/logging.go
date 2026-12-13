package logging

import (
	"context"
	"time"

	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/gotomicro/ego/core/elog"
)

const defaultSlowStepThreshold = 2 * time.Second

// Option 配置基于 elog 的观测器行为。
type Option func(*Observer)

// WithSlowThreshold 设置慢调用告警阈值（默认 2 秒）。
func WithSlowThreshold(threshold time.Duration) Option {
	return func(o *Observer) {
		if threshold > 0 {
			o.slowThreshold = threshold
		}
	}
}

// WithBaseFields 为每条观测日志附加固定上下文字段（如 conversation_id、message_id）。
func WithBaseFields(fields ...elog.Field) Option {
	return func(o *Observer) {
		o.baseFields = append(o.baseFields, fields...)
	}
}

// Observer 是基于 elog 的通用观测器，按执行结果与耗时自动分级输出 Debug / Warn 日志。
type Observer struct {
	harness.NoopObserver
	logger        *elog.Component
	slowThreshold time.Duration
	baseFields    []elog.Field
}

// NewObserver 创建通用 elog 日志观测器。
func NewObserver(logger *elog.Component, opts ...Option) *Observer {
	if logger == nil {
		logger = elog.DefaultLogger.With(elog.FieldComponentName("ai.harness"))
	}
	obs := &Observer{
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

func (o *Observer) OnModelEnd(_ context.Context, res harness.ModelStepResult) error {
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

func (o *Observer) OnToolEnd(_ context.Context, res harness.ToolStepResult, tool harness.Tool) error {
	kind := "tool"
	if describer, ok := tool.(harness.StepDescriber); ok {
		if k, _ := describer.DescribeStep(res.Call.Arguments); k != "" {
			kind = k
		}
	}

	errMsg := harness.ExtractToolErrorSummary(res)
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

func (o *Observer) buildFields(extra ...elog.Field) []elog.Field {
	fields := make([]elog.Field, 0, len(o.baseFields)+len(extra))
	fields = append(fields, o.baseFields...)
	fields = append(fields, extra...)
	return fields
}

var _ harness.LoopObserver = (*Observer)(nil)
