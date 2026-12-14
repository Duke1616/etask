package harness

import (
	"context"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/ai"
)

const (
	defaultMaxSteps = 12
)

// LoopConfig 配置单次 AgentLoop 的运行边界。
type LoopConfig struct {
	MaxSteps           int
	ContextTokenLimit  int
	MaxToolResultChars int
	EnableAutoCompact  bool
	UserKey            string
}

// Callbacks 接收 AgentLoop 执行过程中的实时文本与推理流式输出。
type Callbacks struct {
	OnTextDelta      func(delta string) error
	OnReasoningDelta func(delta string) error
}

// LoopOption 配置 AgentLoop 的扩展能力（如工具执行中间件）。
type LoopOption func(*AgentLoop)

// WithToolMiddlewares 为 AgentLoop 的工具调度器挂载洋葱模型中间件。
func WithToolMiddlewares(mws ...ToolMiddleware) LoopOption {
	return func(l *AgentLoop) {
		l.toolMiddlewares = append(l.toolMiddlewares, mws...)
	}
}

// WithCompactor 为 AgentLoop 指定自定义上下文压缩策略。
func WithCompactor(c Compactor) LoopOption {
	return func(l *AgentLoop) {
		l.compactor = c
	}
}

// SessionState 保存单次任务循环中的可变会话消息（供 ContextAssembler 与循环共享）。
type SessionState struct {
	Messages []ai.Message
}

// AppendAssistant 追加助手消息。
func (s *SessionState) AppendAssistant(msg ai.Message) {
	s.Messages = append(s.Messages, msg)
}

// AppendToolResult 追加工具观察结果。
func (s *SessionState) AppendToolResult(call ai.ToolCall, content string) {
	s.Messages = append(s.Messages, ai.Message{
		Role:       ai.RoleTool,
		ToolCallID: call.ID,
		ToolName:   call.Name,
		Content:    content,
	})
}

// LoopResult 表示一次 AgentLoop 收敛后的最终输出与累计 Token 消耗。
type LoopResult struct {
	Text  string
	Usage ai.Usage
}

// AgentLoop 驱动“模型决策 — 工具执行 — 观察回填”控制循环。
type AgentLoop struct {
	provider        ai.Provider
	assembler       *ContextAssembler
	registry        *ToolRegistry
	scheduler       *ToolScheduler
	compactor       Compactor
	toolMiddlewares []ToolMiddleware
	config          LoopConfig
}

// NewAgentLoop 创建控制循环实例。
func NewAgentLoop(provider ai.Provider, assembler *ContextAssembler, registry *ToolRegistry,
	hooks *HookChain, config LoopConfig, opts ...LoopOption) *AgentLoop {
	if config.MaxSteps <= 0 {
		config.MaxSteps = defaultMaxSteps
	}
	if config.MaxToolResultChars <= 0 {
		config.MaxToolResultChars = defaultMaxToolResultChars
	}
	loop := &AgentLoop{
		provider:  provider,
		assembler: assembler,
		registry:  registry,
		config:    config,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(loop)
		}
	}
	if loop.compactor == nil && config.ContextTokenLimit > 0 {
		loop.compactor = NewDefaultCompactor(CompactOptions{
			TokenLimit:        config.ContextTokenLimit,
			EnableAutoCompact: config.EnableAutoCompact,
			Provider:          provider,
		})
	}
	loop.scheduler = NewToolScheduler(registry, hooks, WithSchedulerMiddlewares(loop.toolMiddlewares...))
	return loop
}

