package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func BenchmarkWorkCatalog10000(b *testing.B) {
	r := setupTestRouter(b)
	if err := store.RunMigrations(); err != nil {
		b.Fatal(err)
	}
	cookie := registerAndLogin(b, r)
	createWorkTestLibrary(b, "bench", "Benchmark", "private")
	files := make([]workTestComic, 0, 10000)
	for i := 1; i <= 1000; i++ {
		for j := 1; j <= 10; j++ {
			title := fmt.Sprintf("第%03d话", j)
			files = append(files, workTestComic{ID: fmt.Sprintf("b-%d-%d", i, j), Path: fmt.Sprintf("作品%04d/%s.cbz", i, title), Title: title})
		}
	}
	createWorkTestComics(b, "bench", files)
	if err := service.PersistDetectedWorksForLibraries([]string{"bench"}); err != nil {
		b.Fatal(err)
	}
	resetWorkCatalogCache()
	b.Cleanup(resetWorkCatalogCache)
	get := func(b *testing.B, path string) []byte {
		response := performAuthedRequest(r, http.MethodGet, path, nil, cookie)
		if response.Code != http.StatusOK {
			b.Fatalf("GET %s: %d %s", path, response.Code, response.Body.String())
		}
		return response.Body.Bytes()
	}
	const first = "/api/works?page=1&pageSize=24"
	const deep = "/api/works?page=40&pageSize=24"
	var list struct {
		Works []service.Work `json:"works"`
		Total int            `json:"total"`
	}
	if err := json.Unmarshal(get(b, deep), &list); err != nil || list.Total != 1000 || len(list.Works) != 24 || list.Works[0].Title != "作品0937" || len(list.Works[0].Units) != 10 {
		b.Fatalf("unexpected deep page: %d works, %d items, err=%v", list.Total, len(list.Works), err)
	}
	for _, test := range []struct{ name, path string }{
		{"ColdFirst", first},
		{"ColdDeep", deep},
		{"ColdFiltered", deep + "&libraryId=bench&search=作品&readingStatus=unread&metaFilter=missing"},
		{"First", first},
		{"Deep", deep},
		{"Latest", first + "&sortBy=addedAt&sortOrder=desc"},
		{"Detail", "/api/works/" + list.Works[0].ID},
		{"Files", "/api/stats/files"},
		{"Counts", "/api/libraries/accessible"},
		{"ColdCounts", "/api/libraries/accessible"},
	} {
		b.Run(test.name, func(b *testing.B) {
			response := get(b, test.path)
			if test.name == "ColdFiltered" {
				if err := json.Unmarshal(response, &list); err != nil || list.Total != 1000 || len(list.Works) != 24 {
					b.Fatalf("filtered page: %d works, %d items, err=%v", list.Total, len(list.Works), err)
				}
				for i, work := range list.Works {
					if work.Title != fmt.Sprintf("作品%04d", 937+i) || len(work.Units) != 10 {
						b.Fatalf("unexpected work %d: %q, %d units", i, work.Title, len(work.Units))
					}
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if test.name == "ColdFirst" || test.name == "ColdDeep" || test.name == "ColdFiltered" {
					resetWorkCatalogCache()
				}
				if test.name == "ColdCounts" {
					b.StopTimer()
					if _, err := store.DB().Exec(`UPDATE LibraryCountRevision SET revision = revision + 1 WHERE libraryId = 'bench'`); err != nil {
						b.Fatal(err)
					}
					b.StartTimer()
				}
				get(b, test.path)
			}
		})
	}
}
