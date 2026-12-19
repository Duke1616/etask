package dao

import (
	"context"
	"time"

	"github.com/Duke1616/etask/internal/domain"
	"gorm.io/gorm"
)

// CodebookProject 映射代码资源项目表。
type CodebookProject struct {
	ID                int64   `gorm:"primaryKey;column:id;type:bigint;autoIncrement;comment:'代码项目自增ID'"`
	TenantID          int64   `gorm:"column:tenant_id;type:bigint unsigned;not null;default:0;index;uniqueIndex:uniq_codebook_project_tenant_name,priority:1;uniqueIndex:uniq_codebook_project_tenant_namespace,priority:1;comment:'租户ID'"`
	Scope             string  `gorm:"column:scope;type:varchar(32);not null;default:'TENANT';index;comment:'作用域，项目仅用于TENANT'"`
	Name              string  `gorm:"column:name;type:varchar(128);not null;uniqueIndex:uniq_codebook_project_tenant_name,priority:2;comment:'项目名称'"`
	Desc              string  `gorm:"column:description;type:varchar(255);not null;default:'';comment:'项目描述'"`
	SortNo            int64   `gorm:"column:sort_no;type:bigint;not null;default:0;comment:'排序号'"`
	Status            string  `gorm:"column:status;type:varchar(32);not null;default:'NORMAL';index;comment:'项目状态 NORMAL/ARCHIVED'"`
	ArtifactEnabled   bool    `gorm:"column:artifact_enabled;type:tinyint(1);not null;default:0;comment:'是否为制品库'"`
	ArtifactNamespace *string `gorm:"column:artifact_namespace;type:varchar(64);uniqueIndex:uniq_codebook_project_tenant_namespace,priority:2;comment:'制品库租户内唯一导入命名空间'"`
	SourceRevision    int64   `gorm:"column:source_revision;type:bigint;not null;default:0;comment:'项目源码修订号'"`
	CTime             int64   `gorm:"column:ctime;type:bigint;comment:'创建时间(毫秒)'"`
	UTime             int64   `gorm:"column:utime;type:bigint;comment:'更新时间(毫秒)'"`
}

func (CodebookProject) TableName() string {
	return "codebook_project"
}

// CodebookProjectDAO 定义代码资源项目的数据访问操作。
type CodebookProjectDAO interface {
	// Create 插入一个代码资源项目。
	Create(ctx context.Context, p CodebookProject) (int64, error)
	// GetByID 根据主键 ID 查询代码资源项目，包括已归档项目。
	GetByID(ctx context.Context, id int64) (CodebookProject, error)
	// List 按状态分页查询代码资源项目。
	List(ctx context.Context, status, keyword string, offset, limit int64) ([]CodebookProject, error)
	// ListArtifactProjects 查询当前租户下全部可作为依赖使用的制品库项目。
	ListArtifactProjects(ctx context.Context) ([]CodebookProject, error)
	// ArtifactNamespaceExists 判断当前租户是否存在同名制品导入命名空间。
	ArtifactNamespaceExists(ctx context.Context, namespace string, excludeID int64) (bool, error)
	// Count 按状态统计代码资源项目总数。
	Count(ctx context.Context, status, keyword string) (int64, error)
	// ListReferenceProjects 分页查询当前租户可引用的正常和归档项目。
	ListReferenceProjects(ctx context.Context, keyword string, excludeProjectID, offset, limit int64) ([]CodebookProject, error)
	// CountReferenceProjects 统计当前租户可引用的正常和归档项目数量。
	CountReferenceProjects(ctx context.Context, keyword string, excludeProjectID int64) (int64, error)
	// GetMaxSortNo 查询当前租户项目最大的排序号。
	GetMaxSortNo(ctx context.Context) (int64, error)
	// Update 更新代码资源项目。
	Update(ctx context.Context, p CodebookProject) (int64, error)
	// Archive 归档代码资源项目，但不影响已有任务和执行能力。
	Archive(ctx context.Context, id int64) (int64, error)
	// Restore 恢复已归档的代码资源项目。
	Restore(ctx context.Context, id int64) (int64, error)
}

// GORMCodebookProjectDAO 基于 GORM 实现 CodebookProjectDAO。
type GORMCodebookProjectDAO struct {
	db *gorm.DB
}

// NewGORMCodebookProjectDAO 创建 GORM 版 CodebookProjectDAO。
func NewGORMCodebookProjectDAO(db *gorm.DB) CodebookProjectDAO {
	return &GORMCodebookProjectDAO{db: db}
}

// Create 插入一个代码资源项目。
func (g *GORMCodebookProjectDAO) Create(ctx context.Context, p CodebookProject) (int64, error) {
	now := time.Now().UnixMilli()
	p.CTime, p.UTime = now, now
	if p.Status == "" {
		p.Status = domain.CodebookProjectStatusNormal.String()
	}
	if p.Scope == "" {
		p.Scope = domain.CodebookScopeTenant.String()
	}
	err := g.db.WithContext(ctx).Create(&p).Error
	return p.ID, err
}

// GetByID 根据主键 ID 查询代码资源项目，包括已归档项目。
func (g *GORMCodebookProjectDAO) GetByID(ctx context.Context, id int64) (CodebookProject, error) {
	var res CodebookProject
	err := g.db.WithContext(ctx).
		Where("id = ?", id).
		First(&res).Error
	return res, err
}

