package dao

import (
	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/errs"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetExecutionForInputScope(t *testing.T) {
	testCases := []struct {
		name          string
		requestID     string
		missingTenant bool
	}{
		{name: "任务参数按租户和执行 ID 查询"},
		{name: "工单快照限定工单来源和请求 ID", requestID: "workflow-test"},
		{name: "缺少租户时插件拒绝查询", missingTenant: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db, recorder := newTaskOverrideDryRunDB(t)
			dao := &GORMTaskExecutionDAO{db: db}
			ctx := t.Context()
			if !tc.missingTenant {
				ctx = ctxutil.WithTenantID(ctx, 7)
			}
			_, err := dao.GetExecutionForInput(ctx, 42, tc.requestID)
			if tc.missingTenant {
				require.ErrorIs(t, err, errs.ErrExecutionNotFound)
				require.ErrorContains(t, err, "缺失有效租户上下文")
				require.NotContains(t, recorder.statement, "SELECT")
				return
			}
			require.NoError(t, err)
			require.Contains(t, recorder.statement, "tenant_id = 7")
			require.Contains(t, recorder.statement, "id = 42")
			if tc.requestID != "" {
				require.Contains(t, recorder.statement, "source = 'WORKFLOW' AND BINARY request_id = 'workflow-test'")
			} else {
				require.NotContains(t, recorder.statement, "request_id")
			}
		})
	}
}
