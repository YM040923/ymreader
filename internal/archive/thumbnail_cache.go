package archive

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

// 同一所有者的不同尺寸落在同一分片，避免 work_、series_ 前缀造成热点。
func thumbnailShard(owner string) string {
	return fmt.Sprintf("%02x", sha256.Sum256([]byte(thumbnailComicID(owner)))[0])
}

func thumbnailComicID(owner string) string {
	id, _, _ := strings.Cut(owner, "~chapter-")
	return id
}

const ChapterCoverWidth, ChapterCoverHeight = 240, 336

func ChapterThumbnailName(id, revision string, page int) string {
	return fmt.Sprintf("%s~chapter-%s-%d_%dx%d.webp", id, revision, page, ChapterCoverWidth, ChapterCoverHeight)
}

func validThumbnailOwner(owner string) bool {
	return owner != "" && owner != "." && owner != ".." && !strings.ContainsAny(owner, "/\\:\x00")
}

func ThumbnailOwner(name string) string {
	owner, _, _ := parseThumbnailName(name)
	return owner
}

func parseThumbnailName(name string) (string, int, int) {
	stem, ok := strings.CutSuffix(name, ".webp")
	i := strings.LastIndex(stem, "_")
	if !ok || i <= 0 || !validThumbnailOwner(stem[:i]) {
		return "", 0, 0
	}
	width, height, ok := strings.Cut(stem[i+1:], "x")
	w, errW := strconv.Atoi(width)
	h, errH := strconv.Atoi(height)
	if !ok || errW != nil || errH != nil || w <= 0 || h <= 0 || width[0] == '+' || height[0] == '+' {
		return "", 0, 0
	}
	return stem[:i], w, h
}

func ProtectedThumbnailOwner(owner string) bool {
	return strings.HasPrefix(owner, "work_") || strings.HasPrefix(owner, "series_") || strings.HasPrefix(owner, "group_")
}

var thumbnailChanges sync.Mutex

type thumbnailPaths struct {
	owner, shard, flat, legacy string
}

func cachePaths(name string) thumbnailPaths {
	owner := ThumbnailOwner(name)
	if owner == "" {
		return thumbnailPaths{}
	}
	root := config.GetThumbnailsDir()
	p := thumbnailPaths{
		owner: owner,
		shard: filepath.Join(root, thumbnailShard(owner), name),
		flat:  filepath.Join(root, name),
	}
	// 带尺寸后缀的 ID 不能把另一漫画的有尺寸封面当作自己的旧文件。
	if ThumbnailOwner(owner+".webp") == "" {
		p.legacy = filepath.Join(root, owner+".webp")
	}
	return p
}

func thumbnailInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, os.ErrInvalid
	}
	return info, nil
}

func (p thumbnailPaths) lookup() (string, os.FileInfo, error) {
	if p.owner == "" {
		return "", nil, os.ErrInvalid
	}
	for _, path := range []string{p.shard, p.flat, p.legacy} {
		if path == "" {
			continue
		}
		info, err := thumbnailInfo(path)
		if err == nil {
			return path, info, nil
		}
		if !os.IsNotExist(err) && err != os.ErrInvalid {
			return "", nil, err
		}
	}
	return "", nil, os.ErrNotExist
}

// 列表、URL 版本号和统计只查看，不迁移。
func StatThumbnail(name string) (os.FileInfo, error) {
	_, info, err := cachePaths(name).lookup()
	return info, err
}

func ensureThumbnailDir(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return os.ErrInvalid
	}
	return nil
}

// 硬链接只在目标不存在时发布；不支持硬链接的卷仍可读取旧文件。
func ResolveThumbnail(name string) (string, os.FileInfo, error) {
	p := cachePaths(name)
	if p.owner == "" {
		return "", nil, os.ErrInvalid
	}
	if info, err := thumbnailInfo(p.shard); err == nil {
		return p.shard, info, nil
	}
	thumbnailChanges.Lock()
	defer thumbnailChanges.Unlock()
	path, info, err := p.lookup()
	if err != nil || path == p.shard {
		return path, info, err
	}
	if ensureThumbnailDir(p.shard) == nil && os.Link(path, p.shard) == nil {
		_ = os.Remove(path)
		return p.shard, info, nil
	}
	return p.lookup()
}

