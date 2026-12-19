package dao

import (
	"testing"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/stretchr/testify/require"
)

func TestProjectChangePlanRejectsConflicts(t *testing.T) {
	paths := map[string]*codebookImportNode{
		"main.go": {entity: Codebook{ID: 7, Kind: domain.CodebookKindFile.String(), CurrentVersionID: 3}},
	}
	create := CodebookProjectChange{
		Operation: domain.CodebookChangeOperationCreate.String(), Path: "new.go", Code: "package main",
	}
	testCases := []struct {
		name    string
		change  CodebookProjectChange
		wantErr error
	}{
		{
			name:    "新建路径与已有文件仅大小写不同",
			change:  CodebookProjectChange{Operation: domain.CodebookChangeOperationCreate.String(), Path: "Main.go"},
			wantErr: errs.ErrCodebookNameConflict,
		},
		{
			name:    "重命名优先检查目标路径占用",
			change:  CodebookProjectChange{Operation: domain.CodebookChangeOperationRename.String(), SourcePath: "missing.go", Path: "main.go"},
			wantErr: errs.ErrCodebookNameConflict,
		},
		{
			name: "更新基于过期版本",
			change: CodebookProjectChange{
				Operation: domain.CodebookChangeOperationUpdate.String(), Path: "main.go", NodeID: 7, ExpectedCurrentVersionID: 2,
			},
			wantErr: errs.ErrCodebookVersionConflict,
		},
		{
			name: "删除时路径已指向不同节点",
			change: CodebookProjectChange{
				Operation: domain.CodebookChangeOperationDelete.String(), Path: "main.go", NodeID: 8, ExpectedCurrentVersionID: 3,
			},
			wantErr: errs.ErrCodebookVersionConflict,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db, recorder := newProjectQueryRecorder(t)
			plan, err := planProjectChanges(db, paths, []CodebookProjectChange{create, tc.change})
			require.ErrorIs(t, err, tc.wantErr)
			require.Nil(t, plan, "冲突时不能返回可部分执行的计划")
			require.Empty(t, recorder.statement, "目录快照已能判断冲突，不应再访问数据库")
		})
	}
}

func TestResolveReplayedChanges(t *testing.T) {
	rename := CodebookProjectChange{
		Operation:  domain.CodebookChangeOperationRename.String(),
		SourcePath: "old.go", Path: "Main.go", NodeID: 7, ExpectedCurrentVersionID: 3,
	}
	paths := map[string]*codebookImportNode{
		"main.go": {entity: Codebook{ID: 7, Kind: domain.CodebookKindFile.String(), CurrentVersionID: 3}},
	}
	stale := rename
	stale.ExpectedCurrentVersionID = 2
	other := rename
	other.NodeID = 8
	missing := rename
	missing.Path = "missing.go"
	testCases := []struct {
		name    string
		changes []CodebookProjectChange
		wantErr error
	}{
		{name: "同一节点已改名且版本未变", changes: []CodebookProjectChange{rename}},
		{name: "目标路径缺失", changes: []CodebookProjectChange{missing}, wantErr: errs.ErrCodebookVersionConflict},
		{name: "目标路径被其他节点占用", changes: []CodebookProjectChange{other}, wantErr: errs.ErrCodebookVersionConflict},
		{name: "改名后内容版本已变", changes: []CodebookProjectChange{stale}, wantErr: errs.ErrCodebookVersionConflict},
		{name: "后续变更冲突时整批失败", changes: []CodebookProjectChange{rename, missing}, wantErr: errs.ErrCodebookVersionConflict},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db, recorder := newProjectQueryRecorder(t)
			got, err := resolveReplayedChanges(db, tc.changes, paths)
			require.ErrorIs(t, err, tc.wantErr)
			require.Empty(t, recorder.statement)
			if tc.wantErr != nil {
				require.Nil(t, got)
				return
			}
			require.Equal(t, []CodebookProjectChangeResult{{
				Operation: rename.Operation, Path: "Main.go", SourcePath: "old.go", NodeID: 7, VersionID: 3,
			}}, got)
		})
	}
}
