package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

const (
	defaultWorkScrapeQueueCapacity = 64
	defaultWorkScrapeWorkers       = 2
	defaultWorkScrapeInterval      = 750 * time.Millisecond
)

type workScrapeJob struct {
	Work      Work
	SkipCover bool
}

type ManualWorkScrapeTask struct {
	ID                string `json:"id"`
	LibraryID         string `json:"libraryId"`
	Status            string `json:"status"`
	Total             int    `json:"total"`
	Current           int    `json:"current"`
	Success           int    `json:"success"`
	Failed            int    `json:"failed"`
	Skipped           int    `json:"skipped"`
	Partial           int    `json:"partial"`
	CurrentEntityType string `json:"currentEntityType,omitempty"`
	CurrentEntityID   string `json:"currentEntityId,omitempty"`
	CurrentTitle      string `json:"currentTitle,omitempty"`
	Error             string `json:"error,omitempty"`
	StartedAt         string `json:"startedAt"`
	FinishedAt        string `json:"finishedAt,omitempty"`
}

type manualWorkScrapeTaskOptions struct {
	Workers int
	Search  func(context.Context, Work) ([]ComicMetadata, error)
	Apply   func(context.Context, workScrapeJob, ComicMetadata) error
}

type manualWorkScrapeTaskState struct {
	snapshot ManualWorkScrapeTask
	cancel   context.CancelFunc
}

type manualWorkScrapeTaskManager struct {
	mu        sync.RWMutex
	tasks     map[string]*manualWorkScrapeTaskState
	workers   chan struct{}
	search    func(context.Context, Work) ([]ComicMetadata, error)
	apply     func(context.Context, workScrapeJob, ComicMetadata) error
	closed    atomic.Bool
	closeOnce sync.Once
}

var manualWorkScrapeTaskSequence atomic.Uint64

func newManualWorkScrapeTaskManager(opts manualWorkScrapeTaskOptions) *manualWorkScrapeTaskManager {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.Apply == nil {
		opts.Apply = func(ctx context.Context, job workScrapeJob, meta ComicMetadata) error {
			err := ApplyWorkMetadataContext(ctx, job.Work, job.SkipCover, meta)
			return WorkScrapeOutcome(job.Work.ID, job.SkipCover, err)
		}
	}
	return &manualWorkScrapeTaskManager{
		tasks:   make(map[string]*manualWorkScrapeTaskState),
		workers: make(chan struct{}, opts.Workers),
		search:  opts.Search,
		apply:   opts.Apply,
	}
}

func (m *manualWorkScrapeTaskManager) Start(libraryID string, works []Work, force bool) (ManualWorkScrapeTask, error) {
	if m == nil || m.closed.Load() {
		return ManualWorkScrapeTask{}, fmt.Errorf("work scrape task manager is closed")
	}
	libraryID = strings.TrimSpace(libraryID)
	if libraryID == "" {
		return ManualWorkScrapeTask{}, fmt.Errorf("library id is required")
	}
	if !tryBeginLibraryOperation(libraryID) {
		return ManualWorkScrapeTask{}, fmt.Errorf("library operation is already running")
	}
	now := time.Now().UTC()
	taskID := fmt.Sprintf("work-scrape-%d-%d", now.UnixNano(), manualWorkScrapeTaskSequence.Add(1))
	ctx, cancel := context.WithCancel(context.Background())
	task := ManualWorkScrapeTask{
		ID: taskID, LibraryID: libraryID, Status: "queued", Total: len(works),
		StartedAt: now.Format(time.RFC3339Nano),
	}
	m.mu.Lock()
	m.tasks[taskID] = &manualWorkScrapeTaskState{snapshot: task, cancel: cancel}
	m.mu.Unlock()
	go m.run(ctx, taskID, libraryID, append([]Work(nil), works...), force)
	return task, nil
}

