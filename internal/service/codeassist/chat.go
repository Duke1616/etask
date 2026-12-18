package codeassist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/ai/harness"
	harnesslog "github.com/Duke1616/etask/internal/ai/harness/observer/logging"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/Duke1616/etask/internal/service/codeassist/tools"
	"github.com/google/uuid"
	"github.com/gotomicro/ego/core/elog"
)

const (
	workspaceAgentMaxTurns     = 16
	workspaceAgentMaxDuration  = 4 * time.Minute
	workspaceContextTokenLimit = 96 * 1024
)

func (s *service) Chat(ctx context.Context, request domain.AIChatRequest, emit EventEmitter) error {
	profile, trimmedContent, err := validateChatRequest(request, emit)
	if err != nil {
		return err
	}
	conversation, release, err := s.acquireConversationRun(ctx, request.ConversationID)
	if err != nil {
		return err
	}
	defer release()

	snapshot, err := s.loadWorkspaceSnapshot(ctx, conversation, request.Context)
	if err != nil {
		return err
	}
	history, err := s.repo.ListMessages(ctx, conversation.ID, messageHistoryLimit)
	if err != nil {
		return err
	}
	assistantMessage, err := s.createTurnMessages(ctx, conversation.ID, profile, trimmedContent)
	if err != nil {
		return err
	}

	startedAt := time.Now()
	var content strings.Builder
	if err = emit(StreamEvent{Type: StreamEventTypeStarted, MessageID: assistantMessage.ID}); err != nil {
		return s.failMessage(ctx, assistantMessage, "", startedAt, emit, err)
	}

	safeEmit := newThreadSafeEmitter(emit)
	recorder := newStepRecorder(assistantMessage.ID, safeEmit)
	result, err := s.runWorkspaceAgent(ctx, agentRunInput{
		conversation: conversation,
		messageID:    assistantMessage.ID,
		profile:      profile,
		history:      history,
		userContent:  trimmedContent,
		snapshot:     snapshot,
		recorder:     recorder,
		onTextDelta: func(delta string) error {
			content.WriteString(delta)
			return safeEmit(StreamEvent{
				Type: StreamEventTypeDelta, MessageID: assistantMessage.ID, Text: delta,
			})
		},
		emit: safeEmit,
	})
	assistantMessage.Steps = recorder.snapshot()
	if err != nil {
		return s.failMessage(ctx, assistantMessage, content.String(), startedAt, emit, err)
	}

	finalText := content.String()
	if finalText == "" && strings.TrimSpace(result.Text) != "" {
		finalText = result.Text
	}
	return s.completeMessage(ctx, assistantMessage, finalText, result.Usage, startedAt, emit)
}

func validateChatRequest(request domain.AIChatRequest, emit EventEmitter) (assistantProfile, string, error) {
	if emit == nil {
		return assistantProfile{}, "", fmt.Errorf("%w: AI event emitter is required", errs.ErrInvalidParameter)
	}
	content := strings.TrimSpace(request.Content)
	if request.ConversationID <= 0 || content == "" || len(content) > maxUserMessageLength {
		return assistantProfile{}, "", fmt.Errorf("%w: invalid AI chat request", errs.ErrInvalidParameter)
	}
	profile, err := resolveProfile(request.ProfileID)
	if err != nil {
		return assistantProfile{}, "", err
	}
	return profile, content, nil
}

// acquireConversationRun 校验会话归属并抢占生成租约，返回的释放函数使用 WithoutCancel
// 确保即使客户端中途断开，数据库中的会话锁也能可靠释放。
func (s *service) acquireConversationRun(ctx context.Context, conversationID int64) (domain.AIConversation, func(), error) {
	conversation, err := s.userConversation(ctx, conversationID)
	if err != nil {
		return domain.AIConversation{}, nil, err
	}
	userID := ctxutil.GetUserID(ctx).Int64()
	runToken := uuid.NewString()
	if err = s.repo.ClaimConversation(ctx, conversation.ID, userID, runToken); err != nil {
		return domain.AIConversation{}, nil, err
	}
	release := func() {
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageSettleTimeout)
		defer cancel()
		_ = s.repo.ReleaseConversation(settleCtx, conversation.ID, runToken)
	}
	return conversation, release, nil
}

func (s *service) createTurnMessages(ctx context.Context, conversationID int64,
	profile assistantProfile, userContent string) (domain.AIMessage, error) {
	if _, err := s.repo.CreateMessage(ctx, domain.AIMessage{
		ConversationID: conversationID,
		Role:           domain.AIMessageRoleUser,
		Content:        userContent,
		Status:         domain.AIMessageStatusCompleted,
		ProfileID:      profile.ID,
		ProfileVersion: profile.Version,
	}); err != nil {
		return domain.AIMessage{}, err
	}
	return s.repo.CreateMessage(ctx, domain.AIMessage{
		ConversationID: conversationID,
		Role:           domain.AIMessageRoleAssistant,
		Status:         domain.AIMessageStatusStreaming,
		Provider:       s.provider.Name(),
		Model:          s.provider.Model(),
		ProfileID:      profile.ID,
		ProfileVersion: profile.Version,
	})
}

