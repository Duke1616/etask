package domain

import (
	"encoding/json"
	"slices"
)

type ExecutionVariable struct {
	RunnerVariable
	Origin InputOrigin
}

func (v ExecutionVariable) Override(next ExecutionVariable) ExecutionVariable {
	next.Secret = v.Secret || next.Secret
	next.Origin = v.Origin.ReplacedBy(next.Origin.Source)
	return next
}

// ExecutionVariableSet 保存按首次出现顺序排列的执行变量。
type ExecutionVariableSet struct {
	Items []ExecutionVariable
}

// MergeExecutionVariables 保留首次出现的位置，并用后续同名变量更新该位置。
func MergeExecutionVariables(items []ExecutionVariable) *ExecutionVariableSet {
	result := &ExecutionVariableSet{Items: []ExecutionVariable{}}
	positions := make(map[string]int, len(items))
	for _, item := range items {
		if position, exists := positions[item.Key]; exists {
			result.Items[position] = result.Items[position].Override(item)
			continue
		}
		positions[item.Key] = len(result.Items)
		result.Items = append(result.Items, item)
	}
	return result
}

func NewExecutionVariableSet(items []RunnerVariable, origins map[string]InputOrigin) *ExecutionVariableSet {
	return &ExecutionVariableSet{Items: NewExecutionVariables(items, origins)}
}

// NewExecutionVariables 给执行单元变量补上来源，来源表按原始键索引。
func NewExecutionVariables(items []RunnerVariable, origins map[string]InputOrigin) []ExecutionVariable {
	if items == nil {
		return nil
	}
	variables := make([]ExecutionVariable, len(items))
	for i, item := range items {
		variables[i] = ExecutionVariable{RunnerVariable: item, Origin: origins[item.Key]}
	}
	return variables
}

func (s ExecutionVariableSet) RunnerVariables() []RunnerVariable {
	if s.Items == nil {
		return nil
	}
	items := make([]RunnerVariable, len(s.Items))
	for i, item := range s.Items {
		items[i] = item.RunnerVariable
	}
	return items
}

// WithRunnerVariables 应用保持键和顺序的值转换，例如加解密。
func (s ExecutionVariableSet) WithRunnerVariables(items []RunnerVariable) ExecutionVariableSet {
	s.Items = slices.Clone(s.Items)
	for i, item := range items {
		s.Items[i].RunnerVariable = item
	}
	return s
}

// executionVariableSnapshot 兼容既有数据库快照和派发消息。
type executionVariableSnapshot struct {
	Items   []RunnerVariable       `json:"items"`
	Origins map[string]InputOrigin `json:"origins,omitempty"`
}

func (s ExecutionVariableSet) MarshalJSON() ([]byte, error) {
	snapshot := executionVariableSnapshot{Items: s.RunnerVariables()}
	for _, item := range s.Items {
		if item.Origin.Source != "" {
			if snapshot.Origins == nil {
				snapshot.Origins = make(map[string]InputOrigin)
			}
			snapshot.Origins[item.Key] = item.Origin
		}
	}
	return json.Marshal(snapshot)
}

func (s *ExecutionVariableSet) UnmarshalJSON(data []byte) error {
	var snapshot executionVariableSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return err
	}
	*s = *NewExecutionVariableSet(snapshot.Items, snapshot.Origins)
	return nil
}
