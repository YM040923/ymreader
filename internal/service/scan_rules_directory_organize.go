package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type directoryOrganizePlan struct {
	ComicID     string `json:"comicId"`
	Mode        string `json:"mode"`
	From        string `json:"from"`
	To          string `json:"to"`
	TargetRoot  string `json:"targetRoot,omitempty"`
	DryRun      bool   `json:"dryRun"`
	FolderComic bool   `json:"folderComic"`
}

func runDirectoryOrganizeAction(result *ScanRuleRunResult, items []store.ComicListItem, rule *config.DirectoryOrganizeRule, workRoots map[string]string) {
	updateProgress(func(p *ScanRuleProgress) {
		p.Stage, p.StageLabel = "directory_organize", "整理本地文件"
		p.Current, p.Total, p.CurrentDir = 0, len(items), ""
	})
	owners, err := LoadLibraryOwnership()
	var targetRoot string
	if err == nil && rule.Mode == "hardlink" {
		targetRoot, err = scanRuleHardlinkRoot(rule.HardlinkTargetDir, owners)
	}
	if err != nil {
		result.Failed += len(items)
		result.record(store.ScanRuleOpLog{Action: "directory_organize", Status: "failed", Message: err.Error()})
		updateProgress(func(p *ScanRuleProgress) { p.Failed, p.Current = result.Failed, p.Total })
		return
	}
	for _, comic := range items {
		oldRel := normalizeScanRelPath(comic.Filename)
		plan := directoryOrganizePlan{
			ComicID: comic.ID, Mode: rule.Mode, From: oldRel, TargetRoot: targetRoot,
			To:          buildWorkAwareDirectoryOrganizeRelPath(oldRel, workRoots[comic.ID], rule.Strategy),
			DryRun:      result.DryRun,
			FolderComic: strings.HasSuffix(oldRel, "/"),
		}
		updateProgress(func(p *ScanRuleProgress) { p.CurrentDir = oldRel })
		changed, err := applyScanRulePlan(&plan, comic.LibraryID, owners)
		entry := store.ScanRuleOpLog{ComicID: plan.ComicID, Action: "directory_organize", FromValue: oldRel, ToValue: plan.To}
		switch {
		case err != nil:
			result.Failed++
			entry.Status, entry.Message = "failed", fmt.Sprintf("%s：%v", oldRel, err)
			result.record(entry)
		case !changed:
			result.Skipped++
		default:
			result.DirectoryOrganized++
			if result.DryRun {
				if len(result.Plans) < 20 {
					result.Plans = append(result.Plans, plan)
				}
			} else {
				if plan.Mode == "hardlink" {
					entry.ToValue = filepath.Join(plan.TargetRoot, filepath.FromSlash(plan.To))
				}
				payload, _ := json.Marshal(plan)
				entry.Status, entry.Message = "success", string(payload)
				result.record(entry)
			}
		}
		result.advance()
	}
}

func scanRuleHardlinkRoot(target string, owners *LibraryOwnership) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		target = config.DefaultOrganizedLibraryDir()
	}
	if store.IsDrive115Root(target) {
		return "", ErrDrive115ReadOnly
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	resolved := canonicalPath(abs)
	for _, claim := range owners.claims {
		if pathWithin(claim.Canonical, resolved) {
			return "", fmt.Errorf("硬链接目标不能位于书库目录内：%s", abs)
		}
	}
	for _, root := range config.GetAllScanDirs() {
		if root := canonicalPath(root); root != "" && pathWithin(root, resolved) {
			return "", fmt.Errorf("硬链接目标不能位于扫描目录内：%s", abs)
		}
	}
	return abs, nil
}

