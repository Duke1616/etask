package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/samber/lo"
)

type todoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

// TodoWriteTool 维护当前多步任务的内存执行清单。
type TodoWriteTool struct {
	items []todoItem
}

func (t *TodoWriteTool) Name() string { return TodoWriteName }
func (t *TodoWriteTool) Description() string {
	return "维护当前多步任务的执行清单（仅用于复杂多文件修改或分步调研的进度跟踪，简单问答无需调用）。"
}
func (t *TodoWriteTool) Parameters() map[string]any {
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
func (t *TodoWriteTool) IsReadOnly() bool        { return true }
func (t *TodoWriteTool) IsConcurrencySafe() bool { return false }
func (t *TodoWriteTool) ReturnDirectly() bool    { return false }

// DescribeStep 实现 harness.StepDescriber，提供多步任务进度的中文摘要。
func (t *TodoWriteTool) DescribeStep(arguments string) (string, string) {
	var args struct {
		Todos []todoItem `json:"todos"`
	}
	if json.Unmarshal([]byte(arguments), &args) != nil || len(args.Todos) == 0 {
		return "tool", "正在更新任务进度"
	}
	doneCount := lo.CountBy(args.Todos, func(item todoItem) bool {
		return item.Status == "completed"
	})
	title := fmt.Sprintf("任务进度 (%d/%d)", doneCount, len(args.Todos))
	if active, ok := lo.Find(args.Todos, func(item todoItem) bool {
		return item.Status == "in_progress" && strings.TrimSpace(item.Content) != ""
	}); ok {
		title += "：" + strings.TrimSpace(active.Content)
	}
	return "tool", title
}

func (t *TodoWriteTool) Execute(_ context.Context, arguments string) (string, error) {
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
	return fmt.Sprintf("已更新任务清单（已完成 %d/%d）。", doneCount, len(t.items)), nil
}
