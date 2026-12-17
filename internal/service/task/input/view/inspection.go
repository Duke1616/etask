// Package view 把执行快照折叠成执行详情使用的脱敏输入展示。
package view

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/Duke1616/etask/internal/domain"
	runnerSvc "github.com/Duke1616/etask/internal/service/runner"
	taskinput "github.com/Duke1616/etask/internal/service/task/input"
	"github.com/samber/lo"
)

type InspectionRow struct {
	Key            string   `json:"key"`
	Group          string   `json:"group,omitempty"`
	Value          string   `json:"value,omitempty"`
	Secret         bool     `json:"secret,omitempty"`
	Source         string   `json:"source"`
	PreviousSource string   `json:"previous_source,omitempty"`
	Overridden     bool     `json:"overridden,omitempty"`
	Chain          []string `json:"chain,omitempty"`
}

func (row InspectionRow) withOrigin(origin domain.InputOrigin) InspectionRow {
	row.Source = origin.Source.Label()
	row.PreviousSource = previousLabel(origin)
	row.Overridden = origin.Overridden
	if len(origin.Chain) > 0 {
		row.Chain = lo.Map(origin.Chain, func(source domain.InputSource, _ int) string { return source.Label() })
	}
	return row
}

// previousLabel 取覆盖链上紧邻当前来源的上一层，供只认单层覆盖的调用方使用。
func previousLabel(origin domain.InputOrigin) string {
	if len(origin.Chain) < 2 {
		return ""
	}
	return origin.Chain[len(origin.Chain)-2].Label()
}

type Inspection struct {
	Parameters []InspectionRow `json:"parameters"`
	Variables  []InspectionRow `json:"variables"`
}

// EffectiveParameters 从本次快照读取实际下发的参数，兼容未提前合并手动覆盖的旧记录。
func EffectiveParameters(execution domain.TaskExecution) (map[string]string, *domain.ParameterOrigins) {
	var params map[string]string
	var origins *domain.ParameterOrigins
	switch {
	case execution.Task.GrpcConfig != nil:
		params = execution.Task.GrpcConfig.Params
		origins = execution.Task.GrpcConfig.InputOrigins
	case execution.Task.HTTPConfig != nil:
		params = execution.Task.HTTPConfig.Params
	}
	if origins == nil {
		legacy := make(map[string]string, len(params)+len(execution.ParamOverrides))
		maps.Copy(legacy, params)
		maps.Copy(legacy, execution.ParamOverrides)
		params = legacy
		origins = &domain.ParameterOrigins{}
	}
	return execution.WithScheduleOverrides(params), origins
}

// Inspect 使用历史快照构造脱敏的输入展示。
func Inspect(execution domain.TaskExecution) Inspection {
	params, origins := EffectiveParameters(execution)
	parameters := make([]InspectionRow, 0, len(params))
	for _, key := range slices.Sorted(maps.Keys(params)) {
		switch key {
		case "vars", "variables":
			continue
		case runnerSvc.ParameterKeyArgs:
			if fields := taskinput.ArgsObject(params[key]); fields != nil {
				parameters = append(parameters, inspectArgs(execution, fields, origins)...)
				continue
			}
		}
		row := InspectionRow{Key: key, Value: params[key]}
		parameters = append(parameters, row.withOrigin(parameterOrigin(execution, key, origins.Parameters[key])))
	}
	return Inspection{Parameters: parameters, Variables: inspectVariables(execution.Variables)}
}

func parameterOrigin(execution domain.TaskExecution, key string, origin domain.InputOrigin) domain.InputOrigin {
	if _, scheduled := execution.Task.ScheduleParams[key]; scheduled {
		return origin.ReplacedBy(domain.InputSourceScheduleOverride)
	}
	if _, manual := execution.ParamOverrides[key]; manual && origin.Source == "" {
		return origin.ReplacedBy(domain.InputSourceManualOverride)
	}
	return origin
}

func inspectArgs(execution domain.TaskExecution, fields map[string]json.RawMessage, origins *domain.ParameterOrigins) []InspectionRow {
	const argsKey = runnerSvc.ParameterKeyArgs
	argsOrigin := parameterOrigin(execution, argsKey, origins.Parameters[argsKey])
	_, scheduled := execution.Task.ScheduleParams[argsKey]
	rows := make([]InspectionRow, 0, len(fields))
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if execution.Source == domain.TaskExecutionSourceWorkflow && isWorkflowContext(key) {
			continue
		}
		origin := origins.Args[key]
		switch {
		case scheduled:
			origin = origin.ReplacedBy(domain.InputSourceScheduleOverride)
		case origin.Source == "":
			origin = argsOrigin
		}
		raw := fields[key]
		var value string
		if raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
			value = string(raw)
		}
		rows = append(rows, InspectionRow{Key: key, Group: argsKey, Value: value}.withOrigin(origin))
	}
	return rows
}

func inspectVariables(snapshot *domain.ExecutionVariableSet) []InspectionRow {
	if snapshot == nil {
		return []InspectionRow{}
	}
	rows := make([]InspectionRow, 0, len(snapshot.Items))
	for _, item := range snapshot.Items {
		row := InspectionRow{Key: item.Key, Secret: item.Secret}
		if !item.Secret {
			row.Value = item.Value
		}
		rows = append(rows, row.withOrigin(item.Origin))
	}
	return rows
}

func isWorkflowContext(key string) bool {
	switch key {
	case "user_info", "ticket_id", "process_inst_id":
		return true
	default:
		return false
	}
}
