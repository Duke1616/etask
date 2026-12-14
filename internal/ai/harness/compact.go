package harness

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/samber/lo"
)

const (
	defaultMaxToolResultChars = 32 * 1024
	defaultKeepRecentResults  = 4
	defaultKeepRecentTurns    = 2
	defaultMicroStub          = "[较早的只读工具输出已折叠，如有需要可重新调用对应工具获取]"
)

// Compactor 定义上下文窗口压缩策略接口，支持按 Agent 场景替换或挂载观测装饰器。
type Compactor interface {
	Compact(ctx context.Context, messages []ai.Message) []ai.Message
}

// CompactorFunc 将函数适配为 Compactor。
type CompactorFunc func(ctx context.Context, messages []ai.Message) []ai.Message

// Compact 执行压缩函数。
func (f CompactorFunc) Compact(ctx context.Context, messages []ai.Message) []ai.Message {
	return f(ctx, messages)
}

// NewDefaultCompactor 创建基于四级渐进策略的默认上下文压缩器。
func NewDefaultCompactor(opts CompactOptions) Compactor {
	return CompactorFunc(func(ctx context.Context, messages []ai.Message) []ai.Message {
		return Compact(ctx, messages, opts)
	})
}

// CompactOptions 配置上下文窗口的渐进式压缩策略。
type CompactOptions struct {
	TokenLimit        int
	KeepRecentTurns   int
	EnableAutoCompact bool
	Provider          ai.Provider
}

// Compact 按“便宜 → 昂贵、链式短路”投影历史消息，确保不超过 TokenLimit（不修改原切片）：
// 1) Snip：成对清理空工具调用；
// 2) MicroCompact：折叠较早的大体积工具输出；
// 3) AutoCompact：若启用且仍超限，调用模型对较早轮次做摘要；
// 4) 兜底裁剪：按完整用户轮次从最早处丢弃，保证 tool_calls 与 tool 响应成对。
func Compact(ctx context.Context, messages []ai.Message, opts CompactOptions) []ai.Message {
	window := Snip(messages)
	if opts.TokenLimit <= 0 || EstimateTokens(window) <= opts.TokenLimit {
		return window
	}

	window = MicroCompact(window, defaultKeepRecentResults)
	if EstimateTokens(window) <= opts.TokenLimit {
		return window
	}

	if opts.EnableAutoCompact && opts.Provider != nil {
		keepTurns := opts.KeepRecentTurns
		if keepTurns <= 0 {
			keepTurns = defaultKeepRecentTurns
		}
		window = autoCompact(ctx, opts.Provider, window, keepTurns)
		if EstimateTokens(window) <= opts.TokenLimit {
			return window
		}
	}

	return dropOldestTurns(window, opts.TokenLimit)
}

// EstimateTokens 粗略估算一组消息的 Token 数量（中英文混合保守按 ~3 字符/Token）。
func EstimateTokens(messages []ai.Message) int {
	totalChars := 0
	for _, m := range messages {
		totalChars += utf8.RuneCountInString(m.Content)
		totalChars += utf8.RuneCountInString(m.ReasoningContent)
		for _, tc := range m.ToolCalls {
			totalChars += utf8.RuneCountInString(tc.Name) + utf8.RuneCountInString(tc.Arguments)
		}
		totalChars += 16
	}
	return (totalChars + 2) / 3
}

// TruncateToolResult 对单条超长工具结果做头尾截断保护，避免单次大文件撑爆窗口。
func TruncateToolResult(content string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultMaxToolResultChars
	}
	runes := []rune(content)
	if len(runes) <= maxChars {
		return content
	}
	headLen := maxChars * 2 / 3
	tailLen := maxChars - headLen
	omitted := len(runes) - headLen - tailLen
	return string(runes[:headLen]) +
		"\n\n... [已截断中间 " + strconv.Itoa(omitted) + " 个字符] ...\n\n" +
		string(runes[len(runes)-tailLen:])
}

// Snip 成对清理空工具结果及其对应的 tool_call，保证消息协议合法。
func Snip(messages []ai.Message) []ai.Message {
	if len(messages) == 0 {
		return nil
	}
	dropIDs := make(map[string]struct{})
	for _, m := range messages {
		if m.Role == ai.RoleTool && m.ToolCallID != "" && strings.TrimSpace(m.Content) == "" {
			dropIDs[m.ToolCallID] = struct{}{}
		}
	}
	if len(dropIDs) == 0 {
		return append([]ai.Message(nil), messages...)
	}

	out := make([]ai.Message, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case ai.RoleAssistant:
			if filtered, keep := filterAssistantToolCalls(m, dropIDs); keep {
				out = append(out, filtered)
			}
		case ai.RoleTool:
			if _, drop := dropIDs[m.ToolCallID]; !drop {
				out = append(out, m)
			}
		default:
			out = append(out, m)
		}
	}
	return out
}

func filterAssistantToolCalls(m ai.Message, dropIDs map[string]struct{}) (ai.Message, bool) {
	if len(m.ToolCalls) == 0 {
		return m, true
	}
	kept := lo.Filter(m.ToolCalls, func(tc ai.ToolCall, _ int) bool {
		_, drop := dropIDs[tc.ID]
		return !drop
	})
	if len(kept) == 0 && strings.TrimSpace(m.Content) == "" {
		return ai.Message{}, false
	}
	clone := m
	clone.ToolCalls = kept
	return clone, true
}

