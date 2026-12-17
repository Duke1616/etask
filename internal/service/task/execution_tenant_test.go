package task

import (
	"testing"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	repositorymocks "github.com/Duke1616/etask/internal/repository/mocks"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestFindExecutionForInputUsesContextTenant(t *testing.T) {
	testCases := []struct {
		name     string
		tenantID int64
	}{
		{name: "从上下文传递租户", tenantID: 7},
		{name: "透传查询层的租户拒绝"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := repositorymocks.NewMockTaskExecutionRepository(gomock.NewController(t))
			service := &executionService{repo: repo}
			ctx := t.Context()
			if tc.tenantID > 0 {
				ctx = ctxutil.WithTenantID(ctx, tc.tenantID)
				repo.EXPECT().GetExecutionForInput(ctx, int64(42), "workflow-test").
					Return(domain.TaskExecution{ID: 42}, nil)
			} else {
				repo.EXPECT().GetExecutionForInput(ctx, int64(42), "workflow-test").Return(domain.TaskExecution{}, errs.ErrExecutionNotFound)
			}
			execution, err := service.FindExecutionForInput(ctx, 42, "workflow-test")
			if tc.tenantID == 0 {
				require.ErrorIs(t, err, errs.ErrExecutionNotFound)
				return
			}
			require.NoError(t, err)
			require.Equal(t, int64(42), execution.ID)
		})
	}
}
