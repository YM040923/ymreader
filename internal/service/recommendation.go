package service

import (
	"log"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ScoredComic represents a recommended comic with scoring details.
type ScoredComic struct {
	ID       string               `json:"id"`
	Title    string               `json:"title"`
	Score    float64              `json:"score"`
	Reasons  []string             `json:"reasons"`
	AIReason string               `json:"aiReason,omitempty"` // AI 生成的自然语言推荐理由
	CoverURL string               `json:"coverUrl"`
	Author   string               `json:"author"`
	Genre    string               `json:"genre"`
	Filename string               `json:"filename"`
	Tags     []store.ComicTagInfo `json:"tags"`

	// Only view=work adds these fields. ID always identifies a physical file,
	// including for AI authorization; WorkID is the shelf/navigation identity.
	WorkID           string  `json:"workId,omitempty"`
	Type             string  `json:"type,omitempty"`
	CoverAspectRatio float64 `json:"coverAspectRatio,omitempty"`
}

type RecommendationOptions struct {
	WorkView    bool
	ContentType string
	Limit       int
	ExcludeRead bool
	Seed        int64
	PreviousIDs []string
}

// RecommendationRepresentative never uses a metadata host, cover override or
// stale cursor as a file ID. A projected edition may have hidden the old file.
func RecommendationRepresentative(work *Work) *WorkUnit {
	var first *WorkUnit
	for i := range work.Units {
		u := &work.Units[i]
		if u.ComicID == "" || u.WorkID != work.ID {
			continue
		}
		if u.ComicID == work.RepresentativeComicID {
			return u
		}
		if first == nil {
			first = u
		}
	}
	return first
}

// GetRecommendations takes only user-scoped inputs. In work view the catalog
// already owns grouping, manual membership, edition selection and progress;
// the only individual files eligible in that view are novels.
func GetRecommendations(works []Work, files []store.ComicListItem, opts RecommendationOptions) []ScoredComic {
	previous := make(map[string]bool, len(opts.PreviousIDs))
	for _, id := range opts.PreviousIDs {
		if id = strings.TrimSpace(id); id != "" {
			previous[id] = true
		}
	}
	candidates := make([]recommendationCandidate, 0, len(works)+len(files))
	if opts.WorkView && opts.ContentType != "novel" {
		seen := make(map[string]bool, len(works))
		for i := range works {
			w := &works[i]
			rep := RecommendationRepresentative(w)
			if w.ID == "" || rep == nil || seen[w.ID] {
				continue
			}
			seen[w.ID] = true
			c := recommendationCandidate{ScoredComic: ScoredComic{
				ID: rep.ComicID, WorkID: w.ID, Type: "comic", Filename: rep.RelativePath,
				Title: w.Title, Author: w.Author, Genre: w.Genre, Tags: w.Tags,
				CoverURL: w.CoverURL, CoverAspectRatio: w.CoverAspectRatio,
			}}
			c.previous = previous[w.ID]
			// ContinuePage is an absolute page in ONE archive, not a work offset.
			for j := range w.Units {
				u := &w.Units[j]
				c.previous = c.previous || previous[u.ComicID]
				if !c.previous && len(previous) > 0 {
					for k := range u.Editions {
						if previous[u.Editions[k].ComicID] {
							c.previous = true
							break
						}
					}
				}
				c.progress += recommendationProgress(u.ReadingStatus, u.LastReadPage, u.PageCount, u.LastReadAt)
			}
			c.progress /= float64(len(w.Units))
			c.setReading(w.ReadingStatus, w.LastReadAt, w.TotalReadTime, w.IsFavorite, w.Rating)
			c.setMetadata(w.LibraryID, w.Categories, w.ExternalRating, w.ExternalRatingMax)
			candidates = append(candidates, c)
		}
	}
	for i := range files {
		f := &files[i]
		kind := firstNonEmpty(f.ComicType, "comic")
		if f.ID == "" || (opts.WorkView && kind != "novel") ||
			(opts.ContentType == "comic" || opts.ContentType == "novel") && kind != opts.ContentType {
			continue
		}
		c := recommendationCandidate{ScoredComic: ScoredComic{
			ID: f.ID, Filename: f.Filename, Title: f.Title, Author: f.Author,
			Genre: f.Genre, Tags: f.Tags, CoverURL: f.CoverURL,
		}}
		if opts.WorkView {
			c.Type, c.CoverAspectRatio = kind, f.CoverAspectRatio
		}
		c.previous = previous[f.ID]
		c.progress = recommendationProgress(f.ReadingStatus, f.LastReadPage, f.PageCount, f.LastReadAt)
		c.setReading(f.ReadingStatus, f.LastReadAt, f.TotalReadTime, f.IsFavorite, f.Rating)
		c.setMetadata(f.LibraryID, f.Categories, f.ExternalRating, &f.ExternalRatingMax)
		candidates = append(candidates, c)
	}
	return rankRecommendations(candidates, opts)
}

// GetSimilarComics returns comics similar to a given comic.
func GetSimilarComics(comicID string, limit int, filterLibraryIDs bool, libraryIDs ...string) ([]ScoredComic, error) {
	target, err := store.GetComicByID(comicID)
	if err != nil || target == nil {
		return []ScoredComic{}, nil
	}

	allComics, err := store.GetAllComicsForRecommendation(filterLibraryIDs, libraryIDs...)
	if err != nil {
		return nil, err
	}

	targetTags := map[string]bool{}
	for _, t := range target.Tags {
		targetTags[t.Name] = true
	}
	targetGenres := map[string]bool{}
	for _, g := range strings.Split(target.Genre, ",") {
		g = strings.TrimSpace(g)
		if g != "" {
			targetGenres[g] = true
		}
	}
	targetCats := map[string]bool{}
	for _, c := range target.Categories {
		targetCats[c.Slug] = true
	}

	var scored []ScoredComic
	for _, comic := range allComics {
		if comic.ID == comicID {
			continue
		}

		var score float64
		var reasons []string

		// Tag overlap (Jaccard)
		comicTags := map[string]bool{}
		for _, t := range comic.Tags {
			comicTags[t.Name] = true
		}
		intersection := 0
		for t := range targetTags {
			if comicTags[t] {
				intersection++
			}
		}
		unionSize := len(targetTags)
		for t := range comicTags {
			if !targetTags[t] {
				unionSize++
			}
		}
		if unionSize > 0 {
			tagSim := float64(intersection) / float64(unionSize)
			score += tagSim * 40
			if tagSim > 0.3 {
				reasons = append(reasons, "similar_tags")
			}
		}

		// Genre overlap
		comicGenres := map[string]bool{}
		for _, g := range strings.Split(comic.Genre, ",") {
			g = strings.TrimSpace(g)
			if g != "" {
				comicGenres[g] = true
			}
		}
		genreIntersection := 0
		for g := range targetGenres {
			if comicGenres[g] {
				genreIntersection++
			}
		}
		genreUnion := len(targetGenres)
		for g := range comicGenres {
			if !targetGenres[g] {
				genreUnion++
			}
		}
		if genreUnion > 0 {
			genreSim := float64(genreIntersection) / float64(genreUnion)
			score += genreSim * 30
			if genreSim > 0.3 {
				reasons = append(reasons, "similar_genre")
			}
		}

		// Same author
		if comic.Author != "" && comic.Author == target.Author {
			score += 20
			reasons = append(reasons, "same_author")
		}

		// Same category
		for _, c := range comic.Categories {
			if targetCats[c.Slug] {
				score += 8
				reasons = append(reasons, "same_category")
				break
			}
		}

		if score > 0 {
			scored = append(scored, ScoredComic{
				ID:       comic.ID,
				Title:    comic.Title,
				Score:    score,
				Reasons:  reasons,
				CoverURL: store.BuildComicCoverURL(comic.ID),
				Author:   comic.Author,
				Genre:    comic.Genre,
				Filename: comic.Filename,
				Tags:     comic.Tags,
			})
		}
	}

	// 使用 sort.Slice 替代冒泡排序，O(n²) → O(n log n)
	sort.Slice(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	if limit > 0 && len(scored) > limit {
		scored = scored[:limit]
	}

	log.Printf("[SimilarComics] comicID=%s, allComics=%d, scored=%d",
		comicID, len(allComics), len(scored))

	// Fallback: when no similar comics found (e.g. target has no metadata),
	// return random comics from the same library scope.
	if len(scored) == 0 && len(allComics) > 1 {
		var fallback []ScoredComic
		for _, comic := range allComics {
			if comic.ID == comicID {
				continue
			}
			fallback = append(fallback, ScoredComic{
				ID:       comic.ID,
				Title:    comic.Title,
				Score:    0,
				Reasons:  []string{"recommended"},
				CoverURL: store.BuildComicCoverURL(comic.ID),
				Author:   comic.Author,
				Genre:    comic.Genre,
				Filename: comic.Filename,
				Tags:     comic.Tags,
			})
		}
		rand.Shuffle(len(fallback), func(i, j int) { fallback[i], fallback[j] = fallback[j], fallback[i] })
		if limit > 0 && len(fallback) > limit {
			fallback = fallback[:limit]
		}
		log.Printf("[SimilarComics] fallback: returning %d comics", len(fallback))
		return fallback, nil
	}
	return scored, nil
}

// ============================================================
// Internal
// ============================================================

type recommendationCandidate struct {
	ScoredComic
	library, author          string
	genres, tags, categories []string
	progress, engagement     float64
	rank                     float64
	previous                 bool
}

func recommendationProgress(status string, page, count int, at *string) float64 {
	if status == "finished" || (at != nil && count > 0 && page >= count-1) {
		return 1
	}
	if count <= 0 || page <= 0 {
		return 0
	}
	return min(1, float64(page)/float64(count))
}

func (c *recommendationCandidate) setReading(status string, at *string, seconds int, favorite bool, rating *int) {
	if status == "finished" {
		c.progress = 1
	}
	c.engagement = 3*c.progress + min(5, float64(seconds)/600)
	if favorite {
		c.engagement += 4
	}
	if at != nil {
		if last, err := time.Parse(time.RFC3339Nano, *at); err == nil {
			age := time.Since(last)
			if age < 7*24*time.Hour {
				c.engagement += 2
			}
			if age < 24*time.Hour {
				c.Score -= 10
			} else if age < 3*24*time.Hour {
				c.Score -= 5
			}
		}
	}
	if rating != nil {
		c.engagement += 2 * float64(*rating-3)
		if *rating >= 4 {
			c.Score += 4
			c.Reasons = append(c.Reasons, "highly_rated")
		} else if *rating <= 2 {
			c.Score -= 8
		}
	}
	// Long series contribute at most one bounded vote, not one per volume.
	c.engagement = max(0, min(10, c.engagement))
	if c.progress >= 0.9 {
		c.Score -= 8
	} else if c.progress == 0 && at == nil && seconds == 0 && status != "reading" {
		c.Score += 6
		c.Reasons = append(c.Reasons, "unread")
	}
}

func (c *recommendationCandidate) setMetadata(library string, categories []store.ComicCategoryInfo, rating, scale *float64) {
	c.library = library
	c.author = strings.ToLower(strings.TrimSpace(c.Author))
	c.genres = uniqueNonEmptyStrings(strings.FieldsFunc(strings.ToLower(c.Genre), func(r rune) bool {
		return strings.ContainsRune(",，、/;；|", r)
	}))
	for _, tag := range c.Tags {
		c.tags = append(c.tags, strings.ToLower(tag.Name))
	}
	c.tags = uniqueNonEmptyStrings(c.tags)
	for _, category := range categories {
		c.categories = append(c.categories, strings.ToLower(firstNonEmpty(category.Slug, category.Name)))
	}
	c.categories = uniqueNonEmptyStrings(c.categories)
	// Light cold-start signals. Unknown page counts and sparse metadata do not
	// disqualify a title. Never compare ratings on different scales directly.
	if c.author != "" {
		c.Score++
	}
	if len(c.tags)+len(c.genres)+len(c.categories) > 0 {
		c.Score += 2
	}
	if rating != nil && scale != nil && *scale > 0 && *rating >= 0 && *rating <= *scale {
		quality := *rating / *scale
		c.Score += 6 * quality
		if quality >= 0.8 && (len(c.Reasons) == 0 || c.Reasons[0] != "highly_rated") {
			c.Reasons = append(c.Reasons, "highly_rated")
		}
	}
}

type recommendationWeights map[string]float64

func (weights recommendationWeights) add(keys []string, vote float64) {
	for _, key := range keys {
		if key != "" {
			weights[key] += vote
		}
	}
}

func (c *recommendationCandidate) match(weights recommendationWeights, keys []string, reason string, ceiling float64) {
	var total float64
	for _, key := range keys {
		// A work is not evidence of a preference for itself.
		total += max(0, weights[key]-c.engagement)
	}
	if total > 0 {
		c.Score += ceiling * total / (total + 6)
		c.Reasons = append(c.Reasons, reason)
	}
}

func rankRecommendations(candidates []recommendationCandidate, opts RecommendationOptions) []ScoredComic {
	authors, genres := recommendationWeights{}, recommendationWeights{}
	tags, categories := recommendationWeights{}, recommendationWeights{}
	for i := range candidates {
		c := &candidates[i]
		if c.engagement > 0 {
			authors.add([]string{c.author}, c.engagement)
			genres.add(c.genres, c.engagement)
			tags.add(c.tags, c.engagement)
			categories.add(c.categories, c.engagement)
		}
	}

	var rng *rand.Rand
	if opts.Seed != 0 {
		rng = rand.New(rand.NewSource(opts.Seed))
	}
	pool := make([]*recommendationCandidate, 0, len(candidates))
	for i := range candidates {
		c := &candidates[i]
		if opts.ExcludeRead && c.progress >= 0.9 {
			continue // still part of the profile above
		}
		baseReasons := c.Reasons
		c.Reasons = []string{}
		c.match(tags, c.tags, "tag_match", 24)
		c.match(genres, c.genres, "genre_match", 18)
		c.match(authors, []string{c.author}, "same_author", 20)
		c.match(categories, c.categories, "same_category", 8)
		c.Reasons = append(c.Reasons, baseReasons...)
		c.Score = math.Max(0, c.Score)
		c.rank = c.Score
		if rng != nil {
			// Explore even on a cold shelf full of ties or zero scores. Keep
			// the reported relevance score independent of the random draw.
			c.rank += (6 + c.Score*0.25) * rng.Float64()
		}
		pool = append(pool, c)
	}
	sort.Slice(pool, func(i, j int) bool {
		a, b := pool[i], pool[j]
		if a.previous != b.previous {
			return !a.previous
		}
		if a.rank != b.rank {
			return a.rank > b.rank
		}
		return a.ID < b.ID
	})

	limit := opts.Limit
	if limit <= 0 || limit > len(pool) {
		limit = len(pool)
	}
	result := make([]ScoredComic, 0, limit)
	usedAuthors, usedGenres, usedLibraries := map[string]int{}, map[string]int{}, map[string]int{}
	for len(result) < limit {
		best := 0
		if opts.WorkView {
			// Rerank within the fresh tier first. Reuse previous titles only
			// after exhausting alternatives, even for very skewed profiles.
			bestRank := math.Inf(-1)
			for i, c := range pool {
				if c.previous != pool[0].previous || c.rank <= bestRank {
					break
				}
				rank := c.rank - float64(8*usedAuthors[c.author]+min(4, usedLibraries[c.library]))
				if len(c.genres) > 0 {
					rank -= float64(2 * min(4, usedGenres[c.genres[0]]))
				}
				if rank > bestRank {
					best, bestRank = i, rank
				}
			}
		}
		c := pool[best]
		if c.author != "" {
			usedAuthors[c.author]++
		}
		if len(c.genres) > 0 {
			usedGenres[c.genres[0]]++
		}
		usedLibraries[c.library]++
		if c.CoverURL == "" {
			c.CoverURL = store.BuildComicCoverURL(c.ID)
		}
		result = append(result, c.ScoredComic)
		// Keep the remainder ordered without shifting the whole catalog.
		copy(pool[1:], pool[:best])
		pool = pool[1:]
	}
	// If the entire shelf fits, a draw can only reorder it. Do not show an
	// identical ordered batch on a shuffle when at least two titles exist.
	if opts.WorkView && opts.Seed != 0 && len(result) > 1 && len(result) == len(opts.PreviousIDs) {
		for i, c := range result {
			if opts.PreviousIDs[i] != c.ID && opts.PreviousIDs[i] != c.WorkID {
				return result
			}
		}
		result[0], result[1] = result[1], result[0]
	}
	return result
}

// IsNovelFilename 判断文件名是否为小说格式
func IsNovelFilename(filename string) bool {
	lower := strings.ToLower(filename)
	return strings.HasSuffix(lower, ".txt") ||
		strings.HasSuffix(lower, ".epub") ||
		strings.HasSuffix(lower, ".mobi") ||
		strings.HasSuffix(lower, ".azw3")
}