func (m *manualWorkScrapeTaskManager) run(ctx context.Context, taskID, libraryID string, works []Work, force bool) {
	defer endLibraryOperation(libraryID)
	defer func() {
		if recovered := recover(); recovered != nil {
			m.finishTask(taskID, "failed", fmt.Sprintf("work scrape task panic: %v", recovered))
		}
	}()
	m.updateTask(taskID, func(task *ManualWorkScrapeTask) { task.Status = "running" })
	for _, work := range works {
		if ctx.Err() != nil {
			m.finishTask(taskID, "canceled", "")
			return
		}
		row := scrapeWorkSnapshot(work)
		if work.MetadataHostType == "work" {
			var err error
			row, err = store.GetLogicalWork(work.ID)
			if err != nil || row == nil {
				m.updateTask(taskID, func(task *ManualWorkScrapeTask) {
					task.Current++
					task.Failed++
					task.Error = "读取作品资料失败"
				})
				continue
			}
			work.Author, work.Year, work.Description = row.Author, row.Year, row.Description
			work.Title = firstNonEmpty(row.Title, work.Title)
		}
		if work.LibraryID != libraryID || work.MetadataHostType == "work" && row.LibraryID != libraryID || MetadataWorkProtected(row) || !force && !MetadataWorkMissing(row, false) {
			m.updateTask(taskID, func(task *ManualWorkScrapeTask) {
				task.Current++
				task.Skipped++
			})
			continue
		}
		m.updateTask(taskID, func(task *ManualWorkScrapeTask) {
			task.CurrentEntityType = "work"
			task.CurrentEntityID = work.ID
			task.CurrentTitle = work.Title
		})
		select {
		case m.workers <- struct{}{}:
		case <-ctx.Done():
			m.finishTask(taskID, "canceled", "")
			return
		}
		var report MetadataSearchReport
		var scrapeErr error
		if m.search != nil {
			report.Results, scrapeErr = m.search(ctx, work)
		} else {
			report, scrapeErr = SearchMetadataForTarget(ctx, workScrapeQuery(work), work.LibraryID, "zh", "comic", work.MetadataMatchTarget(), row, !CanApplyWorkCover(row, false), &work)
		}
		// Starting a library task (even with force) isn't a user selection.
		if scrapeErr == nil && ctx.Err() == nil {
			match, summary, matchErr := report.Resolve(ctx, work.MetadataMatchTarget(), nil)
			if matchErr != nil {
				scrapeErr = MetadataWithDetail(matchErr, MetadataWorkGaps(row, false))
			} else if ctx.Err() == nil {
				scrapeErr = m.apply(ctx, workScrapeJob{
					Work: work, SkipCover: !CanApplyWorkCover(row, false),
				}, match)
			}
			scrapeErr = MetadataWithDetail(scrapeErr, summary)
		}
		<-m.workers
		if ctx.Err() != nil {
			m.finishTask(taskID, "canceled", "")
			return
		}
		m.updateTask(taskID, func(task *ManualWorkScrapeTask) {
			task.Current++
			switch MetadataStatus(scrapeErr) {
			case "skipped":
				task.Skipped++
				task.Error = work.Title + "：" + scrapeErr.Error()
			case "warning":
				task.Partial++
				task.Error = scrapeErr.Error()
			case "failed":
				task.Failed++
				task.Error = scrapeErr.Error()
			default:
				task.Success++
			}
		})
	}
	m.finishTask(taskID, "completed", "")
}

