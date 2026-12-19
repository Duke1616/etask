package codebook

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
)

func (s *service) ApplyProjectChangeSet(ctx context.Context,
	req domain.CodebookProjectChangeSet) ([]domain.CodebookProjectChangeResult, error) {
	if req.ProjectID <= 0 || req.BaseRevision < 0 || len(req.Changes) == 0 || len(req.Changes) > 30 {
		return nil, fmt.Errorf("%w: 项目变更集上下文非法", errs.ErrInvalidParameter)
	}
	project, err := s.repo.GetProjectByID(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	if err = project.ValidateWritable(); err != nil {
		return nil, err
	}
	if err = validateCodebookWriteScope(ctx, project.Scope); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(req.Changes))
	touchedNodes := make(map[int64]struct{}, len(req.Changes))
	for index := range req.Changes {
		change := &req.Changes[index]
		if err = prepareProjectChange(change); err != nil {
			return nil, err
		}
		key := strings.ToLower(change.Path)
		if _, exists := seen[key]; exists {
			return nil, fmt.Errorf("%w: 项目变更集包含重复路径 %s",
				errs.ErrInvalidParameter, change.Path)
		}
		seen[key] = struct{}{}
		if change.NodeID > 0 {
			if _, exists := touchedNodes[change.NodeID]; exists {
				return nil, fmt.Errorf("%w: 项目变更集重复操作节点 %d",
					errs.ErrInvalidParameter, change.NodeID)
			}
			touchedNodes[change.NodeID] = struct{}{}
		}
	}
	return s.repo.ApplyProjectChangeSet(ctx, req)
}

func prepareProjectChange(change *domain.CodebookProjectChange) error {
	var err error
	change.Path, err = validateImportPath(change.Path)
	if err != nil {
		return err
	}
	switch change.Operation {
	case domain.CodebookChangeOperationCreate:
		if err = validateProjectChangeCode(*change); err != nil {
			return err
		}
		if change.NodeID != 0 || change.ExpectedCurrentVersionID != 0 || change.ExpectedHash != "" {
			return fmt.Errorf("%w: 新建文件包含已有版本上下文", errs.ErrInvalidParameter)
		}
	case domain.CodebookChangeOperationUpdate:
		if err = validateProjectChangeCode(*change); err != nil {
			return err
		}
		if !hasProjectChangeBase(*change) {
			return fmt.Errorf("%w: 更新文件缺少基础版本上下文", errs.ErrInvalidParameter)
		}
	case domain.CodebookChangeOperationRename:
		change.SourcePath, err = validateImportPath(change.SourcePath)
		if err != nil {
			return err
		}
		if strings.EqualFold(change.SourcePath, change.Path) || path.Dir(change.SourcePath) != path.Dir(change.Path) {
			return fmt.Errorf("%w: 文件只能在原目录内重命名", errs.ErrInvalidParameter)
		}
		if change.Code != "" || !hasProjectChangeBase(*change) {
			return fmt.Errorf("%w: 重命名文件缺少基础版本上下文", errs.ErrInvalidParameter)
		}
	case domain.CodebookChangeOperationDelete:
		if change.SourcePath != "" || change.Code != "" || !hasProjectChangeBase(*change) {
			return fmt.Errorf("%w: 删除文件缺少基础版本上下文", errs.ErrInvalidParameter)
		}
	default:
		return fmt.Errorf("%w: 不支持的项目变更操作 %s", errs.ErrInvalidParameter, change.Operation)
	}
	return nil
}

func validateProjectChangeCode(change domain.CodebookProjectChange) error {
	if strings.TrimSpace(change.Code) == "" || int64(len(change.Code)) > inlineContentMaxSize {
		return fmt.Errorf("%w: 项目变更文件 %s 内容为空或超出限制",
			errs.ErrInvalidParameter, change.Path)
	}
	return nil
}

func hasProjectChangeBase(change domain.CodebookProjectChange) bool {
	return change.NodeID > 0 && change.ExpectedCurrentVersionID > 0 && change.ExpectedHash != ""
}
