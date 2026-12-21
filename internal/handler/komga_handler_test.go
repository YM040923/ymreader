package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// komgaTestLibrary seeds one comic library with two volumes of one Work so the
// Series -> Book mapping has something real to resolve.
func komgaTestLibrary(t *testing.T) (libraryID string, comicIDs []string) {
	t.Helper()
	libraryDir := t.TempDir()
	library := &model.Library{
		ID: "komga-lib", Name: "Komga 测试库", Type: "comic",
		RootPath: libraryDir, Enabled: true, DefaultAccess: "private", ScanEnabled: true,
	}
	if err := store.CreateLibrary(library); err != nil {
		t.Fatalf("CreateLibrary failed: %v", err)
	}
	comics := []struct {
		id   string
		file string
	}{
		{"komga-comic-1", "久保同学/久保同学 - Vol. 001.cbz"},
		{"komga-comic-2", "久保同学/久保同学 - Vol. 002.cbz"},
	}
	for _, comic := range comics {
		archivePath := filepath.Join(libraryDir, filepath.FromSlash(comic.file))
		if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
			t.Fatalf("mkdir failed: %v", err)
		}
		if err := os.WriteFile(archivePath, createImageCBZ(t), 0o600); err != nil {
			t.Fatalf("write cbz failed: %v", err)
		}
		t.Cleanup(func() { service.InvalidateContentFileCaches(comic.id, archivePath) })
		createOPDSHandlerComic(t, comic.id, comic.file, "comic", library.ID)
		if _, err := store.DB().Exec(`UPDATE "Comic" SET "pageCount" = 1 WHERE "id" = ?`, comic.id); err != nil {
			t.Fatalf("set pageCount failed: %v", err)
		}
		comicIDs = append(comicIDs, comic.id)
	}
	return library.ID, comicIDs
}

func komgaRequest(t *testing.T, router *gin.Engine, method, path, user, secret string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, nil)
	request.SetBasicAuth(user, secret)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestKomgaAuthBasicAndAPIKey(t *testing.T) {
	router := setupTestRouter(t)
	user, token := createOPDSTestUserAndKey(t, "komga-auth-user", "komga-auth")

	if response := komgaRequest(t, router, http.MethodGet, "/api/v1/libraries", user.Username, token); response.Code != http.StatusOK {
		t.Fatalf("Basic API key login returned %d: %s", response.Code, response.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	request.Header.Set("X-API-Key", token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("X-API-Key login returned %d: %s", response.Code, response.Body.String())
	}

	anonymous := httptest.NewRecorder()
	router.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request returned %d, want 401", anonymous.Code)
	}
	if challenge := anonymous.Header().Get("WWW-Authenticate"); !strings.Contains(challenge, "Basic") {
		t.Fatalf("missing Basic challenge: %q", challenge)
	}
}

func TestKomgaMediaMatchesFileFormat(t *testing.T) {
	cases := []struct {
		format, mediaType, profile string
	}{
		{"CBZ", "application/zip", "DIVINA"},
		{"ZIP", "application/zip", "DIVINA"},
		{"CBR", "application/x-rar-compressed", "DIVINA"},
		{"RAR", "application/x-rar-compressed", "DIVINA"},
		{"PDF", "application/pdf", "PDF"},
		{"EPUB", "application/epub+zip", "EPUB"},
		{"7Z", "application/octet-stream", ""},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			book := komgaBookFromUnit(service.Work{ID: "work"}, service.WorkUnit{
				ID: "unit", Format: tc.format, PageCount: 1,
			}, "user")
			if book.Media.MediaType != tc.mediaType || book.Media.MediaProfile != tc.profile {
				t.Fatalf("media = (%q, %q), want (%q, %q)", book.Media.MediaType, book.Media.MediaProfile, tc.mediaType, tc.profile)
			}
		})
	}
}

