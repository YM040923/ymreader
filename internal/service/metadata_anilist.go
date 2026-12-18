package service

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

// ============================================================
// AniList API (free, no key)
// ============================================================

const anilistAPI = "https://graphql.anilist.co"

func SearchAniList(query, lang string) []ComicMetadata {
	return searchAniListWithType(query, lang, "MANGA", "anilist")
}

// SearchAniListNovel searches AniList for light novels.
func SearchAniListNovel(query, lang string) []ComicMetadata {
	return searchAniListWithType(query, lang, "NOVEL", "anilist_novel")
}

func searchAniListWithType(query, lang, mediaType, sourceName string) []ComicMetadata {
	gql := buildAniListQuery(mediaType)

	body, _ := json.Marshal(map[string]interface{}{
		"query":     gql,
		"variables": map[string]string{"search": query},
	})

	resp, err := httpPostJSON(anilistAPI, body, nil, 15*time.Second)
	if err != nil {
		log.Printf("[metadata] AniList search failed: %v", err)
		return nil
	}
	defer resp.Body.Close()

	var data struct {
		Data struct {
			Page struct {
				Media []struct {
					ID    int `json:"id"`
					Title struct {
						Romaji  string  `json:"romaji"`
						English *string `json:"english"`
						Native  *string `json:"native"`
					} `json:"title"`
					Synonyms    []string `json:"synonyms"`
					Format      string   `json:"format"`
					Description *string  `json:"description"`
					Genres      []string `json:"genres"`
					StartDate   struct {
						Year *int `json:"year"`
					} `json:"startDate"`
					CountryOfOrigin *string `json:"countryOfOrigin"`
					Staff           struct {
						Edges []struct {
							Role string `json:"role"`
							Node struct {
								Name struct {
									Full string `json:"full"`
								} `json:"name"`
							} `json:"node"`
						} `json:"edges"`
					} `json:"staff"`
					CoverImage struct {
						Large string `json:"large"`
					} `json:"coverImage"`
					MeanScore *float64 `json:"meanScore"`
				} `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		log.Printf("[metadata] AniList JSON decode failed: %v", err)
		return nil
	}

	if data.Data.Page.Media == nil {
		return nil
	}
	results := make([]ComicMetadata, 0, len(data.Data.Page.Media))
	isZh := strings.HasPrefix(lang, "zh")

	for _, m := range data.Data.Page.Media {
		var authors []string
		for _, e := range m.Staff.Edges {
			role := strings.ToLower(e.Role)
			if strings.Contains(role, "story") || strings.Contains(role, "art") {
				authors = append(authors, e.Node.Name.Full)
			}
		}

		desc := ""
		if m.Description != nil {
			desc = stripHTML(*m.Description)
		}

		title := ""
		if isZh {
			if m.Title.Native != nil {
				title = *m.Title.Native
			}
			if title == "" {
				title = m.Title.Romaji
			}
		} else {
			if m.Title.English != nil {
				title = *m.Title.English
			}
			if title == "" {
				title = m.Title.Romaji
			}
		}

		genre := strings.Join(m.Genres, ", ")
		if genre != "" {
			genre = TranslateGenre(genre, lang)
		}

		mediaLang := ""
		if m.CountryOfOrigin != nil {
			switch strings.ToUpper(*m.CountryOfOrigin) {
			case "JP":
				mediaLang = "ja"
			case "CN", "TW", "HK":
				mediaLang = "zh"
			case "KR":
				mediaLang = "ko"
			case "US", "GB", "AU", "CA":
				mediaLang = "en"
			case "FR":
				mediaLang = "fr"
			default:
				mediaLang = strings.ToLower(*m.CountryOfOrigin)
			}
		}

		aliases := []string{m.Title.Romaji}
		for _, alt := range []*string{m.Title.Native, m.Title.English} {
			if alt != nil {
				aliases = append(aliases, *alt)
			}
		}
		results = append(results, ComicMetadata{
			Title:       title,
			Aliases:     uniqueNonEmptyStrings(append(aliases, m.Synonyms...)),
			otherMedium: sourceName == "anilist" && m.Format == "NOVEL",
			Author:      strings.Join(authors, ", "),
			Year:        m.StartDate.Year,
			Description: desc,
			Genre:       genre,
			Language:    mediaLang,
			CoverURL:    m.CoverImage.Large,
			Source:      sourceName,
			providerID:  fmt.Sprint(m.ID),
		})

		if m.MeanScore != nil && *m.MeanScore > 0 {
			maxVal := float64(100)
			results[len(results)-1].ExternalRating = m.MeanScore
			results[len(results)-1].ExternalRatingMax = &maxVal
			results[len(results)-1].ExternalRatingSource = "anilist"
		}
	}
	return results
}

func buildAniListQuery(mediaType string) string {
	return fmt.Sprintf(`query ($search: String) {
		Page(page: 1, perPage: 10) {
			media(search: $search, type: %s, sort: SEARCH_MATCH) {`, mediaType) + `
				id
				title { romaji english native }
				synonyms
				format
				description(asHtml: false)
				genres
				startDate { year }
				countryOfOrigin
				staff(sort: RELEVANCE, perPage: 5) {
					edges { role node { name { full } } }
				}
				coverImage { large }
				volumes
				meanScore
			}
		}
	}`
}