// Run 执行控制循环直到模型给出最终答复、触发 ReturnDirectly 工具或达到步数/取消边界。
func (l *AgentLoop) Run(ctx context.Context, session *SessionState, cb Callbacks) (LoopResult, error) {
	if l.provider == nil {
		return LoopResult{}, fmt.Errorf("AI provider is required")
	}
	if session == nil {
		session = &SessionState{}
	}

	var totalUsage ai.Usage
	toolDefs := l.registry.Definitions()

	for step := 0; step < l.config.MaxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return LoopResult{Usage: totalUsage}, err
		}

		// 1) 组装上下文并按“便宜 → 昂贵、链式短路”投影到模型窗口。
		messages := l.prepareMessages(ctx)
		stepTools := toolDefs
		if l.config.MaxSteps > 1 && step == l.config.MaxSteps-1 {
			// 最后一轮禁止继续调用工具，引导模型基于已收集的信息给出完整结论，避免直接触顶报错。
			stepTools = nil
			messages = append(messages, ai.Message{
				Role:    ai.RoleSystem,
				Content: "已到达本轮最大工具调用步数限制，请停止调用任何工具，直接基于目前已知信息向用户给出完整、清晰的总结与结论。",
			})
		}

		// 2) 流式请求模型，实时透传文本与推理增量。
		assistantMsg, stepUsage, err := l.streamOneStep(ctx, messages, stepTools, cb)
		totalUsage.InputTokens += stepUsage.InputTokens
		totalUsage.OutputTokens += stepUsage.OutputTokens
		if err != nil {
			return LoopResult{Usage: totalUsage}, err
		}
		session.AppendAssistant(assistantMsg)

		// 3) 若无工具调用，说明已收敛为最终答复。
		if len(assistantMsg.ToolCalls) == 0 {
			if strings.TrimSpace(assistantMsg.Content) == "" {
				return LoopResult{Usage: totalUsage}, fmt.Errorf("agent returned an empty response")
			}
			return LoopResult{
				Text:  assistantMsg.Content,
				Usage: totalUsage,
			}, nil
		}

		// 4) 调度执行工具调用。
		results := l.scheduler.Execute(ctx, assistantMsg.ToolCalls)
		var directOutput string
		returnDirectly := false
		for _, res := range results {
			if res.FatalErr != nil {
				return LoopResult{Usage: totalUsage}, res.FatalErr
			}
			bounded := TruncateToolResult(res.Output, l.config.MaxToolResultChars)
			session.AppendToolResult(res.Call, bounded)

			if res.ReturnDirectly && !res.Denied && !res.Cancelled {
				returnDirectly = true
				directOutput = res.Output
			}
		}

		if err := ctx.Err(); err != nil {
			return LoopResult{Usage: totalUsage}, err
		}
		if returnDirectly {
			if cb.OnTextDelta != nil && strings.TrimSpace(directOutput) != "" {
				if err := cb.OnTextDelta(directOutput); err != nil {
					return LoopResult{Usage: totalUsage}, err
				}
			}
			return LoopResult{
				Text:  directOutput,
				Usage: totalUsage,
			}, nil
		}
	}

	return LoopResult{Usage: totalUsage}, fmt.Errorf("agent exceeded max steps (%d)", l.config.MaxSteps)
}

func (l *AgentLoop) prepareMessages(ctx context.Context) []ai.Message {
	messages := l.assembler.Assemble(ctx)
	if l.compactor != nil {
		return l.compactor.Compact(ctx, messages)
	}
	return messages
}

func (l *AgentLoop) streamOneStep(ctx context.Context, messages []ai.Message,
	tools []ai.Tool, cb Callbacks) (ai.Message, ai.Usage, error) {
	stream, err := l.provider.Stream(ctx, ai.Request{
		Messages: messages,
		Tools:    tools,
		UserKey:  l.config.UserKey,
	})
	if err != nil {
		return ai.Message{}, ai.Usage{}, err
	}
	defer stream.Close()

	var textBuf strings.Builder
	var reasoningBuf strings.Builder
	var toolCalls []ai.ToolCall
	var usage ai.Usage
	completed := false

	for stream.Next() {
		ev := stream.Current()
		switch ev.Type {
		case ai.EventTypeTextDelta:
			textBuf.WriteString(ev.Text)
			if cb.OnTextDelta != nil && ev.Text != "" {
				if err := cb.OnTextDelta(ev.Text); err != nil {
					return ai.Message{}, usage, err
				}
			}
		case ai.EventTypeReasoningDelta:
			reasoningBuf.WriteString(ev.Reasoning)
			if cb.OnReasoningDelta != nil && ev.Reasoning != "" {
				if err := cb.OnReasoningDelta(ev.Reasoning); err != nil {
					return ai.Message{}, usage, err
				}
			}
		case ai.EventTypeToolCall:
			if ev.ToolCall != nil {
				toolCalls = append(toolCalls, *ev.ToolCall)
			}
		case ai.EventTypeCompleted:
			completed = true
			usage = ev.Usage
		case ai.EventTypeFailed:
			if ev.Err == nil {
				return ai.Message{}, usage, fmt.Errorf("AI response failed")
			}
			return ai.Message{}, usage, ev.Err
		}
	}
	if err := stream.Err(); err != nil {
		return ai.Message{}, usage, err
	}
	if !completed {
		return ai.Message{}, usage, fmt.Errorf("AI response ended without completion")
	}

	return ai.Message{
		Role:             ai.RoleAssistant,
		Content:          textBuf.String(),
		ReasoningContent: reasoningBuf.String(),
		ToolCalls:        toolCalls,
	}, usage, nil
}
