package codeassist

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/google/uuid"
)

const (
	workspaceAgentMaxTurns     = 8
	workspaceAgentMaxDuration  = 4 * time.Minute
	workspaceContextTokenLimit = 96 * 1024
)

func (s *service) Chat(ctx context.Context, request domain.AIChatRequest, emit EventEmitter) error {
	if emit == nil {
		return fmt.Errorf("%w: AI event emitter is required", errs.ErrInvalidParameter)
	}
	request.Content = strings.TrimSpace(request.Content)
	if request.ConversationID <= 0 || request.Content == "" || len(request.Content) > maxUserMessageLength {
		return fmt.Errorf("%w: invalid AI chat request", errs.ErrInvalidParameter)
	}
	profile, err := resolveProfile(request.ProfileID)
	if err != nil {
		return err
	}
	conversation, err := s.userConversation(ctx, request.ConversationID)
	if err != nil {
		return err
	}
	userID := ctxutil.GetUserID(ctx).Int64()
	runToken := uuid.NewString()
	if err = s.repo.ClaimConversation(ctx, conversation.ID, userID, runToken); err != nil {
		return err
	}
	defer func() {
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageSettleTimeout)
		defer cancel()
		_ = s.repo.ReleaseConversation(settleCtx, conversation.ID, runToken)
	}()

	snapshot, err := s.loadWorkspaceSnapshot(ctx, conversation, request.Context)
	if err != nil {
		return err
	}
	history, err := s.repo.ListMessages(ctx, conversation.ID, messageHistoryLimit)
	if err != nil {
		return err
	}
	if _, err = s.repo.CreateMessage(ctx, domain.AIMessage{
		ConversationID: conversation.ID,
		Role:           domain.AIMessageRoleUser,
		Content:        request.Content,
		Status:         domain.AIMessageStatusCompleted,
		ProfileID:      profile.ID,
		ProfileVersion: profile.Version,
	}); err != nil {
		return err
	}
	assistantMessage, err := s.repo.CreateMessage(ctx, domain.AIMessage{
		ConversationID: conversation.ID,
		Role:           domain.AIMessageRoleAssistant,
		Status:         domain.AIMessageStatusStreaming,
		Provider:       s.provider.Name(),
		Model:          s.provider.Model(),
		ProfileID:      profile.ID,
		ProfileVersion: profile.Version,
	})
	if err != nil {
		return err
	}

	startedAt := time.Now()
	var content strings.Builder
	// 请求断开后仍用独立上下文收敛消息和会话状态，避免遗留 STREAMING 记录。
	fail := func(cause error) error {
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageSettleTimeout)
		defer cancel()
		status := domain.AIMessageStatusFailed
		if ctx.Err() != nil {
			status = domain.AIMessageStatusCancelled
		}
		assistantMessage.Content = content.String()
		assistantMessage.LatencyMillis = time.Since(startedAt).Milliseconds()
		_ = s.repo.FailMessage(settleCtx, assistantMessage, status, cause.Error())
		_ = emit(StreamEvent{
			Type: StreamEventTypeFailed, MessageID: assistantMessage.ID, Err: cause,
		})
		return cause
	}
	if err = emit(StreamEvent{Type: StreamEventTypeStarted, MessageID: assistantMessage.ID}); err != nil {
		return fail(err)
	}

	var emitMu sync.Mutex
	safeEmit := func(event StreamEvent) error {
		emitMu.Lock()
		defer emitMu.Unlock()
		return emit(event)
	}

	onTextDelta := func(delta string) error {
		content.WriteString(delta)
		return safeEmit(StreamEvent{
			Type:      StreamEventTypeDelta,
			MessageID: assistantMessage.ID,
			Text:      delta,
		})
	}

	result, err := s.runWorkspaceAgent(ctx, agentRunInput{
		conversation: conversation,
		messageID:    assistantMessage.ID,
		profile:      profile,
		history:      history,
		userContent:  request.Content,
		snapshot:     snapshot,
		onTextDelta:  onTextDelta,
		emit:         safeEmit,
	})
	if err != nil {
		return fail(err)
	}

	if content.Len() == 0 && strings.TrimSpace(result.Text) != "" {
		content.WriteString(result.Text)
	}
	assistantMessage.Content = content.String()
	assistantMessage.InputTokens = result.Usage.InputTokens
	assistantMessage.OutputTokens = result.Usage.OutputTokens
	assistantMessage.LatencyMillis = time.Since(startedAt).Milliseconds()
	if err = s.repo.CompleteMessage(ctx, assistantMessage); err != nil {
		return fail(err)
	}
	return emit(StreamEvent{
		Type: StreamEventTypeCompleted, MessageID: assistantMessage.ID, Usage: result.Usage,
	})
}

