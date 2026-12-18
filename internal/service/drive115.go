package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// No background refresh: one explicit action may read at most this many directory pages.
const drivePageBudget = 40
const drivePageSize = 500

var errDriveUnbound = errors.New("请在书库管理中绑定创建此书库的 115 账号")
var errDriveListing = errors.New("115 目录数据不完整或已变化，已停止同步并保留原索引")

type driveProvider interface {
	Account() (drive115.Account, bool)
	List(context.Context, string, string, int, int) ([]drive115.Entry, int, error)
	Download(context.Context, string, string, string) (drive115.DownloadInfo, error)
}

type Drive115Progress struct {
	Running       bool     `json:"running"`
	Folders       int      `json:"folders"`
	Files         int      `json:"files"`
	Added         int      `json:"added"`
	Updated       int      `json:"updated"`
	Missing       int      `json:"missing"`
	Error         string   `json:"error,omitempty"`
	Complete      bool     `json:"complete"`
	Limited       bool     `json:"limited,omitempty"`
	ConflictCount int      `json:"conflictCount,omitempty"`
	Conflicts     []string `json:"conflicts,omitempty"`
	Preparing     bool     `json:"preparing"`
	Prepared      int      `json:"prepared"`
	PrepareTotal  int      `json:"prepareTotal"`
	ChapterCovers int      `json:"chapterCovers,omitempty"`
	Failed        int      `json:"failed"`
	Paused        bool     `json:"paused"`
}

type driveFolder struct {
	id, relative  string
	offset, total int
	images        []store.Drive115Object
	hasBook       bool
}

type driveWalk struct {
	src     store.Drive115Source
	queue   []driveFolder
	seen    map[string]bool
	books   []store.Drive115Book
	folders int
}

type driveJob struct {
	progress Drive115Progress
	walk     *driveWalk
	cancel   context.CancelFunc
	paused   time.Time
	queue    *drivePrepareQueue
}

type driveClient interface {
	driveProvider
	Start(context.Context, string) (string, string, error)
	Poll(context.Context, string, string) (string, error)
	Disconnect() error
}

type Drive115Service struct {
	Client   driveClient
	Cache    *drive115.Cache
	openBlob func(context.Context, drive115.FileSpec) (driveBlob, error)
	mu       sync.Mutex
	jobs     map[string]*driveJob
	zips     driveZipPool
	// Reading a new archive and publishing a manual scan both rebuild the same shelf.
	publish sync.Mutex
}

var driveInstance struct {
	sync.Mutex
	root    string
	service *Drive115Service
}

func Drive115() *Drive115Service {
	root := config.DataDir()
	driveInstance.Lock()
	defer driveInstance.Unlock()
	if driveInstance.service == nil || driveInstance.root != root {
		client := drive115.New(filepath.Join(root, "private"))
		driveInstance.root = root
		driveInstance.service = &Drive115Service{Client: client, jobs: make(map[string]*driveJob)}
	}
	return driveInstance.service
}

func (s *Drive115Service) Disconnect() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.progress.Running {
			return errors.New("请先中止正在进行的同步")
		}
	}
	clear(s.jobs)
	return s.Client.Disconnect()
}

func (s *Drive115Service) BeginRemoval(id string) (func(), bool) {
	s.mu.Lock()
	if j := s.jobs[id]; j != nil && j.progress.Running {
		s.mu.Unlock()
		return nil, false
	}
	delete(s.jobs, id)
	return s.mu.Unlock, true
}

func (s *Drive115Service) Progress(id string) Drive115Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[id]; j != nil {
		return j.progress
	}
	return Drive115Progress{}
}

func (s *Drive115Service) Stop(id string) Drive115Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[id]; j != nil {
		if j.progress.Running {
			j.cancel()
		} else if j.progress.Limited {
			delete(s.jobs, id)
			return Drive115Progress{}
		}
		return j.progress
	}
	return Drive115Progress{}
}

func (s *Drive115Service) Start(src store.Drive115Source) (Drive115Progress, error) {
	return s.startJob(src, false)
}