func TestKomgaBooksExposeMediaTypeForEachFileFormat(t *testing.T) {
	router := setupTestRouter(t)
	createOPDSHandlerLibrary(t, "komga-formats", "comic", true)
	user, token := createOPDSTestUserAndKey(t, "komga-formats-user", "komga-formats")
	for _, comic := range []struct{ id, filename string }{
		{"format-cbz", "CBZ.cbz"},
		{"format-pdf", "PDF.pdf"},
		{"format-epub", "EPUB.epub"},
	} {
		createOPDSHandlerComic(t, comic.id, comic.filename, "comic", "komga-formats")
	}
	if err := store.SetUserLibraryAccess(user.ID, []store.LibraryAccessReq{{LibraryID: "komga-formats", CanView: true}}); err != nil {
		t.Fatal(err)
	}

	response := komgaRequest(t, router, http.MethodGet, "/api/v1/books?unpaged=true", user.Username, token)
	if response.Code != http.StatusOK {
		t.Fatalf("GET books returned %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Content []struct {
			ID    string `json:"id"`
			Media struct {
				Type    string `json:"mediaType"`
				Profile string `json:"mediaProfile"`
			} `json:"media"`
		} `json:"content"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"format-cbz":  {"application/zip", "DIVINA"},
		"format-pdf":  {"application/pdf", "PDF"},
		"format-epub": {"application/epub+zip", "EPUB"},
	}
	for _, book := range result.Content {
		expected, ok := want[book.ID]
		if !ok {
			continue
		}
		if book.Media.Type != expected[0] || book.Media.Profile != expected[1] {
			t.Errorf("%s media = (%q, %q), want (%q, %q)", book.ID, book.Media.Type, book.Media.Profile, expected[0], expected[1])
		}
		delete(want, book.ID)
	}
	if len(want) != 0 {
		t.Fatalf("Komga response omitted formats: %v", want)
	}
}

func TestKomgaSeriesUsesSpringPageWrapper(t *testing.T) {
	router := setupTestRouter(t)
	komgaTestLibrary(t)
	user, token := createOPDSTestUserAndKey(t, "komga-series-user", "komga-series")
	if _, err := store.DB().Exec(`
		INSERT INTO "UserLibraryAccess" ("userId", "libraryId", "canView", "canDownload", "canManage")
		VALUES (?, 'komga-lib', 1, 1, 0)
	`, user.ID); err != nil {
		t.Fatalf("grant library access failed: %v", err)
	}

	response := komgaRequest(t, router, http.MethodGet, "/api/v1/series?page=0&size=10&search=", user.Username, token)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/series returned %d: %s", response.Code, response.Body.String())
	}
	var page struct {
		Content       []map[string]any `json:"content"`
		TotalElements int              `json:"totalElements"`
		TotalPages    int              `json:"totalPages"`
		Number        int              `json:"number"`
		Size          int              `json:"size"`
		Last          bool             `json:"last"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode series page failed: %v", err)
	}
	if page.TotalElements != 1 || len(page.Content) != 1 {
		t.Fatalf("expected one series, got total=%d content=%d", page.TotalElements, len(page.Content))
	}
	series := page.Content[0]
	if series["name"] != "久保同学" {
		t.Fatalf("series name = %v, want 久保同学", series["name"])
	}
	if series["libraryId"] != "komga-lib" {
		t.Fatalf("series libraryId = %v", series["libraryId"])
	}
	metadata, ok := series["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("series metadata missing: %v", series)
	}
	if metadata["title"] != "久保同学" {
		t.Fatalf("metadata.title = %v", metadata["title"])
	}
	if _, ok := series["booksMetadata"]; !ok {
		t.Fatalf("series booksMetadata missing")
	}

	seriesID, _ := series["id"].(string)
	booksResponse := komgaRequest(t, router, http.MethodGet, "/api/v1/series/"+seriesID+"/books?unpaged=true", user.Username, token)
	if booksResponse.Code != http.StatusOK {
		t.Fatalf("GET series books returned %d: %s", booksResponse.Code, booksResponse.Body.String())
	}
	var books struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(booksResponse.Body.Bytes(), &books); err != nil {
		t.Fatalf("decode books failed: %v", err)
	}
	if len(books.Content) != 2 {
		t.Fatalf("expected two books, got %d", len(books.Content))
	}
	first := books.Content[0]
	for _, key := range []string{"id", "seriesId", "seriesTitle", "name", "number", "sizeBytes", "size", "media", "metadata"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("book missing %q: %v", key, first)
		}
	}
	media, _ := first["media"].(map[string]any)
	if media["status"] != "READY" {
		t.Fatalf("book media.status = %v, want READY", media["status"])
	}
	if media["mediaType"] != "application/zip" || media["mediaProfile"] != "DIVINA" {
		t.Fatalf("CBZ media = (%v, %v), want application/zip DIVINA", media["mediaType"], media["mediaProfile"])
	}
	if media["pagesCount"].(float64) != 1 {
		t.Fatalf("book media.pagesCount = %v, want 1", media["pagesCount"])
	}
}

