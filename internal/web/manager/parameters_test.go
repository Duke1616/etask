package manager

import (
	"net/http/httptest"
	"testing"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/errs"
	taskmocks "github.com/Duke1616/etask/internal/service/task/mocks"
	"github.com/ecodeclub/ginx"
	"github.com/gin-gonic/gin"
	"go.uber.org/mock/gomock"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestToExecutionParametersVO(t *testing.T) {
	execution := domain.TaskExecution{
		ID: 42,
		Task: domain.Task{
			GrpcConfig: &domain.GrpcConfig{Params: map[string]string{
				"zeta":   "task",
				"region": "task-region",
			}},
			ScheduleParams: map[string]string{
				"region": "schedule-region",
				"page":   "2",
			},
			MaxExecutionSeconds: 300,
		},
		ParamOverrides: map[string]string{
			"zeta": "manual",
		},
	}

	got := toExecutionParametersVO(execution)
	require.Equal(t, int64(42), got.ExecutionID)
	require.Equal(t, 1, got.ManualOverrideCount)
	require.Equal(t, 2, got.ScheduleOverrideCount)
	require.Equal(t, []string{"page", "region", "zeta"},
		[]string{got.Parameters[0].Key, got.Parameters[1].Key, got.Parameters[2].Key})

	byKey := make(map[string]ExecutionParameterVO, len(got.Parameters))
	for _, parameter := range got.Parameters {
		byKey[parameter.Key] = parameter
	}
	require.Equal(t, "schedule-region", byKey["region"].Value)
	require.Equal(t, "SCHEDULE_OVERRIDE", byKey["region"].Source)
	require.True(t, byKey["region"].ScheduleOverride)
	require.Equal(t, "manual", byKey["zeta"].Value)
	require.Equal(t, "MANUAL_OVERRIDE", byKey["zeta"].Source)
	require.True(t, byKey["zeta"].ManualOverride)
}

func TestToExecutionParametersVOHandlesEmptySnapshot(t *testing.T) {
	got := toExecutionParametersVO(domain.TaskExecution{ID: 7})
	require.Equal(t, int64(7), got.ExecutionID)
	require.Empty(t, got.Parameters)
	require.Zero(t, got.ManualOverrideCount)
	require.Zero(t, got.ScheduleOverrideCount)
}

func TestToExecutionParametersVOMasksSecretVariables(t *testing.T) {
	got := toExecutionParametersVO(domain.TaskExecution{
		ID: 8,
		Variables: domain.NewExecutionVariableSet([]domain.RunnerVariable{
			{Key: "public", Value: "visible"},
			{Key: "token", Value: "top-secret", Secret: true},
		}, nil),
	})
	byKey := make(map[string]ExecutionParameterVO, len(got.Parameters))
	for _, parameter := range got.Parameters {
		byKey[parameter.Key] = parameter
	}
	require.Equal(t, `[{"key":"public","value":"visible","secret":false},{"key":"token","value":"[已脱敏]","secret":true}]`, byKey["variables"].Value)
	require.NotContains(t, byKey["variables"].Value, "top-secret")
}

func TestExecutionParametersTenantScope(t *testing.T) {
	testCases := []struct {
		name     string
		tenantID int64
		allowed  bool
	}{
		{"同租户返回输入快照", 7, true},
		{"跨租户拒绝返回参数", 8, false},
		{"缺少租户时拒绝查询", 0, false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			service := taskmocks.NewMockExecutionService(gomock.NewController(t))
			if tc.allowed {
				service.EXPECT().FindExecutionForInput(gomock.Any(), int64(42), "").Return(domain.TaskExecution{ID: 42, TenantID: 7}, nil)
			} else {
				service.EXPECT().FindExecutionForInput(gomock.Any(), int64(42), "").Return(domain.TaskExecution{}, errs.ErrExecutionNotFound)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("GET", "/executions/42/parameters", nil)
			if tc.tenantID > 0 {
				ctx.Request = ctx.Request.WithContext(ctxutil.WithTenantID(ctx.Request.Context(), tc.tenantID))
			}
			ctx.Params = gin.Params{{Key: "id", Value: "42"}}
			handler := Handler{execSvc: service}
			result, err := handler.ExecutionParameters(&ginx.Context{Context: ctx})
			if !tc.allowed {
				require.ErrorIs(t, err, errs.ErrExecutionNotFound)
				require.Nil(t, result.Data)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, result.Data.(ExecutionParametersVO).Input)
		})
	}
}