func (m *manualWorkScrapeTaskManager) Get(taskID string) (ManualWorkScrapeTask, bool) {
	if m == nil {
		return ManualWorkScrapeTask{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	state, ok := m.tasks[taskID]
	if !ok {
		return ManualWorkScrapeTask{}, false
	}
	return state.snapshot, true
}

func (m *manualWorkScrapeTaskManager) Cancel(taskID string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	state, ok := m.tasks[taskID]
	if ok {
		state.cancel()
	}
	m.mu.RUnlock()
	return ok
}

func (m *manualWorkScrapeTaskManager) updateTask(taskID string, update func(*ManualWorkScrapeTask)) {
	m.mu.Lock()
	if state := m.tasks[taskID]; state != nil {
		update(&state.snapshot)
	}
	m.mu.Unlock()
}

func (m *manualWorkScrapeTaskManager) finishTask(taskID, status, message string) {
	m.updateTask(taskID, func(task *ManualWorkScrapeTask) {
		task.Status = status
		if message != "" {
			task.Error = message
		}
		task.CurrentEntityType = ""
		task.CurrentEntityID = ""
		task.CurrentTitle = ""
		task.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	})
}

func (m *manualWorkScrapeTaskManager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		m.closed.Store(true)
		m.mu.RLock()
		cancels := make([]context.CancelFunc, 0, len(m.tasks))
		for _, task := range m.tasks {
			cancels = append(cancels, task.cancel)
		}
		m.mu.RUnlock()
		for _, cancel := range cancels {
			cancel()
		}
	})
}

var defaultManualWorkScrapeTasks = newManualWorkScrapeTaskManager(manualWorkScrapeTaskOptions{
	Workers: defaultWorkScrapeWorkers,
})

func StartManualWorkScrapeTask(libraryID string, works []Work, force bool) (ManualWorkScrapeTask, error) {
	return defaultManualWorkScrapeTasks.Start(libraryID, works, force)
}

func GetManualWorkScrapeTask(taskID string) (ManualWorkScrapeTask, bool) {
	return defaultManualWorkScrapeTasks.Get(taskID)
}

func CancelManualWorkScrapeTask(taskID string) bool {
	return defaultManualWorkScrapeTasks.Cancel(taskID)
}

type workScrapeQueueOptions struct {
	Capacity int
	Workers  int
	Interval time.Duration
	Enabled  func() bool
	Scrape   func(workScrapeJob) error
	State    func(workScrapeJob, string, error)
	Record   func(workScrapeJob, error)
}

type workScrapeQueue struct {
	jobs      chan workScrapeJob
	enabled   func() bool
	scrape    func(workScrapeJob) error
	state     func(workScrapeJob, string, error)
	record    func(workScrapeJob, error)
	interval  time.Duration
	pendingMu sync.Mutex
	pending   map[string]struct{}
	closeOnce sync.Once
	workers   sync.WaitGroup
}

func newWorkScrapeQueue(opts workScrapeQueueOptions) *workScrapeQueue {
	if opts.Capacity < 1 {
		opts.Capacity = 1
	}
	if opts.Workers < 0 {
		opts.Workers = 0
	}
	if opts.Enabled == nil {
		opts.Enabled = func() bool { return true }
	}
	if opts.Scrape == nil {
		opts.Scrape = func(workScrapeJob) error { return nil }
	}
	if opts.State == nil {
		opts.State = func(workScrapeJob, string, error) {}
	}
	if opts.Record == nil {
		opts.Record = func(workScrapeJob, error) {}
	}
	queue := &workScrapeQueue{
		jobs:     make(chan workScrapeJob, opts.Capacity),
		enabled:  opts.Enabled,
		scrape:   opts.Scrape,
		state:    opts.State,
		record:   opts.Record,
		interval: opts.Interval,
		pending:  make(map[string]struct{}),
	}
	for index := 0; index < opts.Workers; index++ {
		queue.workers.Add(1)
		go queue.worker()
	}
	return queue
}