func (s *service) completeMessage(ctx context.Context, message domain.AIMessage,
	finalText string, usage ai.Usage, startedAt time.Time, emit EventEmitter) error {
	message.Content = finalText
	message.InputTokens = usage.InputTokens
	message.OutputTokens = usage.OutputTokens
	message.LatencyMillis = time.Since(startedAt).Milliseconds()
	if err := s.repo.CompleteMessage(ctx, message); err != nil {
		return s.failMessage(ctx, message, finalText, startedAt, emit, err)
	}
	return emit(StreamEvent{
		Type: StreamEventTypeCompleted, MessageID: message.ID, Usage: usage,
	})
}

// failMessage 在请求取消或失败后使用独立上下文收敛消息状态，避免数据库遗留 STREAMING 记录。
func (s *service) failMessage(ctx context.Context, message domain.AIMessage,
	partialContent string, startedAt time.Time, emit EventEmitter, cause error) error {
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), messageSettleTimeout)
	defer cancel()
	status := domain.AIMessageStatusFailed
	if ctx.Err() != nil {
		status = domain.AIMessageStatusCancelled
	}
	message.Content = partialContent
	message.LatencyMillis = time.Since(startedAt).Milliseconds()
	_ = s.repo.FailMessage(settleCtx, message, status, cause.Error())
	_ = emit(StreamEvent{
		Type: StreamEventTypeFailed, MessageID: message.ID, Err: cause,
	})
	return cause
}

func newThreadSafeEmitter(emit EventEmitter) EventEmitter {
	var mu sync.Mutex
	return func(event StreamEvent) error {
		mu.Lock()
		defer mu.Unlock()
		return emit(event)
	}
}

type agentRunInput struct {
	conversation domain.AIConversation
	messageID    int64
	profile      assistantProfile
	history      []domain.AIMessage
	userContent  string
	snapshot     workspaceSnapshot
	recorder     *stepRecorder
	onTextDelta  func(string) error
	emit         EventEmitter
}

func (s *service) buildToolRegistry(input agentRunInput) *harness.ToolRegistry {
	budget := &workspaceReadBudget{files: make(map[string]int)}
	wrapToolErr := func(err error) error {
		if toolErr, ok := errors.AsType[*workspaceToolError](err); ok {
			return &tools.RecoverableError{Err: toolErr}
		}
		return err
	}

	registry := harness.NewToolRegistry(
		&tools.ReadWorkspaceFilesTool{
			Read: func(ctx context.Context, arguments string) (json.RawMessage, error) {
				res, err := s.readWorkspaceFiles(ctx, input.conversation.ProjectID, input.snapshot, arguments, budget)
				return res, wrapToolErr(err)
			},
		},
		&tools.SearchWorkspaceTool{
			IndexNodes: indexWorkspaceNodes(input.snapshot.workspaceTree),
			IsSafePath: func(p string) bool { return !sensitiveWorkspacePath(p) },
			IsSafeBody: func(c string) bool { return !containsSensitiveWorkspaceContent(c) },
			LoadFile: func(ctx context.Context, node domain.WorkspaceNode) (string, error) {
				fc, err := s.loadWorkspaceFile(ctx, input.conversation.ProjectID, input.snapshot, node)
				return fc.Content, err
			},
		},
		&tools.ValidateCodeTool{
			Validate: func(ctx context.Context, path, code string) []domain.AIDiagnostic {
				return validateCandidate(ctx, workspaceFileLanguage(path), code)
			},
		},
		&tools.ReadSkillTool{
			Find: func(name string) (string, bool) {
				sk, ok := findSkill(name)
				return sk.Content, ok
			},
		},
		&tools.TodoWriteTool{},
	)
	if input.snapshot.projectWritable && input.profile.AllowsChanges {
		registry.Register(&tools.ProposeChangeSetTool{
			Create: func(ctx context.Context, arguments string) (string, error) {
				cs, err := s.createWorkspaceChangeSet(ctx, input.conversation, input.messageID, input.snapshot, arguments)
				if err != nil {
					return "", wrapToolErr(err)
				}
				return cs.Summary, nil
			},
		})
	}
	return registry
}

func (s *service) runWorkspaceAgent(ctx context.Context, input agentRunInput) (harness.LoopResult, error) {
	agentCtx, cancel := context.WithTimeout(ctx, workspaceAgentMaxDuration)
	defer cancel()

	loggingObs := harnesslog.NewObserver(
		elog.DefaultLogger.With(elog.FieldComponentName("service.codeassist")),
		harnesslog.WithBaseFields(
			elog.Int64("conversation_id", input.conversation.ID),
			elog.Int64("message_id", input.messageID),
		),
	)
	observers := harness.NewCompositeObserver(loggingObs, input.recorder)

	provider := harness.WrapProvider(s.provider, observers)
	registry := s.buildToolRegistry(input)
	hooks := harness.NewHookChain(writableChangeSetHook{
		projectWritable: input.snapshot.projectWritable,
		allowsChanges:   input.profile.AllowsChanges,
	})

	session := &harness.SessionState{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: input.userContent}},
	}
	assembler := newContextAssembler(input.profile, input.snapshot, input.history, session)

	loop := harness.NewAgentLoop(provider, assembler, registry, hooks, harness.LoopConfig{
		MaxSteps:          workspaceAgentMaxTurns,
		ContextTokenLimit: workspaceContextTokenLimit,
		EnableAutoCompact: true,
		UserKey: fmt.Sprintf("%d:%d", ctxutil.GetTenantID(ctx).Int64(),
			ctxutil.GetUserID(ctx).Int64()),
	}, harness.WithToolMiddlewares(harness.ObserverMiddleware(observers)))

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
