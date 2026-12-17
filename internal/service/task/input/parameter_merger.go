package input

import (
	"encoding/json"
	"fmt"
	"maps"

	"github.com/Duke1616/etask/internal/domain"
	runnerSvc "github.com/Duke1616/etask/internal/service/runner"
)

type parameterLayer struct {
	source domain.InputSource
	values map[string]string
}

// mergeParameters 从低到高叠加各层，同时记录参数和 args 字段的来源。
func mergeParameters(runnerDefaults map[string]json.RawMessage, layers ...parameterLayer) (map[string]string, *domain.ParameterOrigins, error) {
	defaults, err := runnerSvc.ParameterDefaultValues(runnerDefaults)
	if err != nil {
		return nil, nil, err
	}
	layers = append([]parameterLayer{{source: domain.InputSourceRunnerDefault, values: defaults}}, layers...)

	merged := make(map[string]string)
	origins := &domain.ParameterOrigins{Parameters: make(map[string]domain.InputOrigin)}
	for _, layer := range layers {
		for key, value := range layer.values {
			merged[key] = value
			origins.Parameters[key] = origins.Parameters[key].ReplacedBy(layer.source)
		}
	}

	if _, exists := merged[runnerSvc.ParameterKeyArgs]; exists {
		merged[runnerSvc.ParameterKeyArgs], origins.Args, err = mergeArgs(layers)
		if err != nil {
			return nil, nil, err
		}
	}
	return merged, origins, nil
}

// mergeArgs 只合并末尾连续的 JSON 对象层；遇到空值或非对象时由该层整段覆盖，其下已累积的内容丢弃。
func mergeArgs(layers []parameterLayer) (string, map[string]domain.InputOrigin, error) {
	var raw string
	var fields map[string]json.RawMessage
	var origins map[string]domain.InputOrigin
	var merged bool
	for _, layer := range layers {
		value, exists := layer.values[runnerSvc.ParameterKeyArgs]
		if !exists {
			continue
		}
		raw = value
		next := ArgsObject(value)
		if next == nil {
			fields, origins, merged = nil, make(map[string]domain.InputOrigin), false
			continue
		}
		if fields == nil {
			fields = next
			origins = make(map[string]domain.InputOrigin, len(next))
		} else {
			maps.Copy(fields, next)
			merged = true
		}
		for key := range next {
			origins[key] = origins[key].ReplacedBy(layer.source)
		}
	}
	if !merged {
		return raw, origins, nil
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", nil, fmt.Errorf("序列化合并后的 args 失败: %w", err)
	}
	return string(encoded), origins, nil
}

// ArgsObject 解析 args 字段，非法 JSON 和非对象值都返回 nil。
func ArgsObject(value string) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(value), &fields) != nil {
		return nil
	}
	return fields
}
