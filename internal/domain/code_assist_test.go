package domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAIChangeSetPrepare(t *testing.T) {
	create := AIChangeItem{
		Operation: AIChangeOperationCreate, Path: " Main.go ", Language: " GO ", Code: "package main",
	}
	update := AIChangeItem{
		Operation: AIChangeOperationUpdate, Path: "lib.go", Code: "package lib",
		NodeID: 7, BaseVersionID: 2, BaseHash: "hash",
	}
	rename := AIChangeItem{
		Operation: AIChangeOperationRename, Path: "next.go", SourcePath: " old.go ",
		NodeID: 8, BaseVersionID: 3, BaseHash: "hash",
	}
	remove := AIChangeItem{
		Operation: AIChangeOperationDelete, Path: "obsolete.go",
		NodeID: 9, BaseVersionID: 4, BaseHash: "hash",
	}

	sameNode := remove
	sameNode.NodeID = update.NodeID
	invalidCreate := create
	invalidCreate.BaseVersionID = -1
	missingHash := update
	missingHash.BaseHash = ""
	caseOnly := rename
	caseOnly.SourcePath = " NEXT.GO "
	deleteWithCode := remove
	deleteWithCode.Code = " "

	testCases := []struct {
		name    string
		items   []AIChangeItem
		wantErr string
	}{
		{name: "合法混合变更保留顺序并规范化输入", items: []AIChangeItem{create, update, rename, remove}},
		{
			name:    "先拒绝重名路径再检查操作类型",
			items:   []AIChangeItem{create, {Path: "MAIN.GO"}},
			wantErr: "duplicate path",
		},
		{
			name:    "不同路径不能重复修改同一节点",
			items:   []AIChangeItem{update, sameNode},
			wantErr: "touches node more than once",
		},
		{
			name:    "新增不能带已有文件版本",
			items:   []AIChangeItem{invalidCreate},
			wantErr: "existing file context",
		},
		{
			name:    "更新缺少基础哈希",
			items:   []AIChangeItem{missingHash},
			wantErr: "missing its base version",
		},
		{
			name:    "重命名不能只改变大小写",
			items:   []AIChangeItem{caseOnly},
			wantErr: "missing its source",
		},
		{
			name:    "删除不能附带空白代码",
			items:   []AIChangeItem{deleteWithCode},
			wantErr: "delete item",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			set := AIChangeSet{ConversationID: 1, MessageID: 2, ProjectID: 3, Items: tc.items}
			err := set.Prepare()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, AIChangeSetStatusDraft, set.Status)
			require.Equal(t, "Main.go", set.Items[0].Path)
			require.Equal(t, "go", set.Items[0].Language)
			require.Equal(t, "old.go", set.Items[2].SourcePath)
		})
	}
}
