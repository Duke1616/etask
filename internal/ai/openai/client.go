package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	internalai "github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/pkg/retry"
	"github.com/samber/lo"
)

var _ internalai.Provider = (*Provider)(nil)

// Provider 基于标准 OpenAI ChatCompletions SSE 接口提供流式模型能力，
// 兼容 OpenAI、DeepSeek、Qwen 及各类 OpenAI 兼容网关。
type Provider struct {
	config     Config
	apiKey     string
	httpClient *http.Client
	semaphore  chan struct{}
}

// NewProvider 创建标准 ChatCompletions 模型供应商。
func NewProvider(config Config, apiKey string) (*Provider, error) {
	if err := config.normalize(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("API key is required for provider %s", config.ProviderName)
	}
	return &Provider{
		config: config,
		apiKey: strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   15 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
		semaphore: make(chan struct{}, config.MaxConcurrency),
	}, nil
}

func (p *Provider) Name() string  { return p.config.ProviderName }
func (p *Provider) Model() string { return p.config.Model }

// Stream 发起受并发信号量和超时控制的流式 ChatCompletions 请求。
func (p *Provider) Stream(ctx context.Context, request internalai.Request) (internalai.Stream, error) {
	streamCtx, cancel := context.WithTimeout(ctx, p.config.Timeout)
	select {
	case p.semaphore <- struct{}{}:
	case <-streamCtx.Done():
		cancel()
		return nil, streamCtx.Err()
	}

	release := func() {
		cancel()
		<-p.semaphore
	}

	payload, err := p.buildPayload(request)
	if err != nil {
		release()
		return nil, err
	}

	url := p.completionsURL()
	resp, err := p.doWithRetry(streamCtx, url, payload)
	if err != nil {
		release()
		return nil, err
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	return &chatStream{
		body:      resp.Body,
		scanner:   scanner,
		release:   release,
		toolCalls: make(map[int]*toolCallBuffer),
	}, nil
}

// doWithRetry 仅在 SSE 建连握手阶段对网络瞬时错误或 429/5xx 进行短退避重试；
// 一旦收到 200 OK 开始消费流，绝不重试以避免重复吐字或重复计费。
func (p *Provider) doWithRetry(ctx context.Context, url string, payload []byte) (*http.Response, error) {
	strat, _ := retry.NewRetry(retry.Config{
		Type: "exponential",
		ExponentialBackoff: &retry.ExponentialBackoffConfig{
			InitialInterval: 200 * time.Millisecond,
			MaxInterval:     1 * time.Second,
			MaxRetries:      2,
		},
	})

	for {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("build AI request: %w", err)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)

		resp, err := p.httpClient.Do(httpReq)
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		retryable := err != nil && ctx.Err() == nil
		var callErr error
		if err != nil {
			callErr = fmt.Errorf("call AI endpoint: %w", err)
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			callErr = fmt.Errorf("AI endpoint returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			retryable = isRetryableStatus(resp.StatusCode)
		}
		if !retryable {
			return nil, callErr
		}
		wait, ok := strat.Next()
		if !ok {
			return nil, callErr
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

func (p *Provider) completionsURL() string {
	if strings.HasSuffix(p.config.Endpoint, "/chat/completions") {
		return p.config.Endpoint
	}
	return p.config.Endpoint + "/chat/completions"
}

type chatCompletionRequest struct {
	Model           string        `json:"model"`
	Messages        []chatMessage `json:"messages"`
	Tools           []chatTool    `json:"tools,omitempty"`
	Stream          bool          `json:"stream"`
	StreamOptions   *streamOpts   `json:"stream_options,omitempty"`
	MaxTokens       int64         `json:"max_tokens,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	EnableThinking  *bool         `json:"enable_thinking,omitempty"`
	User            string        `json:"user,omitempty"`
}

type streamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatMessage struct {
	Role             string         `json:"role"`
	Content          any            `json:"content,omitempty"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
	Name             string         `json:"name,omitempty"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type chatToolCall struct {
	Index    *int             `json:"index,omitempty"`
	ID       string           `json:"id,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function chatFunctionCall `json:"function"`
}

type chatFunctionCall struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

func (p *Provider) buildPayload(req internalai.Request) ([]byte, error) {
	messages := lo.Map(req.Messages, func(msg internalai.Message, _ int) chatMessage {
		cm := chatMessage{
			Role:             string(msg.Role),
			ReasoningContent: msg.ReasoningContent,
			ToolCallID:       msg.ToolCallID,
			Name:             msg.ToolName,
		}
		if msg.Content != "" || len(msg.ToolCalls) == 0 {
			cm.Content = msg.Content
		}
		cm.ToolCalls = lo.Map(msg.ToolCalls, func(tc internalai.ToolCall, _ int) chatToolCall {
			return chatToolCall{
				ID:       tc.ID,
				Type:     "function",
				Function: chatFunctionCall{Name: tc.Name, Arguments: tc.Arguments},
			}
		})
		return cm
	})

	tools := lo.Map(req.Tools, func(t internalai.Tool, _ int) chatTool {
		return chatTool{
			Type:     "function",
			Function: chatFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters},
		}
	})

	body := chatCompletionRequest{
		Model:           p.config.Model,
		Messages:        messages,
		Tools:           tools,
		Stream:          true,
		StreamOptions:   &streamOpts{IncludeUsage: true},
		MaxTokens:       p.config.MaxOutputTokens,
		ReasoningEffort: p.config.ReasoningEffort,
		EnableThinking:  p.config.EnableThinking,
		User:            req.UserKey,
	}
	return json.Marshal(body)
}

type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content          string         `json:"content"`
			ReasoningContent string         `json:"reasoning_content"`
			ToolCalls        []chatToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type toolCallBuffer struct {
	id        string
	name      string
	arguments strings.Builder
}

type chatStream struct {
	body        io.ReadCloser
	scanner     *bufio.Scanner
	release     func()
	releaseOnce sync.Once

	pending     []internalai.Event
	current     internalai.Event
	err         error
	done        bool
	sawData     bool
	nonSSEBuf   strings.Builder
	toolStarted bool
	toolCalls   map[int]*toolCallBuffer
	usage       internalai.Usage
}

func (s *chatStream) Next() bool {
	for {
		if len(s.pending) > 0 {
			s.current = s.pending[0]
			s.pending = s.pending[1:]
			return true
		}
		if s.done {
			return false
		}
		if !s.scanner.Scan() {
			if err := s.scanner.Err(); err != nil {
				s.err = fmt.Errorf("read AI stream: %w", err)
				s.done = true
				return false
			}
			// 兼容部分代理网关返回 HTTP 200 但响应体为普通 JSON 错误而非 SSE 流的情况。
			if !s.sawData && s.nonSSEBuf.Len() > 0 {
				s.err = fmt.Errorf("unexpected non-SSE response from AI endpoint: %s", strings.TrimSpace(s.nonSSEBuf.String()))
				s.done = true
				return false
			}
			s.flushCompletion()
			continue
		}
		line := strings.TrimSpace(s.scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			if !s.sawData && s.nonSSEBuf.Len() < 512 {
				if s.nonSSEBuf.Len() > 0 {
					s.nonSSEBuf.WriteByte(' ')
				}
				s.nonSSEBuf.WriteString(line)
			}
			continue
		}
		s.sawData = true
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			s.flushCompletion()
			continue
		}
		if err := s.handleChunk(data); err != nil {
			s.err = err
			s.done = true
			return false
		}
	}
}

func (s *chatStream) handleChunk(raw string) error {
	var chunk sseChunk
	if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
		return fmt.Errorf("decode AI stream chunk: %w", err)
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return fmt.Errorf("AI stream error: %s", chunk.Error.Message)
	}
	if chunk.Usage != nil {
		s.usage = internalai.Usage{
			InputTokens:  chunk.Usage.PromptTokens,
			OutputTokens: chunk.Usage.CompletionTokens,
		}
	}
	if len(chunk.Choices) == 0 {
		return nil
	}
	delta := chunk.Choices[0].Delta
	if delta.ReasoningContent != "" {
		s.pending = append(s.pending, internalai.Event{
			Type:      internalai.EventTypeReasoningDelta,
			Reasoning: delta.ReasoningContent,
		})
	}
	if delta.Content != "" {
		s.pending = append(s.pending, internalai.Event{
			Type: internalai.EventTypeTextDelta,
			Text: delta.Content,
		})
	}
	for _, tc := range delta.ToolCalls {
		if !s.toolStarted {
			s.toolStarted = true
			s.pending = append(s.pending, internalai.Event{Type: internalai.EventTypeToolCallStarted})
		}
		idx := 0
		if tc.Index != nil {
			idx = *tc.Index
		}
		buf, exists := s.toolCalls[idx]
		if !exists {
			buf = &toolCallBuffer{}
			s.toolCalls[idx] = buf
		}
		if tc.ID != "" {
			buf.id = tc.ID
		}
		if tc.Function.Name != "" {
			buf.name += tc.Function.Name
		}
		if tc.Function.Arguments != "" {
			buf.arguments.WriteString(tc.Function.Arguments)
		}
	}
	return nil
}

func (s *chatStream) flushCompletion() {
	if s.done {
		return
	}
	s.done = true
	if len(s.toolCalls) > 0 {
		indices := make([]int, 0, len(s.toolCalls))
		for idx := range s.toolCalls {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			buf := s.toolCalls[idx]
			id := buf.id
			if id == "" {
				id = fmt.Sprintf("call_%d", idx)
			}
			s.pending = append(s.pending, internalai.Event{
				Type: internalai.EventTypeToolCall,
				ToolCall: &internalai.ToolCall{
					ID:        id,
					Name:      buf.name,
					Arguments: buf.arguments.String(),
				},
			})
		}
	}
	s.pending = append(s.pending, internalai.Event{
		Type:  internalai.EventTypeCompleted,
		Usage: s.usage,
	})
}

func (s *chatStream) Current() internalai.Event { return s.current }
func (s *chatStream) Err() error              { return s.err }

func (s *chatStream) Close() error {
	var err error
	s.releaseOnce.Do(func() {
		if s.body != nil {
			err = s.body.Close()
		}
		if s.release != nil {
			s.release()
		}
	})
	return err
}
