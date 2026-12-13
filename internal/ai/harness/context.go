package harness

import (
	"context"

	"github.com/Duke1616/etask/internal/ai"
)

// AssemblyStage 表示上下文组装管线中的一个阶段。
// 静态阶段靠前、动态历史靠后，有利于大模型侧的前缀缓存。
type AssemblyStage interface {
	Contribute(ctx context.Context, messages []ai.Message) []ai.Message
}

// StageFunc 将函数适配为 AssemblyStage。
type StageFunc func(ctx context.Context, messages []ai.Message) []ai.Message

// Contribute 执行阶段逻辑。
func (f StageFunc) Contribute(ctx context.Context, messages []ai.Message) []ai.Message {
	return f(ctx, messages)
}

// ContextAssembler 按注册顺序依次运行各个阶段，拼装完整的多轮请求消息。
type ContextAssembler struct {
	stages []AssemblyStage
}

// NewContextAssembler 创建上下文组装管线。
func NewContextAssembler(stages ...AssemblyStage) *ContextAssembler {
	return &ContextAssembler{stages: stages}
}

// Assemble 执行所有组装阶段并返回最终消息列表。
func (a *ContextAssembler) Assemble(ctx context.Context) []ai.Message {
	var messages []ai.Message
	for _, stage := range a.stages {
		if stage == nil {
			continue
		}
		messages = stage.Contribute(ctx, messages)
	}
	return messages
}
