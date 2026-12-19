package dao

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CodebookProjectChange struct {
	Operation                string
	Path                     string
	SourcePath               string
	NodeID                   int64
	ExpectedCurrentVersionID int64
	ExpectedHash             string
	Code                     string
	Message                  string
	SourceKey                string
	CleanupObjectKeys        []string
}

type CodebookProjectChangeSet struct {
	ProjectID    int64
	BaseRevision int64
	Changes      []CodebookProjectChange
}

type CodebookProjectChangeResult struct {
	Path              string
	SourcePath        string
	Operation         string
	NodeID            int64
	VersionID         int64
	CleanupObjectKeys []string
}

// ApplyProjectChangeSet 原子创建、更新、重命名或删除项目文件，并且只递增一次源码修订号。
func (g *GORMCodebookDAO) ApplyProjectChangeSet(ctx context.Context,
	request CodebookProjectChangeSet) ([]CodebookProjectChangeResult, error) {
	var result []CodebookProjectChangeResult
	err := g.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var project CodebookProject
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND scope = ? AND status = ?", request.ProjectID,
				domain.CodebookScopeTenant.String(), domain.CodebookProjectStatusNormal.String()).
			First(&project).Error; err != nil {
			return err
		}
		var existing []Codebook
		if err := tx.Where("project_id = ? AND scope = ?", request.ProjectID,
			domain.CodebookScopeTenant.String()).Find(&existing).Error; err != nil {
			return err
		}
		root, _ := buildCodebookImportTree(existing)
		paths := indexCodebookImportPaths(root)
		if project.SourceRevision != request.BaseRevision {
			// 上次提交成功但响应丢失时，重试仍携带旧修订号。只有整批结果都能核对上才返回成功。
			var err error
			result, err = resolveReplayedChanges(tx, request.Changes, paths)
			return err
		}
		batch, err := planProjectChanges(tx, paths, request.Changes)
		if err != nil {
			return err
		}
		result, err = batch.apply(ctx, tx, request, existing)
		if err != nil {
			return err
		}
		return bumpProjectSourceRevision(tx, domain.CodebookScopeTenant.String(), request.ProjectID)
	})
	return result, codebookWriteError(err)
}

type projectChangePlan struct {
	creates []CodebookImportFile
	updates []CodebookProjectChange
	renames []CodebookProjectChange
	deletes []CodebookProjectChange
}

// 所有操作都对照同一份初始目录校验，避免前一项写入影响后续冲突判断。
func planProjectChanges(tx *gorm.DB, paths map[string]*codebookImportNode, changes []CodebookProjectChange) (*projectChangePlan, error) {
	plan := &projectChangePlan{}
	for _, change := range changes {
		key := strings.ToLower(change.Path)
		switch change.Operation {
		case domain.CodebookChangeOperationCreate.String():
			if _, exists := paths[key]; exists {
				return nil, errs.ErrCodebookNameConflict
			}
			plan.creates = append(plan.creates, CodebookImportFile{
				Path: change.Path, Code: change.Code,
				StorageType: domain.CodebookContentInline.String(), Size: int64(len(change.Code)),
				ContentType: "text/plain; charset=utf-8", Hash: hashCode(change.Code),
				Message: change.Message, SourceKey: change.SourceKey,
			})
		case domain.CodebookChangeOperationUpdate.String():
			if err := validateExistingFileChange(tx, paths, change.Path, change); err != nil {
				return nil, err
			}
			plan.updates = append(plan.updates, change)
		case domain.CodebookChangeOperationRename.String():
			if _, exists := paths[key]; exists {
				return nil, errs.ErrCodebookNameConflict
			}
			if err := validateExistingFileChange(tx, paths, change.SourcePath, change); err != nil {
				return nil, err
			}
			plan.renames = append(plan.renames, change)
		case domain.CodebookChangeOperationDelete.String():
			if err := validateExistingFileChange(tx, paths, change.Path, change); err != nil {
				return nil, err
			}
			plan.deletes = append(plan.deletes, change)
		default:
			return nil, fmt.Errorf("unsupported Codebook project change operation: %s", change.Operation)
		}
	}

	return plan, nil
}

