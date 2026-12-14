package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/Duke1616/etask/internal/domain"
)

type searchLineHit struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// SearchWorkspaceTool 按路径或文件内容关键词检索工作区文件。
type SearchWorkspaceTool struct {
	IndexNodes map[string]domain.WorkspaceNode
	LoadFile   FileLoaderFunc
	IsSafePath func(path string) bool
	IsSafeBody func(content string) bool
}

func (t *SearchWorkspaceTool) Name() string { return SearchWorkspaceName }
func (t *SearchWorkspaceTool) Description() string {
	return "按路径关键词或文件内容关键词检索当前工作区中的文件，快速定位相关代码位置。"
}
func (t *SearchWorkspaceTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query":       map[string]any{"type": "string", "description": "要搜索的文本或路径关键词"},
			"search_body": map[string]any{"type": "boolean", "description": "是否同时检索文件内容（默认仅检索路径）"},
		},
		"required": []string{"query"}, "additionalProperties": false,
	}
}
func (t *SearchWorkspaceTool) IsReadOnly() bool        { return true }
func (t *SearchWorkspaceTool) IsConcurrencySafe() bool { return true }
func (t *SearchWorkspaceTool) ReturnDirectly() bool    { return false }

// DescribeStep 实现 harness.StepDescriber，提供工作区检索的中文进度描述。
func (t *SearchWorkspaceTool) DescribeStep(arguments string) (string, string) {
	var args struct {
		Query string `json:"query"`
	}
	if json.Unmarshal([]byte(arguments), &args) == nil && strings.TrimSpace(args.Query) != "" {
		return "tool", "正在检索：" + strings.TrimSpace(args.Query)
	}
	return "tool", "正在检索工作区"
}

func (t *SearchWorkspaceTool) Execute(ctx context.Context, arguments string) (string, error) {
	var args struct {
		Query      string `json:"query"`
		SearchBody bool   `json:"search_body"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return `{"error":"invalid search query"}`, nil
	}
	query := strings.TrimSpace(args.Query)
	needle := strings.ToLower(query)
	type matchItem struct {
		Path  string          `json:"path"`
		Layer string          `json:"layer"`
		Hits  []searchLineHit `json:"hits,omitempty"`
	}
	keys := make([]string, 0, len(t.IndexNodes))
	for k := range t.IndexNodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var matches []matchItem
	for _, k := range keys {
		node := t.IndexNodes[k]
		if node.Kind != domain.CodebookKindFile || (t.IsSafePath != nil && !t.IsSafePath(node.RuntimePath)) {
			continue
		}
		pathMatched := strings.Contains(strings.ToLower(node.RuntimePath), needle)
		var hits []searchLineHit
		if args.SearchBody && t.LoadFile != nil {
			content, err := t.LoadFile(ctx, node)
			if err == nil && (t.IsSafeBody == nil || t.IsSafeBody(content)) {
				hits = findMatchingLines(content, needle, 5)
			}
		}
		if pathMatched || len(hits) > 0 {
			matches = append(matches, matchItem{
				Path:  node.RuntimePath,
				Layer: string(node.Layer),
				Hits:  hits,
			})
		}
		if len(matches) >= 30 {
			break
		}
	}
	encoded, err := json.Marshal(map[string]any{"matches": matches})
	if err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	return string(encoded), nil
}

// SummarizeResult 实现 harness.ResultSummarizer，提取检索命中的文件数量与首个命中路径。
func (t *SearchWorkspaceTool) SummarizeResult(output string) string {
	var payload struct {
		Matches []struct {
			Path string `json:"path"`
		} `json:"matches"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(output)), &payload) != nil {
		return ""
	}
	if len(payload.Matches) == 0 {
		return "未命中匹配文件"
	}
	return fmt.Sprintf("命中 %d 个文件，首个：%s", len(payload.Matches), payload.Matches[0].Path)
}

func findMatchingLines(content, lowerNeedle string, maxHits int) []searchLineHit {
	lines := strings.Split(content, "\n")
	var hits []searchLineHit
	for idx, line := range lines {
		if !strings.Contains(strings.ToLower(line), lowerNeedle) {
			continue
		}
		preview := strings.TrimSpace(line)
		if len(preview) > 160 {
			preview = strings.ToValidUTF8(preview[:160], "") + "..."
		}
		hits = append(hits, searchLineHit{Line: idx + 1, Text: preview})
		if len(hits) >= maxHits {
			break
		}
	}
	return hits
}
