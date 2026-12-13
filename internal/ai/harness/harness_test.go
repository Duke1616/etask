package harness

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/stretchr/testify/require"
)

type stubStream struct {
	events []ai.Event
	idx    int
}

func (s *stubStream) Next() bool {
	if s.idx >= len(s.events) {
		return false
	}
	s.idx++
	return true
}

func (s *stubStream) Current() ai.Event { return s.events[s.idx-1] }
func (s *stubStream) Err() error        { return nil }
func (s *stubStream) Close() error      { return nil }

type scriptedProvider struct {
	turns   [][]ai.Event
	step    int
	seenReq []ai.Request
}

func (p *scriptedProvider) Name() string  { return "stub" }
func (p *scriptedProvider) Model() string { return "stub-model" }

func (p *scriptedProvider) Stream(_ context.Context, req ai.Request) (ai.Stream, error) {
	p.seenReq = append(p.seenReq, req)
	events := p.turns[p.step]
	p.step++
	return &stubStream{events: events}, nil
}

type funcTool struct {
	name            string
	readOnly        bool
	concurrencySafe bool
	returnDirectly  bool
	fn              func(ctx context.Context, args string) (string, error)
}

func (t funcTool) Name() string               { return t.name }
func (t funcTool) Description() string        { return t.name }
func (t funcTool) Parameters() map[string]any { return map[string]any{"type": "object"} }
func (t funcTool) IsReadOnly() bool           { return t.readOnly }
func (t funcTool) IsConcurrencySafe() bool    { return t.concurrencySafe }
func (t funcTool) ReturnDirectly() bool       { return t.returnDirectly }
func (t funcTool) Execute(ctx context.Context, args string) (string, error) {
	return t.fn(ctx, args)
}

func TestAgentLoop_StreamingAndParallelReadTools(t *testing.T) {
	var activeConcurrent atomic.Int32
	var maxConcurrent atomic.Int32

	readTool := funcTool{
		name: "read_file", readOnly: true, concurrencySafe: true,
		fn: func(_ context.Context, args string) (string, error) {
			cur := activeConcurrent.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(30 * time.Millisecond)
			activeConcurrent.Add(-1)
			return "content:" + args, nil
		},
	}
	writeTool := funcTool{
		name: "propose", readOnly: false, concurrencySafe: false, returnDirectly: true,
		fn: func(_ context.Context, args string) (string, error) {
			return "applied:" + args, nil
		},
	}

	provider := &scriptedProvider{
		turns: [][]ai.Event{
			{
				{Type: ai.EventTypeTextDelta, Text: "我先读取两个文件。"},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c1", Name: "read_file", Arguments: "a.py"}},
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c2", Name: "read_file", Arguments: "b.py"}},
				{Type: ai.EventTypeCompleted, Usage: ai.Usage{InputTokens: 10, OutputTokens: 5}},
			},
			{
				{Type: ai.EventTypeToolCall, ToolCall: &ai.ToolCall{ID: "c3", Name: "propose", Arguments: "ok"}},
				{Type: ai.EventTypeCompleted, Usage: ai.Usage{InputTokens: 20, OutputTokens: 8}},
			},
		},
	}

	session := &SessionState{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "帮我改代码"}},
	}
	assembler := NewContextAssembler(
		StageFunc(func(_ context.Context, msgs []ai.Message) []ai.Message {
			return append(msgs, ai.Message{Role: ai.RoleSystem, Content: "sys"})
		}),
		StageFunc(func(_ context.Context, msgs []ai.Message) []ai.Message {
			return append(msgs, session.Messages...)
		}),
	)

	var streamed strings.Builder
	loop := NewAgentLoop(provider, assembler, NewToolRegistry(readTool, writeTool), nil, LoopConfig{MaxSteps: 5})
	res, err := loop.Run(context.Background(), session, Callbacks{
		OnTextDelta: func(delta string) error {
			streamed.WriteString(delta)
			return nil
		},
	})

	require.NoError(t, err)
	require.Equal(t, "applied:ok", res.Text)
	require.Equal(t, int64(30), res.Usage.InputTokens)
	require.Equal(t, int64(13), res.Usage.OutputTokens)
	require.Equal(t, int32(2), maxConcurrent.Load(), "连续只读工具应当并发执行")
	require.Equal(t, "我先读取两个文件。applied:ok", streamed.String())

	// 验证第二轮请求收到了完整的历史：system + user + assistant(2 calls) + tool(c1) + tool(c2)
	require.Len(t, provider.seenReq[1].Messages, 5)
	require.Equal(t, "c1", provider.seenReq[1].Messages[3].ToolCallID)
	require.Equal(t, "c2", provider.seenReq[1].Messages[4].ToolCallID)
}

func TestHookChain_DeniesAndFeedsBackToModel(t *testing.T) {
	writeTool := funcTool{
		name: "write_file", readOnly: false, concurrencySafe: false,
		fn: func(_ context.Context, _ string) (string, error) {
			t.Fatal("被钩子拦截的工具不应执行")
			return "", nil
		},
	}
	denyHook := HookChain{}
	_ = denyHook
	chain := NewHookChain(preHookFunc(func(_ context.Context, _ ai.ToolCall, tool Tool) Decision {
		if !tool.IsReadOnly() {
			return Deny("Plan Mode 下禁止写入")
		}
		return Allow()
	}))

	scheduler := NewToolScheduler(NewToolRegistry(writeTool), chain)
	results := scheduler.Execute(context.Background(), []ai.ToolCall{{ID: "1", Name: "write_file"}})
	require.Len(t, results, 1)
	require.True(t, results[0].Denied)
	require.Contains(t, results[0].Output, "Plan Mode 下禁止写入")
}

func TestCompactWindow_PreservesToolPairing(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "u1"},
		{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{ID: "1", Name: "read"}}},
		{Role: ai.RoleTool, ToolCallID: "1", Content: strings.Repeat("x", 1000)},
		{Role: ai.RoleUser, Content: "u2"},
		{Role: ai.RoleAssistant, Content: "ok"},
	}
	compacted := CompactWindow(msgs, 20)
	require.Len(t, compacted, 2)
	require.Equal(t, "u2", compacted[0].Content)
}

type preHookFunc func(ctx context.Context, call ai.ToolCall, tool Tool) Decision

func (f preHookFunc) BeforeExecute(ctx context.Context, call ai.ToolCall, tool Tool) Decision {
	return f(ctx, call, tool)
}
