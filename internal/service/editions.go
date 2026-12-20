package service

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func PreferEdition(at, other *string, format, otherFormat string) bool {
	if readAtAfter(at, other) {
		return true
	}
	if readAtAfter(other, at) {
		return false
	}
	priority := func(f string) int {
		switch f {
		case "EPUB", "CBZ":
			return 0
		case "ZIP", "CBR", "AZW3", "MOBI":
			return 1
		case "PDF":
			return 2
		default:
			return 3
		}
	}
	return priority(format) < priority(otherFormat)
}

func PrepareWorkEditions(works []Work, comics []store.ComicListItem, layouts map[string]store.LibraryLayout) error {
	ids := make([]string, 0, len(comics))
	for _, item := range comics {
		ids = append(ids, item.ID)
	}
	choices, err := store.EditionChoices(ids)
	if err != nil {
		return err
	}
	applyWorkEditions(works, comics, layouts, choices)
	return nil
}

func applyWorkEditions(works []Work, comics []store.ComicListItem, layouts map[string]store.LibraryLayout, choices map[string]string) {
	byID := make(map[string]*store.ComicListItem, len(comics))
	for i := range comics {
		byID[comics[i].ID] = &comics[i]
	}
	for i := range works {
		work := &works[i]
		work.Depth = layouts[work.LibraryID].Depth
		files := make([]store.EditionSource, 0, len(work.Units))
		seen := make(map[string]bool)
		formats := make(map[string]bool)
		for j := range work.Units {
			u := &work.Units[j]
			u.editionKey, u.driveEdition, u.EditionMode = "", nil, ""
			f := byID[u.ComicID]
			if f == nil {
				continue
			}
			u.RelativePath = firstNonEmpty(f.RelativePath, f.Filename)
			u.Format, u.FileSize = store.EditionFormat(firstNonEmpty(f.Filename, u.RelativePath)), f.FileSize
			if _, ok := choices[u.ComicID]; ok {
				u.EditionMode = store.EditionMode(u.ComicID, choices)
			}
			if seen[u.ComicID] {
				continue
			}
			seen[u.ComicID] = true
			formats[u.Format] = true
			files = append(files, store.EditionSource{ID: u.ComicID, LibraryID: work.LibraryID, Kind: "comic",
				RelativePath: u.RelativePath, Format: u.Format, Author: f.Author, Exclude: u.InternalPath != ""})
		}
		work.FileCount = len(files)
		work.Formats = nil
		for format := range formats {
			work.Formats = append(work.Formats, format)
		}
		sort.Strings(work.Formats)
		// Only the original physical cross-format keys may expand a write selection.
		if len(formats) > 1 {
			keys := store.EditionKeys(files, layouts, choices)
			for j := range work.Units {
				u := &work.Units[j]
				u.editionKey = keys[u.ComicID]
			}
		}
		if len(files) > 1 && store.IsDrive115Library(work.LibraryID) {
			prepareDriveEditions(work, files, byID, layouts, choices)
		}
	}
}

// Shared by the chapters of one physical file. IDs stand in for paths and
// fingerprints in the cached projection; neither is used as a write key.
type driveEdition struct {
	volume, version, displayKey string
	unavailable                 bool
	extraPages                  int
}

var driveCopySuffix = regexp.MustCompile(`\s*[（(][1-9][0-9]*[）)]$`)

func prepareDriveEditions(work *Work, files []store.EditionSource, byID map[string]*store.ComicListItem, layouts map[string]store.LibraryLayout, choices map[string]string) {
	type volumeKey struct {
		path, binding string
		internal      bool
	}
	volumes := make(map[volumeKey]int)
	versions := make(map[[2]string]string)
	drive := make(map[string]*driveEdition, len(files))
	unique := make([]store.EditionSource, 0, len(files))
	originals := make(map[string]*store.ComicListItem, len(files))
	for _, file := range files {
		item := byID[file.ID]
		if _, repeated := originals[item.RelativePath]; repeated || file.Exclude {
			originals[item.RelativePath] = nil
		} else {
			originals[item.RelativePath] = item
		}
	}
	for _, file := range files {
		item := byID[file.ID]
		d := &driveEdition{volume: file.ID, version: file.ID, unavailable: item.DriveUnavailable}
		drive[file.ID] = d
		binding, set := choices[file.ID]
		sha := strings.ToLower(item.DriveSHA1)
		if item.LibraryID != work.LibraryID || item.RelativePath == "" || (set && binding == "") ||
			len(sha) != 40 || strings.Trim(sha, "0123456789abcdef") != "" {
			unique = append(unique, file)
			continue
		}
		// A numbered copy must have one unambiguous original with the same fingerprint.
		matchPath := item.RelativePath
		if !set && !file.Exclude && originals[matchPath] != nil {
			ext := path.Ext(matchPath)
			stem := strings.TrimSuffix(matchPath, ext)
			base := driveCopySuffix.ReplaceAllString(stem, "") + ext
			if original := originals[base]; base != matchPath && original != nil && strings.EqualFold(original.DriveSHA1, sha) && original.FileSize == item.FileSize {
				if _, manual := choices[original.ID]; !manual {
					matchPath = base
				}
			}
		}
		key := volumeKey{matchPath, binding, file.Exclude}
		if index, found := volumes[key]; found {
			first := &unique[index]
			d.volume = first.ID
			d.displayKey = "drive\x00" + first.ID
			drive[first.ID].displayKey = d.displayKey
			// Conflicting credits must still veto automatic cross-format binding.
			if a, b := strings.TrimSpace(first.Author), strings.TrimSpace(file.Author); a == "" {
				first.Author = b
			} else if binding == "" && b != "" && !strings.EqualFold(a, b) {
				unique = append(unique, file)
			}
		} else {
			volumes[key] = len(unique)
			unique = append(unique, file)
		}
		version := [2]string{d.volume, sha}
		if first := versions[version]; first != "" {
			d.version = first
		} else {
			versions[version] = file.ID
		}
	}
	// Reuse the normal scope, format and binding rules after removing only
	// proven path collisions. Unknown fingerprints still block ambiguous joins.
	var cross map[string]string
	if len(unique) < len(files) && len(work.Formats) > 1 {
		cross = store.EditionKeys(unique, layouts, choices)
	}
	chapterPages := make(map[string]int)
	for i := range work.Units {
		u := &work.Units[i]
		d := drive[u.ComicID]
		if d == nil {
			continue
		}
		u.driveEdition = d
		if key := cross[d.volume]; key != "" {
			d.displayKey = key
		}
		if u.InternalPath != "" {
			chapterPages[u.ComicID] += u.PageCount
			d.extraPages = max(d.extraPages, u.archivePages, byID[u.ComicID].PageCount)
		}
	}
	for id, pages := range chapterPages {
		drive[id].extraPages = max(0, drive[id].extraPages-pages)
	}
}

