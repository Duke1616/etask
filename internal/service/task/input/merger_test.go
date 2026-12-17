package input

import (
	"encoding/json"
	"testing"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/pkg/variable"
	"github.com/stretchr/testify/require"
)

func TestMergeParameters(t *testing.T) {
	testCases := []struct {
		name      string
		defaults  map[string]json.RawMessage
		layers    []parameterLayer
		want      map[string]string
		wantArgs  map[string]domain.InputOrigin
		wantErr   bool
		errSubstr string
	}{
		{
			name: "多层优先级覆盖_由低到高_Runner默认值_任务参数_绑定参数_运行时覆盖",
			defaults: map[string]json.RawMessage{
				"region":  json.RawMessage(`"default"`),
				"retries": json.RawMessage(`3`),
			},
			layers: []parameterLayer{
				{source: domain.InputSourceTaskSnapshot, values: map[string]string{"region": "task", "name": "demo"}},
				{source: domain.InputSourceBinding, values: map[string]string{"region": "binding"}},
				{source: domain.InputSourceManualOverride, values: map[string]string{"region": "runtime"}},
			},
			want: map[string]string{
				"region": "runtime", "retries": "3", "name": "demo",
			},
		},
		{
			name: "仅任务参数与运行时覆盖",
			layers: []parameterLayer{
				{source: domain.InputSourceTaskSnapshot, values: map[string]string{"foo": "bar", "env": "dev"}},
				{source: domain.InputSourceManualOverride, values: map[string]string{"env": "test"}},
			},
			want: map[string]string{
				"foo": "bar", "env": "test",
			},
		},
		{
			name: "各来源叠加 args 字段并保留显式空值",
			defaults: map[string]json.RawMessage{
				"args": json.RawMessage(`{"region_id":"test-region-1","port":443,"enabled":true,"label":"默认","metadata":{"old":1},"id":9007199254740993}`),
			},
			layers: []parameterLayer{
				{source: domain.InputSourceTaskSnapshot, values: map[string]string{"args": `{"port":8443,"source_ip":"192.0.2.10","enabled":false}`, "limit": "web"}},
				{source: domain.InputSourceBinding, values: map[string]string{"args": `{"port":9443,"metadata":{"new":1},"label":""}`}},
				{source: domain.InputSourceManualOverride, values: map[string]string{"args": `{"port":0,"note":null}`, "limit": "web:&prod"}},
			},
			want: map[string]string{
				"args":  `{"enabled":false,"id":9007199254740993,"label":"","metadata":{"new":1},"note":null,"port":0,"region_id":"test-region-1","source_ip":"192.0.2.10"}`,
				"limit": "web:&prod",
			},
			wantArgs: map[string]domain.InputOrigin{
				"port": {Source: "MANUAL_OVERRIDE", Overridden: true,
					Chain: []domain.InputSource{"RUNNER_DEFAULT", "TASK_SNAPSHOT", "BINDING", "MANUAL_OVERRIDE"}},
				"region_id": {Source: "RUNNER_DEFAULT", Chain: []domain.InputSource{"RUNNER_DEFAULT"}},
				"source_ip": {Source: "TASK_SNAPSHOT", Chain: []domain.InputSource{"TASK_SNAPSHOT"}},
				"enabled": {Source: "TASK_SNAPSHOT", Overridden: true,
					Chain: []domain.InputSource{"RUNNER_DEFAULT", "TASK_SNAPSHOT"}},
				"label": {Source: "BINDING", Overridden: true,
					Chain: []domain.InputSource{"RUNNER_DEFAULT", "BINDING"}},
				"metadata": {Source: "BINDING", Overridden: true,
					Chain: []domain.InputSource{"RUNNER_DEFAULT", "BINDING"}},
				"id":   {Source: "RUNNER_DEFAULT", Chain: []domain.InputSource{"RUNNER_DEFAULT"}},
				"note": {Source: "MANUAL_OVERRIDE", Chain: []domain.InputSource{"MANUAL_OVERRIDE"}},
			},
		},
		{
			name:     "空对象保留默认字段",
			defaults: map[string]json.RawMessage{"args": json.RawMessage(`{"port":443}`)},
			layers: []parameterLayer{
				{source: domain.InputSourceTaskSnapshot, values: map[string]string{"args": "{}"}},
			},
			want:     map[string]string{"args": `{"port":443}`},
			wantArgs: map[string]domain.InputOrigin{"port": {Source: "RUNNER_DEFAULT", Chain: []domain.InputSource{"RUNNER_DEFAULT"}}},
		},
		{
			name:     "空字符串清空整段 args",
			defaults: map[string]json.RawMessage{"args": json.RawMessage(`{"port":443}`)},
			layers: []parameterLayer{
				{source: domain.InputSourceManualOverride, values: map[string]string{"args": ""}},
			},
			want:     map[string]string{"args": ""},
			wantArgs: map[string]domain.InputOrigin{},
		},
		{
			name:     "数组整段覆盖 args 对象",
			defaults: map[string]json.RawMessage{"args": json.RawMessage(`{"port":443}`)},
			layers: []parameterLayer{
				{source: domain.InputSourceTaskSnapshot, values: map[string]string{"args": `[1,2]`}},
			},
			want:     map[string]string{"args": `[1,2]`},
			wantArgs: map[string]domain.InputOrigin{},
		},
		{
			name: "Runner默认参数非法JSON报错",
			defaults: map[string]json.RawMessage{
				"broken": json.RawMessage(`{invalid-json`),
			},
			wantErr:   true,
			errSubstr: "默认参数 broken 非法",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, origins, err := mergeParameters(tc.defaults, tc.layers...)
			if tc.wantErr {
				require.Error(t, err)
				if tc.errSubstr != "" {
					require.ErrorContains(t, err, tc.errSubstr)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantArgs, origins.Args)
		})
	}
}

