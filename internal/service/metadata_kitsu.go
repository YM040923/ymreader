package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const kitsuAPI = "https://kitsu.io/api/edge"

// JSON:API IDs are unique only within a resource type.
type kitsuRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type kitsuRefs struct {
	Data []kitsuRef `json:"data"`
}

type kitsuManga struct {
	kitsuRef
	Attributes struct {
		CanonicalTitle    string            `json:"canonicalTitle"`
		Titles            map[string]string `json:"titles"`
		AbbreviatedTitles []string          `json:"abbreviatedTitles"`
		Subtype           string            `json:"subtype"`
		MangaType         string            `json:"mangaType"`
		Synopsis          string            `json:"synopsis"`
		Description       string            `json:"description"`
		StartDate         string            `json:"startDate"`
		Serialization     string            `json:"serialization"`
		PosterImage       struct {
			Original string `json:"original"`
			Large    string `json:"large"`
			Medium   string `json:"medium"`
		} `json:"posterImage"`
	} `json:"attributes"`
	Relationships struct {
		Genres kitsuRefs `json:"genres"`
		Staff  kitsuRefs `json:"staff"`
	} `json:"relationships"`
}

type kitsuIncluded struct {
	kitsuRef
	Attributes struct {
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"attributes"`
	Relationships struct {
		Person struct {
			Data kitsuRef `json:"data"`
		} `json:"person"`
		Media struct {
			Data *kitsuRef `json:"data"`
		} `json:"media"`
	} `json:"relationships"`
}

func SearchKitsu(query, lang string) []ComicMetadata {
	return searchKitsu(&http.Client{Timeout: 15 * time.Second}, query, lang)
}

func searchKitsu(client *http.Client, query, lang string) []ComicMetadata {
	u := fmt.Sprintf("%s/manga?filter[text]=%s&page[limit]=10&include=genres,staff.person", kitsuAPI, url.QueryEscape(query))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/vnd.api+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var page struct {
		Data     []kitsuManga      `json:"data"`
		Included []json.RawMessage `json:"included"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&page) != nil || page.Data == nil {
		return nil
	}

	// A missing or malformed included resource must not discard the search cards.
	included := make(map[kitsuRef]kitsuIncluded, len(page.Included))
	for _, raw := range page.Included {
		var resource kitsuIncluded
		if json.Unmarshal(raw, &resource) == nil && resource.ID != "" {
			included[resource.kitsuRef] = resource
		}
	}
	results := make([]ComicMetadata, 0, len(page.Data))
	for _, manga := range page.Data {
		if manga.Type == "manga" {
			results = append(results, manga.metadata(included, lang))
		}
	}
	return results
}

func (m kitsuManga) metadata(included map[kitsuRef]kitsuIncluded, lang string) ComicMetadata {
	a := m.Attributes
	title := firstNonEmpty(a.CanonicalTitle, a.Titles["en"], a.Titles["en_jp"], a.Titles["ja_jp"])
	if isTraditionalChineseLang(lang) {
		title = firstNonEmpty(a.Titles["zh_tw"], a.Titles["zh"], a.Titles["zh_cn"], title)
	} else if strings.HasPrefix(lang, "zh") {
		title = firstNonEmpty(a.Titles["zh_cn"], a.Titles["zh_tw"], a.Titles["zh"], title)
	} else {
		title = firstNonEmpty(a.Titles["en"], a.Titles["en_jp"], title)
	}
	aliases := metadataTitleVariants(a.Titles)
	slices.Sort(aliases)
	aliases = append(aliases, a.CanonicalTitle)
	meta := ComicMetadata{
		Title:       title,
		Aliases:     uniqueNonEmptyStrings(append(aliases, a.AbbreviatedTitles...)),
		Description: firstNonEmpty(a.Synopsis, a.Description),
		Publisher:   a.Serialization,
		CoverURL:    firstNonEmpty(a.PosterImage.Large, a.PosterImage.Original, a.PosterImage.Medium),
		Source:      "kitsu",
		providerID:  m.ID,
	}
	var year int
	if _, err := fmt.Sscanf(a.StartDate, "%d", &year); err == nil && year > 0 {
		meta.Year = &year
	}
	for _, kind := range []string{a.Subtype, a.MangaType} {
		switch matchKey(kind) {
		case "novel", "lightnovel", "anime", "artbook":
			meta.otherMedium = true
			return meta
		}
	}

	var genres, authors []string
	for _, ref := range m.Relationships.Genres.Data {
		if ref.Type == "genres" {
			genres = append(genres, TranslateGenre(included[ref].Attributes.Name, lang))
		}
	}
	// Only follow this manga's staff -> mediaStaff -> person link. The page's
	// people collection also contains other works' creators and non-author staff.
	for _, ref := range m.Relationships.Staff.Data {
		staff := included[ref]
		if m.ID == "" || ref.Type != "mediaStaff" {
			continue
		}
		if media := staff.Relationships.Media.Data; media != nil && *media != m.kitsuRef {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(staff.Attributes.Role)) {
		case "story & art", "story", "art", "original story", "original creator", "author", "artist", "writer":
			person := staff.Relationships.Person.Data
			if person.Type == "people" {
				authors = append(authors, included[person].Attributes.Name)
			}
		}
	}
	meta.Author = strings.Join(uniqueNonEmptyStrings(authors), ", ")
	meta.Genre = strings.Join(uniqueNonEmptyStrings(genres), ", ")
	return meta
}