// MicroCompact 保留最近 keepRecent 个工具输出原文，将更早的大工具结果替换为占位符。
func MicroCompact(messages []ai.Message, keepRecent int) []ai.Message {
	if keepRecent <= 0 {
		keepRecent = defaultKeepRecentResults
	}
	var toolIndices []int
	for i, m := range messages {
		if m.Role == ai.RoleTool {
			toolIndices = append(toolIndices, i)
		}
	}
	if len(toolIndices) <= keepRecent {
		return append([]ai.Message(nil), messages...)
	}
	cutoff := toolIndices[len(toolIndices)-keepRecent]
	out := append([]ai.Message(nil), messages...)
	for i := 0; i < cutoff; i++ {
		if out[i].Role == ai.RoleTool && len(out[i].Content) > 512 {
			out[i].Content = defaultMicroStub
		}
	}
	return out
}

// dropOldestTurns 兜底裁剪：仅按完整用户轮次边界丢弃最早历史，并始终保留前缀 System 消息，
// 避免从中间切断 assistant(tool_calls) 与 tool 响应的配对关系。
func dropOldestTurns(window []ai.Message, tokenLimit int) []ai.Message {
	for EstimateTokens(window) > tokenLimit {
		nextTurn := findUserBoundaryFromEnd(window, 1)
		if nextTurn <= 0 {
			// 若只有一轮对话但前面有可丢弃的非 System 消息，不再强拆 tool 配对。
			break
		}
		// 仅保留系统消息 + 较新轮次
		var systemPrefix []ai.Message
		firstUser := findFirstUserIndex(window)
		for i := 0; i < firstUser; i++ {
			if window[i].Role == ai.RoleSystem {
				systemPrefix = append(systemPrefix, window[i])
			}
		}
		secondUser := findSecondUserIndex(window)
		if secondUser <= 0 {
			break
		}
		window = append(systemPrefix, window[secondUser:]...)
	}
	return window
}

// autoCompact 对较早轮次调用模型生成摘要。
// 摘要请求会将历史渲染为纯文本而不直接透传 tool_calls，避免在未附带工具定义时触发接口协议校验报错。
func autoCompact(ctx context.Context, provider ai.Provider, messages []ai.Message, keepTurns int) []ai.Message {
	cutIdx := findUserBoundaryFromEnd(messages, keepTurns)
	if cutIdx <= 0 {
		return messages
	}

	var systemMsgs, toSummarize []ai.Message
	for i := 0; i < cutIdx; i++ {
		if messages[i].Role == ai.RoleSystem {
			systemMsgs = append(systemMsgs, messages[i])
		} else {
			toSummarize = append(toSummarize, messages[i])
		}
	}
	if len(toSummarize) == 0 {
		return messages
	}

	summary, err := summarizeMessages(ctx, provider, toSummarize)
	if err != nil || strings.TrimSpace(summary) == "" {
		return messages
	}

	out := make([]ai.Message, 0, len(systemMsgs)+1+len(messages)-cutIdx)
	out = append(out, systemMsgs...)
	out = append(out, ai.Message{
		Role:    ai.RoleUser,
		Content: "[此前对话历史摘要]\n" + strings.TrimSpace(summary),
	})
	return append(out, messages[cutIdx:]...)
}

func summarizeMessages(ctx context.Context, provider ai.Provider, msgs []ai.Message) (string, error) {
	stream, err := provider.Stream(ctx, ai.Request{
		Messages: []ai.Message{
			{
				Role:    ai.RoleSystem,
				Content: "请将以下历史对话压缩为简洁的技术摘要，保留：1) 用户核心需求与约束；2) 已读取或修改的关键文件路径与结论；3) 未完成的待办事项。只输出摘要文本。",
			},
			{
				Role:    ai.RoleUser,
				Content: renderTranscript(msgs),
			},
		},
	})
	if err != nil {
		return "", err
	}
	defer stream.Close()

	var sb strings.Builder
	for stream.Next() {
		if ev := stream.Current(); ev.Type == ai.EventTypeTextDelta {
			sb.WriteString(ev.Text)
		}
	}
	return sb.String(), stream.Err()
}

func renderTranscript(msgs []ai.Message) string {
	var sb strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case ai.RoleUser:
			sb.WriteString("用户: " + m.Content + "\n")
		case ai.RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				sb.WriteString("助手: " + m.Content + "\n")
			}
			for _, tc := range m.ToolCalls {
				sb.WriteString("助手调用工具: " + tc.Name + "(" + tc.Arguments + ")\n")
			}
		case ai.RoleTool:
			sb.WriteString("工具结果(" + m.ToolName + "): " + TruncateToolResult(m.Content, 1024) + "\n")
		}
	}
	return sb.String()
}

func findFirstUserIndex(messages []ai.Message) int {
	for i, m := range messages {
		if m.Role == ai.RoleUser {
			return i
		}
	}
	return len(messages)
}

func findSecondUserIndex(messages []ai.Message) int {
	seenFirst := false
	for i, m := range messages {
		if m.Role == ai.RoleUser {
			if !seenFirst {
				seenFirst = true
				continue
			}
			return i
		}
	}
	return -1
}

func findUserBoundaryFromEnd(messages []ai.Message, keepTurns int) int {
	var userIndices []int
	for i, m := range messages {
		if m.Role == ai.RoleUser {
			userIndices = append(userIndices, i)
		}
	}
	if len(userIndices) <= keepTurns {
		return -1
	}
	return userIndices[len(userIndices)-keepTurns]
}
