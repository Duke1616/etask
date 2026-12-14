package codeassist

import (
	"testing"

	"github.com/Duke1616/etask/internal/service/codeassist/tools"
	"github.com/stretchr/testify/assert"
)

func TestComputeLineDiff(t *testing.T) {
	oldCode := "line1\nline2\nline3\nline4\n"
	newCode := "line1\nline2_updated\nline3\nline4\nline5\n"

	added, removed, diff := computeLineDiff(oldCode, newCode)
	assert.Equal(t, 2, added)
	assert.Equal(t, 1, removed)
	assert.Contains(t, diff, "@@ -1,4 +1,5 @@")
	assert.Contains(t, diff, "-line2")
	assert.Contains(t, diff, "+line2_updated")
	assert.Contains(t, diff, "+line5")
}

func TestToolResultSummarizers(t *testing.T) {
	readSummary := (&tools.ReadWorkspaceFilesTool{}).SummarizeResult(`{"files":[{"path":"demo.py","content":"a = 1\nb = 2\n"}]}`)
	assert.Contains(t, readSummary, "demo.py（共 2 行）")
	assert.Contains(t, readSummary, "1  a = 1")

	searchSummary := (&tools.SearchWorkspaceTool{}).SummarizeResult(`{"matches":[{"path":"a.py"},{"path":"b.py"}]}`)
	assert.Equal(t, "命中 2 个文件，首个：a.py", searchSummary)
}
