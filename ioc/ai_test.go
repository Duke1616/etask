package ioc

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Duke1616/etask/internal/ai"
	"github.com/stretchr/testify/require"
)

func TestInitProviderFromConfig_ChatCompletions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		require.Equal(t, "/v1/chat/completions", request.URL.Path)
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"id\":\"chat-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"正在分析\"}}]}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"id\":\"chat-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3}}\n\n")
		_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	}))
	defer server.Close()

	for _, tc := range []struct {
		provider string
		envKey   string
	}{
		{provider: "openai", envKey: "OPENAI_API_KEY"},
		{provider: "rawchat", envKey: "RAWCHAT_API_KEY"},
		{provider: "qwen", envKey: "QWEN_API_KEY"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Setenv(tc.envKey, "test-key")
			provider := initProviderFromConfig(aiConfig{
				Provider:        tc.provider,
				Endpoint:        server.URL + "/v1",
				Model:           "test-model",
				MaxOutputTokens: 128,
			})
			require.Equal(t, tc.provider, provider.Name())

			stream, err := provider.Stream(t.Context(), ai.Request{
				Messages: []ai.Message{
					{Role: ai.RoleSystem, Content: "system"},
					{Role: ai.RoleUser, Content: "user"},
				},
			})
			require.NoError(t, err)
			defer stream.Close()

			var events []ai.Event
			for stream.Next() {
				events = append(events, stream.Current())
			}
			require.NoError(t, stream.Err())
			require.Len(t, events, 2)
			require.Equal(t, ai.EventTypeTextDelta, events[0].Type)
			require.Equal(t, "正在分析", events[0].Text)
			require.Equal(t, ai.EventTypeCompleted, events[1].Type)
		})
	}
}

func TestInitProviderFromConfig_Unavailable(t *testing.T) {
	provider := initProviderFromConfig(aiConfig{Provider: "unknown"})
	require.Equal(t, "unavailable", provider.Name())
	require.Error(t, ai.EnsureAvailable(provider))
}
