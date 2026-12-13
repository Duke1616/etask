package codeassist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/samber/lo"
)

const (
	readWorkspaceFilesToolName = "read_workspace_files"
	searchWorkspaceToolName    = "search_workspace"
	todoWriteToolName          = "todo_write"
	proposeChangeSetToolName   = "propose_changeset"
)

type readWorkspaceFilesTool struct {
	svc       *service
	projectID int64
	messageID int64
	prepared  workspaceSnapshot
	budget    *workspaceReadBudget
	emit      EventEmitter
}

func (t *readWorkspaceFilesTool) Name() string { return readWorkspaceFilesToolName }
func (t *readWorkspaceFilesTool) Description() string {
	return "读取当前工作区中与任务相关的文本文件。只读取确实需要的文件；可以并发或分多轮继续读取。"
}
func (t *readWorkspaceFilesTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"paths": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
				"minItems": 1, "maxItems": 12,
			},
		},
		"required": []string{"paths"}, "additionalProperties": false,
	}
}
func (t *readWorkspaceFilesTool) IsReadOnly() bool        { return true }
func (t *readWorkspaceFilesTool) IsConcurrencySafe() bool { return true }
func (t *readWorkspaceFilesTool) ReturnDirectly() bool    { return false }

func (t *readWorkspaceFilesTool) Execute(ctx context.Context, arguments string) (string, error) {
	if err := t.emit(StreamEvent{
		Type: StreamEventTypeProgress, MessageID: t.messageID, Text: formatReadProgress(arguments),
	}); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	result, err := t.svc.readWorkspaceFiles(ctx, t.projectID, t.prepared, arguments, t.budget)
	if err == nil {
		return string(result), nil
	}
	var toolErr *workspaceToolError
	if !errors.As(err, &toolErr) {
		return "", harness.ErrFatalTool{Err: err}
	}
	encoded, encodeErr := json.Marshal(map[string]string{"error": toolErr.Error()})
	if encodeErr != nil {
		return "", harness.ErrFatalTool{Err: fmt.Errorf("encode workspace tool error: %w", encodeErr)}
	}
	return string(encoded), nil
}

type searchWorkspaceTool struct {
	svc       *service
	projectID int64
	messageID int64
	prepared  workspaceSnapshot
	emit      EventEmitter
}

func (t *searchWorkspaceTool) Name() string { return searchWorkspaceToolName }
func (t *searchWorkspaceTool) Description() string {
	return "按路径关键词或文件内容关键词检索当前工作区中的文件，快速定位相关代码位置。"
}
func (t *searchWorkspaceTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query":       map[string]any{"type": "string", "description": "要搜索的文本或路径关键词"},
			"search_body": map[string]any{"type": "boolean", "description": "是否同时检索文件内容（默认仅检索路径）"},
		},
		"required": []string{"query"}, "additionalProperties": false,
	}
}
func (t *searchWorkspaceTool) IsReadOnly() bool        { return true }
func (t *searchWorkspaceTool) IsConcurrencySafe() bool { return true }
func (t *searchWorkspaceTool) ReturnDirectly() bool    { return false }

type searchLineHit struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