func TestKomgaPagesAreOneBased(t *testing.T) {
	router := setupTestRouter(t)
	komgaTestLibrary(t)
	user, token := createOPDSTestUserAndKey(t, "komga-pages-user", "komga-pages")
	if _, err := store.DB().Exec(`
		INSERT INTO "UserLibraryAccess" ("userId", "libraryId", "canView", "canDownload", "canManage")
		VALUES (?, 'komga-lib', 1, 1, 0)
	`, user.ID); err != nil {
		t.Fatalf("grant library access failed: %v", err)
	}

	series := komgaRequest(t, router, http.MethodGet, "/api/v1/series?page=0&size=10", user.Username, token)
	var seriesPage struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(series.Body.Bytes(), &seriesPage); err != nil || len(seriesPage.Content) == 0 {
		t.Fatalf("decode series failed: %v", err)
	}
	seriesID, _ := seriesPage.Content[0]["id"].(string)
	bookPage := komgaRequest(t, router, http.MethodGet, "/api/v1/series/"+seriesID+"/books?unpaged=true", user.Username, token)
	var booksPayload struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(bookPage.Body.Bytes(), &booksPayload); err != nil || len(booksPayload.Content) == 0 {
		t.Fatalf("decode books failed: %v", err)
	}
	bookID, _ := booksPayload.Content[0]["id"].(string)

	pages := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+bookID+"/pages", user.Username, token)
	if pages.Code != http.StatusOK {
		t.Fatalf("GET pages returned %d: %s", pages.Code, pages.Body.String())
	}
	var list []map[string]any
	if err := json.Unmarshal(pages.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode pages failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected one page, got %d", len(list))
	}
	if list[0]["number"].(float64) != 1 {
		t.Fatalf("first page number = %v, want 1 (Komga is 1-based)", list[0]["number"])
	}
	if list[0]["mediaType"] != "image/png" {
		t.Fatalf("page mediaType = %v, want image/png", list[0]["mediaType"])
	}

	image := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+bookID+"/pages/1", user.Username, token)
	if image.Code != http.StatusOK {
		t.Fatalf("GET page image returned %d: %s", image.Code, image.Body.String())
	}
	if !strings.HasPrefix(image.Header().Get("Content-Type"), "image/") {
		t.Fatalf("page image Content-Type = %q", image.Header().Get("Content-Type"))
	}
	outOfRange := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+bookID+"/pages/2", user.Username, token)
	if outOfRange.Code != http.StatusNotFound {
		t.Fatalf("out-of-range page returned %d, want 404", outOfRange.Code)
	}
}

