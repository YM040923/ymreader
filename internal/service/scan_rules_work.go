package service

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ValidateScanRules takes resolved rules. In particular, a broken include or
// exclude expression must not silently turn a restricted run into a full one.
func ValidateScanRules(r *config.ScanRulesConfig) error {
	switch r.ApplyOn {
	case "newOnly", "manual", "all":
	default:
		return fmt.Errorf("未知的扫描规则触发方式")
	}
	if r.AIInfer.Enabled && !meetsConfidence("high", r.AIInfer.MinConfidence) {
		return fmt.Errorf("请选择有效的 AI 最低置信度")
	}
	if d := r.DirectoryOrganize; d.Enabled {
		if d.Mode != "move" && d.Mode != "hardlink" {
			return fmt.Errorf("请选择硬链接或移动原文件")
		}
		if d.Strategy != "smartDir" && d.Strategy != "flat" {
			return fmt.Errorf("未知的目录整理方式")
		}
		if store.HasDrive115Root(d.HardlinkTargetDir) {
			return ErrDrive115ReadOnly
		}
	}
	_, _, err := scanRulePatterns(r.Filters)
	return err
}

func scanRulePatterns(f *config.ScanRuleFilters) (include, exclude *regexp.Regexp, err error) {
	if p := strings.TrimSpace(f.IncludePathRegex); p != "" {
		if include, err = regexp.Compile(p); err != nil {
			return nil, nil, fmt.Errorf("路径包含正则无效：%w", err)
		}
	}
	if p := strings.TrimSpace(f.ExcludePathRegex); p != "" {
		if exclude, err = regexp.Compile(p); err != nil {
			return nil, nil, fmt.Errorf("路径排除正则无效：%w", err)
		}
	}
	return include, exclude, nil
}

// Automatic all means all indexed files in libraries with additions in this
// scan, including unchanged leaves skipped by incremental traversal. A single
// library sync cannot authorize an action in a different library.
func automaticScanRuleIDs(added []string, scope string) ([]string, error) {
	if len(added) == 0 || scope == "manual" {
		return nil, nil
	}
	if scope == "newOnly" {
		return added, nil
	}
	if scope != "all" {
		return nil, fmt.Errorf("未知的扫描规则触发方式")
	}
	items, err := scanRuleItems(added, nil)
	if err != nil {
		return nil, err
	}
	libraries := make(map[string]bool)
	for _, item := range items {
		libraries[item.LibraryID] = true
	}
	return localScanRuleIDs(libraries)
}

func localScanRuleIDs(scope map[string]bool) ([]string, error) {
	libraries, err := store.GetAllLibraries()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, lib := range libraries {
		if !lib.Enabled || !store.IsLocalLibrary(lib) || (scope != nil && !scope[lib.ID]) {
			continue
		}
		members, err := store.GetComicIDsByLibraryID(lib.ID)
		if err != nil {
			return nil, err
		}
		for id := range members {
			if !store.IsDrive115Comic(id) {
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// Load just the fields required for placement and inference in bounded queries.
// Both stored paths matter: relativePath may mask an old ym115: filename.
func scanRuleItems(ids []string, f *config.ScanRuleFilters) ([]store.ComicListItem, error) {
	if f == nil {
		f = &config.ScanRuleFilters{}
	}
	include, exclude, err := scanRulePatterns(f)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	libraries, err := store.GetAllLibraries()
	if err != nil {
		return nil, err
	}
	local := make(map[string]bool)
	for _, lib := range libraries {
		if lib.Enabled && store.IsLocalLibrary(lib) {
			local[lib.ID] = true
		}
	}
	items := make([]store.ComicListItem, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for start := 0; start < len(ids); start += 500 {
		args := make([]any, 0, 500)
		for _, id := range ids[start:min(start+500, len(ids))] {
			if id != "" && !seen[id] && !store.IsDrive115Comic(id) {
				args = append(args, id)
				seen[id] = true
			}
		}
		if len(args) == 0 {
			continue
		}
		rows, err := store.DB().Query(`SELECT id, COALESCE(libraryId,''), filename,
			COALESCE(NULLIF(relativePath,''),filename), title, type, COALESCE(metadataSource,''),
			COALESCE(author,''), COALESCE(publisher,''), COALESCE(language,''), COALESCE(genre,''), year
			FROM Comic WHERE id IN (?`+strings.Repeat(",?", len(args)-1)+`) ORDER BY id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c store.ComicListItem
			if err := rows.Scan(&c.ID, &c.LibraryID, &c.Filename, &c.RelativePath, &c.Title, &c.ComicType,
				&c.MetadataSource, &c.Author, &c.Publisher, &c.Language, &c.Genre, &c.Year); err != nil {
				rows.Close()
				return nil, err
			}
			if !local[c.LibraryID] || isDrive115Source(c.ID, c.LibraryID, c.Filename) || store.IsDrive115Root(c.RelativePath) {
				continue
			}
			fn := strings.ReplaceAll(c.Filename, "\\", "/")
			ext := path.Ext(fn)
			if (len(f.IncludeExt) > 0 && !containsLower(f.IncludeExt, ext)) || containsLower(f.ExcludeExt, ext) ||
				(include != nil && !include.MatchString(fn)) || (exclude != nil && exclude.MatchString(fn)) {
				continue
			}
			items = append(items, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func containsLower(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), target) {
			return true
		}
	}
	return false
}

func filterScanRuleTargets(ids []string, f *config.ScanRuleFilters) []string {
	items, err := scanRuleItems(ids, f)
	if err != nil {
		return nil
	}
	var result []string
	for _, item := range items {
		result = append(result, item.ID)
	}
	return result
}

// The legacy restore service interprets an empty list as every row. Its API
// caller must short-circuit an empty local selection instead of passing it on.
func ScanRuleRestoreTargets(ids []string) ([]string, error) {
	var err error
	if ids == nil {
		ids, err = localScanRuleIDs(nil)
		if err != nil {
			return nil, err
		}
	}
	items, err := scanRuleItems(ids, nil)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, c := range items {
		if !ManualMetadata(c.MetadataSource) {
			targets = append(targets, c.ID)
		}
	}
	return targets, nil
}

// Use the catalog's read-only folder plan, including folder overrides. Neither
// directory paths nor file-name samples require opening a book or caching pages.
func buildScanRuleWorks(items []store.ComicListItem) ([]Work, error) {
	return BuildLibraryWorks(items, WorkBuildOptions{})
}

func workRootForComic(works []Work) map[string]string {
	result := make(map[string]string)
	for _, work := range works {
		for _, unit := range work.Units {
			if strings.TrimSpace(unit.ComicID) != "" {
				result[unit.ComicID] = work.RootPath
			}
		}
	}
	return result
}

func buildWorkAwareDirectoryOrganizeRelPath(oldRel, workRoot, strategy string) string {
	oldRel = normalizeScanRelPath(oldRel)
	workRoot = normalizeScanRelPath(workRoot)
	if oldRel == "" || workRoot == "" {
		return buildDirectoryOrganizeRelPath(oldRel, strategy)
	}
	if strings.HasSuffix(oldRel, "/") {
		return strings.TrimSuffix(workRoot, "/") + "/"
	}
	leaf := path.Base(oldRel)
	workStem := path.Base(strings.TrimSuffix(workRoot, "/"))
	fileStem := strings.TrimSuffix(leaf, path.Ext(leaf))
	if strings.EqualFold(fileStem, workStem) || workRoot == oldRel {
		return oldRel
	}
	return path.Join(workRoot, leaf)
}
