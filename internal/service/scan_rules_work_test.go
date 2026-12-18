package service

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestBuildWorkAwareDirectoryOrganizeRelPathKeepsStandaloneArchiveFlat(t *testing.T) {
	got := buildWorkAwareDirectoryOrganizeRelPath(
		"国漫/恶魔X天使 不能友好相处.zip",
		"国漫/恶魔X天使 不能友好相处",
		"smartDir",
	)
	if want := "国漫/恶魔X天使 不能友好相处.zip"; got != want {
		t.Fatalf("standalone archive target = %q, want %q", got, want)
	}
}

func TestBuildWorkAwareDirectoryOrganizeRelPathGroupsPhysicalUnitsUnderWork(t *testing.T) {
	got := buildWorkAwareDirectoryOrganizeRelPath(
		"日漫/败犬女主太多了/败犬女主太多了 - Vol. 002.cbz",
		"日漫/败犬女主太多了",
		"smartDir",
	)
	if want := "日漫/败犬女主太多了/败犬女主太多了 - Vol. 002.cbz"; got != want {
		t.Fatalf("volume target = %q, want %q", got, want)
	}
}

func TestBuildWorkAwareDirectoryOrganizeRelPathMovesRootLevelUnitsIntoWork(t *testing.T) {
	got := buildWorkAwareDirectoryOrganizeRelPath(
		"败犬女主太多了 - Vol. 002.cbz",
		"败犬女主太多了",
		"smartDir",
	)
	if want := "败犬女主太多了/败犬女主太多了 - Vol. 002.cbz"; got != want {
		t.Fatalf("root volume target = %q, want %q", got, want)
	}
}

