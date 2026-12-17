package domain

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExecutionVariableSnapshotCompatibility(t *testing.T) {
	testCases := []struct {
		name   string
		raw    string
		origin InputOrigin
	}{
		{"旧快照无来源", `{"items":[{"key":"TOKEN","value":"fake-ciphertext","secret":true}]}`, InputOrigin{}},
		{"旧快照带覆盖来源", `{"items":[{"key":"TOKEN","value":"fake-ciphertext","secret":true}],"origins":{"TOKEN":{"source":"TASK_VARIABLE","overridden":true,"chain":["RUNNER_VARIABLE","TASK_VARIABLE"]}}}`,
			InputOrigin{Source: InputSourceTaskVariable, Overridden: true,
				Chain: []InputSource{InputSourceRunnerVariable, InputSourceTaskVariable}}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var set ExecutionVariableSet
			require.NoError(t, json.Unmarshal([]byte(tc.raw), &set))
			require.Equal(t, []ExecutionVariable{{
				RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "fake-ciphertext", Secret: true},
				Origin:         tc.origin,
			}}, set.Items)
			encoded, err := json.Marshal(set)
			require.NoError(t, err)
			require.JSONEq(t, tc.raw, string(encoded))
		})
	}
}

func TestMergeExecutionVariables(t *testing.T) {
	testCases := []struct {
		name  string
		items []ExecutionVariable
		want  []ExecutionVariable
	}{
		{
			name: "首次出现定序_同名原地覆盖且密文不降级",
			items: []ExecutionVariable{
				{RunnerVariable: RunnerVariable{Key: "REGION", Value: "cn"}, Origin: InputOrigin{Source: InputSourceGlobalVariable}},
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "global", Secret: true}, Origin: InputOrigin{Source: InputSourceGlobalVariable}},
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "runner"}, Origin: InputOrigin{Source: InputSourceRunnerVariable}},
			},
			want: []ExecutionVariable{
				{RunnerVariable: RunnerVariable{Key: "REGION", Value: "cn"}, Origin: InputOrigin{Source: InputSourceGlobalVariable}},
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "runner", Secret: true}, Origin: InputOrigin{
					Source: InputSourceRunnerVariable, Overridden: true,
					Chain: []InputSource{InputSourceGlobalVariable, InputSourceRunnerVariable},
				}},
			},
		},
		{
			name: "多层覆盖保留完整来源链",
			items: []ExecutionVariable{
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "global"}, Origin: InputOrigin{Source: InputSourceGlobalVariable}},
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "runner"}, Origin: InputOrigin{Source: InputSourceRunnerVariable}},
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "task"}, Origin: InputOrigin{Source: InputSourceTaskVariable}},
			},
			want: []ExecutionVariable{
				{RunnerVariable: RunnerVariable{Key: "TOKEN", Value: "task"}, Origin: InputOrigin{
					Source: InputSourceTaskVariable, Overridden: true,
					Chain: []InputSource{InputSourceGlobalVariable, InputSourceRunnerVariable, InputSourceTaskVariable},
				}},
			},
		},
		{
			name:  "空输入返回空集合",
			items: nil,
			want:  []ExecutionVariable{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, MergeExecutionVariables(tc.items).Items)
		})
	}
}
