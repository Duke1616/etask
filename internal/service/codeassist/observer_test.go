package codeassist

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	harnesslog "github.com/Duke1616/etask/internal/ai/harness/observer/logging"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/service/codeassist/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubTool struct {
	name string
	fn   func(ctx context.Context, arguments string) (string, error)
}

func (s *stubTool) Name() string               { return s.name }
func (s *stubTool) Description() string        { return s.name }
func (s *stubTool) Parameters() map[string]any { return map[string]any{"type": "object"} }
func (s *stubTool) IsReadOnly() bool           { return true }
func (s *stubTool) IsConcurrencySafe() bool    { return true }
func (s *stubTool) ReturnDirectly() bool       { return false }
func (s *stubTool) Execute(ctx context.Context, arguments string) (string, error) {
	return s.fn(ctx, arguments)
}

type scriptedProvider struct {
	steps [][]ai.Event
	idx   int
}

func (p *scriptedProvider) Name() string  { return "stub" }
func (p *scriptedProvider) Model() string { return "qwen-test" }
func (p *scriptedProvider) Stream(_ context.Context, _ ai.Request) (ai.Stream, error) {
	events := p.steps[p.idx]
	p.idx++
	return &stubStream{events: events, pos: -1}, nil
}

type stubStream struct {
	events []ai.Event
	pos    int
}

func (s *stubStream) Next() bool {
	s.pos++
	return s.pos < len(s.events)
}
func (s *stubStream) Current() ai.Event { return s.events[s.pos] }
func (s *stubStream) Err() error        { return nil }
func (s *stubStream) Close() error      { return nil }

type denyByNameHook struct {
	denyTool string
}

func (h denyByNameHook) BeforeExecute(_ context.Context, call ai.ToolCall, _ harness.Tool) harness.Decision {
	if call.Name == h.denyTool {
		return harness.Deny("当前项目只读")
	}
	return harness.Allow()
}

func TestHarnessObserversAndStepRecorder(t *testing.T) {
	var emitted []StreamEvent
	recorder := newStepRecorder(20, func(ev StreamEvent) error {
		emitted = append(emitted, ev)
		return nil
	})

	registry := harness.NewToolRegistry(
		&tools.ReadSkillTool{
			Find: func(_ string) (string, bool) {
				time.Sleep(2 * time.Millisecond)
				return "skill body", true
			},
		},
		&stubTool{
			name: tools.ReadWorkspaceFilesName,
			fn: func(_ context.Context, _ string) (string, error) {
				return `{"error":"file not found"}`, nil
			},
		},
		&stubTool{
			name: tools.ValidateCodeName,
			fn: func(_ context.Context, _ string) (string, error) {
				return "", errors.New("syntax invalid")
			},
		},
		&stubTool{
			name: tools.ProposeChangeSetName,
			fn:   func(_ context.Context, _ string) (string, error) { return "ok", nil },
		},
	)

	provider := &scriptedProvider{
		steps: [][]ai.Event{
			{
				{Type: ai.EventTypeReasoningDelta, Reasoning: "思考调用工具"},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c1", Name: tools.ReadSkillName, Arguments: `{"name":"etask-script-migration"}`}},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c2", Name: tools.ReadWorkspaceFilesName, Arguments: `{"paths":["a.py"]}`}},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c3", Name: tools.ValidateCodeName, Arguments: `{"files":[]}`}},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c4", Name: tools.ProposeChangeSetName, Arguments: `{}`}},
				{Type: ai.EventTypeCompleted, Usage: ai.Usage{InputTokens: 100, OutputTokens: 30}},
			},
			{
				{Type: ai.EventTypeTextDelta, Text: "已完成分析"},
				{Type: ai.EventTypeCompleted, Usage: ai.Usage{InputTokens: 50, OutputTokens: 15}},
			},
		},
	}

	session := &harness.SessionState{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "分析"}},
	}
	assembler := harness.NewContextAssembler(harness.StageFunc(func(_ context.Context, messages []ai.Message) []ai.Message {
		return append(messages, session.Messages...)
	}))

	observers := harness.NewCompositeObserver(harnesslog.NewObserver(nil), recorder)
	loop := harness.NewAgentLoop(
		harness.WrapProvider(provider, observers),
		assembler,
		registry,
		harness.NewHookChain(denyByNameHook{denyTool: tools.ProposeChangeSetName}),
		harness.LoopConfig{MaxSteps: 4},
		harness.WithToolMiddlewares(harness.ObserverMiddleware(observers)),
	)

	res, err := loop.Run(context.Background(), session, harness.Callbacks{})
	require.NoError(t, err)
	assert.Equal(t, "已完成分析", res.Text)

	steps := recorder.snapshot()
	require.Len(t, steps, 6) // 第1轮模型 + 4个工具 + 第2轮模型

	assert.Equal(t, domain.AIMessageStepKindThinking, steps[0].Kind)
	assert.Equal(t, "第 1 轮模型推理", steps[0].Title)
	assert.Equal(t, domain.AIMessageStepStatusCompleted, steps[0].Status)
	assert.Equal(t, "in:100 out:30", steps[0].Summary)

	byName := make(map[string]domain.AIMessageStep, len(steps))
	for _, s := range steps {
		byName[s.Name] = s
	}

	skillStep := byName[tools.ReadSkillName]
	assert.Equal(t, domain.AIMessageStepKindSkill, skillStep.Kind)
	assert.Equal(t, "正在加载技能：etask-script-migration", skillStep.Title)
	assert.Equal(t, domain.AIMessageStepStatusCompleted, skillStep.Status)
	assert.GreaterOrEqual(t, skillStep.DurationMs, int64(1))

	readStep := byName[tools.ReadWorkspaceFilesName]
	assert.Equal(t, domain.AIMessageStepKindTool, readStep.Kind)
	assert.Equal(t, domain.AIMessageStepStatusFailed, readStep.Status)
	assert.Equal(t, "file not found", readStep.Summary)

	validateStep := byName[tools.ValidateCodeName]
	assert.Equal(t, domain.AIMessageStepStatusFailed, validateStep.Status)
	assert.Equal(t, "syntax invalid", validateStep.Summary)

	proposeStep := byName[tools.ProposeChangeSetName]
	assert.Equal(t, domain.AIMessageStepStatusDenied, proposeStep.Status)
	assert.Contains(t, proposeStep.Summary, "当前项目只读")

	assert.Equal(t, domain.AIMessageStepKindThinking, steps[5].Kind)
	assert.Equal(t, "第 2 轮模型推理", steps[5].Title)
	assert.Equal(t, "in:50 out:15", steps[5].Summary)

	var stepEvents int
	for _, ev := range emitted {
		if ev.Type == StreamEventTypeStep && ev.Step != nil {
			stepEvents++
		}
	}
	assert.Equal(t, 12, stepEvents) // 6 个步骤，start + finish 各 1 次
}