func applyScanRulePlan(plan *directoryOrganizePlan, libraryID string, owners *LibraryOwnership) (bool, error) {
	if isDrive115Source(plan.ComicID, libraryID, plan.From) || store.HasDrive115Root(plan.To, plan.TargetRoot) {
		return false, ErrDrive115ReadOnly
	}
	rel := filepath.FromSlash(strings.TrimSuffix(plan.To, "/"))
	if rel == "" || rel == "." || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return false, fmt.Errorf("整理路径无效：%s", plan.To)
	}
	resolved, err := GlobalFileResolver.ResolveContentPath(plan.ComicID)
	if err != nil || resolved.AbsolutePath == "" || resolved.LibraryID != libraryID || !sameSlashPath(resolved.RelativePath, plan.From) {
		return false, fmt.Errorf("源文件不存在或书库归属已变化")
	}
	source := resolved.AbsolutePath
	if store.HasDrive115Root(source, resolved.RootPath) || !owners.IsOwnedBy(libraryID, source) {
		return false, fmt.Errorf("源文件不在所选本地书库内")
	}
	if plan.Mode == "move" {
		plan.TargetRoot = resolved.RootPath
	}
	if plan.TargetRoot == "" {
		return false, fmt.Errorf("整理目录为空")
	}
	target := filepath.Join(plan.TargetRoot, rel)
	canonicalTarget := canonicalPath(target)
	if !pathWithin(canonicalPath(plan.TargetRoot), canonicalTarget) ||
		(plan.FolderComic && pathWithin(canonicalPath(source), canonicalTarget) && !sameDiskPath(source, target)) {
		return false, fmt.Errorf("整理路径越界或指向源文件夹内部")
	}
	if plan.Mode == "hardlink" {
		if _, inside := owners.ownerForCanonicalPath(canonicalTarget); inside {
			return false, fmt.Errorf("硬链接目标不能位于书库目录内")
		}
		if plan.FolderComic {
			return hardlinkDirectory(source, target, plan.DryRun)
		}
		return hardlinkFile(source, target, plan.DryRun)
	}
	if plan.Mode != "move" || !owners.isCanonicalPathOwnedBy(libraryID, canonicalTarget) {
		return false, fmt.Errorf("不能跨书库移动文件")
	}
	if sameSlashPath(plan.From, plan.To) || sameDiskPath(source, target) {
		return false, nil
	}
	newID := store.PathToID(libraryID, plan.To)
	if newID != plan.ComicID {
		if existing, err := store.GetComicByID(newID); err != nil {
			return false, err
		} else if existing != nil {
			return false, fmt.Errorf("书库中已存在目标文件：%s", plan.To)
		}
	}
	if exists, err := store.ComicRelativePathExists(libraryID, plan.To, plan.ComicID); err != nil {
		return false, err
	} else if exists {
		return false, fmt.Errorf("书库中已存在目标路径：%s", plan.To)
	}
	if _, err := os.Lstat(target); err == nil {
		return false, fmt.Errorf("目标路径已存在：%s", plan.To)
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if plan.DryRun {
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return false, err
	}
	if err := os.Rename(source, target); err != nil {
		return false, err
	}
	if err := store.UpdateComicIdentityAfterMove(plan.ComicID, newID, plan.To, ""); err != nil {
		if rollback := os.Rename(target, source); rollback != nil {
			return false, fmt.Errorf("%v；恢复原路径失败：%w", err, rollback)
		}
		return false, err
	}
	plan.ComicID = newID
	// Empty parent directories were not selected for organization.
	return true, nil
}

func hardlinkDirectory(sourceDir, targetDir string, dryRun bool) (bool, error) {
	changed := false
	err := filepath.WalkDir(sourceDir, func(current string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(sourceDir, current)
		if err != nil {
			return err
		}
		dest := filepath.Join(targetDir, rel)
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("散图目录包含符号链接：%s", rel)
		}
		if d.IsDir() {
			if info, err := os.Lstat(dest); err == nil && !info.IsDir() {
				return fmt.Errorf("目标不是普通文件夹：%s", dest)
			} else if err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		linked, err := hardlinkFile(current, dest, dryRun)
		changed = changed || linked
		return err
	})
	return changed, err
}