func displayEditionKey(u WorkUnit) string {
	if d := u.driveEdition; d != nil && d.displayKey != "" {
		return d.displayKey + "\x00" + u.InternalPath
	}
	return u.editionKey
}

// Keep the cached physical units intact for permission, write and cursor validation.
func ProjectEditions(work Work, unitID, comicID string) Work {
	groups := make(map[string][]WorkUnit)
	selected, continued := comicID, work.ContinueComicID
	if unitID != "" {
		selected = ""
	}
	for _, u := range work.Units {
		if key := displayEditionKey(u); key != "" {
			groups[key] = append(groups[key], u)
		}
		if unitID != "" && u.ID == unitID {
			selected = u.ComicID
		}
		if work.ContinueUnitID != "" && u.ID == work.ContinueUnitID {
			continued = u.ComicID
		}
	}
	// Disjoint layouts have no corresponding chapters. Preserve their own
	// covers even when a different volume in this work does have versions.
	shared := make(map[string]string)
	hasEditions := false
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		hasEditions = true
		for _, u := range group {
			if u.InternalPath != "" && u.driveEdition != nil {
				shared[u.ComicID] = u.driveEdition.displayKey
			}
		}
	}
	if !hasEditions {
		return work
	}
	prefer := func(a, b WorkUnit) bool {
		if (a.ComicID == selected) != (b.ComicID == selected) {
			return a.ComicID == selected
		}
		if (a.ComicID == continued) != (b.ComicID == continued) {
			return a.ComicID == continued
		}
		if x, y := a.driveEdition, b.driveEdition; x != nil && y != nil {
			if x.unavailable != y.unavailable {
				return !x.unavailable
			}
			if x.volume == y.volume {
				return a.ComicID < b.ComicID
			}
		}
		return PreferEdition(a.LastReadAt, b.LastReadAt, a.Format, b.Format)
	}
	units := make([]WorkUnit, 0, len(work.Units))
	archives := make(map[string]WorkUnit)
	work.PageCount, work.CompletedItemCount = 0, 0
	for _, u := range work.Units {
		if key := displayEditionKey(u); key != "" {
			group, ok := groups[key]
			if !ok {
				continue
			}
			delete(groups, key)
			versions := group[:0]
			indices := make(map[string]int)
			hasCursor := false
			for _, alt := range group {
				alt.SortIndex = len(units)
				hasCursor = hasCursor || alt.ID == work.ContinueUnitID
				if d := alt.driveEdition; d != nil {
					if j, exists := indices[d.version]; exists {
						copies := max(1, versions[j].Copies) + 1
						if prefer(alt, versions[j]) {
							versions[j] = alt
						}
						versions[j].Copies = copies
						continue
					}
					indices[d.version] = len(versions)
				}
				versions = append(versions, alt)
			}
			u = versions[0]
			for _, alt := range versions[1:] {
				if prefer(alt, u) {
					u = alt
				}
			}
			if len(versions) > 1 {
				u.Editions = versions
			}
			if hasCursor && u.ID != work.ContinueUnitID {
				work.ContinueUnitID, work.ContinueComicID = u.ID, u.ComicID
				work.ContinuePage = u.StartPage + u.LastReadPage
			}
		}
		if u.driveEdition != nil && u.InternalPath != "" {
			volume := firstNonEmpty(shared[u.ComicID], u.ComicID)
			if old, ok := archives[volume]; !ok || prefer(u, old) {
				archives[volume] = u
			}
		}
		u.SortIndex = len(units)
		units = append(units, u)
		work.PageCount += u.PageCount
		if u.ReadingStatus == "finished" {
			work.CompletedItemCount++
		}
	}
	// Non-chapter pages (e.g. a loose cover) belong to the chosen volume,
	// not to every chapter or to each physical file contributing a bonus.
	for _, u := range archives {
		work.PageCount += u.driveEdition.extraPages
	}
	work.Units, work.ItemCount = units, len(units)
	if work.CompletedItemCount == work.ItemCount {
		work.ReadingStatus = "finished"
	} else if work.CompletedItemCount > 0 || work.ReadingStatus == "finished" {
		work.ReadingStatus = "reading"
	}
	if len(units) == 1 {
		work.RepresentativeComicID = units[0].ComicID
	}
	return work
}

func ExpandEditionSelection(work Work, ids []string) []string {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	keys := make(map[string]bool)
	for _, u := range work.Units {
		if selected[u.ID] && u.editionKey != "" {
			keys[u.editionKey] = true
		}
	}
	for _, u := range work.Units {
		if keys[u.editionKey] && !selected[u.ID] {
			ids = append(ids, u.ID)
		}
	}
	return ids
}