func (t *searchWorkspaceTool) Execute(ctx context.Context, arguments string) (string, error) {
	var args struct {
		Query      string `json:"query"`
		SearchBody bool   `json:"search_body"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return `{"error":"invalid search query"}`, nil
	}
	query := strings.TrimSpace(args.Query)
	if err := t.emit(StreamEvent{
		Type: StreamEventTypeProgress, MessageID: t.messageID, Text: "正在检索：" + query,
	}); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}

	needle := strings.ToLower(query)
	index := indexWorkspaceNodes(t.prepared.workspaceTree)
	type matchItem struct {
		Path  string          `json:"path"`
		Layer string          `json:"layer"`
		Hits  []searchLineHit `json:"hits,omitempty"`
	}
	var matches []matchItem
	for _, node := range index {
		if node.Kind != domain.CodebookKindFile || sensitiveWorkspacePath(node.RuntimePath) {
			continue
		}
		pathMatched := strings.Contains(strings.ToLower(node.RuntimePath), needle)
		var hits []searchLineHit
		if args.SearchBody {
			content, err := t.svc.loadWorkspaceFile(ctx, t.projectID, t.prepared, node)
			if err == nil && !containsSensitiveWorkspaceContent(content.Content) {
				hits = findMatchingLines(content.Content, needle, 5)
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

func formatReadProgress(arguments string) string {
	var args struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || len(args.Paths) == 0 {
		return "正在读取相关项目文件"
	}
	if len(args.Paths) == 1 {
		return "正在读取：" + args.Paths[0]
	}
	if len(args.Paths) == 2 {
		return "正在读取：" + args.Paths[0] + ", " + args.Paths[1]
	}
	return fmt.Sprintf("正在读取：%s 等 %d 个文件", args.Paths[0], len(args.Paths))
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

type proposeChangeSetTool struct {
	svc          *service
	conversation domain.AIConversation
	messageID    int64
	prepared     workspaceSnapshot
	emit         EventEmitter
}

func (t *proposeChangeSetTool) Name() string { return proposeChangeSetToolName }
func (t *proposeChangeSetTool) Description() string {
	return "提交一个完整、可审阅的项目文件变更集，支持创建(create)、更新(update)、同目录重命名(rename)和删除(delete)文件。" +
		"只有用户明确要求生成、修改或修复项目时才调用；候选变更必须包含完整文件内容，不能删除目录。"
}
func (t *proposeChangeSetTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{
				"type":        "string",
				"description": "简要概括本次变更集的目的和改动点",
			},
			"changes": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 30,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"operation": map[string]any{
							"type":        "string",
							"enum":        []string{"create", "update", "rename", "delete"},
							"description": "变更类型：create(新建)、update(覆盖更新)、rename(同目录重命名)、delete(删除文件)",
						},
						"path": map[string]any{
							"type":        "string",
							"description": "目标文件路径；rename 时填同目录下的新路径",
						},
						"source_path": map[string]any{
							"type":        "string",
							"description": "原文件路径：create 填空字符串；update 与 delete 填与 path 相同；rename 填原路径",
						},
						"content": map[string]any{
							"type":        "string",
							"description": "完整的新文件内容；delete 操作必须为空字符串",
						},
					},
					"required":             []string{"operation", "path", "source_path", "content"},
					"additionalProperties": false,
				},
			},
		},
		"required": []string{"summary", "changes"}, "additionalProperties": false,
	}
}
func (t *proposeChangeSetTool) IsReadOnly() bool        { return false }
func (t *proposeChangeSetTool) IsConcurrencySafe() bool { return false }
func (t *proposeChangeSetTool) ReturnDirectly() bool    { return true }

func (t *proposeChangeSetTool) Execute(ctx context.Context, arguments string) (string, error) {
	if err := t.emit(StreamEvent{
		Type: StreamEventTypeProgress, MessageID: t.messageID, Text: "正在校验多文件变更",
	}); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	changeSet, err := t.svc.createWorkspaceChangeSet(ctx, t.conversation, t.messageID, t.prepared, arguments)
	if err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	if summary := strings.TrimSpace(changeSet.Summary); summary != "" {
		return "已生成多文件项目变更建议：" + summary, nil
	}
	return "已生成多文件项目变更建议。", nil
}

type todoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

type todoWriteTool struct {
	messageID int64
	emit      EventEmitter
	items     []todoItem
}

func (t *todoWriteTool) Name() string { return todoWriteToolName }
func (t *todoWriteTool) Description() string {
	return "维护当前多步任务的执行清单（仅用于复杂多文件修改或分步调研的进度跟踪，简单问答无需调用）。"
}
func (t *todoWriteTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"todos": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 20,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":      map[string]any{"type": "string"},
						"content": map[string]any{"type": "string"},
						"status": map[string]any{
							"type": "string",
							"enum": []string{"pending", "in_progress", "completed"},
						},
					},
					"required":             []string{"id", "content", "status"},
					"additionalProperties": false,
				},
			},
		},
		"required": []string{"todos"}, "additionalProperties": false,
	}
}
func (t *todoWriteTool) IsReadOnly() bool        { return true }
func (t *todoWriteTool) IsConcurrencySafe() bool { return false }
func (t *todoWriteTool) ReturnDirectly() bool    { return false }

func (t *todoWriteTool) Execute(_ context.Context, arguments string) (string, error) {
	var args struct {
		Todos []todoItem `json:"todos"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || len(args.Todos) == 0 {
		return `{"error":"invalid todos payload"}`, nil
	}
	t.items = args.Todos

	doneCount := lo.CountBy(t.items, func(item todoItem) bool {
		return item.Status == "completed"
	})
	activeItem, hasActive := lo.Find(t.items, func(item todoItem) bool {
		return item.Status == "in_progress" && strings.TrimSpace(item.Content) != ""
	})
	progressMsg := fmt.Sprintf("任务进度 (%d/%d)", doneCount, len(t.items))
	if hasActive {
		progressMsg += "：" + strings.TrimSpace(activeItem.Content)
	}
	if err := t.emit(StreamEvent{
		Type: StreamEventTypeProgress, MessageID: t.messageID, Text: progressMsg,
	}); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	return fmt.Sprintf("已更新任务清单（已完成 %d/%d）。", doneCount, len(t.items)), nil
}