func ReadThumbnail(name string) ([]byte, error) {
	path, _, err := ResolveThumbnail(name)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func SaveGeneratedThumbnail(name string, data []byte) error {
	return writeThumbnail(name, data, nil, false)
}

func SaveThumbnail(name string, data []byte) error {
	return writeThumbnail(name, data, nil, true)
}

// RepairAnimatedThumbnail 仅供离线定点修复。手动封面与抓取封面共用文件名，
// 调用方须确认来源并提供原始备份和已核实的最少帧数；零长度 RIFF
// 本身无法区分正常结尾和恰好少了整个尾帧。文件已变更时不写回。
func RepairAnimatedThumbnail(name string, backup []byte, minFrames int) (bool, error) {
	owner, width, height := parseThumbnailName(name)
	if owner == "" || minFrames < 2 {
		return false, os.ErrInvalid
	}
	if !bytes.HasPrefix(backup, []byte("RIFF\x00\x00\x00\x00WEBPVP8X")) {
		return false, nil
	}
	fixed := finishGIFWebP(bytes.Clone(backup), width, height, minFrames)
	if fixed == nil {
		return false, os.ErrInvalid
	}

	p := cachePaths(name)
	thumbnailChanges.Lock()
	defer thumbnailChanges.Unlock()
	// 不调用 ResolveThumbnail 迁移旧文件，也不调用 SaveThumbnail 清理其他尺寸。
	path, info, err := p.lookup()
	if err != nil {
		return false, err
	}
	if path == p.legacy || info.Size() != int64(len(backup)) {
		return false, nil
	}
	if dir, err := os.Lstat(filepath.Dir(path)); err != nil || !dir.IsDir() {
		return false, os.ErrInvalid
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, backup) {
		return false, err
	}
	tmp, err := stageThumbnail(path, fixed)
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp)
	// 漫画 URL 版本只精确到秒；作品/系列及 ETag 也依赖修改时间。
	stamp := time.Now()
	if stamp.Unix() <= info.ModTime().Unix() {
		stamp = info.ModTime().Add(time.Second)
	}
	if err := os.Chtimes(tmp, stamp, stamp); err != nil {
		return false, err
	}
	err = os.Rename(tmp, path)
	return err == nil, err
}

func stageThumbnail(path string, data []byte) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".thumbnail-*.tmp")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func writeThumbnail(name string, data, previous []byte, replace bool) error {
	p := cachePaths(name)
	if p.owner == "" || len(data) == 0 {
		return os.ErrInvalid
	}
	if err := ensureThumbnailDir(p.shard); err != nil {
		return err
	}
	tmp, err := stageThumbnail(p.shard, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	thumbnailChanges.Lock()
	defer thumbnailChanges.Unlock()
	if !replace {
		// 生成期间若已有人工封面，只允许替换本次识别出的 PDF 占位图。
		if path, _, lookupErr := p.lookup(); lookupErr == nil {
			if previous == nil {
				return nil
			}
			if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, previous) {
				return err
			}
		} else if !os.IsNotExist(lookupErr) {
			return lookupErr
		}
	}
	if err := os.Rename(tmp, p.shard); err != nil {
		return err
	}
	if replace {
		clearVariants(p.owner, p.shard)
	}
	return nil
}

// RemoveComicThumbnails 仅处理根目录或正确分片内的漫画缓存，不遍历其他目录。
func RemoveComicThumbnails(match func(string, os.FileInfo) bool) (int, int64) {
	return removeComicThumbnails(nil, match)
}