func hardlinkFile(sourceFile, targetFile string, dryRun bool) (bool, error) {
	if targetInfo, err := os.Lstat(targetFile); err == nil {
		sourceInfo, sourceErr := os.Stat(sourceFile)
		if sourceErr == nil && os.SameFile(sourceInfo, targetInfo) {
			return false, nil
		}
		return false, fmt.Errorf("目标路径已存在：%s", targetFile)
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if dryRun {
		return true, nil
	}
	if err := os.MkdirAll(filepath.Dir(targetFile), 0755); err != nil {
		return false, err
	}
	if err := os.Link(sourceFile, targetFile); err != nil {
		return false, err
	}
	return true, nil
}

func buildDirectoryOrganizeRelPath(filename, strategy string) string {
	rel := normalizeScanRelPath(filename)
	if rel == "" {
		return ""
	}
	isFolderComic := strings.HasSuffix(rel, "/")
	relNoSlash := strings.TrimSuffix(rel, "/")
	leaf := path.Base(relNoSlash)
	dir := path.Dir(relNoSlash)

	parts := cleanOrganizeDirParts(dir)
	if strings.EqualFold(strategy, "flat") && len(parts) > 1 {
		parts = []string{parts[0]}
	}
	if len(parts) == 0 {
		fallback := store.FilenameToSmartTitle(rel)
		if isFolderComic {
			fallback = leaf
		}
		fallback = sanitizeDirectorySegment(fallback)
		if fallback == "" {
			fallback = "未分类"
		}
		parts = append(parts, fallback)
	}

	if isFolderComic {
		leafDir := sanitizeDirectorySegment(store.CleanDirNameForGrouping(leaf))
		if leafDir == "" {
			leafDir = sanitizeDirectorySegment(leaf)
		}
		if leafDir != "" && !sameName(parts[len(parts)-1], leafDir) {
			parts = append(parts, leafDir)
		}
		return path.Join(parts...) + "/"
	}

	fileName := sanitizeFileNameSegment(leaf)
	if fileName == "" {
		return ""
	}
	parts = append(parts, fileName)
	return path.Join(parts...)
}

func cleanOrganizeDirParts(dir string) []string {
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	var parts []string
	for _, p := range strings.Split(strings.ReplaceAll(dir, "\\", "/"), "/") {
		p = strings.TrimSpace(p)
		if p == "" || p == "." {
			continue
		}
		cleaned := sanitizeDirectorySegment(store.CleanDirNameForGrouping(p))
		if cleaned == "" || isOrganizeNoiseDir(cleaned) {
			continue
		}
		if len(parts) > 0 && sameName(parts[len(parts)-1], cleaned) {
			continue
		}
		parts = append(parts, cleaned)
	}
	return parts
}

func normalizeScanRelPath(filename string) string {
	rel := filepath.ToSlash(strings.TrimSpace(filename))
	rel = strings.TrimLeft(rel, "/")
	for strings.Contains(rel, "//") {
		rel = strings.ReplaceAll(rel, "//", "/")
	}
	return rel
}

func sanitizeDirectorySegment(s string) string {
	s = sanitizeTitle(strings.TrimSpace(s))
	return sanitizePathSegment(s)
}

func sanitizeFileNameSegment(s string) string {
	return sanitizePathSegment(strings.TrimSpace(s))
}

func sanitizePathSegment(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r < 32 || unicode.IsControl(r) {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	out = strings.Trim(out, " .")
	return out
}

func isOrganizeNoiseDir(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	switch lower {
	case "pdf", "epub", "mobi", "azw3", "azw", "cbz", "cbr", "zip", "rar", "7z", "tar", "txt", "html", "htm",
		"comic", "comics", "manga", "novel", "novels", "book", "books", "ebook", "ebooks", "scan", "scans", "raw":
		return true
	}
	switch strings.TrimSpace(s) {
	case "漫画", "漫畫", "小说", "小說", "电子书", "電子書", "书籍", "書籍", "扫图", "掃圖", "图源", "圖源":
		return true
	}
	return false
}

func sameSlashPath(a, b string) bool {
	na := strings.TrimSuffix(normalizeScanRelPath(a), "/")
	nb := strings.TrimSuffix(normalizeScanRelPath(b), "/")
	if runtime.GOOS == "windows" {
		return strings.EqualFold(na, nb)
	}
	return na == nb
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func sameDiskPath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}
