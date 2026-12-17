// Package input 组装一次任务执行使用的参数和变量。
package input

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	runnerSvc "github.com/Duke1616/etask/internal/service/runner"
	taskbinding "github.com/Duke1616/etask/internal/service/task/binding"
)

//go:generate go tool mockgen -source=./assembler.go -package=inputmocks -destination=./mocks/assembler.mock.go -typed

type AssembleResult struct {
	Task      domain.Task
	Variables *domain.ExecutionVariableSet
}

type ResolvedInput struct {
	Params    map[string]string
	Origins   *domain.ParameterOrigins
	Variables *domain.ExecutionVariableSet
}

// RunnerRequest 描述直接调用 Runner 时提供的临时参数和变量。
type RunnerRequest struct {
	Params    map[string]string
	Variables []domain.RunnerVariable
	Source    domain.InputSource
}

type ExecutionInputAssembler interface {
	Assemble(ctx context.Context, task domain.Task) (AssembleResult, error)
	AssembleRunner(spec domain.RunnerExecutionSpec, request RunnerRequest) (ResolvedInput, error)
}

type executionInputAssembler struct {
	runnerSvc runnerSvc.Service
	resolvers *taskbinding.Registry
}

func NewExecutionInputAssembler(runnerService runnerSvc.Service,
	resolvers *taskbinding.Registry) ExecutionInputAssembler {
	return &executionInputAssembler{runnerSvc: runnerService, resolvers: resolvers}
}

func (a *executionInputAssembler) Assemble(ctx context.Context, task domain.Task) (AssembleResult, error) {
	config := task.GrpcConfig
	if config == nil {
		if task.RunnerID != 0 {
			return AssembleResult{}, errors.New("引用执行单元的任务缺少 gRPC 配置")
		}
		return AssembleResult{Task: task}, nil
	}

	input, err := a.mergeTaskInput(ctx, task)
	if err != nil {
		return AssembleResult{}, err
	}
	snapshot := *config
	snapshot.Params = input.Params
	snapshot.InputOrigins = input.Origins
	task.GrpcConfig = &snapshot
	task.Metadata = maps.Clone(task.Metadata)
	task.PendingParamOverrides = maps.Clone(task.PendingParamOverrides)
	if len(input.Variables.Items) == 0 {
		input.Variables = nil
	}
	return AssembleResult{Task: task, Variables: input.Variables}, nil
}

// taskLayers 描述一条任务路径上各层的叠加顺序，defaults 为执行单元默认参数。
type taskLayers struct {
	defaults   map[string]json.RawMessage
	parameters []parameterLayer
	variables  []variableLayer
}

func (a *executionInputAssembler) mergeTaskInput(ctx context.Context, task domain.Task) (ResolvedInput, error) {
	var layers taskLayers
	var err error
	if task.RunnerID != 0 {
		layers, err = a.runnerLayers(ctx, task)
	} else {
		layers, err = a.bindingLayers(ctx, task)
	}
	if err != nil {
		return ResolvedInput{}, err
	}
	return resolve(layers.defaults, layers.parameters, layers.variables, nil)
}

// runnerLayers 引用执行单元的任务：参数为执行单元默认值 < 任务快照 < 手动覆盖，变量为私有变量 < 任务变量。
func (a *executionInputAssembler) runnerLayers(ctx context.Context, task domain.Task) (taskLayers, error) {
	spec, err := a.runnerSvc.FindForExecution(ctx, task.RunnerID)
	if err != nil {
		return taskLayers{}, fmt.Errorf("查询执行单元失败: %w", err)
	}
	if spec.Runner.Action != domain.RunnerActionRegistered {
		return taskLayers{}, errors.New("执行单元未启用")
	}
	config := task.GrpcConfig
	return taskLayers{
		defaults: spec.Runner.ParameterDefaults,
		parameters: []parameterLayer{
			{source: domain.InputSourceTaskSnapshot, values: config.Params},
			{source: domain.InputSourceManualOverride, values: task.PendingParamOverrides},
		},
		variables: []variableLayer{
			{source: domain.InputSourceRunnerVariable, items: spec.Variables.Items},
			rawVariableLayer(domain.InputSourceTaskVariable, config.Variables),
		},
	}, nil
}

// bindingLayers 原生任务：参数为任务快照 < 绑定解析 < 手动覆盖，变量为任务变量 < 绑定变量。
func (a *executionInputAssembler) bindingLayers(ctx context.Context, task domain.Task) (taskLayers, error) {
	config := task.GrpcConfig
	binding, err := a.resolvers.Resolve(ctx, config.HandlerName, config.Params, task.Metadata)
	if err != nil {
		return taskLayers{}, err
	}
	return taskLayers{
		parameters: []parameterLayer{
			{source: domain.InputSourceTaskSnapshot, values: config.Params},
			{source: domain.InputSourceBinding, values: binding.Parameters},
			{source: domain.InputSourceManualOverride, values: task.PendingParamOverrides},
		},
		variables: []variableLayer{
			rawVariableLayer(domain.InputSourceTaskVariable, config.Variables),
			rawVariableLayer(domain.InputSourceBindingVariable, binding.Variables),
		},
	}, nil
}

func (a *executionInputAssembler) AssembleRunner(spec domain.RunnerExecutionSpec, request RunnerRequest) (ResolvedInput, error) {
	return resolve(spec.Runner.ParameterDefaults,
		[]parameterLayer{{source: request.Source, values: request.Params}},
		[]variableLayer{{source: domain.InputSourceRunnerVariable, items: spec.Variables.Items}, rawVariableLayer(domain.InputSourceRequestVariable, request.Variables)},
		normalizeArgs,
	)
}

// resolve 从低到高叠加各层。refine 在参数合并后、变量合并前执行，nil 表示该路径不需要额外规范化。
func resolve(defaults map[string]json.RawMessage, parameters []parameterLayer, variables []variableLayer,
	refine func(params map[string]string) error) (ResolvedInput, error) {
	params, origins, err := mergeParameters(defaults, parameters...)
	if err != nil {
		return ResolvedInput{}, err
	}
	if refine != nil {
		if err = refine(params); err != nil {
			return ResolvedInput{}, err
		}
	}
	items, err := normalizeVariables(variables)
	if err != nil {
		return ResolvedInput{}, err
	}
	return ResolvedInput{Params: params, Origins: origins, Variables: domain.MergeExecutionVariables(items)}, nil
}

// normalizeArgs 要求直接调用 Runner 时 args 是合法 JSON；任务路径不适用，空串在那边表示清空整段 args。
func normalizeArgs(params map[string]string) error {
	args := strings.TrimSpace(params[runnerSvc.ParameterKeyArgs])
	switch {
	case args == "":
		args = "{}"
	case !json.Valid([]byte(args)):
		return errs.ErrInvalidExecutionArgs
	}
	params[runnerSvc.ParameterKeyArgs] = args
	return nil
}
