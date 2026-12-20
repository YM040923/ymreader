package service

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func recommendationWork(id string, volumes int) Work {
	w := Work{ID: id, LibraryID: "library", Title: id, CoverURL: "/cover/" + id}
	for n := 1; n <= volumes; n++ {
		w.Units = append(w.Units, WorkUnit{
			WorkID: id, ComicID: fmt.Sprintf("%s-file-%d", id, n), PageCount: 100,
		})
	}
	w.RepresentativeComicID = w.Units[0].ComicID
	return w
}

func TestWorkRecommendationsReplaceBatchBeforeLimit(t *testing.T) {
	// Five very large series must not consume the 30 recommendation slots.
	var works []Work
	for i := 0; i < 65; i++ {
		volumes := 1
		if i < 5 {
			volumes = 100
		}
		w := recommendationWork(fmt.Sprintf("work-%02d", i), volumes)
		if i < 5 {
			w.Author, w.Genre = "Favorite author", "Fantasy"
			w.IsFavorite = true
		}
		works = append(works, w)
	}
	works = append(works, works[0]) // duplicate catalog input must not get a second slot or vote
	opts := RecommendationOptions{WorkView: true, Limit: 30, Seed: 42}
	first := GetRecommendations(works, nil, opts)
	if len(first) != 30 || !reflect.DeepEqual(first, GetRecommendations(works, nil, opts)) {
		t.Fatalf("want 30 reproducible recommendations, got %d", len(first))
	}
	seen := map[string]bool{}
	for _, item := range first {
		if seen[item.WorkID] || item.ID != item.WorkID+"-file-1" || item.Type != "comic" {
			t.Fatalf("duplicate work or invalid representative: %+v", item)
		}
		seen[item.WorkID] = true
		opts.PreviousIDs = append(opts.PreviousIDs, item.WorkID)
	}
	// Even the same seed and a strong preference cannot repeat a prior work.
	second := GetRecommendations(works, nil, opts)
	if len(second) != 30 {
		t.Fatalf("refresh returned %d works", len(second))
	}
	for _, item := range second {
		if seen[item.WorkID] {
			t.Fatalf("repeated %s despite enough alternatives", item.WorkID)
		}
		seen[item.WorkID] = true
	}
}

func TestWorkRecommendationsBackfillAndColdShuffle(t *testing.T) {
	works := []Work{recommendationWork("a", 4), recommendationWork("b", 1), recommendationWork("c", 1)}
	for i := range works {
		works[i].ReadingStatus = "finished" // all scores are zero
	}
	novel := store.ComicListItem{ID: "n", ComicType: "novel", Filename: "story.epub", CoverURL: "/novel-cover"}
	opts := RecommendationOptions{WorkView: true, Limit: 3, Seed: 99, PreviousIDs: []string{"a-file-4", "b", "n", "b", "stale"}}
	got := GetRecommendations(works, []store.ComicListItem{novel}, opts)
	if len(got) != 3 || got[0].WorkID != "c" || got[1].ID == got[2].ID {
		t.Fatalf("expected one new work before two distinct backfills: %+v", got)
	}
	first := GetRecommendations(works, nil, RecommendationOptions{WorkView: true, Limit: 3, Seed: 99})
	opts.PreviousIDs = nil
	for _, item := range first {
		opts.PreviousIDs = append(opts.PreviousIDs, item.WorkID)
	}
	if next := GetRecommendations(works, nil, opts); len(next) != 3 || reflect.DeepEqual(first, next) {
		t.Fatalf("small cold shelf did not rotate: %+v", next)
	}
}

func TestWorkRecommendationsPersonalSignalsAndProgress(t *testing.T) {
	read := recommendationWork("history", 25)
	read.ReadingStatus, read.IsFavorite = "finished", true
	read.Author, read.Genre = "Writer", "Drama、Fantasy"
	read.Tags = []store.ComicTagInfo{{Name: "Mystery"}}
	match := recommendationWork("match", 2)
	match.Author, match.Genre = "writer", " fantasy "
	match.Tags = []store.ComicTagInfo{{Name: "mystery"}}
	match.Units[0].ReadingStatus = "finished"
	match.ContinuePage = 99 // finished one volume, not the work
	match.RepresentativeComicID = "removed-file"
	other := recommendationWork("other", 1)
	opts := RecommendationOptions{WorkView: true, Limit: 8, ExcludeRead: true}
	got := GetRecommendations([]Work{other, read, match}, nil, opts)
	if len(got) != 2 || got[0].WorkID != "match" || got[0].ID != "match-file-1" || got[0].Score <= got[1].Score {
		t.Fatalf("finished work should inform preferences without using a slot: %+v", got)
	}
	if !reflect.DeepEqual(got[0].Reasons, []string{"tag_match", "genre_match", "same_author"}) {
		t.Fatalf("unexpected reasons for partially read work: %v", got[0].Reasons)
	}
	read.Units = read.Units[:1]
	if fewer := GetRecommendations([]Work{other, read, match}, nil, opts); !reflect.DeepEqual(got, fewer) {
		t.Fatalf("volume count inflated the profile: %+v", fewer)
	}
}

func TestWorkRecommendationsQualityAndDiversity(t *testing.T) {
	a, b, c := recommendationWork("a", 1), recommendationWork("b", 1), recommendationWork("c", 1)
	a.Author, b.Author, c.Author = "One", "One", "Two"
	rating, scale := 9.0, 10.0
	a.ExternalRating, a.ExternalRatingMax = &rating, &scale
	b.ExternalRating, b.ExternalRatingMax = &rating, &scale
	got := GetRecommendations([]Work{c, b, a}, nil, RecommendationOptions{WorkView: true, Limit: 2})
	if len(got) != 2 || got[0].WorkID != "a" || got[1].WorkID != "c" || got[0].Score <= got[1].Score {
		t.Fatalf("expected quality lead and author diversity: %+v", got)
	}
}
