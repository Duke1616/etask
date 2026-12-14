package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/ai/harness"
)

// ReadWorkspaceFilesTool 负责并发或分批读取工作区文本文件。
type ReadWorkspaceFilesTool struct {
	Read FileReaderFunc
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

// DescribeStep 实现 harness.StepDescriber，提供文件读取的中文进度描述。
func (t *ReadWorkspaceFilesTool) DescribeStep(arguments string) (string, string) {
	var args struct {
		Paths []string `json:"paths"`
	}
	if json.Unmarshal([]byte(arguments), &args) != nil || len(args.Paths) == 0 {
		return "tool", "正在读取相关项目文件"
	}
	if len(args.Paths) == 1 {
		return "tool", "正在读取：" + args.Paths[0]
	}
	if len(args.Paths) == 2 {
		return "tool", "正在读取：" + args.Paths[0] + ", " + args.Paths[1]
	}
	return "tool", fmt.Sprintf("正在读取：%s 等 %d 个文件", args.Paths[0], len(args.Paths))
}

func (t *ReadWorkspaceFilesTool) Execute(ctx context.Context, arguments string) (string, error) {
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

// SummarizeResult 实现 harness.ResultSummarizer，提取读取文件的行数与前 6 行代码预览。
func (t *ReadWorkspaceFilesTool) SummarizeResult(output string) string {
	var payload struct {
		Files []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(output)), &payload) != nil || len(payload.Files) == 0 {
		return ""
	}
	first := payload.Files[0]
	normalized := strings.ReplaceAll(first.Content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	limit := min(len(lines), 6)
	var sb strings.Builder
	for i := 0; i < limit; i++ {
		fmt.Fprintf(&sb, "%d  %s\n", i+1, lines[i])
	}
	preview := strings.TrimRight(sb.String(), "\n")
	if len(lines) > limit {
		preview += fmt.Sprintf("\n...（共 %d 行）", len(lines))
	}
	if len(payload.Files) == 1 {
		return fmt.Sprintf("%s（共 %d 行）\n%s", first.Path, len(lines), preview)
	}
	return fmt.Sprintf("共读取 %d 个文件（首个 %s 共 %d 行）\n%s", len(payload.Files), first.Path, len(lines), preview)
}
