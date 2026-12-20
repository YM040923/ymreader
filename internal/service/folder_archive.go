package service

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/store"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

// 独立封面保留物理页码；章内封面仍是所在话的第一页。
func inferFlatArchive(images []archiveImage, total int, wrapper string) archiveLayout {
	flat := archiveLayout{TotalPages: total}
	if len(images) != total {
		return flat
	}
	const root = "archive/"
	var units []archiveUnit
	var names []string
	seen := map[string]bool{}
	oneLevel := true
	for _, image := range images {
		dirs := image.dirs
		if len(dirs) > 0 && dirs[0] == wrapper {
			dirs = dirs[1:]
		}
		if len(dirs) == 0 && image.isCover && (image.pageIndex == 0 || image.pageIndex == total-1) {
			continue
		}
		if len(dirs) == 0 || strings.TrimSpace(dirs[0]) == "" {
			return flat
		}
		oneLevel = oneLevel && len(dirs) == 1
		key := strings.Join(image.dirs[:len(image.dirs)-len(dirs)+1], "/")
		if len(units) == 0 || units[len(units)-1].Path != key {
			if seen[key] {
				return flat
			}
			seen[key] = true
			name := strings.TrimSpace(dirs[0])
			names = append(names, name)
			units = append(units, archiveUnit{Title: name, DisplayLabel: name, Path: key, StartPage: image.pageIndex, CoverPage: image.pageIndex})
		}
		units[len(units)-1].PageCount++
	}
	if len(units) < 2 {
		return flat
	}
	if oneLevel && workmodel.NumberedChapterSeries(names) {
		return archiveLayout{TotalPages: total, Units: units, Numbered: true}
	}
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = root + name + ".cbz"
	}
	plan := workmodel.PlanFolders(paths, 0, nil)
	for _, name := range paths {
		if p := plan[name]; p.Root != "archive" || p.Standalone {
			return flat
		}
	}
	return archiveLayout{TotalPages: total, Units: units}
}

// 只细分原先合在一起的正文，不能吞掉独立章节、附篇或原本可读的页。
func refineArchive(old, next archiveLayout) bool {
	if !next.Numbered || next.TotalPages != old.TotalPages || len(next.Units) <= len(old.Units) {
		return false
	}
	if len(old.Units) == 0 {
		return true
	}
	sort.Slice(old.Units, func(i, j int) bool { return old.Units[i].StartPage < old.Units[j].StartPage })
	index := 0
	for _, prev := range old.Units {
		end := prev.StartPage + prev.PageCount
		if index >= len(next.Units) || prev.PageCount <= 0 || next.Units[index].StartPage != prev.StartPage {
			return false
		}
		first := &next.Units[index]
		if !strings.HasPrefix(prev.Path, "/body/") && (prev.Path != first.Path || prev.PageCount != first.PageCount) {
			return false
		}
		if prev.PageCount == first.PageCount {
			first.PriorPath, first.PriorLabel = prev.PriorPath, prev.PriorLabel
			if first.PriorPath == "" && (first.Path != prev.Path || first.DisplayLabel != prev.DisplayLabel) {
				first.PriorPath, first.PriorLabel = prev.Path, prev.DisplayLabel
			}
		}
		for page := prev.StartPage; page < end; index++ {
			if index >= len(next.Units) || next.Units[index].StartPage != page || next.Units[index].PageCount <= 0 {
				return false
			}
			page += next.Units[index].PageCount
			if page > end {
				return false
			}
		}
	}
	return index == len(next.Units)
}

// 索引和待重建标记一起提交；中断后旧页名仍可用于重试，不访问网盘。
func expandCachedDriveChapters(firstGrouping bool) error {
	tx, err := store.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT f.libraryId,f.comicId,f.revision,f.layout,f.pages FROM Drive115File f JOIN Comic c ON c.id=f.comicId
		WHERE f.available=1 AND f.pages<>'' AND f.layout<>'' AND instr(f.pages,'/')>0 AND c.type='comic'
		AND (instr(f.layout,'/body/')>0 OR coalesce(json_array_length(CASE WHEN json_valid(f.layout) THEN f.layout END,'$.Units'),0)=0)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type change struct{ lib, id, revision, before, after string }
	var changes []change
	for rows.Next() {
		var c change
		var raw string
		if err := rows.Scan(&c.lib, &c.id, &c.revision, &c.before, &raw); err != nil {
			return err
		}
		var old archiveLayout
		var names []string
		if json.Unmarshal([]byte(c.before), &old) != nil || old.TotalPages <= 1 ||
			json.Unmarshal([]byte(raw), &names) != nil || len(names) != old.TotalPages {
			continue
		}
		layout := layoutFromImages(names)
		if !refineArchive(old, layout) {
			if !firstGrouping || len(old.Units) > 0 || len(layout.Units) < 2 {
				continue
			}
			covered := 0
			for _, u := range layout.Units {
				covered += u.PageCount
			}
			if covered != len(names) {
				continue
			}
		}
		layout.IndexVersion = old.IndexVersion
		encoded, err := json.Marshal(layout)
		if err != nil {
			return err
		}
		c.after = string(encoded)
		changes = append(changes, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		res, err := tx.Exec(`UPDATE Drive115File SET layout=? WHERE comicId=? AND revision=? AND layout=? AND available=1`, c.after, c.id, c.revision, c.before)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("archive changed while updating chapters")
		}
		if _, err := tx.Exec(`UPDATE WorkShelfState SET ready=0,revision=revision+1 WHERE libraryId=?`, c.lib); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE WorkShelfState SET ready=0,revision=revision+1 WHERE libraryId IN (
		SELECT s.libraryId FROM WorkShelf s JOIN Library l ON l.id=s.libraryId
		WHERE substr(l.id,1,5)<>'d115_' AND l.type='comic' AND instr(s.unitText,'正文')>0)`); err != nil {
		return err
	}
	return tx.Commit()
}