func (q *workScrapeQueue) Enqueue(job workScrapeJob) bool {
	if q == nil || strings.TrimSpace(job.Work.ID) == "" {
		return false
	}
	if !q.enabled() {
		q.state(job, "disabled", nil)
		return false
	}
	q.pendingMu.Lock()
	if _, exists := q.pending[job.Work.ID]; exists {
		q.pendingMu.Unlock()
		return false
	}
	q.pending[job.Work.ID] = struct{}{}
	q.pendingMu.Unlock()

	select {
	case q.jobs <- job:
		q.state(job, "queued", nil)
		return true
	default:
		q.finish(job.Work.ID)
		q.state(job, "deferred", errors.New("automatic work scrape queue is full"))
		log.Printf("[auto-work-scrape] queue full; skipped work %s", job.Work.ID)
		return false
	}
}

func (q *workScrapeQueue) worker() {
	defer q.workers.Done()
	var limiter <-chan time.Time
	var ticker *time.Ticker
	if q.interval > 0 {
		ticker = time.NewTicker(q.interval)
		defer ticker.Stop()
		limiter = ticker.C
	}
	for job := range q.jobs {
		if limiter != nil {
			<-limiter
		}
		if !q.enabled() {
			q.state(job, "disabled", nil)
			q.finish(job.Work.ID)
			continue
		}
		q.state(job, "running", nil)
		err := q.safeScrape(job)
		q.state(job, MetadataStatus(err), err)
		q.record(job, err)
		q.finish(job.Work.ID)
	}
}

func (q *workScrapeQueue) safeScrape(job workScrapeJob) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("automatic work scrape panic: %v", recovered)
		}
	}()
	return q.scrape(job)
}

func (q *workScrapeQueue) finish(workID string) {
	q.pendingMu.Lock()
	delete(q.pending, workID)
	q.pendingMu.Unlock()
}

func (q *workScrapeQueue) Close() {
	if q == nil {
		return
	}
	q.closeOnce.Do(func() {
		close(q.jobs)
		q.workers.Wait()
	})
}

var defaultAutomaticWorkScrapeQueue = newWorkScrapeQueue(workScrapeQueueOptions{
	Capacity: defaultWorkScrapeQueueCapacity,
	Workers:  defaultWorkScrapeWorkers,
	Interval: defaultWorkScrapeInterval,
	Enabled:  config.IsScraperEnabled,
	Scrape:   scrapeWorkAutomatically,
	State:    recordAutomaticWorkScrapeState,
	Record:   recordAutomaticWorkScrapeOutcome,
})

func ScheduleAutomaticWorkScrape(libraryIDs, changedComicIDs []string) {
	scheduleAutomaticWorkScrape(
		libraryIDs,
		changedComicIDs,
		discoverAutomaticWorkScrapeJobs,
		defaultAutomaticWorkScrapeQueue.Enqueue,
		config.IsScraperEnabled,
		func(err error) { log.Printf("[auto-work-scrape] discovery failed: %v", err) },
	)
}

func scheduleAutomaticWorkScrape(
	libraryIDs, changedComicIDs []string,
	discover func([]string, []string) ([]workScrapeJob, error),
	enqueue func(workScrapeJob) bool,
	enabled func() bool,
	reportError func(error),
) {
	if enabled == nil || !enabled() || len(changedComicIDs) == 0 {
		return
	}
	libraries := append([]string(nil), libraryIDs...)
	changed := append([]string(nil), changedComicIDs...)
	go func() {
		jobs, err := discover(libraries, changed)
		if err != nil {
			if reportError != nil {
				reportError(err)
			}
			return
		}
		for _, job := range jobs {
			enqueue(job)
		}
	}()
}

func discoverAutomaticWorkScrapeJobs(libraryIDs, changedComicIDs []string) ([]workScrapeJob, error) {
	libraryIDs = uniqueNonEmptyStrings(libraryIDs)
	if err := store.MigrateComicSeriesToLogicalWorks(); err != nil {
		return nil, err
	}
	result, err := store.GetAllComics(store.ComicListOptions{
		ContentType:      "comic",
		SortBy:           "title",
		SortOrder:        "asc",
		Page:             0,
		PageSize:         0,
		LibraryIDs:       libraryIDs,
		FilterLibraryIDs: len(libraryIDs) > 0,
	})
	if err != nil {
		return nil, err
	}
	works, err := BuildLibraryWorks(result.Comics, WorkBuildOptions{})
	if err != nil {
		return nil, err
	}
	if err := PrepareLibraryScrapeWorks(works); err != nil {
		return nil, err
	}
	return selectAutomaticWorkScrapeJobs(works, changedComicIDs), nil
}