func TestMergeVariables(t *testing.T) {
	testCases := []struct {
		name      string
		layers    []variableLayer
		want      []variable.Item
		wantErr   bool
		errSubstr string
	}{
		{
			name: "多层覆盖与顺序稳定保持",
			layers: []variableLayer{
				rawVariableLayer(domain.InputSourceRunnerVariable, []variable.Item{{Key: "REGION", Value: "cn"}, {Key: "TOKEN", Value: "default", Secret: true}}),
				rawVariableLayer(domain.InputSourceTaskVariable, []variable.Item{{Key: "TOKEN", Value: "task", Secret: false}, {Key: "DEBUG", Value: "true"}}),
				rawVariableLayer(domain.InputSourceBindingVariable, []variable.Item{{Key: "TOKEN", Value: "binding", Secret: true}}),
			},
			want: []variable.Item{
				{Key: "REGION", Value: "cn"},
				{Key: "TOKEN", Value: "binding", Secret: true},
				{Key: "DEBUG", Value: "true"},
			},
		},
		{
			name: "同名覆盖保留底层Secret状态_防止安全降级",
			layers: []variableLayer{
				rawVariableLayer(domain.InputSourceRunnerVariable, []variable.Item{
					{Key: "PASSWORD", Value: "initial-secret", Secret: true},
				}),
				rawVariableLayer(domain.InputSourceTaskVariable, []variable.Item{
					{Key: "PASSWORD", Value: "overridden-value", Secret: false},
				}),
			},
			want: []variable.Item{
				{Key: "PASSWORD", Value: "overridden-value", Secret: true},
			},
		},
		{
			name: "拒绝空Key变量",
			layers: []variableLayer{
				rawVariableLayer(domain.InputSourceTaskVariable, []variable.Item{{Value: "invalid"}}),
			},
			wantErr:   true,
			errSubstr: "变量名称不能为空",
		},
		{
			name: "首尾空格被自动Trim",
			layers: []variableLayer{
				rawVariableLayer(domain.InputSourceTaskVariable, []variable.Item{{Key: "  TRIMMED_KEY  ", Value: "val"}}),
			},
			want: []variable.Item{
				{Key: "TRIMMED_KEY", Value: "val"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			items, err := normalizeVariables(tc.layers)
			if tc.wantErr {
				require.Error(t, err)
				if tc.errSubstr != "" {
					require.ErrorContains(t, err, tc.errSubstr)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, domain.MergeExecutionVariables(items).RunnerVariables())
		})
	}
}
