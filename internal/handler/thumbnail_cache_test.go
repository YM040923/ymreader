package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/archive"
	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func thumbnailFixture(t testing.TB) (*gin.Engine, *http.Request) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	if err := store.InitDB(filepath.Join(dir, "test.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.CloseDB() })
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	lib := &model.Library{ID: "thumb-lib", Name: "thumb-lib", Type: "comic", RootPath: dir, Enabled: true, DefaultAccess: "private"}
	if err := store.CreateLibrary(lib); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := store.DB().Exec(`INSERT INTO "Comic" ("id","filename","title","type","libraryId","relativePath","addedAt","updatedAt") VALUES ('thumb-id','book.cbz','Book','comic',?,'book.cbz',?,?)`, lib.ID, now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.cbz"), []byte("PK\x05\x06"+string(make([]byte, 18))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(config.GetThumbnailsDir(), 0755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 64<<10)
	copy(data, "RIFF0000WEBP")
	if err := os.WriteFile(filepath.Join(config.GetThumbnailsDir(), archive.ThumbnailCacheName("thumb-id")), data, 0600); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/api/comics/:id/thumbnail", NewImageHandler().GetThumbnail)
	req := httptest.NewRequest(http.MethodGet, "/api/comics/thumb-id/thumbnail", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.Len() != len(data) || w.Header().Get("ETag") == "" {
		t.Fatalf("warmup status=%d bytes=%d headers=%v", w.Code, w.Body.Len(), w.Header())
	}
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	return r, req
}

func TestThumbnailCacheOnlyDoesNotOpenArchive(t *testing.T) {
	r, req := thumbnailFixture(t)
	req.URL.RawQuery = "cached=1"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotModified || !strings.HasPrefix(w.Header().Get("Cache-Control"), "private") {
		t.Fatalf("cached hit: %d %v", w.Code, w.Header())
	}
	file, _, err := archive.ResolveThumbnail(archive.ThumbnailCacheName("thumb-id"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cached miss: %d %v", w.Code, w.Header())
	}
}

func TestThumbnailConditionalAfterAccess(t *testing.T) {
	r, req := thumbnailFixture(t)
	name := archive.ThumbnailCacheName("thumb-id")
	shard, _, err := archive.ResolveThumbnail(name)
	if err != nil {
		t.Fatal(err)
	}
	flat := filepath.Join(config.GetThumbnailsDir(), name)
	if err := os.Rename(shard, flat); err != nil {
		t.Fatal(err)
	}
	user, _ := createOPDSTestUserAndKey(t, "thumb-denied", "thumb-denied")
	private := gin.New()
	private.GET("/api/comics/:id/thumbnail", func(c *gin.Context) {
		c.Set("auth_user", &model.AuthUser{ID: user.ID, Username: user.Username, Role: user.Role})
		c.Set(contextKeyPrivateImageCache, true)
		NewImageHandler().GetThumbnail(c)
	})
	denied := httptest.NewRecorder()
	private.ServeHTTP(denied, req)
	if denied.Code != http.StatusForbidden || denied.Header().Get("ETag") != "" {
		t.Fatalf("denied status=%d headers=%v", denied.Code, denied.Header())
	}
	if _, err := os.Stat(flat); err != nil {
		t.Fatal("permission check migrated cover")
	}
	if err := store.SetUserLibraryAccess(user.ID, []store.LibraryAccessReq{{LibraryID: "thumb-lib", CanView: true}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(config.DataDir(), "book.cbz")); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	private.ServeHTTP(w, req)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != req.Header.Get("If-None-Match") || w.Header().Get("Vary") != "Authorization, Cookie" || w.Header().Get("Cache-Control") != "private, max-age=300, must-revalidate" {
		t.Fatalf("conditional status=%d headers=%v", w.Code, w.Header())
	}
	if err := archive.SaveThumbnail(name, []byte("\x89PNG\r\n\x1a\nchanged")); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("ETag") == req.Header.Get("If-None-Match") {
		t.Fatalf("changed status=%d headers=%v", w.Code, w.Header())
	}
}

func TestThumbnailStatsAndAdminCleanup(t *testing.T) {
	r, _ := thumbnailFixture(t)
	r.POST("/stats", NewThumbnailHandler().ManageThumbnails)
	r.POST("/clear", NewDataAdminHandler().ClearCache)
	name := archive.ThumbnailCacheName("thumb-id")
	for _, item := range []string{archive.ThumbnailCacheName("unknown"), archive.WorkCoverCacheName("thumb-id"), archive.SeriesCoverCacheName("thumb-id")} {
		if err := archive.SaveThumbnail(item, []byte("cached")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(config.GetThumbnailsDir(), name), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{store.BuildComicCoverURL("thumb-id"), store.BuildSeriesCoverURL("thumb-id"), store.BuildLogicalWorkCoverURL("thumb-id")} {
		if !strings.Contains(url, "?v=") {
			t.Fatalf("no cache version: %s", url)
		}
	}
	for _, tc := range []struct {
		path, field string
		body        gin.H
		want        float64
	}{
		{"/stats", "existing", gin.H{"action": "stats"}, 1},
		{"/clear", "deleted", gin.H{"target": "thumbnails", "orphanOnly": true}, 1},
		{"/clear", "deleted", gin.H{"target": "thumbnails"}, 2},
		{"/stats", "missing", gin.H{"action": "stats"}, 1},
	} {
		w := performRequest(r, http.MethodPost, tc.path, tc.body)
		var result gin.H
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result[tc.field] != tc.want {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}

func BenchmarkGetThumbnail304(b *testing.B) {
	r, req := thumbnailFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != req.Header.Get("If-None-Match") {
			b.Fatalf("status=%d bytes=%d headers=%v", w.Code, w.Body.Len(), w.Header())
		}
	}
}