func TestApplyInferredToLogicalWorkDoesNotRewritePhysicalComicMetadata(t *testing.T) {
	setupTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.DB().Exec(`
		INSERT INTO "Library" ("id", "name", "type", "rootPath", "enabled", "scanEnabled", "createdAt", "updatedAt")
		VALUES ('library', 'Library', 'comic', '/library', 1, 1, ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertDetectedLogicalWorks([]store.LogicalWorkSeed{{
		LibraryID:   "library",
		RootPath:    "日漫/作品",
		ContentType: "comic",
		Title:       "作品",
	}}); err != nil {
		t.Fatal(err)
	}
	workID := stableWorkID("library", "日漫/作品")
	// LogicalWork uses the shared Work stable-ID implementation, not Comic IDs.
	logical, err := store.GetLogicalWork(workID)
	if err != nil || logical == nil {
		t.Fatalf("logical work = %#v err=%v", logical, err)
	}
	applied, err := applyInferredToLogicalWork(Work{
		ID:       logical.ID,
		Title:    "作品",
		RootPath: "日漫/作品",
	}, &InferredTitleStructure{
		Title:      "作品 中文名",
		Author:     "作者",
		Language:   "zh",
		Confidence: "high",
	}, true, false)
	if err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	updated, err := store.GetLogicalWork(logical.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "作品 中文名" || updated.Author != "作者" ||
		updated.MetadataSource != "ai_scan_rules" {
		t.Fatalf("updated logical work = %#v", updated)
	}
}

func TestApplyInferredToLogicalWorkPreservesExistingTitleUnlessOverwriteEnabled(t *testing.T) {
	setupTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.DB().Exec(`
		INSERT INTO "Library" ("id", "name", "type", "rootPath", "enabled", "scanEnabled", "createdAt", "updatedAt")
		VALUES ('library', 'Library', 'comic', '/library', 1, 1, ?, ?)
	`, now, now); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertDetectedLogicalWorks([]store.LogicalWorkSeed{{
		LibraryID:   "library",
		RootPath:    "日漫/作品",
		ContentType: "comic",
		Title:       "原始标题",
	}}); err != nil {
		t.Fatal(err)
	}
	workID := stableWorkID("library", "日漫/作品")
	applied, err := applyInferredToLogicalWork(Work{
		ID:       workID,
		Title:    "原始标题",
		RootPath: "日漫/作品",
	}, &InferredTitleStructure{
		Title:      "AI 标题",
		Author:     "作者",
		Confidence: "high",
	}, false, false)
	if err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	updated, err := store.GetLogicalWork(workID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "原始标题" || updated.Author != "作者" {
		t.Fatalf("updated logical work = %#v", updated)
	}
}

func scanRulesFixture(t *testing.T, rules *config.ScanRulesConfig) string {
	t.Helper()
	t.Setenv("DATA_DIR", t.TempDir())
	t.Setenv("COMICS_DIR", t.TempDir())
	t.Setenv("NOVELS_DIR", t.TempDir())
	if err := config.SaveSiteConfig(&config.SiteConfig{ScanRules: rules}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = config.SaveSiteConfig(&config.SiteConfig{})
		ResetScannerDirectorySnapshot()
	})
	return newRefreshLibrary(t)
}

func TestScanRulesScannerQueuesOnlyInsertsAcrossBusyRuns(t *testing.T) {
	rules := &config.ScanRulesConfig{Enabled: true, ApplyOn: "newOnly", DirectoryOrganize: &config.DirectoryOrganizeRule{Enabled: true}}
	root := scanRulesFixture(t, rules)
	// Reserve the manual slot while all three real scanner entry points finish.
	// Inspect the queued jobs synchronously; no worker touches the filesystem.
	if !scanRuleJobs.claim(nil) {
		t.Fatal("unexpected running task")
	}
	t.Cleanup(func() {
		for scanRuleJobs.release() != nil {
		}
	})
	write := func(name string, pages ...string) {
		t.Helper()
		createTestZip(t, filepath.Join(root, name), pages)
	}
	write("one.cbz", "1.jpg")
	if n, _, err := SyncLibraryByID("updates"); err != nil || n != 1 {
		t.Fatalf("library sync: %d %v", n, err)
	}
	write("one.cbz", "1.jpg", "2.jpg")
	write("two.cbz", "1.jpg")
	if got := ForceSyncComicsToDatabase(); got.Failed || got.Added != 1 {
		t.Fatalf("forced sync: %+v", got)
	}
	write("two.cbz", "1.jpg", "2.jpg")
	write("three.cbz", "1.jpg")
	ResetScannerDirectorySnapshot()
	noteDirectoryEvent(filepath.Join(root, "three.cbz"))
	SyncComicsToDatabase()
	if _, err := RunScanRules(ScanRuleRunOptions{Manual: true}); err != ErrScanRulesBusy {
		t.Fatalf("busy manual request: %v", err)
	}
	for _, name := range []string{"one.cbz", "two.cbz", "three.cbz"} {
		job := scanRuleJobs.release()
		want := store.PathToID("updates", name)
		if job == nil || !slices.Equal(job.ComicIDs, []string{want}) {
			t.Fatalf("queued %s: %+v", name, job)
		}
	}
	if extra := scanRuleJobs.release(); extra != nil {
		t.Fatalf("extra job: %+v", extra)
	}
	latest := LatestScanRuleAdditions()
	if latest.Added != 1 || latest.ids[0] != store.PathToID("updates", "three.cbz") {
		t.Fatalf("latest additions: %+v", latest)
	}
	if n, _, err := SyncLibraryByID("updates"); err != nil || n != 0 {
		t.Fatalf("unchanged scan: %d %v", n, err)
	}
	if _, err := RunScanRules(ScanRuleRunOptions{Manual: true, DryRun: true, ScanBatchID: latest.BatchID}); err != ErrScanBatchStale {
		t.Fatalf("stale manual batch: %v", err)
	}
	got, err := RunScanRules(ScanRuleRunOptions{Manual: true, DryRun: true})
	if err != nil || got.PhysicalTotal != 0 || got.Notice == "" {
		t.Fatalf("empty scan must not select recent rows: %+v, %v", got, err)
	}
}

func TestScanRulesManualLargeBatchAndLibraryBoundaries(t *testing.T) {
	rules := &config.ScanRulesConfig{Enabled: true, ApplyOn: "manual", AIInfer: &config.AIInferRule{Enabled: true}}
	scanRulesFixture(t, rules)
	if err := store.CreateLibrary(&model.Library{ID: "other", Name: "Other", Type: "comic", RootPath: t.TempDir(), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		ID       string
		Filename string
		Title    string
		FileSize int64
	}
	libraries := make(map[string]string)
	var ids []string
	for i := 0; i < 1003; i++ {
		id := fmt.Sprintf("book-%04d", i)
		ids = append(ids, id)
		libraries[id] = "updates"
		rows = append(rows, struct {
			ID       string
			Filename string
			Title    string
			FileSize int64
		}{id, "Series/" + id + ".cbz", id, 1})
	}
	if err := store.BulkCreateComicsWithSource(rows, nil, libraries); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO Comic(id,filename,relativePath,title,libraryId) VALUES
		('old','old.cbz','old.cbz','old','updates'), ('elsewhere','other.cbz','other.cbz','elsewhere','other'),
		('c115_wrong','remote.cbz','remote.cbz','remote','updates'),
		('bad-path','ym115://remote/a.cbz','a.cbz','bad','updates'),
		('bad-relative','b.cbz','ym115://remote/b.cbz','bad','updates')`); err != nil {
		t.Fatal(err)
	}
	RunScanRulesForNewlyAdded(ids)
	if IsScanRulesRunning() {
		t.Fatal("manual-only triggered automatically")
	}
	got, err := RunScanRules(ScanRuleRunOptions{Manual: true, DryRun: true})
	if err != nil || got.PhysicalTotal != len(ids) || got.Inferred != 0 {
		t.Fatalf("manual last batch was truncated or expanded: %+v %v", got, err)
	}
	all, err := automaticScanRuleIDs(ids[:1], "all")
	if err != nil {
		t.Fatal(err)
	}
	targets := filterScanRuleTargets(all, nil)
	if len(targets) != len(ids)+1 || !slices.Contains(targets, "old") || slices.Contains(targets, "elsewhere") {
		t.Fatalf("all-mode automatic scope: %d targets", len(targets))
	}
	if ids, err := automaticScanRuleIDs(nil, "all"); err != nil || len(ids) != 0 {
		t.Fatalf("empty all-mode scan: %v %v", ids, err)
	}
	if ids, err := ScanRuleRestoreTargets([]string{"c115_wrong", "bad-path", "bad-relative"}); err != nil || len(ids) != 0 {
		t.Fatalf("remote rows in restore: %v %v", ids, err)
	}
	allRules := *rules
	allRules.ApplyOn = "all"
	explicit, err := RunScanRules(ScanRuleRunOptions{Manual: true, DryRun: true, ComicIDs: []string{}, OverrideRules: &allRules})
	if err != nil || explicit.PhysicalTotal != 0 {
		t.Fatalf("explicit empty selection widened: %+v %v", explicit, err)
	}
}

