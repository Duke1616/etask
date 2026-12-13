package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Duke1616/etask/internal/ai/harness"
)

// ReadWorkspaceFilesTool 负责并发或分批读取工作区文本文件。
type ReadWorkspaceFilesTool struct {
	Read FileReaderFunc
	Emit ProgressEmitter
}

func (t *ReadWorkspaceFilesTool) Name() string { return ReadWorkspaceFilesName }
func (t *ReadWorkspaceFilesTool) Description() string {
	return "读取当前工作区中与任务相关的文本文件。只读取确实需要的文件；可以并发或分多轮继续读取。"
}
func (t *ReadWorkspaceFilesTool) Parameters() map[string]any {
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
func (t *ReadWorkspaceFilesTool) IsReadOnly() bool        { return true }
func (t *ReadWorkspaceFilesTool) IsConcurrencySafe() bool { return true }
func (t *ReadWorkspaceFilesTool) ReturnDirectly() bool    { return false }

func (t *ReadWorkspaceFilesTool) Execute(ctx context.Context, arguments string) (string, error) {
	if err := t.Emit(formatReadProgress(arguments)); err != nil {
		return "", harness.ErrFatalTool{Err: err}
	}
	result, err := t.Read(ctx, arguments)
	if err == nil {
		return string(result), nil
	}
	var recoverable *RecoverableError
	if !errors.As(err, &recoverable) {
		return "", harness.ErrFatalTool{Err: err}
	}
	encoded, encodeErr := json.Marshal(map[string]string{"error": recoverable.Error()})
	if encodeErr != nil {
		return "", harness.ErrFatalTool{Err: fmt.Errorf("encode workspace tool error: %w", encodeErr)}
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
