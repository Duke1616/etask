package codeassist

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/Duke1616/etask/internal/domain"
)

// stepRecorder 实现 harness.LoopObserver，专注于将通用生命周期事件
// 映射为前端结构化步骤轨迹（message.step）与 AIMessage.Steps 持久化快照。
// 日志观测已正交拆分为 harness.LoggingObserver，二者通过 WithObservers 组合。
type stepRecorder struct {
	messageID int64
	emit      EventEmitter

	seq        atomic.Int64
	mu         sync.Mutex
	steps      []domain.AIMessageStep
	index      map[string]int
	modelSteps map[int]string
	toolSteps  map[string]string
}

func newStepRecorder(messageID int64, emit EventEmitter) *stepRecorder {
	return &stepRecorder{
		messageID:  messageID,
		emit:       emit,
		index:      make(map[string]int),
		modelSteps: make(map[int]string),
		toolSteps:  make(map[string]string),
	}
}

func (r *stepRecorder) OnModelStart(_ context.Context, step int, model string) error {
	title := fmt.Sprintf("第 %d 轮模型推理", step)
	created, err := r.startStep(domain.AIMessageStepKindThinking, model, title, false)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.modelSteps[step] = created.ID
	r.mu.Unlock()
	return nil
}

func (r *stepRecorder) OnModelEnd(_ context.Context, res harness.ModelStepResult) error {
	r.mu.Lock()
	stepID := r.modelSteps[res.Step]
	delete(r.modelSteps, res.Step)
	r.mu.Unlock()
	if stepID == "" {
		return nil
	}

	status := domain.AIMessageStepStatusCompleted
	summary := ""
	if res.Usage.InputTokens > 0 || res.Usage.OutputTokens > 0 {
		summary = fmt.Sprintf("in:%d out:%d", res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if res.Err != nil {
		status = domain.AIMessageStepStatusFailed
		summary = truncateStepSummary(res.Err.Error(), 120)
	}
	r.finishStep(stepID, status, res.DurationMs, summary)
	return nil
}

func (r *stepRecorder) OnToolStart(_ context.Context, call ai.ToolCall, tool harness.Tool) error {
	kind, title := resolveToolStepMeta(call, tool)
	created, err := r.startStep(kind, call.Name, title, true)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.toolSteps[toolCallStepKey(call)] = created.ID
	r.mu.Unlock()
	return nil
}

func (r *stepRecorder) OnToolEnd(_ context.Context, res harness.ToolStepResult, tool harness.Tool) error {
	r.mu.Lock()
	key := toolCallStepKey(res.Call)
	stepID := r.toolSteps[key]
	delete(r.toolSteps, key)
	r.mu.Unlock()
	if stepID == "" {
		return nil
	}

	status, summary := classifyToolResultStatus(res, tool)
	r.finishStep(stepID, status, res.DurationMs, summary)
	return nil
}

func resolveToolStepMeta(call ai.ToolCall, tool harness.Tool) (domain.AIMessageStepKind, string) {
	if describer, ok := tool.(harness.StepDescriber); ok {
		kindStr, title := describer.DescribeStep(call.Arguments)
		kind := domain.AIMessageStepKindTool
		if kindStr == string(domain.AIMessageStepKindSkill) {
			kind = domain.AIMessageStepKindSkill
		}
		if strings.TrimSpace(title) != "" {
			return kind, title
		}
		return kind, "正在执行工具：" + call.Name
	}
	return domain.AIMessageStepKindTool, "正在执行工具：" + call.Name
}

func toolCallStepKey(call ai.ToolCall) string {
	if call.ID != "" {
		return call.ID
	}
	return call.Name
}

func (r *stepRecorder) startStep(kind domain.AIMessageStepKind, name, title string,
	emitLegacyProgress bool) (domain.AIMessageStep, error) {
	step := domain.AIMessageStep{
		ID:     fmt.Sprintf("step-%d", r.seq.Add(1)),
		Kind:   kind,
		Name:   name,
		Title:  title,
		Status: domain.AIMessageStepStatusRunning,
	}

	r.mu.Lock()
	r.index[step.ID] = len(r.steps)
	r.steps = append(r.steps, step)
	r.mu.Unlock()

	if emitLegacyProgress && r.emit != nil {
		if err := r.emit(StreamEvent{
			Type:      StreamEventTypeProgress,
			MessageID: r.messageID,
			Text:      title,
		}); err != nil {
			return step, err
		}
	}
	if r.emit != nil {
		copied := step
		if err := r.emit(StreamEvent{
			Type:      StreamEventTypeStep,
			MessageID: r.messageID,
			Step:      &copied,
		}); err != nil {
			return step, err
		}
	}
	return step, nil
}

func (r *stepRecorder) finishStep(id string, status domain.AIMessageStepStatus,
	durationMs int64, summary string) {
	r.mu.Lock()
	idx, ok := r.index[id]
	if !ok {
		r.mu.Unlock()
		return
	}
	r.steps[idx].Status = status
	r.steps[idx].DurationMs = durationMs
	if summary != "" {
		r.steps[idx].Summary = summary
	}
	step := r.steps[idx]
	r.mu.Unlock()

	if r.emit != nil {
		copied := step
		_ = r.emit(StreamEvent{
			Type:      StreamEventTypeStep,
			MessageID: r.messageID,
			Step:      &copied,
		})
	}
}

func (r *stepRecorder) snapshot() []domain.AIMessageStep {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steps) == 0 {
		return nil
	}
	out := make([]domain.AIMessageStep, len(r.steps))
	copy(out, r.steps)
	return out
}

func classifyToolResultStatus(res harness.ToolStepResult, tool harness.Tool) (domain.AIMessageStepStatus, string) {
	if res.Denied {
		return domain.AIMessageStepStatusDenied, truncateStepSummary(res.Output, 120)
	}
	if res.Err != nil {
		return domain.AIMessageStepStatusFailed, truncateStepSummary(res.Err.Error(), 120)
	}
	var errPayload struct {
		Error string `json:"error"`
	}
	if strings.HasPrefix(strings.TrimSpace(res.Output), "{") &&
		json.Unmarshal([]byte(res.Output), &errPayload) == nil && errPayload.Error != "" {
		return domain.AIMessageStepStatusFailed, truncateStepSummary(errPayload.Error, 120)
	}
	if summarizer, ok := tool.(harness.ResultSummarizer); ok {
		return domain.AIMessageStepStatusCompleted, truncateStepSummary(summarizer.SummarizeResult(res.Output), 420)
	}
	return domain.AIMessageStepStatusCompleted, truncateStepSummary(res.Output, 240)
}

func truncateStepSummary(text string, maxRunes int) string {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return string(runes[:maxRunes]) + "..."
}

var _ harness.LoopObserver = (*stepRecorder)(nil)