type agentRunInput struct {
	conversation domain.AIConversation
	messageID    int64
	profile      assistantProfile
	history      []domain.AIMessage
	userContent  string
	snapshot     workspaceSnapshot
	onTextDelta  func(string) error
	emit         EventEmitter
}

func (s *service) runWorkspaceAgent(ctx context.Context, input agentRunInput) (harness.LoopResult, error) {
	agentCtx, cancel := context.WithTimeout(ctx, workspaceAgentMaxDuration)
	defer cancel()

	budget := &workspaceReadBudget{files: make(map[string]int)}
	registry := harness.NewToolRegistry(
		&readWorkspaceFilesTool{
			svc: s, projectID: input.conversation.ProjectID, messageID: input.messageID,
			prepared: input.snapshot, budget: budget, emit: input.emit,
		},
		&searchWorkspaceTool{
			svc: s, projectID: input.conversation.ProjectID, messageID: input.messageID,
			prepared: input.snapshot, emit: input.emit,
		},
		&readSkillTool{messageID: input.messageID, emit: input.emit},
		&todoWriteTool{messageID: input.messageID, emit: input.emit},
	)
	if input.snapshot.projectWritable && input.profile.AllowsChanges {
		registry.Register(&proposeChangeSetTool{
			svc: s, conversation: input.conversation, messageID: input.messageID,
			prepared: input.snapshot, emit: input.emit,
		})
	}

	hooks := harness.NewHookChain(writableChangeSetHook{
		projectWritable: input.snapshot.projectWritable,
		allowsChanges:   input.profile.AllowsChanges,
	})

	session := &harness.SessionState{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: input.userContent}},
	}
	assembler := newContextAssembler(input.profile, input.snapshot, input.history, session)

	loop := harness.NewAgentLoop(s.provider, assembler, registry, hooks, harness.LoopConfig{
		MaxSteps:          workspaceAgentMaxTurns,
		ContextTokenLimit: workspaceContextTokenLimit,
		EnableAutoCompact: true,
		UserKey: fmt.Sprintf("%d:%d", ctxutil.GetTenantID(ctx).Int64(),
			ctxutil.GetUserID(ctx).Int64()),
	})

	reasoningNotified := false
	return loop.Run(agentCtx, session, harness.Callbacks{
		OnTextDelta: input.onTextDelta,
		OnReasoningDelta: func(_ string) error {
			if reasoningNotified {
				return nil
			}
			reasoningNotified = true
			return input.emit(StreamEvent{
				Type:      StreamEventTypeProgress,
				MessageID: input.messageID,
				Text:      "正在深度思考",
			})
		},
	})
}

// writableChangeSetHook 在工具执行前校验当前项目与 Profile 是否允许生成候选变更。
type writableChangeSetHook struct {
	projectWritable bool
	allowsChanges   bool
}

func (h writableChangeSetHook) BeforeExecute(_ context.Context, _ ai.ToolCall, tool harness.Tool) harness.Decision {
	if tool.IsReadOnly() {
		return harness.Allow()
	}
	if !h.projectWritable {
		return harness.Deny("当前项目处于只读/归档状态，禁止生成候选变更。")
	}
	if !h.allowsChanges {
		return harness.Deny("当前协作 Profile 为只读模式，禁止生成候选变更。")
	}
	return harness.Allow()
}