func TestKomgaReadProgressRoundTrip(t *testing.T) {
	router := setupTestRouter(t)
	_, comicIDs := komgaTestLibrary(t)
	user, token := createOPDSTestUserAndKey(t, "komga-progress-user", "komga-progress")
	if _, err := store.DB().Exec(`
		INSERT INTO "UserLibraryAccess" ("userId", "libraryId", "canView", "canDownload", "canManage")
		VALUES (?, 'komga-lib', 1, 1, 0)
	`, user.ID); err != nil {
		t.Fatalf("grant library access failed: %v", err)
	}

	_ = comicIDs
	series := komgaRequest(t, router, http.MethodGet, "/api/v1/series?page=0&size=10", user.Username, token)
	var seriesPage struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(series.Body.Bytes(), &seriesPage); err != nil || len(seriesPage.Content) == 0 {
		t.Fatalf("decode series failed: %v", err)
	}
	seriesID, _ := seriesPage.Content[0]["id"].(string)
	booksPayload := komgaRequest(t, router, http.MethodGet, "/api/v1/series/"+seriesID+"/books?unpaged=true", user.Username, token)
	var booksPage struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(booksPayload.Body.Bytes(), &booksPage); err != nil || len(booksPage.Content) == 0 {
		t.Fatalf("decode books failed: %v", err)
	}
	comicID, _ := booksPage.Content[0]["id"].(string)
	patch := httptest.NewRequest(http.MethodPatch, "/api/v1/books/"+comicID+"/read-progress", strings.NewReader(`{"page":1}`))
	patch.Header.Set("Content-Type", "application/json")
	patch.SetBasicAuth(user.Username, token)
	patchResponse := httptest.NewRecorder()
	router.ServeHTTP(patchResponse, patch)
	if patchResponse.Code != http.StatusNoContent {
		t.Fatalf("PATCH read-progress returned %d: %s", patchResponse.Code, patchResponse.Body.String())
	}

	get := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+comicID+"/read-progress", user.Username, token)
	if get.Code != http.StatusOK {
		t.Fatalf("GET read-progress returned %d: %s", get.Code, get.Body.String())
	}
	var progress map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &progress); err != nil {
		t.Fatalf("decode progress failed: %v", err)
	}
	if progress["page"].(float64) != 1 {
		t.Fatalf("progress page = %v, want 1", progress["page"])
	}
	if progress["completed"].(bool) != true {
		t.Fatalf("single-page book should be completed, got %v", progress["completed"])
	}

	cleared := komgaRequest(t, router, http.MethodDelete, "/api/v1/books/"+comicID+"/read-progress", user.Username, token)
	if cleared.Code != http.StatusNoContent {
		t.Fatalf("DELETE read-progress returned %d", cleared.Code)
	}
}

func komgaPackedLibrary(t *testing.T) (*gin.Engine, *model.User, string, string, []map[string]any) {
	t.Helper()
	router := setupTestRouter(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	libraryDir := t.TempDir()
	library := &model.Library{
		ID: "komga-packed-lib", Name: "打包漫画", Type: "comic",
		RootPath: libraryDir, Enabled: true, DefaultAccess: "private", ScanEnabled: true,
	}
	if err := store.CreateLibrary(library); err != nil {
		t.Fatalf("CreateLibrary failed: %v", err)
	}

	// One archive holding three chapter folders, like a Chinese webtoon release.
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, name := range []string{
		"第0001话/001.png", "第0001话/002.png",
		"第0002话/001.png", "第0002话/002.png", "第0002话/003.png",
		"第0003话/001.png",
	} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create entry failed: %v", err)
		}
		if _, err := entry.Write(komgaPNGBytes(t)); err != nil {
			t.Fatalf("write entry failed: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip failed: %v", err)
	}

	const filename = "大王饶命.cbz"
	archivePath := filepath.Join(libraryDir, filename)
	if err := os.WriteFile(archivePath, buffer.Bytes(), 0o600); err != nil {
		t.Fatalf("write archive failed: %v", err)
	}
	const comicID = "komga-packed-comic"
	t.Cleanup(func() { service.InvalidateContentFileCaches(comicID, archivePath) })
	createOPDSHandlerComic(t, comicID, filename, "comic", library.ID)
	if _, err := store.DB().Exec(`UPDATE "Comic" SET "pageCount" = 6 WHERE "id" = ?`, comicID); err != nil {
		t.Fatalf("set pageCount failed: %v", err)
	}

	if err := service.PersistDetectedWorksForLibraries([]string{library.ID}); err != nil {
		t.Fatal(err)
	}
	user, token := createOPDSTestUserAndKey(t, "komga-packed-user", "komga-packed")
	if _, err := store.DB().Exec(`
		INSERT INTO "UserLibraryAccess" ("userId", "libraryId", "canView", "canDownload", "canManage")
		VALUES (?, 'komga-packed-lib', 1, 1, 0)
	`, user.ID); err != nil {
		t.Fatalf("grant library access failed: %v", err)
	}

	series := komgaRequest(t, router, http.MethodGet, "/api/v1/series?page=0&size=10", user.Username, token)
	var seriesPage struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(series.Body.Bytes(), &seriesPage); err != nil || len(seriesPage.Content) != 1 {
		t.Fatalf("series decode failed: %v %s", err, series.Body.String())
	}
	seriesID, _ := seriesPage.Content[0]["id"].(string)

	books := komgaRequest(t, router, http.MethodGet, "/api/v1/series/"+seriesID+"/books?unpaged=true", user.Username, token)
	var booksPage struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(books.Body.Bytes(), &booksPage); err != nil {
		t.Fatalf("books decode failed: %v", err)
	}
	if len(booksPage.Content) != 3 {
		t.Fatalf("expected 3 chapters as books, got %d: %s", len(booksPage.Content), books.Body.String())
	}
	seen := make(map[string]struct{})
	for _, book := range booksPage.Content {
		id, _ := book["id"].(string)
		if id == "" {
			t.Fatalf("book missing id: %v", book)
		}
		if id == comicID {
			t.Fatalf("chapter book reused the physical comic id: %v", book)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate book id %q", id)
		}
		seen[id] = struct{}{}
	}

	return router, user, token, seriesID, booksPage.Content
}

