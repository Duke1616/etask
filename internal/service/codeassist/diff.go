package codeassist

import (
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

const (
	diffContextLines   = 3
	maxDiffOutputRunes = 12 * 1024
)

// computeLineDiff 基于开源 difflib 计算两份文本的行级增删统计与带上下文的 Unified Diff 片段。
func computeLineDiff(oldText, newText string) (added int, removed int, diff string) {
	oldLines := splitNormalizedLines(oldText)
	newLines := splitNormalizedLines(newText)

	matcher := difflib.NewMatcher(oldLines, newLines)
	for _, op := range matcher.GetOpCodes() {
		switch op.Tag {
		case 'i': // insert
			added += op.J2 - op.J1
		case 'd': // delete
			removed += op.I2 - op.I1
		case 'r': // replace
			removed += op.I2 - op.I1
			added += op.J2 - op.J1
		}
	}
	if added == 0 && removed == 0 {
		return 0, 0, ""
	}

	rawDiff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:       linesWithNewline(oldLines),
		B:       linesWithNewline(newLines),
		Context: diffContextLines,
	})
	if err != nil {
		return added, removed, ""
	}

	out := strings.TrimRight(rawDiff, "\n")
	if runes := []rune(out); len(runes) > maxDiffOutputRunes {
		return added, removed, string(runes[:maxDiffOutputRunes]) + "\n... [Diff 过长已截断]"
	}
	return added, removed, out
}

func countTextLines(text string) int {
	return len(splitNormalizedLines(text))
}

func splitNormalizedLines(text string) []string {
	if text == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func linesWithNewline(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line + "\n"
	}
	return out
}
