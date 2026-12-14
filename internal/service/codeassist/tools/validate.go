package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/samber/lo"
)

// ValidateCodeTool 对草稿代码执行语法与契约静态检查。
type ValidateCodeTool struct {
	Validate CodeValidatorFunc
}

func (t *ValidateCodeTool) Name() string { return ValidateCodeName }
func (t *ValidateCodeTool) Description() string {
	return "对草稿代码执行语法与 etask 运行契约静态检查（支持 Python/Shell/YAML），不产生持久化变更。"
}
func (t *ValidateCodeTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"files": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 20,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "description": "文件路径（用于识别语言）"},
						"code": map[string]any{"type": "string", "description": "待校验的完整代码内容"},
					},
					"required":             []string{"path", "code"},
					"additionalProperties": false,
				},
			},
		},
		"required": []string{"files"}, "additionalProperties": false,
	}
}
func (t *ValidateCodeTool) IsReadOnly() bool        { return true }
func (t *ValidateCodeTool) IsConcurrencySafe() bool { return true }
func (t *ValidateCodeTool) ReturnDirectly() bool    { return false }

// DescribeStep 实现 harness.StepDescriber，提供代码校验的中文进度描述。
func (t *ValidateCodeTool) DescribeStep(arguments string) (string, string) {
	var args struct {
		Files []json.RawMessage `json:"files"`
	}
	if json.Unmarshal([]byte(arguments), &args) == nil && len(args.Files) > 0 {
		return "tool", fmt.Sprintf("正在校验代码语法（%d 个文件）", len(args.Files))
	}
	return "tool", "正在校验代码语法"
}

func (t *ValidateCodeTool) Execute(ctx context.Context, arguments string) (string, error) {
	var args struct {
		Files []struct {
			Path string `json:"path"`
			Code string `json:"code"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || len(args.Files) == 0 {
		return `{"error":"invalid validate_code arguments"}`, nil
	}
	type fileDiag struct {
		Path        string                `json:"path"`
		Passed      bool                  `json:"passed"`
		Diagnostics []domain.AIDiagnostic `json:"diagnostics,omitempty"`
	}
	allPassed := true
	results := make([]fileDiag, 0, len(args.Files))
	for _, f := range args.Files {
		diags := t.Validate(ctx, f.Path, f.Code)
		passed := !lo.ContainsBy(diags, func(d domain.AIDiagnostic) bool {
			return d.Severity == domain.AIDiagnosticSeverityError
		})
		if !passed {
			allPassed = false
		}
		results = append(results, fileDiag{
			Path:        f.Path,
			Passed:      passed,
			Diagnostics: diags,
		})
	}
	encoded, err := json.Marshal(map[string]any{
		"passed":  allPassed,
		"results": results,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// SummarizeResult 实现 harness.ResultSummarizer，提取静态校验通过状态。
func (t *ValidateCodeTool) SummarizeResult(output string) string {
	var payload struct {
		Passed  bool `json:"passed"`
		Results []struct {
			Path string `json:"path"`
		} `json:"results"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(output)), &payload) != nil {
		return ""
	}
	if payload.Passed {
		return fmt.Sprintf("语法校验通过（%d 个文件）", len(payload.Results))
	}
	return fmt.Sprintf("发现语法或契约问题（%d 个文件）", len(payload.Results))
}