func selectAutomaticWorkScrapeJobs(works []Work, changedComicIDs []string) []workScrapeJob {
	changed := make(map[string]struct{}, len(changedComicIDs))
	for _, comicID := range changedComicIDs {
		if comicID = strings.TrimSpace(comicID); comicID != "" {
			changed[comicID] = struct{}{}
		}
	}
	jobs := make([]workScrapeJob, 0)
	for _, work := range works {
		if !workContainsChangedComic(work, changed) {
			continue
		}
		row := scrapeWorkSnapshot(work)
		// Legacy series can mark just a cover as manual. Never replace it.
		if work.MetadataHostType == "series" && work.CoverLocked && ManualMetadata(row.MetadataSource) {
			row.MetadataSource = ""
		}
		if !MetadataWorkMissing(row, false) {
			continue
		}
		jobs = append(jobs, workScrapeJob{Work: work, SkipCover: !CanApplyWorkCover(row, false)})
	}
	return jobs
}

func workContainsChangedComic(work Work, changed map[string]struct{}) bool {
	for _, comicID := range PhysicalComicIDs(work) {
		if _, ok := changed[comicID]; ok {
			return true
		}
	}
	return false
}

func workScrapeQuery(work Work) string {
	return strings.TrimSpace(work.Title)
}

func scrapeWorkAutomatically(job workScrapeJob) error {
	if job.Work.MetadataHostType == "work" {
		row, err := store.GetLogicalWork(job.Work.ID)
		if err != nil {
			return err
		}
		if row == nil || !MetadataWorkMissing(row, job.SkipCover) {
			return ErrMetadataProtected
		}
		job.Work.Author, job.Work.Year = row.Author, row.Year
		return ScrapeWorkMetadata(job.Work, job.SkipCover)
	}
	if ManualMetadata(job.Work.MetadataSource) {
		return ErrMetadataProtected
	}
	target := job.Work.MetadataMatchTarget()
	report, err := SearchMetadataForTarget(context.Background(), job.Work.Title, job.Work.LibraryID, "zh", "comic", target, nil, job.SkipCover, &job.Work)
	if err != nil {
		return err
	}
	match, _, err := report.Resolve(context.Background(), target, nil)
	if err != nil {
		return err
	}
	return applyAutomaticWorkMetadata(job, match)
}

// ScrapeWorkMetadata performs one explicit Work-level metadata scrape. It is
// intentionally separate from the automatic queue so callers can keep
// automatic scraping disabled while still offering manual actions.
func ScrapeWorkMetadata(work Work, skipCover bool) error {
	return ScrapeWorkMetadataContext(context.Background(), work, "", skipCover)
}

