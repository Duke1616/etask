package task

import (
	"testing"
	"testing/synctest"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	repositorymocks "github.com/Duke1616/etask/internal/repository/mocks"
	"github.com/gotomicro/ego/core/elog"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestExecutionRunningReports(t *testing.T) {
	testCases := []struct {
		name   string
		source domain.TaskExecutionSource
	}{
		{name: "普通任务", source: domain.TaskExecutionSourceTask},
		{name: "代码预览", source: domain.TaskExecutionSourceCodebookPreview},
		{name: "工作流", source: domain.TaskExecutionSourceWorkflow},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				repo := repositorymocks.NewMockTaskExecutionRepository(gomock.NewController(t))
				service := executionService{repo: repo}
				execution := domain.TaskExecution{ID: 1, Source: tc.source, Status: domain.TaskExecutionStatusPrepare}
				state := domain.ExecutionState{ID: 1, Status: domain.TaskExecutionStatusRunning, RunningProgress: 10, ExecutorNodeID: "node-a"}
				repo.EXPECT().GetByID(ctx, state.ID).Return(execution, nil)
				repo.EXPECT().SetRunningState(ctx, state.ID, int32(10), "node-a").Return(nil)
				// 成功写入会异步读取快照用于广播，必须等它结束才能模拟下一次上报。
				repo.EXPECT().GetByID(gomock.Any(), state.ID).Return(execution, nil)
				require.NoError(t, service.UpdateState(ctx, state))
				synctest.Wait()

				execution.Status = domain.TaskExecutionStatusRunning
				state.RunningProgress = 60
				repo.EXPECT().GetByID(ctx, state.ID).Return(execution, nil)
				repo.EXPECT().UpdateRunningProgress(ctx, state.ID, int32(60), "node-a").Return(nil)
				repo.EXPECT().GetByID(gomock.Any(), state.ID).Return(execution, nil)
				require.NoError(t, service.UpdateState(ctx, state))
				synctest.Wait()
			})
		})
	}
}

func TestPreviewFailureReports(t *testing.T) {
	testCases := []struct {
		name     string
		reported domain.TaskExecutionStatus
	}{
		{name: "预览任务不能自行重试", reported: domain.TaskExecutionStatusFailedRetryable},
		{name: "预览任务不能重新调度", reported: domain.TaskExecutionStatusFailedRescheduled},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			repo := repositorymocks.NewMockTaskExecutionRepository(gomock.NewController(t))
			service := executionService{repo: repo, logger: elog.DefaultLogger}
			execution := domain.TaskExecution{ID: 1, Source: domain.TaskExecutionSourceCodebookPreview, Status: domain.TaskExecutionStatusRunning}
			repo.EXPECT().GetByID(ctx, execution.ID).Return(execution, nil).Times(2)
			repo.EXPECT().UpdateScheduleResult(ctx, execution.ID, []domain.TaskExecutionStatus{execution.Status},
				domain.TaskExecutionStatusFailed, int32(0), gomock.Any(), gomock.Nil(), "", "").Return(false, nil)
			err := service.UpdateState(ctx, domain.ExecutionState{ID: execution.ID, Status: tc.reported})
			require.ErrorIs(t, err, errs.ErrInvalidTaskExecutionStatus)
		})
	}
}
