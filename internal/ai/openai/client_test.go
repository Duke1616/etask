package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	internalai "github.com/Duke1616/etask/internal/ai"
	"github.com/stretchr/testify/require"
)

func TestProviderStream_MultiTurnAndParallelToolCalls(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		require.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&captured))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"reasoning_content":"先查文件"}}]}`,
			`{"choices":[{"delta":{"content":"好的，我来检查。"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.py\"}"}},{"index":1,"id":"call_b","type":"function","function":{"name":"grep","arguments":"{\"q\":\"main\"}"}}]}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":120,"completion_tokens":35}}`,
		}
		for _, c := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	provider, err := NewProvider(Config{
		ProviderName: "rawchat",
		Endpoint:     srv.URL + "/v1",
		Model:        "gpt-test",
		Timeout:      10 * time.Second,
	}, "test-key")
	require.NoError(t, err)
	require.Equal(t, "rawchat", provider.Name())

	stream, err := provider.Stream(context.Background(), internalai.Request{
		Messages: []internalai.Message{
			{Role: internalai.RoleSystem, Content: "sys"},
			{Role: internalai.RoleUser, Content: "hi"},
		},
		Tools: []internalai.Tool{{Name: "read_file", Parameters: map[string]any{"type": "object"}}},
	})
	require.NoError(t, err)
	defer stream.Close()

	var events []internalai.Event
	for stream.Next() {
		events = append(events, stream.Current())
	}
	require.NoError(t, stream.Err())

	// 验证请求体确实发送了标准 messages 数组
	msgs, ok := captured["messages"].([]any)
	require.True(t, ok)
	require.Len(t, msgs, 2)

	// 验证事件顺序：reasoning -> text -> tool_call_started -> tool_call[0] -> tool_call[1] -> completed
	require.Len(t, events, 6)
	require.Equal(t, internalai.EventTypeReasoningDelta, events[0].Type)
	require.Equal(t, "先查文件", events[0].Reasoning)
	require.Equal(t, internalai.EventTypeTextDelta, events[1].Type)
	require.Equal(t, "好的，我来检查。", events[1].Text)
	require.Equal(t, internalai.EventTypeToolCallStarted, events[2].Type)
	require.Equal(t, internalai.EventTypeToolCall, events[3].Type)
	require.Equal(t, "call_a", events[3].ToolCall.ID)
	require.Equal(t, `{"path":"a.py"}`, events[3].ToolCall.Arguments)
	require.Equal(t, internalai.EventTypeToolCall, events[4].Type)
	require.Equal(t, "call_b", events[4].ToolCall.ID)
	require.Equal(t, internalai.EventTypeCompleted, events[5].Type)
	require.Equal(t, int64(120), events[5].Usage.InputTokens)
	require.Equal(t, int64(35), events[5].Usage.OutputTokens)
}

func TestProviderStream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad request"}`))
	}))
	defer srv.Close()

	provider, err := NewProvider(Config{
		Endpoint: srv.URL,
		Model:    "gpt-test",
	}, "test-key")
	require.NoError(t, err)

	_, err = provider.Stream(context.Background(), internalai.Request{
		Messages: []internalai.Message{{Role: internalai.RoleUser, Content: "hi"}},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "400")
}

func TestProviderStream_NonSSEResponseError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":{"message":"upstream gateway timeout"}}`))
	}))
	defer srv.Close()

	provider, err := NewProvider(Config{
		Endpoint: srv.URL,
		Model:    "gpt-test",
	}, "test-key")
	require.NoError(t, err)

	stream, err := provider.Stream(context.Background(), internalai.Request{
		Messages: []internalai.Message{{Role: internalai.RoleUser, Content: "hi"}},
	})
	require.NoError(t, err)
	defer stream.Close()

	require.False(t, stream.Next())
	require.Error(t, stream.Err())
	require.Contains(t, stream.Err().Error(), "upstream gateway timeout")
}

func TestProviderStream_RetriesTransient503(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"overloaded"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	provider, err := NewProvider(Config{
		Endpoint: srv.URL,
		Model:    "gpt-test",
	}, "test-key")
	require.NoError(t, err)

	stream, err := provider.Stream(context.Background(), internalai.Request{
		Messages: []internalai.Message{{Role: internalai.RoleUser, Content: "hi"}},
	})
	require.NoError(t, err)
	defer stream.Close()

	require.True(t, stream.Next())
	require.Equal(t, "ok", stream.Current().Text)
	require.Equal(t, 2, attempts)
}
