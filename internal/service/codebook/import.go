package codebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/Duke1616/eiam/pkg/ctxutil"
	artifactarchive "github.com/Duke1616/etask/internal/artifact/archive"
	"github.com/Duke1616/etask/internal/domain"
	"github.com/Duke1616/etask/internal/errs"
	"github.com/Duke1616/etask/pkg/blobstore"
	"golang.org/x/sync/errgroup"
)

//go:generate go tool mockgen -source=./import.go -package=codebookmocks -destination=./mocks/project_file_repository.mock.go -typed

const (
	inlineContentMaxSize = int64(64 << 10)
	importMaxFileSize    = int64(512 << 20)
	importMaxTotalSize   = int64(1 << 30)
	importMaxFileCount   = 10000
	importMaxDepth       = 64
)

// ImportFile 描述一个待导入文件及其项目内相对路径。
type ImportFile struct {
	Path        string
	Size        int64
	ContentType string
	Open        func() (io.ReadCloser, error)
}

// ImportRequest 描述一次原子项目文件导入。
type ImportRequest struct {
	ProjectID      int64
	ParentID       int64
	Files          []ImportFile
	OverwritePaths []string
}

// ProjectFileRepository 是项目文件服务依赖的最小 Codebook 仓储能力。
type ProjectFileRepository interface {
	// GetProjectByID 查询导入目标项目。
	GetProjectByID(ctx context.Context, id int64) (domain.CodebookProject, error)
	// GetNodeByID 查询导入目标目录元信息。
	GetNodeByID(ctx context.Context, id int64) (domain.Codebook, error)
	// GetByID 查询文件及其当前版本内容元数据。
	GetByID(ctx context.Context, id int64) (domain.Codebook, error)
	// Import 原子写入已经完成内容持久化的项目文件树。
	Import(ctx context.Context, request domain.CodebookImport) (domain.CodebookImportResult, error)
	// Delete 原子删除节点子树，并返回需要清理的外部内容对象。
	Delete(ctx context.Context, id int64) (domain.CodebookDeleteResult, error)
}

// ProjectFileService 提供项目文件导入和内容读取能力。
type ProjectFileService interface {
	// Import 校验并原子导入文件树。
	Import(ctx context.Context, request ImportRequest) (domain.CodebookImportResult, error)
	// Open 打开项目文件当前版本的内容流。
	Open(ctx context.Context, nodeID int64) (domain.Codebook, io.ReadCloser, error)
	// Delete 删除节点子树及其 Blob 内容。
	Delete(ctx context.Context, nodeID int64) (int64, error)
	// CleanupObjects 清理已经从数据库解除引用的 Blob 内容。
	CleanupObjects(ctx context.Context, keys []string) error
}

type projectFileService struct {
	repo  ProjectFileRepository
	store blobstore.Store
}

// NewProjectFileService 创建 Codebook 项目文件服务。
func NewProjectFileService(repo ProjectFileRepository, store blobstore.Store) ProjectFileService {
	return &projectFileService{repo: repo, store: store}
}

func (s *projectFileService) Import(ctx context.Context,
	request ImportRequest) (domain.CodebookImportResult, error) {
	if err := s.validateImportTarget(ctx, request); err != nil {
		return domain.CodebookImportResult{}, err
	}
	overwrite, err := validateImportFiles(request)
	if err != nil {
		return domain.CodebookImportResult{}, err
	}

	tenantID := ctxutil.GetTenantID(ctx).Int64()
	prepared := make([]domain.CodebookImportFile, 0, len(request.Files))
	for _, file := range request.Files {
		content, err := s.prepareImportFile(ctx, tenantID, file)
		if err != nil {
			s.cleanupImport(ctx, prepared)
			return domain.CodebookImportResult{}, err
		}
		content.Overwrite = overwrite[strings.ToLower(file.Path)]
		prepared = append(prepared, content)
	}
	result, err := s.repo.Import(ctx, domain.CodebookImport{
		ProjectID: request.ProjectID, ParentID: request.ParentID, Files: prepared,
	})
	if err != nil {
		s.cleanupImport(ctx, prepared)
		return domain.CodebookImportResult{}, err
	}
	return result, nil
}

