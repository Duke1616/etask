package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/Duke1616/etask/internal/ai/harness"
)

// ProposeChangeSetTool 生成可审阅的多文件变更集（含语法门禁自修复反馈）。
type ProposeChangeSetTool struct {
	Create ChangeSetCreatorFunc
}

func (t *ProposeChangeSetTool) Name() string { return ProposeChangeSetName }
func (t *ProposeChangeSetTool) Description() string {
	return "提交一个完整、可审阅的项目文件变更集，支持创建(create)、更新(update)、同目录重命名(rename)和删除(delete)文件。" +
		"只有用户明确要求生成、修改或修复项目时才调用；候选变更必须包含完整文件内容，不能删除目录。"
}
func (t *ProposeChangeSetTool) Parameters() map[string]any {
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
func (t *ProposeChangeSetTool) IsReadOnly() bool        { return false }
func (t *ProposeChangeSetTool) IsConcurrencySafe() bool { return false }
func (t *ProposeChangeSetTool) ReturnDirectly() bool    { return true }

// DescribeStep 实现 harness.StepDescriber，提供候选变更生成的中文进度描述。
func (t *ProposeChangeSetTool) DescribeStep(_ string) (string, string) {
	return "tool", "正在校验多文件变更"
}

func (t *ProposeChangeSetTool) Execute(ctx context.Context, arguments string) (string, error) {
	summary, err := t.Create(ctx, arguments)
	if err != nil {
		// 可恢复的校验/路径错误（如语法错误）作为普通 error 返回，触发模型在下一轮自我修复，
		// 不设置 ErrFatalTool 且不触发 ReturnDirectly。
		var recoverable *RecoverableError
		if errors.As(err, &recoverable) {
			return "", recoverable
		}
		return "", harness.ErrFatalTool{Err: err}
	}
	if trimmed := strings.TrimSpace(summary); trimmed != "" {
		return "已生成多文件项目变更建议：" + trimmed, nil
	}
	return "已生成多文件项目变更建议。", nil
}
