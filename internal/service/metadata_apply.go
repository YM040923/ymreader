package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const maxCoverDownloadBytes = 20 << 20

var (
	seriesCoverDownload sync.Map // seriesID -> chan struct{}
	workCoverDownload   sync.Map // workID -> chan struct{}
)

func BuildRatingUpdates(meta ComicMetadata) map[string]interface{} {
	if meta.ExternalRating == nil {
		return nil
	}
	updates := map[string]interface{}{
		"externalRating":       *meta.ExternalRating,
		"externalRatingSource": meta.ExternalRatingSource,
	}
	if meta.ExternalRatingMax != nil {
		updates["externalRatingMax"] = *meta.ExternalRatingMax
	}
	if meta.ExternalRatingUpdatedAt != nil {
		updates["externalRatingUpdatedAt"] = *meta.ExternalRatingUpdatedAt
	} else {
		updates["externalRatingUpdatedAt"] = time.Now().UTC()
	}
	return updates
}

// Legacy uploads and page selections may only exist in the thumbnail cache.
func canApplyComicCover(row *store.ComicListItem, overwrite bool) bool {
	if overwrite {
		return true
	}
	if ManualMetadata(row.MetadataSource) || strings.TrimSpace(row.CoverImageURL) != "" {
		return false
	}
	_, err := archive.StatThumbnail(archive.ThumbnailCacheName(row.ID))
	return os.IsNotExist(err)
}

func ApplyMetadata(comicID string, meta ComicMetadata, lang string, overwrite bool, opts ...ApplyOption) (*store.ComicListItem, error) {
	opt := ApplyOption{}
	if len(opts) > 0 {
		opt = opts[0]
	}
	row, err := store.GetComicByID(comicID)
	if err != nil || row == nil {
		return nil, fmt.Errorf("comic not found: %s", comicID)
	}
	overwrite = overwrite && meta.ManualReplacementAllowed()
	if ManualMetadata(row.MetadataSource) && !overwrite {
		return row, ErrMetadataProtected
	}
	var coverErr error
	var cover []byte
	var ratio *float64
	if !opt.SkipCover && strings.TrimSpace(meta.CoverURL) != "" && canApplyComicCover(row, overwrite) {
		before := row
		cover, ratio, coverErr = fetchMetadataCover(context.Background(), meta.CoverURL)
		row, err = store.GetComicByID(comicID)
		if err != nil || row == nil || row.LibraryID != before.LibraryID || row.UpdatedAt != before.UpdatedAt || row.MetadataSource != before.MetadataSource {
			return row, ErrMetadataProtected
		}
	}
	updates := ComicMetadataUpdates(row, meta, overwrite)
	if len(cover) > 0 && canApplyComicCover(row, overwrite) {
		save := archive.SaveGeneratedThumbnail
		if overwrite {
			save = archive.SaveThumbnail
		}
		if coverErr = save(archive.ThumbnailCacheName(comicID), cover); coverErr == nil {
			updates["coverImageUrl"] = meta.CoverURL
			if ratio != nil {
				updates["coverAspectRatio"] = *ratio
			}
		}
	}
	if coverErr != nil {
		coverErr = errors.New("封面下载或缓存失败")
	}
	if !opt.PreserveMetadataSource && (len(updates) > 0 || overwrite && meta.hasText()) && changedString(row.MetadataSource, meta.Source, overwrite) != nil {
		updates["metadataSource"] = meta.Source
	}
	if len(updates) > 0 {
		if err := store.UpdateComicFields(comicID, updates); err != nil {
			return row, fmt.Errorf("update comic fields: %w", err)
		}
	}
	changed := len(updates) != 0
	tagsChanged, err := ApplyComicTags(row, MetadataTagNames(meta), overwrite)
	if err != nil {
		return row, MetadataOutcome(changed, errors.New("保存标签失败"))
	}
	changed = changed || tagsChanged
	if changed {
		row, err = store.GetComicByID(comicID)
		if err != nil {
			return row, MetadataOutcome(true, err)
		}
	}
	return row, MetadataOutcome(changed, coverErr)
}

type metadataCover struct {
	url   string
	data  []byte
	ratio *float64
}