func removeComicThumbnails(ids map[string]struct{}, match func(string, os.FileInfo) bool) (int, int64) {
	root := config.GetThumbnailsDir()
	count := 0
	var size int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if filepath.Dir(path) != root || len(name) != 2 || strings.Trim(name, "0123456789abcdef") != "" {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		owner := ThumbnailOwner(name)
		if owner == "" {
			// 无尺寸旧格式仅自动识别 12 位十六进制漫画 ID。
			id, ok := strings.CutSuffix(name, ".webp")
			_, known := ids[id]
			if !ok || (!known && (len(id) != 12 || strings.Trim(id, "0123456789abcdefABCDEF") != "")) {
				return nil
			}
			owner = id
		}
		if ProtectedThumbnailOwner(owner) || (filepath.Dir(path) != root && filepath.Base(filepath.Dir(path)) != thumbnailShard(owner)) {
			return nil
		}
		thumbnailChanges.Lock()
		defer thumbnailChanges.Unlock()
		info, err := os.Lstat(path)
		if err == nil && info.Mode().IsRegular() && match(thumbnailComicID(owner), info) && os.Remove(path) == nil {
			count++
			size += info.Size()
		}
		return nil
	})
	return count, size
}

func ClearComicThumbnails(ids map[string]struct{}) int {
	count, _ := removeComicThumbnails(ids, func(owner string, _ os.FileInfo) bool {
		_, ok := ids[owner]
		return ids == nil || ok
	})
	return count
}

func ClearWorkCoverCache(workID string) {
	ClearThumbnailCache("work_" + workID)
}

func ClearSeriesCoverCache(seriesID string) {
	ClearThumbnailCache("series_" + seriesID)
}

func ClearThumbnailCache(owner string) {
	thumbnailChanges.Lock()
	defer thumbnailChanges.Unlock()
	clearVariants(owner, "")
}

func clearVariants(owner, keep string) {
	for _, path := range thumbnailVariants(owner) {
		if path != keep && (keep == "" || !strings.Contains(filepath.Base(path), "~chapter-")) {
			_ = os.Remove(path)
		}
	}
}

// 仅显式重置、替换或合并需要枚举未知尺寸，分片优先于旧目录。
func thumbnailVariants(owner string) []string {
	if !validThumbnailOwner(owner) {
		return nil
	}
	root := config.GetThumbnailsDir()
	var paths []string
	for _, dir := range []string{filepath.Join(root, thumbnailShard(owner)), root} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name := entry.Name()
			id := ThumbnailOwner(name)
			if entry.Type().IsRegular() && strings.HasPrefix(name, owner) && (id == owner || thumbnailComicID(id) == owner) {
				paths = append(paths, filepath.Join(dir, name))
			}
		}
	}
	legacy := filepath.Join(root, owner+".webp")
	if info, err := os.Lstat(legacy); err == nil && info.Mode().IsRegular() && ThumbnailOwner(filepath.Base(legacy)) == "" {
		paths = append(paths, legacy)
	}
	return paths
}

func MigrateThumbnailCache(sourceID, targetID string) {
	if !validThumbnailOwner(targetID) || sourceID == targetID {
		return
	}
	thumbnailChanges.Lock()
	defer thumbnailChanges.Unlock()
	for _, path := range thumbnailVariants(sourceID) {
		suffix := strings.TrimPrefix(filepath.Base(path), sourceID)
		name := targetID + suffix
		if suffix == ".webp" {
			name = ThumbnailCacheName(targetID)
		}
		target := cachePaths(name)
		if name != ThumbnailCacheName(targetID) {
			target.legacy = ""
		}
		if _, _, err := target.lookup(); err == nil {
			_ = os.Remove(path)
			continue
		} else if !os.IsNotExist(err) {
			continue
		}
		if _, err := thumbnailInfo(path); err == nil && ensureThumbnailDir(target.shard) == nil && os.Link(path, target.shard) == nil {
			_ = os.Remove(path)
		}
	}
}
