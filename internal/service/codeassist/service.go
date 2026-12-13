package codeassist

import (
	"context"
	"fmt"
	"time"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/ai"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/Duke1616/etask/internal/repository"
	codebookSvc "github.com/Duke1616/etask/internal/service/codebook"
)

const (
	maxUserMessageLength   = 16 * 1024
	maxEditorCodeLength    = 256 * 1024
	messageHistoryLimit    = 20
	messageDetailLimit     = 200
	conversationListLimit  = 50
	messageSettleTimeout   = 10 * time.Second
)

// StreamEventType 表示发送给前端的 AI 对话事件类型。
type StreamEventType string

const (
	StreamEventTypeStarted   StreamEventType = "message.started"
	StreamEventTypeDelta     StreamEventType = "message.delta"
	StreamEventTypeProgress  StreamEventType = "message.progress"
	StreamEventTypeStep      StreamEventType = "message.step"
	StreamEventTypeCompleted StreamEventType = "message.completed"
	StreamEventTypeFailed    StreamEventType = "message.failed"
)

// StreamEvent 是 CodeAssist 输出给 Web 层的稳定事件。
type StreamEvent struct {
	Type      StreamEventType
	MessageID int64
	Text      string
	Step      *domain.AIMessageStep
	Usage     ai.Usage
	Err       error
}

// EventEmitter 接收一次对话产生的实时事件。
type EventEmitter func(StreamEvent) error

//go:generate go tool mockgen -source=./service.go -package=codeassistmocks -destination=./mocks/service.mock.go -typed
// Service 定义 AI 代码助手业务能力。
type Service interface {
	// CreateConversation 创建项目级 AI 会话。
	CreateConversation(ctx context.Context, projectID int64, title string) (domain.AIConversation, error)
	// ListConversations 查询当前用户在项目下的 AI 会话。
	ListConversations(ctx context.Context, projectID int64) ([]domain.AIConversation, error)
	// ConversationDetail 查询当前用户的会话消息和候选变更。
	ConversationDetail(ctx context.Context, conversationID int64) ([]domain.AIMessage,
		[]domain.AIChangeSet, error)
	// Chat 执行一次流式对话。
	Chat(ctx context.Context, request domain.AIChatRequest, emit EventEmitter) error
	// ApplyChangeSet 原子应用一个或多个文件的候选变更。
	ApplyChangeSet(ctx context.Context, id int64) ([]domain.CodebookProjectChangeResult, error)
}

type service struct {
	repo      repository.CodeAssistRepository
	codebooks codebookSvc.Service
	workspace codebookSvc.WorkspaceService
	files     codebookSvc.ProjectFileService
	provider  ai.Provider
}

// NewService 创建 AI 代码助手服务。
func NewService(repo repository.CodeAssistRepository, codebooks codebookSvc.Service,
	workspace codebookSvc.WorkspaceService, files codebookSvc.ProjectFileService,
	provider ai.Provider) Service {
	return &service{
		repo:      repo,
		codebooks: codebooks,
		workspace: workspace,
		files:     files,
		provider:  provider,
	}
}

func (s *service) CreateConversation(ctx context.Context, projectID int64,
	title string) (domain.AIConversation, error) {
	if err := ai.EnsureAvailable(s.provider); err != nil {
		return domain.AIConversation{}, err
	}
	if _, err := s.codebooks.GetProjectByID(ctx, projectID); err != nil {
		return domain.AIConversation{}, err
	}
	conversation := domain.AIConversation{
		UserID:    ctxutil.GetUserID(ctx).Int64(),
		ProjectID: projectID,
		Title:     title,
		Provider:  s.provider.Name(),
		Model:     s.provider.Model(),
		Status:    domain.AIConversationStatusActive,
	}
	if err := conversation.ValidateCreate(); err != nil {
		return domain.AIConversation{}, err
	}
	return s.repo.CreateConversation(ctx, conversation)
}

func (s *service) ListConversations(ctx context.Context, projectID int64) ([]domain.AIConversation, error) {
	if projectID <= 0 {
		return nil, fmt.Errorf("%w: invalid AI conversation project", errs.ErrInvalidParameter)
	}
	if _, err := s.codebooks.GetProjectByID(ctx, projectID); err != nil {
		return nil, err
	}
	return s.repo.ListConversations(ctx, ctxutil.GetUserID(ctx).Int64(), projectID, conversationListLimit)
}

func (s *service) ConversationDetail(ctx context.Context,
	conversationID int64) ([]domain.AIMessage, []domain.AIChangeSet, error) {
	if _, err := s.userConversation(ctx, conversationID); err != nil {
		return nil, nil, err
	}
	messages, err := s.repo.ListMessages(ctx, conversationID, messageDetailLimit)
	if err != nil {
		return nil, nil, err
	}
	changeSets, err := s.repo.ListChangeSets(ctx, conversationID)
	return messages, changeSets, err
}

func (s *service) userConversation(ctx context.Context, id int64) (domain.AIConversation, error) {
	if id <= 0 {
		return domain.AIConversation{}, fmt.Errorf("%w: invalid AI conversation ID", errs.ErrInvalidParameter)
	}
	conversation, err := s.repo.GetConversationByID(ctx, id)
	if err != nil {
		return domain.AIConversation{}, err
	}
	if conversation.UserID != ctxutil.GetUserID(ctx).Int64() {
		return domain.AIConversation{}, fmt.Errorf("AI conversation is not accessible")
	}
	return conversation, nil
}
