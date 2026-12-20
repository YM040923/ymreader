package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ResolvedFile 代表一个已经解析出绝对路径的文件实体
type ResolvedFile struct {
	ContentID    string
	LibraryID    string
	LibraryType  string
	RootPath     string
	RelativePath string
	AbsolutePath string
	IsFolder     bool
}

// FileResolver 接口定义文件路径解析服务
type FileResolver interface {
	ResolveContentPath(contentID string) (ResolvedFile, error)
}

// defaultFileResolver 默认实现
type defaultFileResolver struct{}

// NewFileResolver 创建一个新的文件解析器
func NewFileResolver() FileResolver {
	return &defaultFileResolver{}
}

var GlobalFileResolver = NewFileResolver()

var ErrDrive115ReadOnly = fmt.Errorf("115 书库只读，不能操作源文件，请在书库管理中手动同步")

// The comic ID remains authoritative even if a legacy repair cleared libraryId.
func isDrive115Source(id, libraryID, path string) bool {
	return store.IsDrive115Comic(id) || store.IsDrive115Library(libraryID) || store.IsDrive115Root(path)
}

// ResolveContentPath 根据 contentID (comicID) 解析出文件的真实绝对路径
// 强制依赖于 Library 的 RootPaths，不再回退到旧的全局目录遍历
func (r *defaultFileResolver) ResolveContentPath(contentID string) (ResolvedFile, error) {
	if store.IsDrive115Comic(contentID) {
		return ResolvedFile{}, ErrDrive115ReadOnly
	}
	// 1. 获取书籍记录
	comic, err := store.GetComicByID(contentID)
	if err != nil || comic == nil {
		return ResolvedFile{}, fmt.Errorf("content not found: %s", contentID)
	}

	if isDrive115Source(comic.ID, comic.LibraryID, comic.Filename) || store.IsDrive115Root(comic.RelativePath) {
		return ResolvedFile{}, ErrDrive115ReadOnly
	}
	isFolder := strings.HasSuffix(comic.Filename, "/")

	// 2. 必须存在 LibraryID，强制基于书库解析
	if comic.LibraryID == "" {
		// 临时兼容：如果库 ID 为空，则退回到全局目录查找（以平滑过渡历史数据）
		return fallbackResolve(contentID, comic.Filename, isFolder)
	}

	lib, libErr := store.GetLibraryByID(comic.LibraryID)
	if libErr != nil || lib == nil {
		return ResolvedFile{}, fmt.Errorf("library %s not found for content %s", comic.LibraryID, contentID)
	}

	// GetLibraryByID already includes the primary and all additional roots.
	allRootPaths := libraryRootPaths(*lib)
	if len(allRootPaths) == 0 {
		return ResolvedFile{}, ErrDrive115ReadOnly
	}

	// 4. 遍历所有根路径，寻找物理文件
	for _, dir := range allRootPaths {
		if dir == "" {
			continue
		}
		
		// 强化检测：防止路径逃逸 (cross-library deletion attack)
		cleanDir := filepath.Clean(dir)
		cleanFile := filepath.Clean(comic.Filename)
		if filepath.IsAbs(cleanFile) {
			continue // 拒绝绝对路径
		}
		
		fp := filepath.Join(cleanDir, cleanFile)
		
		rel, err := filepath.Rel(cleanDir, fp)
		if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
			continue
		}

		if isFolder {
			fp = filepath.Join(dir, strings.TrimSuffix(comic.Filename, "/"))
			if info, statErr := os.Stat(fp); statErr == nil && info.IsDir() {
				return ResolvedFile{
					ContentID:    contentID,
					LibraryID:    comic.LibraryID,
					LibraryType:  lib.Type,
					RootPath:     dir,
					RelativePath: comic.Filename,
					AbsolutePath: fp,
					IsFolder:     true,
				}, nil
			}
		} else {
			if _, statErr := os.Stat(fp); statErr == nil {
				return ResolvedFile{
					ContentID:    contentID,
					LibraryID:    comic.LibraryID,
					LibraryType:  lib.Type,
					RootPath:     dir,
					RelativePath: comic.Filename,
					AbsolutePath: fp,
					IsFolder:     false,
				}, nil
			}
		}
	}

	return ResolvedFile{}, fmt.Errorf("file not found in library %s for content %s (%s)", comic.LibraryID, contentID, comic.Filename)
}

// fallbackResolve 兼容历史遗留的没有 LibraryID 的数据
func fallbackResolve(contentID, filename string, isFolder bool) (ResolvedFile, error) {
	if store.IsDrive115Comic(contentID) || store.IsDrive115Root(filename) {
		return ResolvedFile{}, ErrDrive115ReadOnly
	}
	for _, dir := range config.GetAllScanDirs() {
		if store.IsDrive115Root(dir) {
			continue
		}
		fp := filepath.Join(dir, filename)
		if isFolder {
			fp = filepath.Join(dir, strings.TrimSuffix(filename, "/"))
			if info, statErr := os.Stat(fp); statErr == nil && info.IsDir() {
				return ResolvedFile{
					ContentID:    contentID,
					RelativePath: filename,
					AbsolutePath: fp,
					IsFolder:     true,
				}, nil
			}
		} else {
			if _, statErr := os.Stat(fp); statErr == nil {
				return ResolvedFile{
					ContentID:    contentID,
					RelativePath: filename,
					AbsolutePath: fp,
					IsFolder:     false,
				}, nil
			}
		}
	}
	return ResolvedFile{}, fmt.Errorf("file not found in global search for content %s (%s)", contentID, filename)
}