func (s *Drive115Service) Prepare(src store.Drive115Source) (Drive115Progress, error) {
	return s.startJob(src, true)
}

func (s *Drive115Service) startJob(src store.Drive115Source, prepareOnly bool) (Drive115Progress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.Client.Account()
	if !ok || account.ID != src.Account {
		return Drive115Progress{}, errDriveUnbound
	}
	if !src.Enabled || !store.IsDrive115Library(src.LibraryID) || src.Folder == "0" || src.Folder == "" {
		return Drive115Progress{}, errors.New("请先启用已选择文件夹的 115 书库")
	}
	for id, j := range s.jobs {
		if j.progress.Running {
			if id == src.LibraryID {
				return j.progress, nil
			}
			return Drive115Progress{}, errors.New("另一个 115 书库正在同步，请稍后再试")
		}
		if j.progress.Limited && time.Since(j.paused) > 30*time.Minute {
			delete(s.jobs, id)
		}
	}
	j := s.jobs[src.LibraryID]
	if prepareOnly && (src.NeedsSync || j != nil && j.progress.Limited) {
		return Drive115Progress{}, errors.New("请先完成网盘目录同步")
	}
	if s.Cache != nil && s.Cache.Paused() {
		return Drive115Progress{}, errDrivePaused
	}
	if !tryBeginLibraryOperation(src.LibraryID) {
		return Drive115Progress{}, errors.New("书库正在处理其他任务，请稍后再试")
	}
	// Publish Running under s.mu before another operation can reserve this library.
	defer endLibraryOperation(src.LibraryID)
	ctx, cancel := context.WithCancel(context.Background())
	if prepareOnly {
		p := Drive115Progress{Running: true, Complete: true, Preparing: true}
		if j != nil && j.progress.Complete {
			p.ConflictCount, p.Conflicts = j.progress.ConflictCount, j.progress.Conflicts
			p.Folders, p.Missing = j.progress.Folders, j.progress.Missing
		}
		j = &driveJob{progress: p, cancel: cancel}
		s.jobs[src.LibraryID] = j
		go func() {
			defer cancel()
			s.prepare(ctx, j, src)
		}()
	} else {
		if j == nil || !j.progress.Limited || j.walk.src != src {
			j = &driveJob{walk: &driveWalk{src: src, queue: []driveFolder{{id: src.Folder}}, seen: map[string]bool{src.Folder: true}}}
			s.jobs[src.LibraryID] = j
		}
		j.cancel = cancel
		j.progress.Running, j.progress.Limited = true, false
		go func() {
			defer cancel()
			s.sync(ctx, j)
		}()
	}
	return j.progress, nil
}

func (s *Drive115Service) sync(ctx context.Context, j *driveJob) {
	walk := j.walk
	progress := func() {
		s.mu.Lock()
		j.progress.Folders, j.progress.Files = walk.folders, len(walk.books)
		s.mu.Unlock()
	}
	scan, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	limited, err := walk.scan(scan, s.Client, drivePageBudget, progress)
	var changes store.Drive115Changes
	if err == nil && !limited {
		changes, err = s.publishBooks(scan, walk)
	}
	s.mu.Lock()
	if err != nil || limited {
		j.progress.Running = false
		if err != nil {
			j.progress.Error = err.Error()
			if scan.Err() != nil {
				j.progress.Error = "同步已中止或超时，未删除本地记录"
			}
			j.walk = nil
		} else {
			j.progress.Limited = true
			j.paused = time.Now()
		}
		s.mu.Unlock()
		return
	}
	j.progress.Complete, j.progress.Preparing = true, true
	j.progress.Added, j.progress.Updated, j.progress.Missing = changes.Added, changes.Updated, changes.Missing
	j.progress.ConflictCount, j.progress.Conflicts = changes.ConflictCount, changes.Conflicts
	src := walk.src
	j.walk = nil
	s.mu.Unlock()
	cancel()
	s.prepare(ctx, j, src)
}

