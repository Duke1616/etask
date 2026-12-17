package input

import (
	"fmt"
	"strings"

	"github.com/Duke1616/etask/internal/domain"
)

type variableLayer struct {
	source domain.InputSource
	items  []domain.ExecutionVariable
}

func rawVariableLayer(source domain.InputSource, items []domain.RunnerVariable) variableLayer {
	return variableLayer{source: source, items: domain.NewExecutionVariables(items, nil)}
}

func normalizeVariables(layers []variableLayer) ([]domain.ExecutionVariable, error) {
	var items []domain.ExecutionVariable
	for _, layer := range layers {
		for _, item := range layer.items {
			item.Key = strings.TrimSpace(item.Key)
			if item.Key == "" {
				return nil, fmt.Errorf("%s 变量名称不能为空", layer.source)
			}
			if item.Origin.Source == "" {
				item.Origin.Source = layer.source
			}
			items = append(items, item)
		}
	}
	return items, nil
}