func TestScanRulesPreviewIsReadOnlyAndUsesUnsavedForm(t *testing.T) {
	root := scanRulesFixture(t, nil)
	createTestZip(t, filepath.Join(root, "Selected.cbz"), []string{"1.jpg"})
	if _, err := store.DB().Exec(`INSERT INTO Comic(id,filename,relativePath,title,libraryId) VALUES
		('book','Selected.cbz','Selected.cbz','Selected','updates'),
		('other','Other.cbz','Other.cbz','Old {NN}','updates')`); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "links")
	rules := &config.ScanRulesConfig{
		Enabled: true, ApplyOn: "all", AIInfer: &config.AIInferRule{Enabled: true},
		DirectoryOrganize: &config.DirectoryOrganizeRule{Enabled: true, HardlinkTargetDir: target},
		Filters:           &config.ScanRuleFilters{IncludePathRegex: "^Selected", IncludeExt: []string{".CBZ"}},
	}
	opts := ScanRuleRunOptions{Manual: true, DryRun: true, OverrideRules: rules}
	res, err := RunScanRules(opts)
	if err != nil || res.PhysicalTotal != 1 || res.AICandidates != 1 || res.Inferred != 0 || res.Failed != 0 ||
		len(res.Plans) != 1 || res.Plans[0].Mode != "hardlink" || res.Plans[0].ComicID != "book" {
		t.Fatalf("offline preview: %+v %v", res, err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("preview created target directory: %v", err)
	}
	if rules.DirectoryOrganize.Mode != "" || rules.AIInfer.MinConfidence != "" || config.GetSiteConfig().ScanRules != nil {
		t.Fatal("preview modified the form or site config")
	}
	var count int
	if err := store.DB().QueryRow(`SELECT count(*) FROM LogicalWork`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("preview persisted works: %d %v", count, err)
	}
	rules.Filters.ExcludePathRegex = "["
	if _, err := RunScanRules(opts); err == nil {
		t.Fatal("invalid filter broadened the selection")
	}
	rules.Filters.ExcludePathRegex = ""
	rules.DirectoryOrganize.HardlinkTargetDir = root
	res, err = RunScanRules(opts)
	if err != nil || res.Failed != 1 || len(res.Errors) == 0 {
		t.Fatalf("unsafe target not visible: %+v %v", res, err)
	}
	if n, err := store.CountScanRuleOpLogs(); err != nil || n != 0 {
		t.Fatalf("preview wrote logs: %d %v", n, err)
	}
	rules.DirectoryOrganize.HardlinkTargetDir = "ym115://drive"
	if _, err := RunScanRules(opts); err != ErrDrive115ReadOnly {
		t.Fatalf("remote directory not rejected: %v", err)
	}
	rules.AIInfer.Enabled = false
	rules.DirectoryOrganize.HardlinkTargetDir = target
	opts.DryRun = false
	res, err = RunScanRules(opts)
	if err != nil || res.DirectoryOrganized != 1 {
		t.Fatalf("explicit hardlink run: %+v %v", res, err)
	}
	var title string
	if err := store.DB().QueryRow(`SELECT title FROM Comic WHERE id='other'`).Scan(&title); err != nil || title != "Old {NN}" {
		t.Fatalf("unselected title changed: %q %v", title, err)
	}
	if _, err := os.Stat(filepath.Join(root, "Selected.cbz")); err != nil {
		t.Fatalf("original moved: %v", err)
	}
}

func TestScanRuleAIRespectsLocksAndManualProvenance(t *testing.T) {
	scanRulesFixture(t, nil)
	work := Work{ID: stableWorkID("updates", "Series"), LibraryID: "updates", RootPath: "Series", Title: "Series"}
	if err := store.UpsertDetectedLogicalWorks([]store.LogicalWorkSeed{{LibraryID: work.LibraryID, RootPath: work.RootPath, Title: work.Title}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		locked bool
		source string
	}{{true, ""}, {false, "manual"}, {false, "external"}} {
		if _, err := store.DB().Exec(`UPDATE LogicalWork SET metadataLocked=?, metadataSource=? WHERE id=?`, tc.locked, tc.source, work.ID); err != nil {
			t.Fatal(err)
		}
		applied, err := applyInferredToLogicalWork(work, &InferredTitleStructure{Title: "AI", Author: "AI", Version: "AI"}, true, false)
		if err != nil || applied {
			t.Fatalf("protected work changed: %+v %v %v", tc, applied, err)
		}
	}
	if meetsConfidence("unknown", "medium") || meetsConfidence("medium", "high") || !meetsConfidence("high", "medium") {
		t.Fatal("unexpected confidence threshold")
	}
}