func (s *Drive115Service) publishBooks(ctx context.Context, walk *driveWalk) (store.Drive115Changes, error) {
	s.publish.Lock()
	defer s.publish.Unlock()
	changes, err := store.ApplyDrive115Snapshot(ctx, walk.src, walk.books)
	if err != nil {
		var dbErr interface{ Code() int }
		reason := "本地索引写入失败"
		switch {
		case errors.Is(err, store.ErrDrive115InvalidEntry):
			reason = store.ErrDrive115InvalidEntry.Error()
		case errors.Is(err, sql.ErrNoRows):
			reason = "书库已停用、移除或绑定已变更"
		case store.IsSQLiteBusyError(err):
			reason = "本地数据库正忙，请稍后再试"
		case errors.As(err, &dbErr):
			reason = fmt.Sprintf("本地数据库写入失败（SQLite %d）", dbErr.Code())
		}
		return store.Drive115Changes{}, fmt.Errorf("未能保存 115 目录快照：%s，原书库未被替换", reason)
	}
	for _, id := range changes.Invalidated {
		archive.ClearThumbnailCache(id)
		InvalidateContentFileCaches(id, "")
	}
	if err := PersistDetectedWorksForLibraries([]string{walk.src.LibraryID}); err != nil {
		return changes, errors.New("文件清单已保存，作品归组未完成，请重新同步")
	}
	return changes, nil
}

func ValidDriveName(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." && len(name) <= 1024 && !strings.ContainsAny(name, `/\`) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func (w *driveWalk) scan(ctx context.Context, api driveProvider, budget int, progress func()) (bool, error) {
	for ; len(w.queue) != 0 && budget > 0; budget-- {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		dir := w.queue[0]
		entries, total, err := api.List(ctx, w.src.Account, dir.id, dir.offset, drivePageSize)
		if err != nil {
			return false, err
		}
		if total < dir.offset+len(entries) || dir.offset > 0 && total != dir.total || len(entries) == 0 && dir.offset < total || len(entries) > drivePageSize {
			return false, errDriveListing
		}
		for _, e := range entries {
			if e.Parent != dir.id || e.ID == "" || w.seen[e.ID] || !ValidDriveName(e.Name) || len(w.seen) >= 150000 {
				return false, errDriveListing
			}
			w.seen[e.ID] = true
			if strings.HasPrefix(e.Name, ".") || e.Name == "__MACOSX" {
				continue
			}
			rel := path.Join(dir.relative, e.Name)
			if len(rel) > 4096 || strings.Count(rel, "/") > 64 {
				return false, errDriveListing
			}
			if e.Folder {
				w.queue = append(w.queue, driveFolder{id: e.ID, relative: rel})
				continue
			}
			ext := strings.ToLower(path.Ext(rel))
			image := config.IsImageFile(e.Name)
			if !image && (!config.IsSupportedArchive(rel) || ext == ".azw3") {
				continue
			}
			if e.Size <= 0 || e.PickCode == "" {
				return false, errDriveListing
			}
			obj := store.Drive115Object{ID: e.ID, Name: rel, PickCode: e.PickCode, Size: e.Size, SHA1: e.SHA1, Updated: e.Updated}
			if image {
				obj.Name = e.Name
				dir.images = append(dir.images, obj)
			} else {
				dir.hasBook = true
				w.books = append(w.books, store.Drive115Book{Drive115Object: obj})
			}
		}
		dir.total, dir.offset = total, dir.offset+len(entries)
		if dir.offset < total {
			w.queue[0] = dir
		} else {
			if !dir.hasBook && len(dir.images) >= 2 {
				sort.SliceStable(dir.images, func(i, j int) bool { return archive.ImageNameLess(dir.images[i].Name, dir.images[j].Name) })
				folder := store.Drive115Object{ID: dir.id, Name: firstNonEmpty(dir.relative, w.src.FolderName) + "/"}
				for _, image := range dir.images {
					folder.Size += image.Size
				}
				w.books = append(w.books, store.Drive115Book{Drive115Object: folder, Images: dir.images})
			}
			w.folders++
			w.queue[0] = driveFolder{}
			w.queue = w.queue[1:]
		}
		progress()
	}
	return len(w.queue) > 0, ctx.Err()
}
