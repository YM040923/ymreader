package store

import (
	"path"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

func EditionFormat(filename string) string {
	if strings.HasSuffix(filename, "/") || strings.HasSuffix(filename, `\`) || path.Ext(filename) == "" {
		return "目录"
	}
	return strings.ToUpper(strings.TrimPrefix(path.Ext(filename), "."))
}

type EditionSource struct {
	ID, LibraryID, Kind, RelativePath, Format, Author string
	Exclude                                          bool
}

func EditionMode(id string, choices map[string]string) string {
	group, exists := choices[id]
	if !exists {
		return "auto"
	}
	if group == "" {
		return "separate"
	}
	return "bound"
}

func editionKey(f EditionSource, scope string, choices map[string]string) string {
	if f.Exclude || f.Format == "目录" || f.RelativePath == "" {
		return ""
	}
	if group, set := choices[f.ID]; set {
		if group == "" {
			return ""
		}
		return "manual\x00" + f.LibraryID + "\x00" + group
	}
	rel := workmodel.NormalizePath(f.RelativePath)
	base := path.Base(rel)
	stem := strings.ToLower(strings.Join(strings.Fields(strings.TrimSuffix(base, path.Ext(base))), " "))
	if stem == "" {
		return ""
	}
	parent := path.Dir(rel)
	// Keep the parent series in the key for names like 第1卷 or 001.
	if scope == "library" || scope == "global" {
		if workmodel.LooksLikeUnitLabel(stem) || strings.Trim(stem, "0123456789 ._-") == "" {
			parent = path.Base(parent)
		} else {
			parent = ""
		}
	}
	namespace := "library:" + f.LibraryID
	if scope == "global" {
		namespace = "global"
	}
	return namespace + "\x00" + parent + "\x00" + stem
}

func EditionKeys(files []EditionSource, layouts map[string]LibraryLayout, choices map[string]string) map[string]string {
	groups := make(map[string][]EditionSource)
	for _, f := range files {
		if key := editionKey(f, layouts[f.LibraryID].EditionScope, choices); key != "" {
			groups[key] = append(groups[key], f)
		}
	}
	out := make(map[string]string)
	for key, group := range groups {
		if len(group) < 2 {
			continue
		}
		formats := make(map[string]bool)
		author, kind := "", ""
		ambiguous := false
		for _, f := range group {
			if formats[f.Format] {
				ambiguous = true
			}
			formats[f.Format] = true
			if _, manual := choices[f.ID]; manual {
				continue
			}
			if a := strings.TrimSpace(f.Author); a != "" {
				if author != "" && !strings.EqualFold(a, author) {
					ambiguous = true
				}
				author = a
			}
			if f.Format != "PDF" {
				if kind != "" && f.Kind != kind {
					ambiguous = true
				}
				kind = f.Kind
			}
		}
		if !ambiguous {
			for _, f := range group {
				out[f.ID] = key
			}
		}
	}
	return out
}

func ShelfEditionKeys(files []ShelfFile, layouts map[string]LibraryLayout) map[string]string {
	choices := make(map[string]string)
	sources := make([]EditionSource, 0, len(files))
	for _, f := range files {
		if f.GroupID.Valid {
			choices[f.ID] = f.GroupID.String
		}
		sources = append(sources, EditionSource{f.ID, f.LibraryID, f.Type, f.RelativePath, EditionFormat(f.Filename), f.Author, false})
	}
	return EditionKeys(sources, layouts, choices)
}