func TestKomgaMultiChapterArchiveExposesDistinctBooks(t *testing.T) {
	router, user, token, seriesID, books := komgaPackedLibrary(t)
	const comicID = "komga-packed-comic"
	// Page lists must be scoped to the chapter, not the whole archive.
	firstID, _ := books[0]["id"].(string)
	thumb := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+firstID+"/pages/3/thumbnail", user.Username, token)
	if thumb.Code != http.StatusNotFound {
		t.Fatalf("chapter overflow thumbnail returned %d, want 404", thumb.Code)
	}
	firstPages := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+firstID+"/pages", user.Username, token)
	var firstList []map[string]any
	if err := json.Unmarshal(firstPages.Body.Bytes(), &firstList); err != nil {
		t.Fatalf("decode chapter pages failed: %v", err)
	}
	if len(firstList) != 2 {
		t.Fatalf("chapter 1 should expose 2 pages, got %d", len(firstList))
	}

	secondID, _ := books[1]["id"].(string)
	secondPages := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+secondID+"/pages", user.Username, token)
	var secondList []map[string]any
	if err := json.Unmarshal(secondPages.Body.Bytes(), &secondList); err != nil {
		t.Fatalf("decode chapter pages failed: %v", err)
	}
	if len(secondList) != 3 {
		t.Fatalf("chapter 2 should expose 3 pages, got %d", len(secondList))
	}

	// Chapter 2 page 1 must resolve to archive page 3, not page 1.
	image := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+secondID+"/pages/1", user.Username, token)
	if image.Code != http.StatusOK {
		t.Fatalf("chapter 2 first page returned %d: %s", image.Code, image.Body.String())
	}
	outOfRange := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+secondID+"/pages/4", user.Username, token)
	if outOfRange.Code != http.StatusNotFound {
		t.Fatalf("chapter overflow page returned %d, want 404", outOfRange.Code)
	}

	patch := func(body string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPatch, "/api/v1/books/"+secondID+"/read-progress", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetBasicAuth(user.Username, token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("PATCH %s: got %d, want %d: %s", body, w.Code, want, w.Body.String())
		}
	}
	checkPosition := func() {
		t.Helper()
		cursor, err := store.GetUserWorkProgress(user.ID, seriesID)
		if err != nil || cursor == nil || cursor.UnitID != secondID || cursor.ComicID != comicID || cursor.RelativePage != 1 || cursor.AbsolutePage != 3 {
			t.Fatalf("unexpected work position: %+v, %v", cursor, err)
		}
		get := komgaRequest(t, router, http.MethodGet, "/api/v1/books/"+secondID+"/read-progress", user.Username, token)
		var progress struct {
			Page      int  `json:"page"`
			Completed bool `json:"completed"`
		}
		if err := json.Unmarshal(get.Body.Bytes(), &progress); err != nil || get.Code != http.StatusOK || progress.Page != 2 || progress.Completed {
			t.Fatalf("wrong chapter progress: %d %s", get.Code, get.Body.String())
		}
		var page, sessions int
		if err := store.DB().QueryRow(`SELECT lastReadPage FROM UserComicState WHERE comicId=? AND userId=?`, comicID, user.ID).Scan(&page); err != nil || page != 3 {
			t.Fatalf("unexpected file position: %d, %v", page, err)
		}
		if err := store.DB().QueryRow(`SELECT count(*) FROM ReadingSession WHERE comicId=? AND userId=?`, comicID, user.ID).Scan(&sessions); err != nil || sessions != 0 {
			t.Fatalf("a position update created a reading session: %d, %v", sessions, err)
		}
	}
	patch(`{"page":2}`, http.StatusNoContent)
	checkPosition()
	patch(`{"page":4}`, http.StatusBadRequest)
	if _, err := store.DB().Exec(`CREATE TRIGGER reject_komga_file BEFORE UPDATE ON UserComicState BEGIN SELECT RAISE(ABORT,'simulated file failure'); END`); err != nil {
		t.Fatal(err)
	}
	patch(`{"page":3}`, http.StatusInternalServerError)
	checkPosition()
}