func (batch *projectChangePlan) apply(ctx context.Context, tx *gorm.DB, request CodebookProjectChangeSet, existing []Codebook) ([]CodebookProjectChangeResult, error) {
	applied := make(map[string]CodebookProjectChangeResult, len(request.Changes))
	if len(batch.creates) > 0 {
		plan, err := buildCodebookImportPlan(CodebookImport{
			ProjectID: request.ProjectID, Files: batch.creates,
		}, existing, time.Now().UnixMilli())
		if err != nil {
			return nil, err
		}
		if err = plan.persist(tx, codebookAuthorUserID(ctx)); err != nil {
			return nil, err
		}
		for _, node := range plan.files {
			applied[strings.ToLower(node.file.Path)] = CodebookProjectChangeResult{
				Path: node.file.Path, Operation: domain.CodebookChangeOperationCreate.String(),
				NodeID: node.entity.ID, VersionID: node.versionID,
			}
		}
	}
	for _, change := range batch.updates {
		versionID, err := applyCodebookUpdate(tx, ctx, change)
		if err != nil {
			return nil, err
		}
		applied[strings.ToLower(change.Path)] = CodebookProjectChangeResult{
			Path: change.Path, Operation: change.Operation,
			NodeID: change.NodeID, VersionID: versionID,
		}
	}
	for _, change := range batch.renames {
		versionID, err := applyCodebookRename(tx, change)
		if err != nil {
			return nil, err
		}
		applied[strings.ToLower(change.Path)] = CodebookProjectChangeResult{
			Path: change.Path, SourcePath: change.SourcePath, Operation: change.Operation,
			NodeID: change.NodeID, VersionID: versionID,
		}
	}
	for _, change := range batch.deletes {
		objectKeys, err := applyCodebookDelete(tx, change)
		if err != nil {
			return nil, err
		}
		applied[strings.ToLower(change.Path)] = CodebookProjectChangeResult{
			Path: change.Path, Operation: change.Operation, NodeID: change.NodeID,
			CleanupObjectKeys: objectKeys,
		}
	}
	// 分组写入后按调用方提交的顺序返回结果。
	result := make([]CodebookProjectChangeResult, 0, len(request.Changes))
	for _, change := range request.Changes {
		result = append(result, applied[strings.ToLower(change.Path)])
	}
	return result, nil
}

func resolveReplayedChanges(tx *gorm.DB, changes []CodebookProjectChange,
	paths map[string]*codebookImportNode) ([]CodebookProjectChangeResult, error) {
	results := make([]CodebookProjectChangeResult, 0, len(changes))
	for _, change := range changes {
		node, exists := paths[strings.ToLower(change.Path)]
		result := CodebookProjectChangeResult{Path: change.Path, Operation: change.Operation, NodeID: change.NodeID}
		switch change.Operation {
		case domain.CodebookChangeOperationDelete.String():
			// 原路径消失也可能是文件改名，必须同时确认原节点已删除。
			var count int64
			if err := tx.Model(&Codebook{}).Where("id = ?", change.NodeID).Count(&count).Error; err != nil {
				return nil, err
			}
			if exists || count > 0 {
				return nil, errs.ErrCodebookVersionConflict
			}
			result.CleanupObjectKeys = change.CleanupObjectKeys
		case domain.CodebookChangeOperationRename.String():
			// 改名沿用原内容版本，目标路径应指向同一节点和版本。
			if !exists || node.entity.ID != change.NodeID || node.entity.CurrentVersionID != change.ExpectedCurrentVersionID {
				return nil, errs.ErrCodebookVersionConflict
			}
			result.SourcePath = change.SourcePath
			result.VersionID = node.entity.CurrentVersionID
		default:
			// 新建和更新都会产生版本。只比较内容会把其他来源写入的相同代码误认成本次提交。
			if !exists || node.entity.Kind != domain.CodebookKindFile.String() || node.entity.CurrentVersionID == 0 || change.SourceKey == "" {
				return nil, errs.ErrCodebookVersionConflict
			}
			var version CodebookVersion
			if err := tx.Where("id = ? AND node_id = ?", node.entity.CurrentVersionID, node.entity.ID).First(&version).Error; err != nil {
				return nil, err
			}
			if version.SourceKey == nil || *version.SourceKey != change.SourceKey || version.Hash != hashCode(change.Code) {
				return nil, errs.ErrCodebookVersionConflict
			}
			result.NodeID = node.entity.ID
			result.VersionID = version.ID
		}
		results = append(results, result)
	}
	return results, nil
}

