package codeassist

import (
	"testing"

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

func TestSummarizeToolSuccess(t *testing.T) {
	summary := summarizeToolSuccess("read_workspace_files", `{"files":[{"path":"demo.py","content":"a = 1\nb = 2\n"}]}`)
	assert.Contains(t, summary, "demo.py（共 2 行）")
	assert.Contains(t, summary, "1  a = 1")

	searchSummary := summarizeToolSuccess("search_workspace", `{"matches":[{"path":"a.py"},{"path":"b.py"}]}`)
	assert.Equal(t, "命中 2 个文件，首个：a.py", searchSummary)
}
