package handler

import (
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

type metadataTarget struct {
	EntityType  string
	EntityID    string
	Title       string
	Author      string
	Filename    string
	ContentType string
	Work        *service.Work
	Comic       *store.ComicListItem
	LogicalWork *store.LogicalWork

	// Request-scoped, never included in progress events or search/AI input.
	userID     string
	coverOnly  bool
	local      []metadataReference
	recognized *service.RecognizedContent
	outcome    *metadataOutcome
}

type metadataOutcome struct {
	fields map[string]string
	detail string
}

type metadataReference struct {
	workID, libraryID string
	files             []string
}

// Enumerate only authorized local comic libraries, without probing archives,
// materializing Works or using the unfiltered global catalog. Preserve any
// explicit libraryIds filter, including a deliberately empty intersection.
func metadataReferences(c *gin.Context) map[string][]metadataReference {
	uid := getUserID(c)
	ids, filtered, err := resolveWorkLibraryScope(c)
	if err != nil || uid == "" {
		return nil
	}
	if !filtered {
		ids, err = store.GetUserAccessibleLibraryIDs(uid)
		if err != nil {
			return nil
		}
	}
	var allowed []string
	for _, id := range ids {
		if !store.IsDrive115Library(id) && canUseMetadataLibrary(uid, id) {
			allowed = append(allowed, id)
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	result, err := store.GetAllComics(store.ComicListOptions{
		UserID: uid, ContentType: "comic", LibraryIDs: allowed, FilterLibraryIDs: true,
	})
	if err != nil {
		return nil
	}
	// Use the same folder placements and stable IDs as LibraryScrapeWorks,
	// but never open a reference archive or import manual memberships.
	works, err := service.BuildLibraryWorks(result.Comics, service.WorkBuildOptions{})
	if err != nil {
		return nil
	}
	memberships, err := store.GetWorkMemberships(allowed, true)
	if err != nil {
		return nil
	}
	workIDs := make([]string, 0, len(works))
	for _, work := range works {
		workIDs = append(workIDs, work.ID)
	}
	rows, err := store.GetLogicalWorksByIDs(workIDs)
	if err != nil {
		return nil
	}
	index := make(map[string][]metadataReference)
	for _, work := range works {
		row, ok := rows[work.ID]
		if !ok || row.LibraryID != work.LibraryID || row.MetadataSource == "" || service.MetadataWorkProtected(&row) {
			continue
		}
		files := service.PhysicalComicIDs(work)
		for _, id := range files {
			if store.IsDrive115Comic(id) || memberships[id] != "" {
				files = nil
				break
			}
		}
		if len(files) != 0 {
			key := service.MetadataTitleKey(row.Title, row.Author)
			index[key] = append(index[key], metadataReference{work.ID, work.LibraryID, files})
		}
	}
	return index
}

func canUseMetadataLibrary(uid, id string) bool {
	view, err := store.UserCanViewLibrary(uid, id)
	if err != nil || !view {
		return false
	}
	manage, err := store.UserCanManageLibrary(uid, id)
	return err == nil && manage
}

// An admin being able to see both libraries isn't enough: the destination
// must not expose private text to a wider direct or group audience. Reject
// even equivalent grants via different routes rather than guessing membership.
func metadataAudienceAllows(from, to string) bool {
	var ok bool
	err := store.DB().QueryRow(`SELECT EXISTS (
		SELECT 1 FROM Library s, Library t WHERE s.id=? AND t.id=? AND s.enabled=1 AND t.enabled=1
		AND s.type IN ('comic','mixed') AND (s.defaultAccess='public' OR (t.defaultAccess='private'
		AND NOT EXISTS (SELECT 1 FROM UserLibraryAccess a WHERE a.libraryId=t.id AND a.canView=1
			AND NOT EXISTS (SELECT 1 FROM UserLibraryAccess b WHERE b.libraryId=s.id AND b.userId=a.userId AND b.canView=1))
		AND NOT EXISTS (SELECT 1 FROM GroupLibraryAccess a WHERE a.libraryId=t.id AND a.canView=1
			AND NOT EXISTS (SELECT 1 FROM GroupLibraryAccess b WHERE b.libraryId=s.id AND b.groupId=a.groupId AND b.canView=1))
		)))`, from, to).Scan(&ok)
	return err == nil && ok
}

func metadataFiles(uid, libraryID string, ids []string) []store.ComicListItem {
	items, err := store.GetWorkPageComics(store.ComicListOptions{
		ContentType: "comic", UserID: uid, LibraryIDs: []string{libraryID}, FilterLibraryIDs: true,
	}, ids)
	if err != nil || len(items) != len(ids) {
		return nil
	}
	for _, item := range items {
		if item.LibraryID != libraryID || item.DriveUnavailable || store.IsDrive115Library(libraryID) != store.IsDrive115Comic(item.ID) {
			return nil
		}
	}
	return items
}

func (target metadataTarget) verifiedLocal(prefs service.MetadataSourcePreferences, public service.ComicMetadata) (service.ComicMetadata, bool) {
	if len(target.local) == 0 || target.Work == nil || target.protected() || !store.IsDrive115Library(target.libraryID()) || !canUseMetadataLibrary(target.userID, target.libraryID()) {
		return service.ComicMetadata{}, false
	}
	row := target.LogicalWork
	if row == nil {
		row = &store.LogicalWork{ID: target.EntityID, LibraryID: target.libraryID(), Title: target.Title}
	}
	files := metadataFiles(target.userID, target.libraryID(), service.PhysicalComicIDs(*target.Work))
	if len(files) == 0 {
		return service.ComicMetadata{}, false
	}
	var match service.ComicMetadata
	var exact, ambiguous bool
	for _, ref := range target.local {
		if !canUseMetadataLibrary(target.userID, ref.libraryID) || !metadataAudienceAllows(ref.libraryID, row.LibraryID) {
			continue
		}
		donor, err := store.GetLogicalWork(ref.workID)
		if err != nil || donor == nil || donor.LibraryID != ref.libraryID {
			continue
		}
		local := metadataFiles(target.userID, ref.libraryID, ref.files)
		if len(local) == 0 {
			continue
		}
		sameFiles := service.SameMetadataFiles(files, local)
		candidate, ok := prefs.VerifiedLocalMetadata(row, donor, public, sameFiles)
		if !ok || exact && !sameFiles {
			continue
		}
		// A weaker author-only match must not hide the exact edition. At
		// equal strength accept duplicate patches, never pick by scan order.
		if match.Source != "" && exact == sameFiles {
			if match.Source != candidate.Source || match.Author != candidate.Author || match.Genre != candidate.Genre ||
				match.Description != candidate.Description || !sameMetadataYear(match.Year, candidate.Year) || match.YearUncertain() != candidate.YearUncertain() {
				ambiguous = true
			}
			continue
		}
		match, exact, ambiguous = candidate, sameFiles, false
	}
	if ambiguous {
		return service.ComicMetadata{}, false
	}
	return match, match.Source != ""
}

type metadataTargetSelection struct {
	ID         string
	EntityType string
}

func discoverMetadataTargets(c *gin.Context, selections []metadataTargetSelection) ([]metadataTarget, error) {
	catalog, err := NewWorkHandler().loadWorkCatalog(c)
	if err != nil {
		return nil, err
	}
	workIDs := make([]string, 0, len(catalog.Works))
	for _, work := range catalog.Works {
		workIDs = append(workIDs, work.ID)
	}
	persisted, err := store.GetLogicalWorksByIDs(workIDs)
	if err != nil {
		return nil, err
	}

	targets := make([]metadataTarget, 0, len(catalog.Works))
	byWorkID := make(map[string]metadataTarget, len(catalog.Works))
	byComicID := make(map[string]metadataTarget)
	for index := range catalog.Works {
		work := catalog.Works[index]
		target := metadataTarget{
			EntityType: "work", EntityID: work.ID, Title: work.Title, Author: work.Author,
			Filename: work.RootPath, ContentType: "comic", Work: &work,
		}
		if logical, ok := persisted[work.ID]; ok {
			applyScrapeRow(&target, logical)
		} else {
			// Never treat a unit's creator/year as proof of Work identity.
			target.Author, work.Author, work.Year = "", "", nil
		}
		byWorkID[target.EntityID] = target
		for _, comicID := range service.PhysicalComicIDs(work) {
			byComicID[comicID] = target
		}
		targets = append(targets, target)
	}

	libraryIDs, filterLibraries, err := resolveWorkLibraryScope(c)
	if err != nil {
		return nil, err
	}
	novels, err := store.GetAllComics(store.ComicListOptions{
		ContentType: "novel", SortBy: "title", SortOrder: "asc", Page: 0, PageSize: 0,
		UserID: getUserID(c), LibraryIDs: libraryIDs, FilterLibraryIDs: filterLibraries,
	})
	if err != nil {
		return nil, err
	}
	byNovelID := make(map[string]metadataTarget, len(novels.Comics))
	for index := range novels.Comics {
		comic := novels.Comics[index]
		target := metadataTarget{
			EntityType: "comic", EntityID: comic.ID, Title: comic.Title, Author: comic.Author,
			Filename: comic.Filename, ContentType: "novel", Comic: &comic,
		}
		byNovelID[comic.ID] = target
		targets = append(targets, target)
	}

	if selections == nil {
		return targets, nil
	}
	selected := make([]metadataTarget, 0, len(selections))
	seen := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		id := strings.TrimSpace(selection.ID)
		if id == "" {
			continue
		}
		var target metadataTarget
		var ok bool
		switch strings.ToLower(strings.TrimSpace(selection.EntityType)) {
		case "work":
			target, ok = byWorkID[id]
		case "comic":
			if target, ok = byNovelID[id]; !ok {
				target, ok = byComicID[id]
			}
		default:
			if target, ok = byWorkID[id]; !ok {
				if target, ok = byNovelID[id]; !ok {
					target, ok = byComicID[id]
				}
			}
		}
		if !ok {
			continue
		}
		key := target.EntityType + ":" + target.EntityID
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		selected = append(selected, target)
	}
	return selected, nil
}

func metadataTargetMissing(target metadataTarget) bool {
	if target.EntityType == "work" {
		return service.MetadataWorkMissing(target.LogicalWork, false)
	}
	if target.Comic == nil {
		return true
	}
	return strings.TrimSpace(target.Comic.MetadataSource) == ""
}

func applyScrapeRow(target *metadataTarget, row store.LogicalWork) {
	target.LogicalWork = &row
	work := target.Work
	work.MetadataHostType, work.MetadataHostID = "work", work.ID
	if strings.TrimSpace(row.Title) != "" {
		target.Title, work.Title = row.Title, row.Title
	}
	target.Author, work.Author, work.Year = row.Author, row.Author, row.Year
	work.MetadataSource = row.MetadataSource
	work.CoverLocked, work.CoverComicID, work.StoredCoverURL = row.CoverLocked, row.CoverComicID, row.CoverURL
}

func (target metadataTarget) libraryID() string {
	if target.Work != nil {
		return target.Work.LibraryID
	}
	if target.Comic != nil {
		return target.Comic.LibraryID
	}
	return ""
}

func (target metadataTarget) cloud() bool {
	return store.IsDrive115Library(target.libraryID()) || store.IsDrive115Comic(target.EntityID) ||
		target.Work != nil && store.IsDrive115Comic(target.Work.RepresentativeComicID)
}

func (target metadataTarget) protected() bool {
	if target.EntityType == "work" {
		return target.Work == nil || service.MetadataWorkProtected(target.LogicalWork) ||
			target.LogicalWork != nil && target.LogicalWork.LibraryID != target.Work.LibraryID
	}
	return target.Comic == nil || target.Comic.DriveUnavailable || service.ManualMetadata(target.Comic.MetadataSource)
}

func (target metadataTarget) protectedReason() error {
	why := "作品不可用或所属书库已变化"
	switch {
	case target.LogicalWork != nil && target.LogicalWork.MetadataLocked:
		why = "作品资料已锁定"
	case target.LogicalWork != nil && service.ManualMetadata(target.LogicalWork.MetadataSource), target.Comic != nil && service.ManualMetadata(target.Comic.MetadataSource):
		why = "已保留手工编辑的资料"
	case target.LogicalWork != nil && target.LogicalWork.MissingSince != nil, target.Comic != nil && target.Comic.DriveUnavailable:
		why = "作品已不可用"
	}
	return service.MetadataWithDetail(service.ErrMetadataProtected, why)
}

func metadataTargetSearchQuery(target metadataTarget) string {
	if target.cloud() || target.EntityType == "work" {
		return strings.TrimSpace(target.Title)
	}
	return service.BuildSearchQuery(target.Title, target.Filename)
}

func metadataProgressEvent(target metadataTarget, current, total int) gin.H {
	event := gin.H{
		"type": "progress", "current": current, "total": total,
		"entityType": target.EntityType, "entityId": target.EntityID, "title": target.Title,
	}
	if target.EntityType == "work" {
		comicID := ""
		if target.Work != nil {
			comicID = target.Work.RepresentativeComicID
			if comicID == "" {
				ids := service.PhysicalComicIDs(*target.Work)
				if len(ids) > 0 {
					comicID = ids[0]
				}
			}
			if target.Work.CoverURL != "" {
				event["coverUrl"] = target.Work.CoverURL
			}
		}
		event["comicId"] = comicID
		event["filename"] = target.Filename
	} else {
		event["comicId"] = target.EntityID
		event["filename"] = target.Filename
	}
	event["libraryId"] = target.libraryID()
	if target.coverOnly {
		event["coverOnly"] = true
	}
	if target.cloud() {
		delete(event, "coverUrl")
		event["filename"] = target.Title
	}
	return event
}

func coverScrapeTargets(targets []metadataTarget) []metadataTarget {
	filtered := make([]metadataTarget, 0, len(targets))
	for _, target := range targets {
		if target.EntityType == "work" && target.ContentType == "comic" && !target.protected() && service.CanApplyWorkCover(target.LogicalWork, false) {
			target.coverOnly = true
			filtered = append(filtered, target)
		}
	}
	return filtered
}

func filterMissingMetadataTargets(targets []metadataTarget, mode string, skipCover ...bool) []metadataTarget {
	if mode != "missing" {
		return targets
	}
	filtered := make([]metadataTarget, 0, len(targets))
	for _, target := range targets {
		missing := metadataTargetMissing(target)
		if len(skipCover) > 0 && skipCover[0] && target.EntityType == "work" {
			missing = service.MetadataWorkMissing(target.LogicalWork, true)
		}
		if missing && !target.protected() {
			filtered = append(filtered, target)
		}
	}
	return filtered
}

func requireMetadataTargetWork(target metadataTarget) (service.Work, error) {
	if target.Work == nil || target.EntityType != "work" {
		return service.Work{}, fmt.Errorf("metadata target %s is not a Work", target.EntityID)
	}
	return *target.Work, nil
}
