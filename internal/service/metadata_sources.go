package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

// The slice is the priority order, including disabled entries. An empty enabled
// set is intentional: never pass it to SearchMetadata's legacy default branch.
type MetadataSource struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type MetadataSourcePreferences struct {
	Global     []MetadataSource            `json:"global"`
	Libraries  map[string][]MetadataSource `json:"libraries"`
	Configured bool                        `json:"configured"`
}

var (
	metadataSourcesMu         sync.Mutex
	ErrInvalidMetadataSources = errors.New("数据源必须包含全部七个漫画源，且不能重复")
	ErrNoMetadataSources      = errors.New("未启用自动刮削数据源")
)

func defaultMetadataSources() []MetadataSource {
	return []MetadataSource{
		{"anilist", true}, {"bangumi", true}, {"mangadex", true},
		{"mangaupdates", true}, {"kitsu", true}, {"tencent", false}, {"bilibili", false},
	}
}

func validMetadataSources(sources []MetadataSource) bool {
	remaining := make(map[string]bool)
	for _, source := range defaultMetadataSources() {
		remaining[source.ID] = true
	}
	for _, source := range sources {
		if !remaining[source.ID] {
			return false
		}
		delete(remaining, source.ID)
	}
	return len(remaining) == 0
}

func metadataSourcesPath() string {
	return filepath.Join(config.DataDir(), "metadata-sources.json")
}

func LoadMetadataSources() (MetadataSourcePreferences, error) {
	metadataSourcesMu.Lock()
	defer metadataSourcesMu.Unlock()
	return readMetadataSources()
}

func readMetadataSources() (MetadataSourcePreferences, error) {
	// Configurations saved before the manual picker shared these settings have no flag.
	prefs := MetadataSourcePreferences{Configured: true}
	data, err := os.ReadFile(metadataSourcesPath())
	if os.IsNotExist(err) {
		return MetadataSourcePreferences{Global: defaultMetadataSources(), Libraries: make(map[string][]MetadataSource)}, nil
	}
	if err != nil || json.Unmarshal(data, &prefs) != nil || !validMetadataSources(prefs.Global) || prefs.Libraries == nil {
		return MetadataSourcePreferences{}, errors.New("读取刮削源设置失败")
	}
	for id, sources := range prefs.Libraries {
		if id == "" || !validMetadataSources(sources) {
			return MetadataSourcePreferences{}, errors.New("书库刮削源设置无效")
		}
	}
	return prefs, nil
}

// Update only the edited scope, not a stale copy of other libraries' settings.
func SaveMetadataSources(libraryID string, inherit bool, sources []MetadataSource) (MetadataSourcePreferences, error) {
	metadataSourcesMu.Lock()
	defer metadataSourcesMu.Unlock()
	var empty MetadataSourcePreferences
	if (inherit && (libraryID == "" || len(sources) != 0)) || (!inherit && !validMetadataSources(sources)) {
		return empty, ErrInvalidMetadataSources
	}
	prefs, err := readMetadataSources()
	if err != nil {
		return empty, err
	}
	switch {
	case inherit:
		delete(prefs.Libraries, libraryID)
	case libraryID == "":
		prefs.Global = sources
		prefs.Configured = true
	default:
		prefs.Libraries[libraryID] = sources
	}
	path := metadataSourcesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return empty, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".metadata-sources-*.tmp")
	if err != nil {
		return empty, err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(prefs)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return empty, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return empty, err
	}
	return prefs, nil
}

func (p MetadataSourcePreferences) enabled(libraryID string) []string {
	sources := p.Global
	if override, ok := p.Libraries[libraryID]; ok {
		sources = override
	}
	var ids []string
	for _, source := range sources {
		if source.Enabled {
			ids = append(ids, source.ID)
		}
	}
	return ids
}

func (p MetadataSourcePreferences) IsFirstSource(libraryID, source string) bool {
	ids := p.enabled(libraryID)
	return len(ids) > 0 && ids[0] == source
}

// Reject disabled scopes before opening an archive or sending any AI prompt.
func CheckAutomaticMetadataSources(libraryID string) error {
	prefs, err := LoadMetadataSources()
	if err != nil {
		return err
	}
	if len(prefs.enabled(libraryID)) == 0 {
		return ErrNoMetadataSources
	}
	return nil
}

// Candidate pickers must show alternatives even when an earlier source is complete.
func SearchAutomaticMetadata(query, libraryID, lang, contentType string) ([]ComicMetadata, error) {
	report, err := SearchAutomaticMetadataReport(query, libraryID, lang, contentType)
	if err == nil && len(report.Results) == 0 && len(report.failed) != 0 {
		err = fmt.Errorf("%w；%s", ErrMetadataSearchUnavailable, report.summary(nil))
	}
	return report.Results, err
}

func SearchAutomaticMetadataReport(query, libraryID, lang, contentType string) (MetadataSearchReport, error) {
	if contentType == "novel" {
		report := searchMetadataReport(query, []string{"googlebooks", "anilist_novel", "bangumi_novel"}, lang)
		report.novel = true
		return report, nil
	}
	var report MetadataSearchReport
	prefs, err := LoadMetadataSources()
	if err != nil {
		return report, err
	}
	results, err := prefs.searchComic(query, libraryID, lang, func(q string, ids []string, language string, _ ...string) []ComicMetadata {
		report = searchMetadataReport(q, ids, language)
		return report.Results
	})
	report.Results = results
	return report, err
}

func (p MetadataSourcePreferences) searchComic(query, libraryID, lang string, search func(string, []string, string, ...string) []ComicMetadata) ([]ComicMetadata, error) {
	sources := p.enabled(libraryID)
	if len(sources) == 0 {
		return nil, ErrNoMetadataSources
	}
	results := search(query, sources, lang, "comic")
	enabled := make(map[string]bool, len(sources))
	for _, source := range sources {
		enabled[source] = true
	}
	filtered := results[:0]
	for _, item := range results {
		if enabled[item.Source] {
			filtered = append(filtered, item)
		}
	}
	orderMetadataSources(filtered, sources)
	return filtered, nil
}

func orderMetadataSources(results []ComicMetadata, sources []string) {
	rank := make(map[string]int, len(sources))
	for i, id := range sources {
		rank[id] = i
	}
	sort.SliceStable(results, func(i, j int) bool {
		return rank[results[i].Source] < rank[results[j].Source]
	})
}
