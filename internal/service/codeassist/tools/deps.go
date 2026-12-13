package tools

import (
	"context"
	"encoding/json"

	"github.com/Duke1616/etask/internal/domain"
)

const (
	ReadWorkspaceFilesName = "read_workspace_files"
	SearchWorkspaceName    = "search_workspace"
	ValidateCodeName       = "validate_code"
	ReadSkillName          = "read_skill"
	TodoWriteName          = "todo_write"
	ProposeChangeSetName   = "propose_changeset"
)

// RecoverableError 表示可反馈给大模型并在下一轮自我修正的工具错误。
// 非 RecoverableError 将被视为致命系统错误并中止控制循环。
type RecoverableError struct {
	Err error
}

func (e *RecoverableError) Error() string { return e.Err.Error() }
func (e *RecoverableError) Unwrap() error { return e.Err }

// ProgressEmitter 向外层流式通道发送进度文本。
type ProgressEmitter func(text string) error

// FileReaderFunc 读取工作区文件并返回编码后的 JSON 结果。
type FileReaderFunc func(ctx context.Context, arguments string) (json.RawMessage, error)

// FileLoaderFunc 按工作区节点加载文本内容（仅用于内容检索）。
type FileLoaderFunc func(ctx context.Context, node domain.WorkspaceNode) (string, error)

// CodeValidatorFunc 对单份代码执行静态语法与契约诊断。
type CodeValidatorFunc func(ctx context.Context, path, code string) []domain.AIDiagnostic

// SkillFinderFunc 按技能名称查询完整技能手册正文。
type SkillFinderFunc func(name string) (string, bool)

// ChangeSetCreatorFunc 创建并校验候选变更集，成功返回摘要文本。
type ChangeSetCreatorFunc func(ctx context.Context, arguments string) (string, error)
