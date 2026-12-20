package handler

import (
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/service"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func (catalog *workCatalog) visibleWorks() []service.Work {
	catalog.visibleOnce.Do(func() {
		catalog.visible = catalog.Works
		copied := false
		for i, work := range catalog.Works {
			if len(work.Formats) < 2 && !store.IsDrive115Library(work.LibraryID) {
				continue
			}
			projected := service.ProjectEditions(work, "", "")
			if len(projected.Units) == len(work.Units) {
				continue
			}
			if !copied {
				catalog.visible = append([]service.Work(nil), catalog.Works...)
				copied = true
			}
			catalog.visible[i] = projected
		}
	})
	return catalog.visible
}

type workSearchIndex struct {
	text  []string
	pairs map[[2]rune][]int
}

func workSearchText(work service.Work) string {
	var text strings.Builder
	add := func(value string) {
		if value != "" {
			text.WriteString(strings.ToLower(value))
			text.WriteByte(0)
		}
	}
	add(work.Title)
	add(work.RootPath)
	add(work.Author)
	add(work.Publisher)
	add(work.Description)
	add(work.Genre)
	for _, unit := range work.Units {
		add(unit.DisplayLabel)
		if unit.DisplayLabel != unit.Title {
			add(unit.Title)
		}
	}
	return text.String()
}

func (index *workSearchIndex) build(works []service.Work) {
	index.text = make([]string, len(works))
	index.pairs = make(map[[2]rune][]int)
	for i, work := range works {
		index.text[i] = workSearchText(work)
		var prev rune
		for _, r := range index.text[i] {
			if prev != 0 && r != 0 {
				pair := [2]rune{prev, r}
				ids := index.pairs[pair]
				if len(ids) == 0 || ids[len(ids)-1] != i {
					index.pairs[pair] = append(ids, i)
				}
			}
			prev = r
		}
	}
}

func (catalog *workCatalog) matchingWorks(filters workFilters) []service.Work {
	visible := catalog.visibleWorks()
	terms := strings.Fields(strings.ToLower(filters.search))
	if len(terms) == 0 {
		return filterWorks(visible, filters)
	}
	// Index all physical labels but return the logical reading order, scoped to this catalog.
	catalog.searchOnce.Do(func() { catalog.searchIndex.build(catalog.Works) })
	index := catalog.searchIndex
	var candidates []int
	for _, term := range terms {
		var prev rune
		for _, r := range term {
			if prev != 0 {
				ids := index.pairs[[2]rune{prev, r}]
				if len(ids) == 0 {
					return []service.Work{}
				}
				if candidates == nil || len(ids) < len(candidates) {
					candidates = ids
				}
			}
			prev = r
		}
	}
	matches := make([]service.Work, 0)
	visit := func(i int) {
		for _, term := range terms {
			if !strings.Contains(index.text[i], term) {
				return
			}
		}
		if workMatchesFilters(visible[i], filters, nil) {
			matches = append(matches, visible[i])
		}
	}
	if candidates == nil {
		for i := range visible {
			visit(i)
		}
	} else {
		for _, i := range candidates {
			visit(i)
		}
	}
	return matches
}
