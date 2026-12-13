package harness

import (
	"strings"
	"unicode/utf8"

	"github.com/Duke1616/etask/internal/ai"
)

const (
	defaultMaxToolResultChars = 32 * 1024
	defaultKeepRecentResults  = 4
	defaultMicroStub          = "[较早的只读工具输出已折叠，如有需要可重新调用对应工具获取]"
)

// EstimateTokens 粗略估算一组消息的 Token 数量（中英文混合保守按 ~3 字符/Token）。
func EstimateTokens(messages []ai.Message) int {
	totalChars := 0
	for _, m := range messages {
		totalChars += utf8.RuneCountInString(m.Content)
		totalChars += utf8.RuneCountInString(m.ReasoningContent)
		for _, tc := range m.ToolCalls {
			totalChars += utf8.RuneCountInString(tc.Name) + utf8.RuneCountInString(tc.Arguments)
		}
		totalChars += 16 // 角色与结构开销
	}
	return (totalChars + 2) / 3
}

// TruncateToolResult 第①层：对单条超长工具结果做头尾截断保护，避免单次大文件撑爆窗口。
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
		"\n\n... [已截断中间 " + itoa(omitted) + " 个字符] ...\n\n" +
		string(runes[len(runes)-tailLen:])
}

// Snip 第②层：清理空结果或被拒绝的工具调用对（成对保留或清理，保证消息协议合法）。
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
			if len(m.ToolCalls) == 0 {
				out = append(out, m)
				continue
			}
			kept := make([]ai.ToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				if _, drop := dropIDs[tc.ID]; !drop {
					kept = append(kept, tc)
				}
			}
			if len(kept) == 0 && strings.TrimSpace(m.Content) == "" {
				continue
			}
			clone := m
			clone.ToolCalls = kept
			out = append(out, clone)
		case ai.RoleTool:
			if _, drop := dropIDs[m.ToolCallID]; drop {
				continue
			}
			out = append(out, m)
		default:
			out = append(out, m)
		}
	}
	return out
}

// MicroCompact 第③层：保留最近 keepRecent 个工具输出原文，将更早的大工具结果替换为轻量占位符。
func MicroCompact(messages []ai.Message, keepRecent int) []ai.Message {
	if keepRecent <= 0 {
		keepRecent = defaultKeepRecentResults
	}
	toolIndices := make([]int, 0)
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

// CompactWindow 按“便宜 → 昂贵、链式短路”对历史消息做窗口投影，确保不超过 tokenLimit。
// 该函数仅返回投影后的窗口，不修改调用方持有的原始历史。
func CompactWindow(messages []ai.Message, tokenLimit int) []ai.Message {
	window := Snip(messages)
	if tokenLimit <= 0 || EstimateTokens(window) <= tokenLimit {
		return window
	}
	window = MicroCompact(window, defaultKeepRecentResults)
	if EstimateTokens(window) <= tokenLimit {
		return window
	}
	// 兜底：按“完整用户轮次”从最早处丢弃，保证 tool_calls 与 tool 响应始终成对。
	for EstimateTokens(window) > tokenLimit {
		nextTurn := findSecondUserIndex(window)
		if nextTurn <= 0 {
			break
		}
		window = window[nextTurn:]
	}
	return window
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

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