func (s *projectFileService) validateImportTarget(ctx context.Context, request ImportRequest) error {
	if request.ProjectID <= 0 {
		return fmt.Errorf("%w: 项目 ID 非法", errs.ErrInvalidParameter)
	}
	if len(request.Files) == 0 || len(request.Files) > importMaxFileCount {
		return fmt.Errorf("%w: 导入文件数量必须在 1 到 %d 之间",
			errs.ErrInvalidParameter, importMaxFileCount)
	}
	project, err := s.repo.GetProjectByID(ctx, request.ProjectID)
	if err != nil {
		return err
	}
	if project.Scope != domain.CodebookScopeTenant {
		return fmt.Errorf("%w: 只能向租户项目导入文件", errs.ErrInvalidParameter)
	}
	if err = project.ValidateWritable(); err != nil {
		return err
	}
	if err = validateCodebookWriteScope(ctx, project.Scope); err != nil {
		return err
	}
	if request.ParentID > 0 {
		parent, parentErr := s.repo.GetNodeByID(ctx, request.ParentID)
		if parentErr != nil {
			return parentErr
		}
		if !parent.IsDirectory() || parent.ProjectID != request.ProjectID {
			return fmt.Errorf("%w: 导入目标不是当前项目目录", errs.ErrInvalidParameter)
		}
	}

	return nil
}

// 在上传前校验整批文件，避免无效清单产生需要回收的对象。
func validateImportFiles(request ImportRequest) (map[string]bool, error) {
	totalSize := int64(0)
	// 只有清单中的文件可以申请覆盖。默认不覆盖，重复声明同一路径不影响结果。
	overwrite := make(map[string]bool, len(request.Files))
	for index := range request.Files {
		file := &request.Files[index]
		var err error
		file.Path, err = validateImportPath(file.Path)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(file.Path)
		if _, exists := overwrite[key]; exists {
			return nil, fmt.Errorf("%w: 导入内容包含重复路径 %s",
				errs.ErrInvalidParameter, file.Path)
		}
		overwrite[key] = false
		if file.Size < 0 || file.Size > importMaxFileSize {
			return nil, fmt.Errorf("%w: 文件 %s 大小超出限制",
				errs.ErrInvalidParameter, file.Path)
		}
		totalSize += file.Size
		if totalSize > importMaxTotalSize {
			return nil, fmt.Errorf("%w: 导入文件总大小超出限制",
				errs.ErrInvalidParameter)
		}
	}
	for _, value := range request.OverwritePaths {
		overwritePath, overwriteErr := validateImportPath(value)
		if overwriteErr != nil {
			return nil, overwriteErr
		}
		key := strings.ToLower(overwritePath)
		if _, exists := overwrite[key]; !exists {
			return nil, fmt.Errorf("%w: 覆盖路径不在上传清单中: %s",
				errs.ErrInvalidParameter, overwritePath)
		}
		overwrite[key] = true
	}

	return overwrite, nil
}

func (s *projectFileService) prepareImportFile(ctx context.Context, tenantID int64,
	file ImportFile) (prepared domain.CodebookImportFile, err error) {
	if file.Open == nil {
		return prepared, fmt.Errorf("%w: 文件 %s 缺少内容", errs.ErrInvalidParameter, file.Path)
	}
	reader, err := file.Open()
	if err != nil {
		return prepared, fmt.Errorf("打开文件 %s 失败: %w", file.Path, err)
	}
	// 每个文件处理完立即关闭，避免整批导入期间一直占用文件句柄。读取失败时保留原始错误。
	defer func() {
		if closeErr := reader.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("关闭文件 %s 失败: %w", file.Path, closeErr)
		}
	}()

	// 大文件直接流式上传，只有小文件需要读入内存判断能否作为可编辑文本保存。
	if file.Size > inlineContentMaxSize {
		return s.putBlob(ctx, tenantID, file, reader, nil)
	}
	// 多读一个字节才能发现声明长度小于实际长度的情况。
	content, err := io.ReadAll(io.LimitReader(reader, file.Size+1))
	if err != nil {
		return prepared, fmt.Errorf("读取文件 %s 失败: %w", file.Path, err)
	}
	if int64(len(content)) != file.Size {
		return prepared, fmt.Errorf("%w: 文件 %s 大小不一致", errs.ErrInvalidParameter, file.Path)
	}
	if !isEditableText(content) {
		return s.putBlob(ctx, tenantID, file, bytes.NewReader(content), content)
	}
	hash := sha256.Sum256(content)
	return domain.CodebookImportFile{
		Path: file.Path, Code: string(content), StorageType: domain.CodebookContentInline,
		Size: file.Size, ContentType: detectContentType(file.Path, file.ContentType, content),
		Hash: hex.EncodeToString(hash[:]),
	}, nil
}