// A URL is not a usable cover until it has been downloaded and decoded.
func fetchMetadataCover(ctx context.Context, raw string) ([]byte, *float64, error) {
	url := strings.Replace(strings.TrimSpace(raw), "http://", "https://", 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "NowenReader/1.0")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("download cover returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverDownloadBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxCoverDownloadBytes {
		return nil, nil, errors.New("invalid cover response")
	}
	var ratio *float64
	if info, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && info.Height > 0 {
		aspect := float64(info.Width) / float64(info.Height)
		ratio = &aspect
	}
	webp, _, err := archive.ResizeImageToWebP(data, config.GetThumbnailWidth(), config.GetThumbnailHeight(), 85)
	if err != nil || len(webp) == 0 {
		return nil, nil, errors.New("invalid cover image")
	}
	return webp, ratio, nil
}

func cacheCoverAsThumbnail(comicID, coverURL string) error {
	data, _, err := fetchMetadataCover(context.Background(), coverURL)
	if err != nil {
		return err
	}
	return archive.SaveGeneratedThumbnail(archive.ThumbnailCacheName(comicID), data)
}

func PrepareSelectedSeriesCover(ctx context.Context, before store.SeriesSummary, url string) (*float64, error) {
	data, ratio, err := fetchMetadataCover(ctx, url)
	if err != nil {
		return nil, errors.New("封面下载或转换失败，已保留原封面")
	}
	detail, err := store.GetSeriesDetail(before.ID, "")
	if err != nil || detail == nil || detail.Series.LibraryID != before.LibraryID || detail.Series.UpdatedAt != before.UpdatedAt || detail.Series.StoredCoverURL != before.StoredCoverURL {
		return nil, ErrMetadataProtected
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := archive.SaveThumbnail(archive.SeriesCoverCacheName(before.ID), data); err != nil {
		return nil, errors.New("封面缓存失败")
	}
	return ratio, nil
}

func applyAutomaticSeriesCover(id, url string) error {
	data, ratio, err := fetchMetadataCover(context.Background(), url)
	if err != nil {
		return errors.New("封面下载或转换失败")
	}
	detail, err := store.GetSeriesDetail(id, "")
	if err != nil || detail == nil || detail.Series.MetadataLocked || ManualMetadata(detail.Series.MetadataSource) ||
		detail.Series.StoredCoverURL != "" || detail.Series.CoverComicID != "" {
		return ErrMetadataProtected
	}
	if err := archive.SaveGeneratedThumbnail(archive.SeriesCoverCacheName(id), data); err != nil {
		return errors.New("封面缓存失败")
	}
	return store.UpdateSeriesMetadata(id, store.SeriesMetadataUpdate{CoverURL: &url, CoverAspectRatio: ratio})
}

func DownloadSeriesCover(seriesID, coverURL string) {
	if seriesID == "" || coverURL == "" {
		return
	}
	ch, loaded := seriesCoverDownload.LoadOrStore(seriesID, make(chan struct{}))
	done := ch.(chan struct{})
	if loaded {
		<-done
		return
	}
	defer func() {
		close(done)
		seriesCoverDownload.Delete(seriesID)
	}()
	data, ratio, err := fetchMetadataCover(context.Background(), coverURL)
	if err != nil {
		return
	}
	if current, err := store.GetSeriesStoredCoverURL(seriesID); err != nil || current != coverURL {
		return
	}
	if err := archive.SaveThumbnail(archive.SeriesCoverCacheName(seriesID), data); err != nil {
		return
	}
	if ratio != nil {
		_ = store.UpdateSeriesMetadata(seriesID, store.SeriesMetadataUpdate{CoverAspectRatio: ratio})
	}
}

// OPDS/Komga cache fills must never rewrite a newer cover selection.
func DownloadWorkCover(workID, coverURL string) {
	if workID == "" || coverURL == "" {
		return
	}
	channel, loaded := workCoverDownload.LoadOrStore(workID, make(chan struct{}))
	done := channel.(chan struct{})
	if loaded {
		<-done
		return
	}
	defer func() {
		close(done)
		workCoverDownload.Delete(workID)
	}()
	data, _, err := fetchMetadataCover(context.Background(), coverURL)
	if err != nil {
		return
	}
	if row, err := store.GetLogicalWork(workID); err != nil || row == nil || row.CoverURL != coverURL {
		return
	}
	if err := archive.SaveGeneratedThumbnail(archive.WorkCoverCacheName(workID), data); err != nil {
		log.Printf("[metadata] Work cover cache failed for %s: %v", workID, err)
	}
}

// ApplyScrapedWork re-reads protection immediately before writing, even when a
// batch used a catalog snapshot taken before a long search.
func ApplyScrapedWork(ctx context.Context, id string, meta ComicMetadata, tags []string, overwrite, lock bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	row, err := store.GetLogicalWork(id)
	if err != nil {
		return false, err
	}
	if row == nil {
		return false, errors.New("读取作品资料失败")
	}
	replace := lock && overwrite && meta.ManualReplacementAllowed()
	if row.MissingSince != nil || !replace && MetadataWorkProtected(row) {
		return false, ErrMetadataProtected
	}
	var coverErr error
	changed := false
	if meta.coverFailed && meta.CoverURL == "" && CanApplyWorkCover(row, false) {
		coverErr = errors.New("在线封面不可用，已保留原封面")
	}
	if strings.TrimSpace(meta.CoverURL) != "" && (replace || meta.CoverURL != row.CoverURL && CanApplyWorkCover(row, false)) {
		coverErr = applyMetadataWorkCover(ctx, row, meta, replace, lock)
		if errors.Is(coverErr, ErrMetadataProtected) {
			return false, coverErr
		}
		changed = coverErr == nil
		row, err = store.GetLogicalWork(id)
		if err != nil || row == nil || row.MissingSince != nil || !replace && MetadataWorkProtected(row) {
			return changed, ErrMetadataProtected
		}
	}
	if err := ctx.Err(); err != nil {
		return changed, err
	}
	wrote, err := writeWorkMetadataFields(row, meta, tags, replace, lock)
	if err != nil {
		return changed || wrote, err
	}
	return changed || wrote, coverErr
}

func writeWorkMetadataFields(row *store.LogicalWork, meta ComicMetadata, tags []string, overwrite, lock bool) (bool, error) {
	update, changed := WorkMetadataUpdate(row, meta, overwrite)
	if changed {
		if lock {
			update.MetadataLocked = &lock
		}
		if err := store.UpdateLogicalWorkMetadata(row.ID, update); err != nil {
			return false, err
		}
	}
	if overwrite && len(tags) != 0 {
		current, err := store.GetLogicalWorkTags(row.ID)
		if err != nil {
			return changed, err
		}
		if !SameMetadataTags(current, tags) {
			err = store.ReplaceLogicalWorkTags(row.ID, tags)
			return changed || err == nil, err
		}
		return changed, nil
	}
	added, err := AddMetadataWorkTags(row.ID, tags)
	return changed || added, err
}

func (m ComicMetadata) OnlyCover() (ComicMetadata, error) {
	if m.CoverURL == "" && !m.coverFailed {
		return ComicMetadata{}, ErrNoOnlineCover
	}
	return ComicMetadata{Source: firstNonEmpty(m.FieldSources["封面"], m.Source), CoverURL: m.CoverURL,
		preparedCover: m.preparedCover, coverFailed: m.coverFailed}, nil
}

func applyMetadataWorkCover(ctx context.Context, row *store.LogicalWork, meta ComicMetadata, overwrite, lock bool) error {
	url := meta.CoverURL
	cover := meta.preparedCover
	if cover == nil || cover.url != url {
		data, ratio, err := fetchMetadataCover(ctx, url)
		if err != nil {
			return errors.New("封面下载或转换失败，已保留原封面")
		}
		cover = &metadataCover{url: url, data: data, ratio: ratio}
	}
	current, err := store.GetLogicalWork(row.ID)
	if err != nil {
		return err
	}
	if current == nil || current.MissingSince != nil || !overwrite && !CanApplyWorkCover(current, false) ||
		current.CoverURL != row.CoverURL || current.CoverComicID != row.CoverComicID || current.CoverLocked != row.CoverLocked ||
		current.LibraryID != row.LibraryID || current.Title != row.Title || current.CoverSource != row.CoverSource || !current.UpdatedAt.Equal(row.UpdatedAt) {
		return ErrMetadataProtected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	source, empty := "remote", ""
	return store.ApplyLogicalWorkCover(current, store.LogicalWorkCoverUpdate{
		CoverURL: &url, CoverSource: &source, CoverLocked: &lock, CoverAspectRatio: cover.ratio, CoverComicID: &empty,
	}, overwrite, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := archive.SaveThumbnail(archive.WorkCoverCacheName(row.ID), cover.data); err != nil {
			return errors.New("封面缓存失败")
		}
		return nil
	})
}
