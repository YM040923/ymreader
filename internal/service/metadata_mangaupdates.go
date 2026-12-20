package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const mangaupdatesAPI = "https://api.mangaupdates.com/v1"

// The search record is a subset of GET /series/{id}. hit_title belongs to
// the search hit, not the record; associated titles belong to the series.
type mangaUpdatesSeries struct {
	ID          int64  `json:"series_id"`
	Title       string `json:"title"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Year        string `json:"year"`
	Image       struct {
		URL struct {
			Original string `json:"original"`
			Thumb    string `json:"thumb"`
		} `json:"url"`
	} `json:"image"`
	Associated []struct {
		Title string `json:"title"`
	} `json:"associated"`
	Genres []struct {
		Genre string `json:"genre"`
	} `json:"genres"`
	Authors []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"authors"`
	Publishers []struct {
		PublisherName string `json:"publisher_name"`
		Type          string `json:"type"`
	} `json:"publishers"`
}

func SearchMangaUpdates(query, lang string) []ComicMetadata {
	return searchMangaUpdates(&http.Client{Timeout: 15 * time.Second}, query, lang)
}

func searchMangaUpdates(client *http.Client, query, lang string) []ComicMetadata {
	body, _ := json.Marshal(map[string]any{"search": query, "stype": "title", "perpage": 10})
	resp, err := client.Post(mangaupdatesAPI+"/series/search", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var data struct {
		Results []struct {
			Record   mangaUpdatesSeries `json:"record"`
			HitTitle string             `json:"hit_title"`
		} `json:"results"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&data) != nil || data.Results == nil {
		return nil
	}

	// Prefer exact primary titles, then exact source aliases in provider order.
	// A substring or a high search rank alone is not grounds for another request.
	want := matchKey(query)
	var primary, alternatives []int
	results := make([]ComicMetadata, len(data.Results))
	for i, hit := range data.Results {
		rec := hit.Record
		meta := rec.metadata(hit.HitTitle, lang)
		results[i] = meta
		if want == "" || rec.ID <= 0 || meta.otherMedium || meta.Author != "" {
			continue
		}
		if matchKey(rec.Title) == want {
			primary = append(primary, i)
		} else if slices.ContainsFunc(meta.Aliases, func(s string) bool { return matchKey(s) == want }) {
			alternatives = append(alternatives, i)
		}
	}
	candidates := append(primary, alternatives...)
	if len(candidates) == 0 {
		return results
	}

	// Share a time budget and a two-ID cap across all hits. Do not retry a
	// refusal or keep requesting more series when the detail endpoint fails.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	details := make(map[int64]*mangaUpdatesSeries)
	for _, i := range candidates {
		id := data.Results[i].Record.ID
		if _, seen := details[id]; seen {
			continue
		}
		details[id] = fetchMangaUpdatesSeries(ctx, client, id)
		if details[id] == nil || len(details) == 2 {
			break
		}
	}
	for _, i := range candidates {
		id := data.Results[i].Record.ID
		series, attempted := details[id]
		if !attempted {
			continue
		}
		meta := &results[i]
		if series == nil || series.ID != id {
			meta.detailUnavailable = true
			continue
		}
		detail := series.metadata("", lang)
		if detail.otherMedium {
			meta.otherMedium = true
			continue
		}
		meta.Author = detail.Author
		meta.Aliases = uniqueNonEmptyStrings(append(meta.Aliases, detail.Aliases...))
		if meta.Year == nil {
			meta.Year = detail.Year
		}
		fillMetadataBlanks(meta, detail)
	}
	return results
}

func fetchMangaUpdatesSeries(ctx context.Context, client *http.Client, id int64) *mangaUpdatesSeries {
	u := fmt.Sprintf("%s/series/%d", mangaupdatesAPI, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var series mangaUpdatesSeries
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&series) != nil {
		return nil
	}
	return &series
}

func (s mangaUpdatesSeries) metadata(hitTitle, lang string) ComicMetadata {
	meta := ComicMetadata{
		Title:       firstNonEmpty(s.Title, hitTitle),
		Description: stripHTML(s.Description),
		CoverURL:    firstNonEmpty(s.Image.URL.Original, s.Image.URL.Thumb),
		Source:      "mangaupdates",
		providerID:  fmt.Sprint(s.ID),
	}
	aliases := []string{s.Title, hitTitle}
	for _, alt := range s.Associated {
		aliases = append(aliases, alt.Title)
	}
	meta.Aliases = uniqueNonEmptyStrings(aliases)
	var year int
	if _, err := fmt.Sscanf(s.Year, "%d", &year); err == nil && year > 0 {
		meta.Year = &year
	}
	for _, p := range s.Publishers {
		if strings.TrimSpace(p.PublisherName) == "" {
			continue
		}
		if strings.EqualFold(p.Type, "Original") {
			meta.Publisher = p.PublisherName
			break
		}
		meta.Publisher = firstNonEmpty(meta.Publisher, p.PublisherName)
	}
	var genres, authors []string
	for _, g := range s.Genres {
		genres = append(genres, TranslateGenre(g.Genre, lang))
	}
	meta.Genre = strings.Join(uniqueNonEmptyStrings(genres), ", ")
	switch matchKey(s.Type) {
	case "novel", "lightnovel", "artbook", "dramacd", "anime":
		meta.otherMedium = true
		return meta
	}
	for _, a := range s.Authors {
		switch strings.ToLower(strings.TrimSpace(a.Type)) {
		case "author", "artist":
			authors = append(authors, a.Name)
		}
	}
	meta.Author = strings.Join(uniqueNonEmptyStrings(authors), ", ")
	return meta
}