func TestKomgaChapterProgressAndRollback(t *testing.T) {
	router, user, token, seriesID, books := komgaPackedLibrary(t)
	const comicID = "komga-packed-comic"
	const done = `{"completed":true}`
	ids := []string{"", books[0]["id"].(string), books[1]["id"].(string), books[2]["id"].(string)}
	request := func(method string, chapter int, body string, want int) []byte {
		t.Helper()
		path := "/api/v1/books/" + ids[chapter] + "/read-progress"
		if chapter == 0 {
			path = "/api/v1/series/" + seriesID + "/read-progress"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetBasicAuth(user.Username, token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s: got %d, want %d: %s", method, path, body, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	check := func(chapter, page int, completed, dated bool) {
		t.Helper()
		data := request("GET", chapter, "", 200)
		var p struct {
			Page      int
			Completed bool
			ReadDate  *string
		}
		if err := json.Unmarshal(data, &p); err != nil || p.Page != page || p.Completed != completed || (p.ReadDate != nil) != dated {
			t.Fatalf("chapter %d progress: %s, %v", chapter, data, err)
		}
	}
	cursor := func(chapter, abs int, status string) {
		t.Helper()
		p, err := store.GetUserWorkProgress(user.ID, seriesID)
		if err != nil || p == nil || p.UnitID != ids[chapter] || p.AbsolutePage != abs {
			t.Fatalf("cursor: %+v, %v", p, err)
		}
		var page, global int
		var state string
		err = store.DB().QueryRow(`SELECT s.lastReadPage, c.lastReadPage, s.readingStatus FROM UserComicState s
			JOIN Comic c ON c.id=s.comicId WHERE s.userId=? AND s.comicId=?`, user.ID, comicID).Scan(&page, &global, &state)
		if err != nil || page != abs || global != abs || state != status {
			t.Fatalf("file: %d/%d %s, %v", page, global, state, err)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := store.DB().Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	check(1, 1, false, false)
	request("PATCH", 1, done, 204)
	cursor(1, 1, "reading")
	request("PATCH", 2, `{"page":2}`, 204)
	check(1, 2, true, true)
	check(2, 2, false, true)
	check(3, 1, false, false)
	exec(`CREATE TRIGGER reject_work BEFORE UPDATE ON UserWorkProgress BEGIN SELECT RAISE(ABORT,'work'); END`)
	request("PATCH", 3, done, 500)
	cursor(2, 3, "reading")
	check(3, 1, false, false)
	exec(`DROP TRIGGER reject_work`)
	request("PATCH", 3, done, 204)
	cursor(3, 5, "reading")
	check(1, 2, true, true)
	check(2, 2, false, true)
	check(3, 1, true, true)
	request("DELETE", 1, "", 204)
	check(1, 1, false, false)
	check(2, 2, false, true)
	cursor(3, 5, "reading")
	exec(`CREATE TRIGGER reject_clear BEFORE DELETE ON UserWorkProgress BEGIN SELECT RAISE(ABORT,'clear'); END`)
	request("DELETE", 3, "", 500)
	check(3, 1, true, true)
	cursor(3, 5, "reading")
	exec(`DROP TRIGGER reject_clear`)
	request("DELETE", 3, "", 204)
	check(1, 1, false, false)
	check(2, 2, false, true)
	check(3, 1, false, false)
	cursor(2, 3, "reading")
	batch := `{"books":[{"bookId":"` + ids[1] + `"},{"bookId":"` + ids[3] + `"}]}`
	request("POST", 0, strings.Replace(batch, ids[3], "unknown", 1), 400)
	check(1, 1, false, false)
	exec(`CREATE TRIGGER reject_last BEFORE UPDATE ON UserComicState WHEN NEW.lastReadPage=5 BEGIN SELECT RAISE(ABORT,'last'); END`)
	request("POST", 0, batch, 500)
	check(1, 1, false, false)
	cursor(2, 3, "reading")
	exec(`DROP TRIGGER reject_last`)
	request("POST", 0, batch, 204)
	check(1, 2, true, true)
	check(2, 2, false, true)
	check(3, 1, true, true)
	var sessions int
	if err := store.DB().QueryRow(`SELECT count(*) FROM ReadingSession WHERE userId=?`, user.ID).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("phantom sessions: %d, %v", sessions, err)
	}
	request("DELETE", 1, "", 204)
	result, err := store.RecordReadingActivityWithWork(store.ReadingActivityInput{
		UserID: user.ID, WorkID: seriesID, ComicID: comicID, UnitID: ids[1], UnitPageCount: 2,
		ClientSessionID: "web", Sequence: 1, TrackProgress: true,
	})
	if err != nil || !result.PositionAccepted {
		t.Fatalf("web position: %+v, %v", result, err)
	}
	check(1, 1, false, true)
	check(2, 2, false, true)
	check(3, 1, true, true)
	cursor(1, 0, "reading")
	request("PATCH", 2, done, 204)
	check(1, 1, false, true)
	check(2, 3, true, true)
	cursor(2, 4, "reading")
	if err := store.UpdateReadingProgress(comicID, 2, 6, user.ID); err != nil {
		t.Fatal(err)
	}
	check(2, 1, false, true)
	check(3, 1, true, true)
	if err := store.SetWorkReadingStatus(user.ID, []string{comicID}, "finished"); err != nil {
		t.Fatal(err)
	}
	check(1, 2, true, false)
	check(2, 3, true, false)
	check(3, 1, true, true)
	request("DELETE", 1, "", 204)
	check(1, 1, false, false)
	check(2, 3, true, true)
	check(3, 1, true, true)
	request("PATCH", 2, `{"page":2}`, 204)
	if err := store.ClearReadingProgress(comicID, user.ID); err != nil {
		t.Fatal(err)
	}
	check(1, 1, false, false)
	check(2, 1, false, false)
	check(3, 1, false, false)
	request("PATCH", 3, done, 204)
	check(1, 1, false, false)
	check(2, 1, false, false)
	request("DELETE", 3, "", 204)
	check(3, 1, false, false)
	if p, err := store.GetUserWorkProgress(user.ID, seriesID); err != nil || p != nil {
		t.Fatalf("expected no remaining cursor: %+v, %v", p, err)
	}
	request("PATCH", 1, done, 204)
	if err := store.UpdateReadingProgress(comicID, 3, 6, user.ID); err != nil {
		t.Fatal(err)
	}
	request("DELETE", 2, "", 204)
	cursor(1, 1, "reading")
	check(1, 2, true, true)
	check(2, 1, false, false)
}

func TestKomgaBasePathAndInferredCompletion(t *testing.T) {
	t.Setenv("BASE_PATH", "/reader/")
	u := service.WorkUnit{ID: "one", ComicID: "comic", ReadingStatus: "finished", PageCount: 5}
	w := service.Work{ID: "work", Units: []service.WorkUnit{u}}
	if komgaSeriesFromWork(w, "").URL != "/reader/api/v1/series/work" || komgaBookFromUnit(w, u, "").URL != "/reader/api/v1/books/comic" {
		t.Fatal("Komga URL missing base path")
	}
	if p := NewKomgaHandler().unitReadProgress(w, u, ""); p["page"] != 5 || p["completed"] != true || p["readDate"] != nil {
		t.Fatalf("inferred completion: %v", p)
	}
}

func TestKomgaTaxonomyEndpoints(t *testing.T) {
	router := setupTestRouter(t)
	komgaTestLibrary(t)
	user, token := createOPDSTestUserAndKey(t, "komga-taxonomy-user", "komga-taxonomy")
	if _, err := store.DB().Exec(`
		INSERT INTO "UserLibraryAccess" ("userId", "libraryId", "canView", "canDownload", "canManage")
		VALUES (?, 'komga-lib', 1, 1, 0)
	`, user.ID); err != nil {
		t.Fatalf("grant library access failed: %v", err)
	}
	if _, err := store.DB().Exec(`
		UPDATE "Comic" SET "genre" = '恋爱,校园', "author" = '雪森宁宁' WHERE "id" = 'komga-comic-1'
	`); err != nil {
		t.Fatalf("seed metadata failed: %v", err)
	}
	if _, err := store.DB().Exec(`
		UPDATE "Comic" SET "genre" = '恋爱', "author" = '雪森宁宁' WHERE "id" = 'komga-comic-2'
	`); err != nil {
		t.Fatalf("seed metadata failed: %v", err)
	}

	genres := komgaRequest(t, router, http.MethodGet, "/api/v1/genres", user.Username, token)
	if genres.Code != http.StatusOK {
		t.Fatalf("GET genres returned %d: %s", genres.Code, genres.Body.String())
	}
	var genreList []string
	if err := json.Unmarshal(genres.Body.Bytes(), &genreList); err != nil {
		t.Fatalf("decode genres failed: %v", err)
	}
	joined := strings.Join(genreList, ",")
	if !strings.Contains(joined, "恋爱") || !strings.Contains(joined, "校园") {
		t.Fatalf("genres = %v, want 恋爱 and 校园", genreList)
	}

	authors := komgaRequest(t, router, http.MethodGet, "/api/v1/authors", user.Username, token)
	if authors.Code != http.StatusOK {
		t.Fatalf("GET authors returned %d: %s", authors.Code, authors.Body.String())
	}
	var authorList []map[string]string
	if err := json.Unmarshal(authors.Body.Bytes(), &authorList); err != nil {
		t.Fatalf("decode authors failed: %v", err)
	}
	if len(authorList) == 0 || authorList[0]["name"] != "雪森宁宁" || authorList[0]["role"] != "writer" {
		t.Fatalf("authors = %v, want 雪森宁宁/writer", authorList)
	}

	collections := komgaRequest(t, router, http.MethodGet, "/api/v1/collections?unpaged=true", user.Username, token)
	if collections.Code != http.StatusOK {
		t.Fatalf("GET collections returned %d", collections.Code)
	}
}

// komgaPNGBytes is a tiny valid PNG used as a page inside test archives.
func komgaPNGBytes(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	page := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			page.Set(x, y, color.NRGBA{R: 200, G: 60, B: 60, A: 255})
		}
	}
	if err := png.Encode(&buffer, page); err != nil {
		t.Fatalf("encode png failed: %v", err)
	}
	return buffer.Bytes()
}
