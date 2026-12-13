package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchWorkspaceTool_DeterministicOrderAndLineHits(t *testing.T) {
	nodes := map[string]domain.WorkspaceNode{
		"z.py": {RuntimePath: "z.py", Kind: domain.CodebookKindFile, Layer: domain.WorkspaceLayerProject},
		"a.py": {RuntimePath: "a.py", Kind: domain.CodebookKindFile, Layer: domain.WorkspaceLayerProject},
		"m.py": {RuntimePath: "m.py", Kind: domain.CodebookKindFile, Layer: domain.WorkspaceLayerProject},
	}

	tool := &SearchWorkspaceTool{
		IndexNodes: nodes,
		LoadFile: func(_ context.Context, node domain.WorkspaceNode) (string, error) {
			if node.RuntimePath == "m.py" {
				return "line1\nhello target here\nline3\n", nil
			}
			return "nothing\n", nil
		},
		Emit: func(string) error { return nil },
	}

	raw, err := tool.Execute(context.Background(), `{"query":"target","search_body":true}`)
	require.NoError(t, err)

	var resp struct {
		Matches []struct {
			Path string `json:"path"`
			Hits []struct {
				Line int    `json:"line"`
				Text string `json:"text"`
			} `json:"hits"`
		} `json:"matches"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	require.Len(t, resp.Matches, 1)
	assert.Equal(t, "m.py", resp.Matches[0].Path)
	require.Len(t, resp.Matches[0].Hits, 1)
	assert.Equal(t, 2, resp.Matches[0].Hits[0].Line)
	assert.Equal(t, "hello target here", resp.Matches[0].Hits[0].Text)

	// 验证超过 30 条截断时的确定性字母序
	many := make(map[string]domain.WorkspaceNode, 35)
	for i := 0; i < 35; i++ {
		name := string(rune('a'+i/26)) + string(rune('a'+i%26)) + "_match.py"
		many[name] = domain.WorkspaceNode{
			RuntimePath: name,
			Kind:        domain.CodebookKindFile,
			Layer:       domain.WorkspaceLayerProject,
		}
	}
	tool.IndexNodes = many
	tool.LoadFile = nil

	rawMany, err := tool.Execute(context.Background(), `{"query":"match"}`)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(rawMany), &resp))
	require.Len(t, resp.Matches, 30)
	for i := 1; i < len(resp.Matches); i++ {
		assert.True(t, strings.Compare(resp.Matches[i-1].Path, resp.Matches[i].Path) < 0)
	}
}

func TestValidateCodeTool(t *testing.T) {
	t.Run("passed", func(t *testing.T) {
		tool := &ValidateCodeTool{
			Validate: func(_ context.Context, _ string, _ string) []domain.AIDiagnostic {
				return []domain.AIDiagnostic{
					{Severity: domain.AIDiagnosticSeverityWarning, Code: "W001", Message: "minor style"},
				}
			},
			Emit: func(string) error { return nil },
		}
		raw, err := tool.Execute(context.Background(), `{"files":[{"path":"ok.py","code":"print(1)"}]}`)
		require.NoError(t, err)
		assert.Contains(t, raw, `"passed":true`)
		assert.Contains(t, raw, `"W001"`)
	})

	t.Run("failed with syntax error", func(t *testing.T) {
		tool := &ValidateCodeTool{
			Validate: func(_ context.Context, _ string, _ string) []domain.AIDiagnostic {
				return []domain.AIDiagnostic{
					{Severity: domain.AIDiagnosticSeverityError, Code: "SYNTAX", Message: "invalid syntax"},
				}
			},
			Emit: func(string) error { return nil },
		}
		raw, err := tool.Execute(context.Background(), `{"files":[{"path":"bad.py","code":"def ("}]}`)
		require.NoError(t, err)
		assert.Contains(t, raw, `"passed":false`)
		assert.Contains(t, raw, `"SYNTAX"`)
		assert.Contains(t, raw, `"invalid syntax"`)
	})
}

func TestReadWorkspaceFilesTool_RecoverableError(t *testing.T) {
	tool := &ReadWorkspaceFilesTool{
		Read: func(_ context.Context, _ string) (json.RawMessage, error) {
			return nil, &RecoverableError{Err: errors.New("file not found: missing.py")}
		},
		Emit: func(string) error { return nil },
	}

	raw, err := tool.Execute(context.Background(), `{"paths":["missing.py"]}`)
	require.NoError(t, err)

	var resp map[string]string
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	assert.Contains(t, resp["error"], "file not found: missing.py")
}
