package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nowen-reader/nowen-reader/internal/model"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestNovelSearchLimitsAndLease(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	setupScannerTestDB(t)
	if err := store.RunMigrations(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fp := filepath.Join(root, "large.txt")
	const id = "search-large"
	t.Cleanup(func() { InvalidateContentFileCaches(id, fp) })
	var book strings.Builder
	for i := 1; i <= 201; i++ {
		fmt.Fprintf(&book, "第%d章\n江南\n", i)
	}
	if err := os.WriteFile(fp, []byte(book.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateLibrary(&model.Library{ID: "search", Name: "Search", RootPath: root, Type: "novel", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO "Comic" ("id", "filename", "title", "libraryId", "type") VALUES (?, 'large.txt', 'Book', 'search', 'novel')`, id); err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]int{0: 100, 999: 200} {
		got, err := SearchNovel(context.Background(), id, "江南", limit)
		if err != nil || !got.Truncated || got.ScannedChapters != 201 || len(got.Items) != want || got.Items[want-1].ChapterIndex != want-1 {
			t.Fatalf("limit=%d: result=%+v err=%v", limit, got, err)
		}
		readerPoolMu.Lock()
		refs := readerPool[fp].refs
		readerPoolMu.Unlock()
		if refs != 1 {
			t.Fatalf("expected only pool reference, got %d", refs)
		}
	}
}

func TestNovelSearchFailuresAndCancellation(t *testing.T) {
	terms := []string{"江南"}
	failure := errors.New("unreadable chapter")
	got, err := scanNovel(context.Background(), 3, nil, terms, 1, func(i int) (string, error) {
		if i == 1 {
			return "江南", nil
		}
		return "", failure
	})
	if err != nil || got.ScannedChapters != 3 || got.FailedChapters != 2 || got.Truncated || len(got.Items) != 1 || got.Items[0].ChapterIndex != 1 {
		t.Fatalf("partial failure: %+v %v", got, err)
	}
	if _, err := scanNovel(context.Background(), 2, nil, terms, 1, func(int) (string, error) {
		return "", failure
	}); err != ErrNovelExtraction {
		t.Fatalf("all chapters failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, err = scanNovel(ctx, 4, nil, terms, 1, func(int) (string, error) {
		calls++
		cancel()
		return "江南", nil
	})
	if err != context.Canceled || calls != 1 {
		t.Fatalf("cancel during extraction: calls=%d err=%v", calls, err)
	}
	if _, err := SearchNovel(ctx, "unused", "江南", 0); err != context.Canceled {
		t.Fatalf("pre-canceled: %v", err)
	}
}

func TestNovelSearchRuneSnippet(t *testing.T) {
	text := strings.Repeat("甲", 99) + "K江南" + strings.Repeat("乙", 298)
	result, err := scanNovel(context.Background(), 1, nil, []string{"江南"}, 1, func(int) (string, error) { return text, nil })
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("missing match: %+v %v", result, err)
	}
	got := result.Items[0]
	if got.PositionRatio != 0.25 || got.MatchCount != 1 || !utf8.ValidString(got.MatchText) || !strings.Contains(got.MatchText, "K江南") || utf8.RuneCountInString(got.MatchText) != 164 {
		t.Fatalf("snippet: %+v", got)
	}
}
