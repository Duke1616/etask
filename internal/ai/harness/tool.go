package harness

import (
	"context"
	"sync"

	"github.com/Duke1616/etask/internal/ai"
)

// Tool 定义 Agent 可调用的受控工具接口。
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]any
	IsReadOnly() bool
	IsConcurrencySafe() bool
	ReturnDirectly() bool
	Execute(ctx context.Context, arguments string) (string, error)
}

// ToolRegistry 维护当前会话可用的工具集合。
type ToolRegistry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]Tool
}

// NewToolRegistry 创建工具注册表。
func NewToolRegistry(tools ...Tool) *ToolRegistry {
	r := &ToolRegistry{
		tools: make(map[string]Tool, len(tools)),
	}
	for _, t := range tools {
		r.Register(t)
	}
	return r
}

// Register 注册或覆盖一个工具。
func (r *ToolRegistry) Register(t Tool) {
	if t == nil || t.Name() == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[t.Name()]; !exists {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
}

// Find 按名称查找工具。
func (r *ToolRegistry) Find(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// Definitions 导出供模型使用的工具定义列表。
func (r *ToolRegistry) Definitions() []ai.Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]ai.Tool, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		defs = append(defs, ai.Tool{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Parameters(),
		})
	}
	return defs
}
