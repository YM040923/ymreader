package handler

import (
	"fmt"

	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func syncScrapedVolumes(ids []string, meta service.ComicMetadata, tags []string, overwrite, syncRating bool) (success, failed int, err error) {
	meta.Title = "" // never replace unit titles with the Work title
	if !syncRating {
		meta.ExternalRating = nil
	}
	for _, id := range ids {
		row, readErr := store.GetComicByID(id)
		if readErr != nil || row == nil {
			failed++ // a read error must never turn into an unconditional write
			continue
		}
		if service.ManualMetadata(row.MetadataSource) {
			continue
		}
		updates := service.ComicMetadataUpdates(row, meta, overwrite)
		if len(updates) > 0 {
			if updateErr := store.UpdateComicFields(id, updates); updateErr != nil {
				failed++
				continue
			}
		}
		tagsChanged, tagErr := service.ApplyComicTags(row, tags, overwrite)
		if tagErr != nil {
			failed++
			continue
		}
		if tagsChanged || len(updates) > 0 {
			success++
		}
	}
	if failed > 0 {
		err = fmt.Errorf("%d 个阅读单元同步失败", failed)
	}
	return success, failed, err
}
