package codeassist

import (
	"context"
	"testing"

	"github.com/Duke1616/etask/internal/service/codeassist/tools"
	"github.com/stretchr/testify/require"
)

func TestReadSkillAndTodoWriteTools(t *testing.T) {
	var progress []string
	emit := func(text string) error {
		progress = append(progress, text)
		return nil
	}

	skillTool := &tools.ReadSkillTool{
		Emit: emit,
		Find: func(name string) (string, bool) {
			sk, ok := findSkill(name)
			return sk.Content, ok
		},
	}
	require.Len(t, builtinSkills, 3)
	content, err := skillTool.Execute(context.Background(), `{"name":"etask-script-migration"}`)
	require.NoError(t, err)
	require.Contains(t, content, "ETASK_ARGS_FILE")

	ansibleContent, err := skillTool.Execute(context.Background(), `{"name":"ansible-playbook-guide"}`)
	require.NoError(t, err)
	require.Contains(t, ansibleContent, "FQCN")

	unknown, err := skillTool.Execute(context.Background(), `{"name":"missing-skill"}`)
	require.NoError(t, err)
	require.Contains(t, unknown, "unknown skill")

	todoTool := &tools.TodoWriteTool{Emit: emit}
	res, err := todoTool.Execute(context.Background(), `{"todos":[{"id":"1","content":"迁移 site.yml","status":"completed"},{"id":"2","content":"迁移 main.py","status":"in_progress"}]}`)
	require.NoError(t, err)
	require.Contains(t, res, "1/2")
	require.Equal(t, []string{
		"正在加载技能：etask-script-migration",
		"正在加载技能：ansible-playbook-guide",
		"任务进度 (1/2)：迁移 main.py",
	}, progress)
}
