package codebook

import (
	"context"
	"fmt"
	"strings"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/Duke1616/etask/pkg/sorter"
	"golang.org/x/sync/errgroup"
)

func (s *service) CreateProject(ctx context.Context, req domain.CodebookProject) (int64, error) {
	tenantID := ctxutil.GetTenantID(ctx).Int64()
	if tenantID <= 0 {
		return 0, fmt.Errorf("%w: 租户 ID 不能为空", errs.ErrInvalidParameter)
	}
	req.Scope = domain.CodebookScopeTenant
	if err := req.Validate(); err != nil {
		return 0, err
	}
	if err := s.validateArtifactNamespace(ctx, req.ArtifactNamespace, 0); err != nil {
		return 0, err
	}
	if req.SortNo <= 0 {
		sortNo, err := s.repo.GetProjectMaxSortNo(ctx)
		if err != nil {
			return 0, err
		}
		req.SortNo = sortNo + sorter.DefaultIndexGap
	}
	return s.repo.CreateProject(ctx, req)
}

func (s *service) GetProjectByID(ctx context.Context, id int64) (domain.CodebookProject, error) {
	if id <= 0 {
		return domain.CodebookProject{}, fmt.Errorf("%w: 项目 ID 非法: %d", errs.ErrInvalidParameter, id)
	}
	return s.repo.GetProjectByID(ctx, id)
}

func (s *service) ListProjects(ctx context.Context,
	query domain.CodebookProjectListQuery) ([]domain.CodebookProject, int64, error) {
	query.Keyword = strings.TrimSpace(query.Keyword)
	if query.Scope == "" {
		query.Scope = domain.CodebookScopeTenant
	}
	if !query.Scope.Valid() {
		return nil, 0, fmt.Errorf("%w: 项目作用域非法: %s", errs.ErrInvalidParameter, query.Scope)
	}
	if query.Status == "" {
		query.Status = domain.CodebookProjectStatusNormal
	}
	if !query.Status.Valid() {
		return nil, 0, fmt.Errorf("%w: 项目状态非法: %s", errs.ErrInvalidParameter, query.Status)
	}
	if query.Scope == domain.CodebookScopeSystem && query.Status != domain.CodebookProjectStatusNormal {
		return nil, 0, fmt.Errorf("%w: 公共库不支持归档状态", errs.ErrInvalidParameter)
	}
	if query.Offset < 0 || query.Limit < 0 {
		return nil, 0, fmt.Errorf("%w: 分页参数非法", errs.ErrInvalidParameter)
	}
	var (
		eg    errgroup.Group
		res   []domain.CodebookProject
		total int64
	)
	eg.Go(func() error {
		var err error
		res, err = s.repo.ListProjects(ctx, query)
		return err
	})
	eg.Go(func() error {
		var err error
		total, err = s.repo.CountProjects(ctx, query)
		return err
	})
	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}
	return res, total, nil
}

func (s *service) ListReferenceProjects(ctx context.Context, keyword string, excludeProjectID, offset, limit int64) ([]domain.CodebookProject, int64, error) {
	if excludeProjectID < 0 || offset < 0 || limit < 0 {
		return nil, 0, fmt.Errorf("%w: 分页参数非法", errs.ErrInvalidParameter)
	}
	if limit == 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	keyword = strings.TrimSpace(keyword)
	var (
		eg       errgroup.Group
		projects []domain.CodebookProject
		total    int64
	)
	eg.Go(func() error {
		var err error
		projects, err = s.repo.ListReferenceProjects(ctx, keyword, excludeProjectID, offset, limit)
		return err
	})
	eg.Go(func() error {
		var err error
		total, err = s.repo.CountReferenceProjects(ctx, keyword, excludeProjectID)
		return err
	})
	if err := eg.Wait(); err != nil {
		return nil, 0, err
	}
	return projects, total, nil
}

func (s *service) SystemChildren(ctx context.Context, rootID, parentID int64) ([]domain.Codebook, error) {
	if rootID <= 0 || parentID < 0 {
		return nil, fmt.Errorf("%w: SYSTEM 项目目录参数非法", errs.ErrInvalidParameter)
	}
	actualParentID := parentID
	if parentID == 0 {
		root, err := s.repo.GetByID(ctx, rootID)
		if err != nil {
			return nil, err
		}
		if root.Scope != domain.CodebookScopeSystem || !root.IsDirectory() || root.ParentID != 0 {
			return nil, fmt.Errorf("%w: SYSTEM 项目根节点非法: %d", errs.ErrInvalidParameter, rootID)
		}
		actualParentID = rootID
	} else {
		parent, err := s.repo.GetNodeByID(ctx, parentID)
		if err != nil {
			return nil, err
		}
		rootPath := fmt.Sprintf("/%d/", rootID)
		if parent.Scope != domain.CodebookScopeSystem ||
			(parent.ID != rootID && !strings.Contains(parent.PathIDs, rootPath)) {
			return nil, fmt.Errorf("%w: SYSTEM 项目目录不属于当前项目", errs.ErrInvalidParameter)
		}
	}
	return s.repo.ListChildrenByScope(ctx, 0, actualParentID, domain.CodebookScopeSystem)
}

func (s *service) UpdateProject(ctx context.Context, req domain.CodebookProject) (int64, error) {
	if req.ID <= 0 {
		return 0, fmt.Errorf("%w: 项目 ID 非法: %d", errs.ErrInvalidParameter, req.ID)
	}
	old, err := s.repo.GetProjectByID(ctx, req.ID)
	if err != nil {
		return 0, err
	}
	if err = old.ValidateWritable(); err != nil {
		return 0, err
	}
	if old.ArtifactNamespace != "" && req.ArtifactNamespace != "" && req.ArtifactNamespace != old.ArtifactNamespace {
		return 0, fmt.Errorf("%w: 制品库导入命名空间设置后不能修改", errs.ErrInvalidParameter)
	}
	if req.ArtifactNamespace == "" {
		req.ArtifactNamespace = old.ArtifactNamespace
	}
	req.MergeForUpdate(old)
	if err = req.Validate(); err != nil {
		return 0, err
	}
	if err = s.validateArtifactNamespace(ctx, req.ArtifactNamespace, req.ID); err != nil {
		return 0, err
	}
	return s.repo.UpdateProject(ctx, req)
}

func (s *service) validateArtifactNamespace(ctx context.Context, namespace string, excludeID int64) error {
	if namespace == "" {
		return nil
	}
	exists, err := s.repo.ArtifactNamespaceExists(ctx, namespace, excludeID)
	if err != nil {
		return fmt.Errorf("查询制品库导入命名空间失败: %w", err)
	}
	if exists {
		return fmt.Errorf("%w: 制品库导入命名空间 %s 已存在", errs.ErrInvalidParameter, namespace)
	}
	return nil
}

func (s *service) validateProjectWrite(ctx context.Context, projectID int64) error {
	project, err := s.repo.GetProjectByID(ctx, projectID)
	if err != nil {
		return err
	}
	return project.ValidateWritable()
}

func (s *service) ArchiveProject(ctx context.Context, id int64) (int64, error) {
	if id <= 0 {
		return 0, fmt.Errorf("%w: 项目 ID 非法: %d", errs.ErrInvalidParameter, id)
	}
	return s.repo.ArchiveProject(ctx, id)
}

func (s *service) RestoreProject(ctx context.Context, id int64) (int64, error) {
	if id <= 0 {
		return 0, fmt.Errorf("%w: 项目 ID 非法: %d", errs.ErrInvalidParameter, id)
	}
	return s.repo.RestoreProject(ctx, id)
}
