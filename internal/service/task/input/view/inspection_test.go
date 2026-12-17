package view

import (
	"encoding/json"
	"testing"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestInspect(t *testing.T) {
	testCases := []struct {
		name       string
		execution  domain.TaskExecution
		parameters []InspectionRow
		variables  []InspectionRow
	}{
		{
			name: "工单展示最终字段并折叠系统上下文",
			execution: domain.TaskExecution{
				Source: domain.TaskExecutionSourceWorkflow,
				Task: domain.Task{GrpcConfig: &domain.GrpcConfig{
					Params: map[string]string{"args": `{"port":8443,"ticket_id":17,"user_info":"test","region":"test-region"}`},
					InputOrigins: &domain.ParameterOrigins{Args: map[string]domain.InputOrigin{
						"port":   {Source: "WORKFLOW_INPUT", Overridden: true, Chain: []domain.InputSource{"RUNNER_DEFAULT", "WORKFLOW_INPUT"}},
						"region": {Source: "RUNNER_DEFAULT", Chain: []domain.InputSource{"RUNNER_DEFAULT"}},
					}},
				}},
			},
			parameters: []InspectionRow{
				{Key: "port", Group: "args", Value: "8443", Source: "本次传入", Overridden: true, PreviousSource: "默认参数",
					Chain: []string{"默认参数", "本次传入"}},
				{Key: "region", Group: "args", Value: "test-region", Source: "默认参数", Chain: []string{"默认参数"}},
			},
		},
		{
			name: "试运行输入和请求变量使用同一展示来源",
			execution: domain.TaskExecution{
				Source: domain.TaskExecutionSourceCodebookPreview,
				Task: domain.Task{GrpcConfig: &domain.GrpcConfig{
					Params: map[string]string{"args": `{"mode":"test"}`},
					InputOrigins: &domain.ParameterOrigins{Args: map[string]domain.InputOrigin{
						"mode": {Source: domain.InputSourceRequestInput},
					}},
				}},
				Variables: domain.NewExecutionVariableSet([]domain.RunnerVariable{{Key: "MODE", Value: "test"}}, map[string]domain.InputOrigin{
					"MODE": {Source: domain.InputSourceRequestVariable},
				}),
			},
			parameters: []InspectionRow{{Key: "mode", Group: "args", Value: "test", Source: "本次传入"}},
			variables:  []InspectionRow{{Key: "MODE", Value: "test", Source: "本次传入"}},
		},
		{
			name: "绑定参数和变量使用同一展示来源并保留任务配置覆盖关系",
			execution: domain.TaskExecution{
				Source: domain.TaskExecutionSourceTask,
				Task: domain.Task{GrpcConfig: &domain.GrpcConfig{
					Params: map[string]string{"mode": "test"},
					InputOrigins: &domain.ParameterOrigins{Parameters: map[string]domain.InputOrigin{
						"mode": {Source: domain.InputSourceBinding, Overridden: true,
							Chain: []domain.InputSource{domain.InputSourceTaskSnapshot, domain.InputSourceBinding}},
					}},
				}},
				Variables: domain.NewExecutionVariableSet([]domain.RunnerVariable{{Key: "MODE", Value: "test"}}, map[string]domain.InputOrigin{
					"MODE": {Source: domain.InputSourceBindingVariable, Overridden: true,
						Chain: []domain.InputSource{domain.InputSourceTaskVariable, domain.InputSourceBindingVariable}},
				}),
			},
			parameters: []InspectionRow{{Key: "mode", Value: "test", Source: "绑定解析", PreviousSource: "任务配置", Overridden: true,
				Chain: []string{"任务配置", "绑定解析"}}},
			variables: []InspectionRow{{Key: "MODE", Value: "test", Source: "绑定解析", PreviousSource: "任务配置", Overridden: true,
				Chain: []string{"任务配置", "绑定解析"}}},
		},
		{
			name: "旧执行快照保留调度覆盖并标记未知来源",
			execution: domain.TaskExecution{
				Task: domain.Task{
					GrpcConfig:     &domain.GrpcConfig{Params: map[string]string{"limit": "test", "args": `{"port":443}`}},
					ScheduleParams: map[string]string{"limit": "latest-test"},
				},
			},
			parameters: []InspectionRow{
				{Key: "port", Group: "args", Value: "443"},
				{Key: "limit", Value: "latest-test", Source: "调度覆盖", Chain: []string{"调度覆盖"}},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			execution := tc.execution
			if execution.Variables == nil {
				execution.Variables = domain.NewExecutionVariableSet([]domain.RunnerVariable{{Key: "TOKEN", Value: "fake-secret", Secret: true}}, map[string]domain.InputOrigin{
					"TOKEN": {Source: domain.InputSourceRunnerVariable, Overridden: true,
						Chain: []domain.InputSource{domain.InputSourceGlobalVariable, domain.InputSourceRunnerVariable}},
				})
			}
			view := Inspect(execution)
			require.Equal(t, tc.parameters, view.Parameters)
			expectedVariables := tc.variables
			if expectedVariables == nil {
				expectedVariables = []InspectionRow{{Key: "TOKEN", Secret: true, Source: "私有变量", Overridden: true, PreviousSource: "全局变量",
					Chain: []string{"全局变量", "私有变量"}}}
			}
			require.Equal(t, expectedVariables, view.Variables)
			encoded, err := json.Marshal(view)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "fake-secret")
		})
	}
}
