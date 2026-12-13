package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/ai/harness"
)

// ReadSkillTool 按需加载技能手册完整正文（渐进式披露）。
type ReadSkillTool struct {
	Find SkillFinderFunc
	Emit ProgressEmitter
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
	if err := t.Emit("正在加载技能：" + name); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	return content, nil
}