func applyCodebookUpdate(tx *gorm.DB, ctx context.Context,
	change CodebookProjectChange) (int64, error) {
	var maxVersionNo int64
	if err := tx.Model(&CodebookVersion{}).Where("node_id = ?", change.NodeID).
		Select("COALESCE(MAX(version_no), 0)").Scan(&maxVersionNo).Error; err != nil {
		return 0, err
	}
	sourceKey := change.SourceKey
	version := CodebookVersion{
		NodeID: change.NodeID, Scope: domain.CodebookScopeTenant.String(),
		VersionNo: maxVersionNo + 1, Code: change.Code,
		StorageType: domain.CodebookContentInline.String(), Size: int64(len(change.Code)),
		ContentType: "text/plain; charset=utf-8", Hash: hashCode(change.Code),
		Message: change.Message, AuthorUserID: codebookAuthorUserID(ctx),
		CTime: time.Now().UnixMilli(),
	}
	if sourceKey != "" {
		version.SourceKey = &sourceKey
	}
	if err := tx.Create(&version).Error; err != nil {
		return 0, err
	}
	if err := tx.Model(&Codebook{}).Where("id = ?", change.NodeID).
		Updates(map[string]any{
			"current_version_id": version.ID, "utime": time.Now().UnixMilli(),
		}).Error; err != nil {
		return 0, err
	}
	return version.ID, nil
}

func validateExistingFileChange(tx *gorm.DB, paths map[string]*codebookImportNode,
	filePath string, change CodebookProjectChange) error {
	node, exists := paths[strings.ToLower(filePath)]
	if !exists || node.entity.ID != change.NodeID ||
		node.entity.Kind != domain.CodebookKindFile.String() ||
		node.entity.CurrentVersionID != change.ExpectedCurrentVersionID {
		return errs.ErrCodebookVersionConflict
	}
	var version CodebookVersion
	if err := tx.Where("id = ? AND node_id = ?", change.ExpectedCurrentVersionID,
		change.NodeID).First(&version).Error; err != nil {
		return err
	}
	actualHash := version.Hash
	// 兼容未保存哈希的历史版本，仍需核对内容。
	if actualHash == "" {
		actualHash = hashCode(version.Code)
	}
	if actualHash != change.ExpectedHash {
		return errs.ErrCodebookVersionConflict
	}
	return nil
}

func applyCodebookRename(tx *gorm.DB, change CodebookProjectChange) (int64, error) {
	if err := renameCodebookNode(tx, change.NodeID, path.Base(change.Path),
		time.Now().UnixMilli()); err != nil {
		return 0, err
	}
	return change.ExpectedCurrentVersionID, nil
}

func applyCodebookDelete(tx *gorm.DB, change CodebookProjectChange) ([]string, error) {
	var objectKeys []string
	if err := tx.Model(&CodebookVersion{}).
		Where("node_id = ? AND storage_type = ? AND object_key <> ''", change.NodeID,
			domain.CodebookContentBlob.String()).
		Distinct("object_key").Pluck("object_key", &objectKeys).Error; err != nil {
		return nil, err
	}
	// 删除会移除全部历史版本。清理清单不一致时中止事务，避免提交后遗漏对象。
	slices.Sort(objectKeys)
	expectedKeys := slices.Clone(change.CleanupObjectKeys)
	slices.Sort(expectedKeys)
	if !slices.Equal(objectKeys, expectedKeys) {
		return nil, errs.ErrCodebookVersionConflict
	}
	if err := tx.Where("node_id = ?", change.NodeID).Delete(&CodebookVersion{}).Error; err != nil {
		return nil, err
	}
	result := tx.Where("id = ?", change.NodeID).Delete(&Codebook{})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return objectKeys, nil
}

func indexCodebookImportPaths(root *codebookImportNode) map[string]*codebookImportNode {
	result := make(map[string]*codebookImportNode)
	var walk func(*codebookImportNode, string)
	walk = func(parent *codebookImportNode, parentPath string) {
		for _, child := range parent.children {
			childPath := path.Join(parentPath, child.entity.Name)
			result[strings.ToLower(childPath)] = child
			walk(child, childPath)
		}
	}
	walk(root, "")
	return result
}