func (s *projectFileService) putBlob(ctx context.Context, tenantID int64, file ImportFile,
	reader io.Reader, sample []byte) (domain.CodebookImportFile, error) {
	contentType := detectContentType(file.Path, file.ContentType, sample)
	objectKey := fmt.Sprintf("codebook-content/%d/%s", tenantID, uuid.New().String())
	hash := sha256.New()
	if err := s.store.Put(ctx, objectKey, io.TeeReader(reader, hash), blobstore.PutOptions{
		Size: file.Size, ContentType: contentType,
	}); err != nil {
		return domain.CodebookImportFile{}, fmt.Errorf("保存文件 %s 失败: %w", file.Path, err)
	}
	return domain.CodebookImportFile{
		Path: file.Path, StorageType: domain.CodebookContentBlob, ObjectKey: objectKey,
		Size: file.Size, ContentType: contentType, Hash: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

// 提交前只有外部对象已落盘，内联文本随事务一起回滚。清理失败不能掩盖原始导入错误。
func (s *projectFileService) cleanupImport(ctx context.Context, files []domain.CodebookImportFile) {
	for _, file := range files {
		if file.StorageType == domain.CodebookContentBlob {
			_ = s.store.Delete(ctx, file.ObjectKey)
		}
	}
}

func (s *projectFileService) Open(ctx context.Context,
	nodeID int64) (domain.Codebook, io.ReadCloser, error) {
	if nodeID <= 0 {
		return domain.Codebook{}, nil, fmt.Errorf("%w: 文件 ID 非法", errs.ErrInvalidParameter)
	}
	file, err := s.repo.GetByID(ctx, nodeID)
	if err != nil {
		return domain.Codebook{}, nil, err
	}
	if !file.IsFile() {
		return domain.Codebook{}, nil, fmt.Errorf("%w: 目录没有文件内容", errs.ErrInvalidParameter)
	}
	if file.StorageType == domain.CodebookContentBlob {
		reader, openErr := s.store.Open(ctx, file.ObjectKey)
		return file, reader, openErr
	}
	return file, io.NopCloser(strings.NewReader(file.Code)), nil
}

// Delete 删除节点子树，并在数据库事务提交后清理对应的 Blob 内容。
func (s *projectFileService) Delete(ctx context.Context, nodeID int64) (int64, error) {
	if nodeID <= 0 {
		return 0, fmt.Errorf("%w: 文件 ID 非法", errs.ErrInvalidParameter)
	}
	node, err := s.repo.GetNodeByID(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	if err = validateCodebookWriteScope(ctx, node.Scope); err != nil {
		return 0, err
	}
	if node.Scope == domain.CodebookScopeTenant {
		project, projectErr := s.repo.GetProjectByID(ctx, node.ProjectID)
		if projectErr != nil {
			return 0, projectErr
		}
		if projectErr = project.ValidateWritable(); projectErr != nil {
			return 0, projectErr
		}
	}
	result, err := s.repo.Delete(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	if err = s.CleanupObjects(context.WithoutCancel(ctx), result.ObjectKeys); err != nil {
		return result.NodeCount, err
	}
	return result.NodeCount, nil
}

func (s *projectFileService) CleanupObjects(ctx context.Context, keys []string) error {
	var group errgroup.Group
	group.SetLimit(8)
	for _, key := range uniqueObjectKeys(keys) {
		group.Go(func() error {
			if err := s.store.Delete(ctx, key); err != nil {
				return fmt.Errorf("删除文件内容 %s 失败: %w", key, err)
			}
			return nil
		})
	}
	return group.Wait()
}

func validateImportPath(value string) (string, error) {
	clean, err := artifactarchive.ValidatePath(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("%w: %v", errs.ErrInvalidParameter, err)
	}
	segments := strings.Split(clean, "/")
	if len(segments) > importMaxDepth {
		return "", fmt.Errorf("%w: 文件路径层级超出限制: %s", errs.ErrInvalidParameter, clean)
	}
	for _, segment := range segments {
		if len(segment) > 128 || strings.ContainsRune(segment, '\x00') {
			return "", fmt.Errorf("%w: 文件路径节点非法: %s", errs.ErrInvalidParameter, segment)
		}
	}
	return clean, nil
}

func isEditableText(content []byte) bool {
	return utf8.Valid(content) && !bytes.ContainsRune(content, '\x00')
}

func detectContentType(name, declared string, sample []byte) string {
	if value, _, err := mime.ParseMediaType(strings.TrimSpace(declared)); err == nil && value != "" {
		return value
	}
	if value := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); value != "" {
		return value
	}
	if len(sample) > 0 {
		return http.DetectContentType(sample)
	}
	return "application/octet-stream"
}