func ScrapeWorkMetadataContext(ctx context.Context, work Work, query string, skipCover bool) error {
	if strings.TrimSpace(work.ID) == "" {
		return fmt.Errorf("work id is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if work.MetadataHostType != "work" {
		work.MetadataHostType = "work"
		work.MetadataHostID = work.ID
	}
	row, err := store.GetLogicalWork(work.ID)
	if err != nil {
		return err
	}
	if row == nil || MetadataWorkProtected(row) || work.LibraryID != "" && work.LibraryID != row.LibraryID {
		return ErrMetadataProtected
	}
	work.Author, work.Year, work.LibraryID, work.Description = row.Author, row.Year, row.LibraryID, row.Description
	if row.Title != "" {
		work.Title = row.Title
	}
	if strings.TrimSpace(query) == "" || store.IsDrive115Library(work.LibraryID) {
		query = workScrapeQuery(work)
	}
	if strings.TrimSpace(query) == "" {
		return ErrNoTrustedMetadata
	}
	report, err := SearchMetadataForTarget(ctx, query, work.LibraryID, "zh", "comic", work.MetadataMatchTarget(), row, skipCover, &work)
	if err != nil {
		return MetadataWithDetail(err, MetadataWorkGaps(row, skipCover))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	match, summary, err := report.Resolve(ctx, work.MetadataMatchTarget(), nil)
	if err != nil {
		return MetadataWithDetail(MetadataWithDetail(err, MetadataWorkGaps(row, skipCover)), summary)
	}
	err = ApplyWorkMetadataContext(ctx, work, skipCover, match)
	return MetadataWithDetail(WorkScrapeOutcome(work.ID, skipCover, err), summary)
}

func ApplyWorkMetadataContext(ctx context.Context, work Work, skipCover bool, meta ComicMetadata) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if skipCover || work.CoverLocked {
		meta.CoverURL, meta.preparedCover, meta.coverFailed = "", nil, false
	}
	return retryWorkScrapeSQLite(ctx, func() error {
		changed, err := ApplyScrapedWork(ctx, work.ID, meta, MetadataTagNames(meta), false, false)
		if changed {
			InvalidateAllCaches()
			if err == nil && !skipCover && !work.CoverLocked && meta.CoverURL == "" {
				row, readErr := store.GetLogicalWork(work.ID)
				if readErr != nil {
					err = readErr
				} else if CanApplyWorkCover(row, false) {
					err = ErrNoOnlineCover
				}
			}
		}
		return MetadataOutcome(changed, err)
	})
}

func retryWorkScrapeSQLite(ctx context.Context, operation func() error) error {
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		err = operation()
		if err == nil || errors.Is(err, ErrMetadataPartial) || !store.IsSQLiteBusyError(err) {
			return err
		}
		delay := time.Duration(25*(1<<attempt)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return ctx.Err()
		}
	}
	return err
}

