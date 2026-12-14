package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ReadSkillTool 按需加载技能手册完整正文（渐进式披露）。
type ReadSkillTool struct {
	Find SkillFinderFunc
}

func (t *ReadSkillTool) Name() string { return ReadSkillName }
func (t *ReadSkillTool) Description() string {
	return "按技能名称读取完整的领域操作手册正文。在任务匹配可用技能清单时调用。"
}
func (t *ReadSkillTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{
				"type":        "string",
				"description": "可用技能清单中的技能名称（如 etask-script-migration）",
			},
		},
		"required": []string{"name"}, "additionalProperties": false,
	}
}
func (t *ReadSkillTool) IsReadOnly() bool        { return true }
func (t *ReadSkillTool) IsConcurrencySafe() bool { return true }
func (t *ReadSkillTool) ReturnDirectly() bool    { return false }

// DescribeStep 实现 harness.StepDescriber，声明技能加载的步骤分类与人类可读标题。
func (t *ReadSkillTool) DescribeStep(arguments string) (string, string) {
	var args struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(arguments), &args) == nil && strings.TrimSpace(args.Name) != "" {
		return "skill", "正在加载技能：" + strings.TrimSpace(args.Name)
	}
	return "skill", "正在加载技能手册"
}

func (t *ReadSkillTool) Execute(_ context.Context, arguments string) (string, error) {
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || strings.TrimSpace(args.Name) == "" {
		return `{"error":"invalid skill name"}`, nil
	}
	name := strings.TrimSpace(args.Name)
	content, ok := t.Find(name)
	if !ok {
		return fmt.Sprintf(`{"error":"unknown skill: %s"}`, name), nil
	}
	return content, nil
}

// SummarizeResult 实现 harness.ResultSummarizer，提示已加载的规范手册字符数。
func (t *ReadSkillTool) SummarizeResult(output string) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return ""
	}
	return fmt.Sprintf("已加载规范手册（%d 字符）", len([]rune(trimmed)))
}
