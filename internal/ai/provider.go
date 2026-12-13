package ai

import "context"

// Role 表示对话消息角色。
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall 表示模型生成的一次工具调用。
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Message 表示发送给模型或从模型返回的标准化多轮消息。
type Message struct {
	Role             Role       `json:"role"`
	Content          string     `json:"content,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	ToolName         string     `json:"tool_name,omitempty"`
}

// Tool 描述允许模型调用的受控工具定义。
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Request 描述一次模型请求所需的标准化多轮上下文与可用工具。
type Request struct {
	Messages []Message
	Tools    []Tool
	UserKey  string
}

// Usage 记录一次模型响应消耗的 Token。
type Usage struct {
	InputTokens  int64
	OutputTokens int64
}

// EventType 表示模型流中的事件类型。
type EventType string

const (
	EventTypeTextDelta       EventType = "TEXT_DELTA"
	EventTypeReasoningDelta  EventType = "REASONING_DELTA"
	EventTypeToolCallStarted EventType = "TOOL_CALL_STARTED"
	EventTypeToolCall        EventType = "TOOL_CALL"
	EventTypeCompleted       EventType = "COMPLETED"
	EventTypeFailed          EventType = "FAILED"
)

// Event 是模型供应商输出的统一流事件。
type Event struct {
	Type      EventType
	Text      string
	Reasoning string
	ToolCall  *ToolCall
	Usage     Usage
	Err       error
}

//go:generate go tool mockgen -source=./provider.go -package=aimocks -destination=./mocks/provider.mock.go -typed
// Stream 是一次模型流式响应。
type Stream interface {
	// Next 推进到下一个事件。
	Next() bool
	// Current 返回当前事件。
	Current() Event
	// Err 返回流结束时的错误。
	Err() error
	// Close 关闭模型响应流。
	Close() error
}

// Provider 定义大模型需要提供的最小流式能力。
type Provider interface {
	// Name 返回供应商名称。
	Name() string
	// Model 返回当前使用的模型名称。
	Model() string
	// Stream 创建一次流式模型响应。
	Stream(ctx context.Context, request Request) (Stream, error)
}