// List 按状态分页查询代码资源项目。
func (g *GORMCodebookProjectDAO) List(ctx context.Context, status, keyword string,
	offset, limit int64) ([]CodebookProject, error) {
	var res []CodebookProject
	db := g.projectsByStatus(ctx, status, keyword)
	err := db.
		Order("sort_no ASC, id ASC").
		Offset(int(offset)).
		Limit(int(limit)).
		Find(&res).Error
	return res, err
}

// ListArtifactProjects 查询当前租户下全部可作为依赖使用的制品库项目。
func (g *GORMCodebookProjectDAO) ListArtifactProjects(ctx context.Context) ([]CodebookProject, error) {
	var res []CodebookProject
	err := g.db.WithContext(ctx).
		Where("scope = ? AND artifact_enabled = ?", domain.CodebookScopeTenant.String(), true).
		Order("sort_no ASC, id ASC").
		Find(&res).Error
	return res, err
}

// ArtifactNamespaceExists 判断当前租户是否存在同名制品导入命名空间。
func (g *GORMCodebookProjectDAO) ArtifactNamespaceExists(ctx context.Context, namespace string, excludeID int64) (bool, error) {
	var count int64
	db := g.db.WithContext(ctx).Model(&CodebookProject{}).
		Where("artifact_namespace = ?", namespace)
	if excludeID > 0 {
		db = db.Where("id <> ?", excludeID)
	}
	err := db.Count(&count).Error
	return count > 0, err
}

// Count 按状态统计代码资源项目总数。
func (g *GORMCodebookProjectDAO) Count(ctx context.Context, status, keyword string) (int64, error) {
	var count int64
	err := g.projectsByStatus(ctx, status, keyword).Count(&count).Error
	return count, err
}

func (g *GORMCodebookProjectDAO) projectsByStatus(ctx context.Context, status, keyword string) *gorm.DB {
	db := g.db.WithContext(ctx).Model(&CodebookProject{}).Where("status = ?", status)
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("name LIKE ? OR description LIKE ?", like, like)
	}
	return db
}

func (g *GORMCodebookProjectDAO) ListReferenceProjects(ctx context.Context, keyword string,
	excludeProjectID, offset, limit int64) ([]CodebookProject, error) {
	var projects []CodebookProject
	db := g.referenceProjects(ctx, keyword, excludeProjectID)
	err := db.Order("sort_no ASC, name ASC, id ASC").
		Offset(int(offset)).Limit(int(limit)).Find(&projects).Error
	return projects, err
}

func (g *GORMCodebookProjectDAO) CountReferenceProjects(ctx context.Context, keyword string, excludeProjectID int64) (int64, error) {
	var total int64
	err := g.referenceProjects(ctx, keyword, excludeProjectID).Count(&total).Error
	return total, err
}

func (g *GORMCodebookProjectDAO) referenceProjects(ctx context.Context, keyword string, excludeProjectID int64) *gorm.DB {
	db := g.db.WithContext(ctx).Model(&CodebookProject{}).Where("scope = ? AND status IN ?", domain.CodebookScopeTenant.String(), []string{
		domain.CodebookProjectStatusNormal.String(),
		domain.CodebookProjectStatusArchived.String(),
	})
	if keyword != "" {
		like := "%" + keyword + "%"
		db = db.Where("name LIKE ? OR description LIKE ?", like, like)
	}
	if excludeProjectID > 0 {
		db = db.Where("id <> ?", excludeProjectID)
	}
	return db
}

// GetMaxSortNo 查询当前租户项目最大的排序号。
func (g *GORMCodebookProjectDAO) GetMaxSortNo(ctx context.Context) (int64, error) {
	var sortNo int64
	err := g.db.WithContext(ctx).
		Model(&CodebookProject{}).
		Where("status = ?", domain.CodebookProjectStatusNormal.String()).
		Select("COALESCE(MAX(sort_no), 0)").
		Scan(&sortNo).Error
	return sortNo, err
}

// Update 更新代码资源项目。
func (g *GORMCodebookProjectDAO) Update(ctx context.Context, p CodebookProject) (int64, error) {
	res := g.db.WithContext(ctx).Model(&CodebookProject{}).
		Where("id = ?", p.ID).
		Updates(map[string]any{
			"name":               p.Name,
			"description":        p.Desc,
			"sort_no":            p.SortNo,
			"artifact_enabled":   p.ArtifactEnabled,
			"artifact_namespace": p.ArtifactNamespace,
			"utime":              time.Now().UnixMilli(),
		})
	return res.RowsAffected, res.Error
}

// Archive 归档代码资源项目，但不影响已有任务和执行能力。
func (g *GORMCodebookProjectDAO) Archive(ctx context.Context, id int64) (int64, error) {
	res := g.db.WithContext(ctx).Model(&CodebookProject{}).
		Where("id = ? AND status = ?", id, domain.CodebookProjectStatusNormal.String()).
		Updates(map[string]any{
			"status": domain.CodebookProjectStatusArchived.String(),
			"utime":  time.Now().UnixMilli(),
		})
	return res.RowsAffected, res.Error
}

// Restore 恢复已归档的代码资源项目。
func (g *GORMCodebookProjectDAO) Restore(ctx context.Context, id int64) (int64, error) {
	res := g.db.WithContext(ctx).Model(&CodebookProject{}).
		Where("id = ? AND status = ?", id, domain.CodebookProjectStatusArchived.String()).
		Updates(map[string]any{
			"status": domain.CodebookProjectStatusNormal.String(),
			"utime":  time.Now().UnixMilli(),
		})
	return res.RowsAffected, res.Error
}
