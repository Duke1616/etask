// Package input 负责组装任务执行阶段使用的最终参数和变量。
package input

import (
	"encoding/json"
	"fmt"
	"maps"

	runnerSvc "github.com/Duke1616/etask/internal/service/runner"
)

// ParameterMergeInput 描述参数的各个来源。
// 来源优先级从低到高依次为 Runner 默认值、任务参数、绑定参数、运行时覆盖。
type ParameterMergeInput struct {
	RunnerDefaults   map[string]json.RawMessage
	TaskParams       map[string]string
	BindingParams    map[string]string
	RuntimeOverrides map[string]string
}

// ParameterMerger 合并执行阶段使用的普通参数。
type ParameterMerger struct{}

// Merge 按 Runner 默认值、任务参数、绑定参数、运行时覆盖的顺序合并参数。
func (ParameterMerger) Merge(input ParameterMergeInput) (map[string]string, error) {
	merged, err := runnerSvc.MergeParameterDefaults(input.RunnerDefaults, nil)
	if err != nil {
		return nil, err
	}
	layers := []map[string]string{input.TaskParams, input.BindingParams, input.RuntimeOverrides}
	for _, layer := range layers {
		if err := applyParameterLayer(merged, layer); err != nil {
			return nil, err
		}
	}
	return merged, nil
}

func applyParameterLayer(params, layer map[string]string) error {
	previousArgs := params[runnerSvc.ParameterKeyArgs]
	maps.Copy(params, layer)
	nextArgs, exists := layer[runnerSvc.ParameterKeyArgs]
	if !exists || previousArgs == "" {
		return nil
	}
	args, err := mergeArgs(previousArgs, nextArgs)
	if err != nil {
		return err
	}
	params[runnerSvc.ParameterKeyArgs] = args
	return nil
}

// mergeArgs 只合并两个 JSON 对象的顶层字段，保留其他入参类型和显式清空的覆盖语义。
func mergeArgs(base, override string) (string, error) {
	var defaults, fields map[string]json.RawMessage
	if json.Unmarshal([]byte(base), &defaults) != nil || defaults == nil {
		return override, nil
	}
	if json.Unmarshal([]byte(override), &fields) != nil || fields == nil {
		return override, nil
	}
	maps.Copy(defaults, fields)
	encoded, err := json.Marshal(defaults)
	if err != nil {
		return "", fmt.Errorf("序列化合并后的 args 失败: %w", err)
	}
	return string(encoded), nil
}
