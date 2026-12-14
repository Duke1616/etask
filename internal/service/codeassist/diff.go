package codeassist

import (
	"fmt"
	"strings"
)

const (
	diffContextLines = 3
	maxDiffOutputRunes = 12 * 1024
	maxDiffLCSLines    = 1500
)

type diffLineKind uint8

const (
	diffEqual diffLineKind = iota
	diffDelete
	diffInsert
)

type diffOp struct {
	kind diffLineKind
	text string
}

// computeLineDiff 计算两份文本的行级增删统计与带上下文的 Unified Diff 片段。
func computeLineDiff(oldText, newText string) (added int, removed int, diff string) {
	oldLines := splitNormalizedLines(oldText)
	newLines := splitNormalizedLines(newText)

	if len(oldLines) > maxDiffLCSLines || len(newLines) > maxDiffLCSLines {
		// 超大文件跳过 O(N*M) LCS，退化为简明行数差异，避免占用过多 CPU 与内存。
		return len(newLines), len(oldLines), ""
	}

	ops := buildDiffOps(oldLines, newLines)
	for _, op := range ops {
		switch op.kind {
		case diffInsert:
			added++
		case diffDelete:
			removed++
		}
	}
	if added == 0 && removed == 0 {
		return 0, 0, ""
	}
	return added, removed, formatUnifiedHunks(ops, diffContextLines)
}

func countTextLines(text string) int {
	if text == "" {
		return 0
	}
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

func buildDiffOps(oldLines, newLines []string) []diffOp {
	n, m := len(oldLines), len(newLines)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	ops := make([]diffOp, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		if oldLines[i] == newLines[j] {
			ops = append(ops, diffOp{kind: diffEqual, text: oldLines[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{kind: diffDelete, text: oldLines[i]})
			i++
		} else {
			ops = append(ops, diffOp{kind: diffInsert, text: newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{kind: diffDelete, text: oldLines[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{kind: diffInsert, text: newLines[j]})
	}
	return ops
}

func formatUnifiedHunks(ops []diffOp, ctx int) string {
	type indexedOp struct {
		op      diffOp
		oldLine int
		newLine int
	}
	indexed := make([]indexedOp, len(ops))
	oldNo, newNo := 1, 1
	for i, op := range ops {
		indexed[i] = indexedOp{op: op, oldLine: oldNo, newLine: newNo}
		switch op.kind {
		case diffEqual:
			oldNo++
			newNo++
		case diffDelete:
			oldNo++
		case diffInsert:
			newNo++
		}
	}

	var sb strings.Builder
	i := 0
	for i < len(indexed) {
		if indexed[i].op.kind == diffEqual {
			i++
			continue
		}
		start := max(0, i-ctx)
		end := i
		for end < len(indexed) {
			if indexed[end].op.kind != diffEqual {
				end++
				continue
			}
			// 若连续相同行不超过 2*ctx，则合并进同一个 hunk 块，避免碎片化。
			nextChange := end
			for nextChange < len(indexed) && indexed[nextChange].op.kind == diffEqual {
				nextChange++
			}
			if nextChange < len(indexed) && nextChange-end <= ctx*2 {
				end = nextChange
				continue
			}
			end = min(len(indexed), end+ctx)
			break
		}

		oldStart := indexed[start].oldLine
		newStart := indexed[start].newLine
		oldCount, newCount := 0, 0
		for k := start; k < end; k++ {
			switch indexed[k].op.kind {
			case diffEqual:
				oldCount++
				newCount++
			case diffDelete:
				oldCount++
			case diffInsert:
				newCount++
			}
		}

		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k < end; k++ {
			switch indexed[k].op.kind {
			case diffEqual:
				sb.WriteString(" " + indexed[k].op.text + "\n")
			case diffDelete:
				sb.WriteString("-" + indexed[k].op.text + "\n")
			case diffInsert:
				sb.WriteString("+" + indexed[k].op.text + "\n")
			}
		}
		i = end
	}

	out := strings.TrimRight(sb.String(), "\n")
	if len([]rune(out)) > maxDiffOutputRunes {
		runes := []rune(out)
		return string(runes[:maxDiffOutputRunes]) + "\n... [Diff 过长已截断]"
	}
	return out
}