func applyAutomaticWorkMetadata(job workScrapeJob, meta ComicMetadata) error {
	if job.Work.MetadataHostType == "work" {
		work, err := store.GetLogicalWork(job.Work.MetadataHostID)
		if err != nil {
			return err
		}
		if work == nil {
			return fmt.Errorf("logical Work metadata host not found: %s", job.Work.MetadataHostID)
		}
		if meta.Title != "" || !job.SkipCover {
			return ApplyWorkMetadataContext(context.Background(), job.Work, job.SkipCover, meta)
		}
		// Legacy titleless, coverless patches only add missing fields/tags.
		// No search path uses such a patch without checking protection first.
		changed, err := writeWorkMetadataFields(work, meta, MetadataTagNames(meta), false, false)
		if err != nil {
			return err
		}
		if changed {
			InvalidateAllCaches()
		}
		return nil
	}
	if job.Work.MetadataHostType == "series" {
		detail, err := store.GetSeriesDetail(job.Work.MetadataHostID, "")
		if err != nil {
			return err
		}
		if detail == nil {
			return fmt.Errorf("series metadata host not found: %s", job.Work.MetadataHostID)
		}
		if detail.Series.MetadataLocked || ManualMetadata(detail.Series.MetadataSource) {
			return ErrMetadataProtected
		}
		update := store.SeriesMetadataUpdate{}
		changed := false
		if detail.Series.Author == "" && meta.Author != "" {
			update.Author = &meta.Author
			changed = true
		}
		if detail.Series.Publisher == "" && meta.Publisher != "" {
			update.Publisher = &meta.Publisher
			changed = true
		}
		if detail.Series.Description == "" && meta.Description != "" {
			update.Description = &meta.Description
			changed = true
		}
		if detail.Series.Language == "" && meta.Language != "" {
			update.Language = &meta.Language
			changed = true
		}
		if detail.Series.Genre == "" && meta.Genre != "" {
			update.Genre = &meta.Genre
			changed = true
		}
		if detail.Series.Year == nil && meta.Year != nil {
			update.Year = meta.Year
			changed = true
		}
		if detail.Series.ExternalRating == nil && meta.ExternalRating != nil {
			update.ExternalRating = meta.ExternalRating
			update.ExternalRatingMax = meta.ExternalRatingMax
			update.ExternalRatingSource = &meta.ExternalRatingSource
			updatedAt := time.Now().UTC()
			update.ExternalRatingUpdatedAt = &updatedAt
			changed = true
		}
		coverNeeded := !job.SkipCover && !job.Work.CoverLocked && detail.Series.CoverComicID == "" &&
			detail.Series.StoredCoverURL == "" && meta.CoverURL != ""
		if changed && detail.Series.MetadataSource != "manual" && meta.Source != "" {
			update.MetadataSource = &meta.Source
		}
		if changed {
			if err := store.UpdateSeriesMetadata(detail.Series.ID, update); err != nil {
				return err
			}
		}
		if names := MetadataTagNames(meta); len(names) > 0 {
			added, err := mergeAutomaticSeriesTags(detail.Series.ID, names)
			if err != nil {
				return MetadataOutcome(changed, err)
			}
			changed = changed || added
		}
		if coverNeeded {
			if err := applyAutomaticSeriesCover(detail.Series.ID, meta.CoverURL); err != nil {
				return MetadataOutcome(changed, err)
			}
			changed = true
		}
		if changed {
			InvalidateAllCaches()
		}
		return MetadataOutcome(changed, nil)
	}
	_, err := ApplyAutomaticComicMetadata(job.Work.MetadataHostID, meta, "zh", false, job.SkipCover || job.Work.CoverLocked)
	if err == nil {
		InvalidateAllCaches()
	}
	return err
}

func mergeAutomaticSeriesTags(seriesID string, incoming []string) (bool, error) {
	existing, err := store.GetSeriesTags(seriesID)
	if err != nil {
		return false, err
	}
	names := make([]string, 0, len(existing))
	for _, tag := range existing {
		names = append(names, tag.Name)
	}
	names = uniqueNonEmptyStrings(append(names, incoming...))
	if len(names) == len(existing) {
		return false, nil
	}
	err = store.SetSeriesTags(seriesID, names)
	return err == nil, err
}

func recordAutomaticWorkScrapeOutcome(job workScrapeJob, scrapeErr error) {
	status := MetadataStatus(scrapeErr)
	message := ""
	if scrapeErr != nil {
		message = scrapeErr.Error()
	}
	comicID := job.Work.RepresentativeComicID
	if comicID == "" {
		ids := PhysicalComicIDs(job.Work)
		if len(ids) > 0 {
			comicID = ids[0]
		}
	}
	if comicID == "" {
		return
	}
	_ = store.InsertSyncLog(comicID, "auto_work_scrape", "scanner", "", map[string]interface{}{
		"workId": job.Work.ID,
		"status": status,
		"error":  message,
	}, nil)
}

func recordAutomaticWorkScrapeState(job workScrapeJob, status string, stateErr error) {
	if job.Work.MetadataHostType != "work" || strings.TrimSpace(job.Work.MetadataHostID) == "" {
		return
	}
	message := ""
	if stateErr != nil {
		message = stateErr.Error()
	}
	var scrapedAt *time.Time
	if status == "success" {
		now := time.Now().UTC()
		scrapedAt = &now
	}
	if err := store.UpdateLogicalWorkScrapeState(job.Work.MetadataHostID, status, message, scrapedAt); err != nil {
		log.Printf("[auto-work-scrape] failed to persist Work %s state %s: %v", job.Work.MetadataHostID, status, err)
	}
}

func uniqueNonEmptyStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
