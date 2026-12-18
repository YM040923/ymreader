package service

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestMetadataSourceScopesAndExplicitOptIn(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	prefs, err := LoadMetadataSources()
	if err != nil || strings.Join(prefs.enabled("d115_test"), ",") != "anilist,bangumi,mangadex,mangaupdates,kitsu" {
		t.Fatalf("unexpected defaults: %+v %v", prefs, err)
	}
	if _, err := os.Stat(metadataSourcesPath()); !os.IsNotExist(err) {
		t.Fatal("reading defaults wrote settings")
	}
	invalid := defaultMetadataSources()
	invalid[3] = invalid[0]
	if _, err := SaveMetadataSources("", false, invalid); !errors.Is(err, ErrInvalidMetadataSources) {
		t.Fatal("accepted duplicate source")
	}
	for i := range prefs.Global {
		prefs.Global[i].Enabled = false
	}
	if _, err := SaveMetadataSources("", false, prefs.Global); err != nil {
		t.Fatal(err)
	}
	if _, err := prefs.searchComic("测试作品", "local", "zh", func(string, []string, string, ...string) []ComicMetadata {
		t.Fatal("called search with no enabled sources")
		return nil
	}); !errors.Is(err, ErrNoMetadataSources) {
		t.Fatalf("empty selection fell back to defaults: %v", err)
	}
	override := append([]MetadataSource(nil), prefs.Global...)
	override[5], override[6] = override[6], override[5]
	override[5].Enabled, override[6].Enabled = true, true
	if _, err := SaveMetadataSources("d115_test", false, override); err != nil {
		t.Fatal(err)
	}
	prefs, err = LoadMetadataSources()
	if err != nil || len(prefs.enabled("local")) != 0 || strings.Join(prefs.enabled("d115_test"), ",") != "bilibili,tencent" {
		t.Fatalf("lost scoped order: %+v %v", prefs, err)
	}
	results, err := prefs.searchComic("测试作品", "d115_test", "zh", func(query string, sources []string, lang string, kind ...string) []ComicMetadata {
		if query != "测试作品" || strings.Join(sources, ",") != "bilibili,tencent" || lang != "zh" || len(kind) != 1 || kind[0] != "comic" {
			t.Fatalf("wrong automatic query: %s %v %s %v", query, sources, lang, kind)
		}
		return []ComicMetadata{{Source: "tencent"}, {Source: "anilist"}, {Source: "bilibili"}}
	})
	if err != nil || len(results) != 2 || results[0].Source != "bilibili" {
		t.Fatalf("completion order beat configured priority: %+v %v", results, err)
	}
	prefs, err = SaveMetadataSources("d115_test", true, nil)
	if err != nil || len(prefs.Libraries) != 0 || len(prefs.enabled("d115_test")) != 0 {
		t.Fatalf("inherit did not remove the override: %+v %v", prefs, err)
	}
}

func TestAutomaticMetadataPriorityAndEquivalentFill(t *testing.T) {
	year, other := 2020, 2021
	rating, max := 88.0, 100.0
	target := ComicMetadata{Title: "山海手记", Author: "林岚", Year: &year}
	primary, supplement := target, target
	primary.Source, primary.Description = "tencent", "首选简介"
	supplement.Source, supplement.Description, supplement.Publisher = "anilist", "不覆盖", "出版社"
	supplement.ExternalRating, supplement.ExternalRatingMax, supplement.ExternalRatingSource = &rating, &max, "anilist"
	results := []ComicMetadata{
		supplement, {Title: target.Title, Author: "其他作者", CoverURL: "first-cover", Source: "bilibili"},
		{Title: target.Title, Year: &other, Genre: "同源其他版本", Source: "bilibili"},
		{Title: target.Title, Author: target.Author, Publisher: "同源其他版本", Source: "bilibili"}, primary,
	}
	orderMetadataSources(results, []string{"bilibili", "tencent", "anilist"})
	got, err := SelectAutomaticMetadata(target, results)
	if err != nil || got.Source != "bilibili" || got.Author != "其他作者" || got.Publisher != "出版社" || got.Description != "首选简介" || got.Genre != "" || got.CoverURL != "first-cover" ||
		got.ExternalRating != &rating || got.ExternalRatingMax != &max || got.ExternalRatingSource != "anilist" || got.Year != &year {
		t.Fatalf("unexpected merge: %+v %v", got, err)
	}
	if onlyTitle, err := SelectAutomaticMetadata(ComicMetadata{Title: target.Title}, results); err != nil || onlyTitle.Source != got.Source || onlyTitle.Author != got.Author {
		t.Fatal("local credits affected source priority", onlyTitle, err)
	}
}

func TestAutomaticMetadataAcceptsTitleAliasButGuardsAITags(t *testing.T) {
	target := ComicMetadata{Title: "山海手记 第１卷", Author: "林岚"}
	item := ComicMetadata{Title: "Mountain Notes", Aliases: []string{"山海手记"}, Author: target.Author, Source: "mangadex"}
	match, err := SelectAutomaticMetadata(target, []ComicMetadata{item})
	if err != nil || match.Source != item.Source {
		t.Fatal("corroborated source alias rejected")
	}
	for _, wrong := range []string{"Mountain Notes Vol. 2", "Mountain Notes 2"} {
		bad := item
		bad.Title = wrong
		if _, err := SelectAutomaticMetadata(target, []ComicMetadata{bad}); !errors.Is(err, ErrNoTrustedMetadata) {
			t.Fatalf("alias bypassed edition check for %q", wrong)
		}
	}
	target.Author = ""
	if got, err := SelectAutomaticMetadata(target, []ComicMetadata{item}); err != nil || got.Source != item.Source {
		t.Fatal("authorless target rejected a matching alias", got, err)
	}
	AddRecognizedMetadataTags(&match, &RecognizedContent{Title: item.Title, Author: "其他人", Tags: "错误"})
	if match.ExtraTags != "" {
		t.Fatal("unrelated AI tags accepted")
	}
	AddRecognizedMetadataTags(&match, &RecognizedContent{Title: item.Title, Author: item.Author, Tags: "日常，冒险,日常"})
	if names := MetadataTagNames(match); strings.Join(names, ",") != "日常,冒险" {
		t.Fatalf("AI tags = %v", names)
	}
}

func TestMetadataLocalEvidenceRequiresEditionOrCreator(t *testing.T) {
	prefs := MetadataSourcePreferences{Global: defaultMetadataSources()}
	to := store.LogicalWork{ID: "cloud", LibraryID: "d115_test", Title: "山海手记"}
	from := store.LogicalWork{ID: "local", LibraryID: "books", Title: "山海手記", Author: "林岚", Genre: "奇幻", MetadataSource: "bangumi", CoverURL: "/private/file", CoverComicID: "private-id"}
	a := []store.ComicListItem{{Filename: "山海手记/01.cbz", FileSize: 820051}, {Filename: "山海手记/02.cbz", FileSize: 670003}}
	b := []store.ComicListItem{{Filename: "本地/02.cbz", FileSize: 670003}, {Filename: "本地/01.cbz", FileSize: 820051}}
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, ComicMetadata{}, false); ok {
		t.Fatal("title alone is insufficient")
	}
	hit := ComicMetadata{Source: "bangumi", Title: to.Title, Author: from.Author}
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, hit, false); ok {
		t.Fatal("one provider cannot corroborate its own cached data")
	}
	confirmed, err := SelectAutomaticMetadata(ComicMetadata{Title: to.Title}, []ComicMetadata{
		hit, {Source: "mangadex", Title: to.Title, Author: "林嵐"},
	})
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, confirmed, false); err != nil || ok {
		t.Fatalf("online title selection must not authorize local reuse: %+v %v", confirmed, err)
	}
	got, ok := prefs.VerifiedLocalMetadata(&to, &from, ComicMetadata{}, SameMetadataFiles(a, b))
	if !ok || got.Author != from.Author || got.Genre != from.Genre || got.CoverURL != "" || got.Title != to.Title || got.Source != "bangumi" {
		t.Fatalf("edition match: %+v", got)
	}
	b[0].FileSize++
	if SameMetadataFiles(a, b) || SameMetadataFiles(a[:1], b[1:]) || SameMetadataFiles(nil, nil) {
		t.Fatal("weak pattern accepted")
	}
	for _, change := range []func(*store.LogicalWork){
		func(w *store.LogicalWork) { w.MetadataLocked = true },
		func(w *store.LogicalWork) { w.MetadataSource = "manual" },
		func(w *store.LogicalWork) { w.MetadataSource = "bilibili" }, // disabled
		func(w *store.LogicalWork) { w.Title += " 第2卷" },
		func(w *store.LogicalWork) { w.Title += " 外传" },
		func(w *store.LogicalWork) { w.LibraryID = "d115_other" },
	} {
		bad := from
		change(&bad)
		if _, ok := prefs.VerifiedLocalMetadata(&to, &bad, ComicMetadata{}, true); ok {
			t.Fatalf("reused ineligible donor: %+v", bad)
		}
	}
	to.Author = "云舟"
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, ComicMetadata{}, true); ok {
		t.Fatal("pattern overrode conflicting authors")
	}
	to.Author = from.Author
	prefs.Libraries = map[string][]MetadataSource{to.LibraryID: {}}
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, ComicMetadata{}, true); ok {
		t.Fatal("disabled target sources ignored")
	}
}

func TestMetadataLocalEvidenceSeparatesPageCountsAndDates(t *testing.T) {
	prefs := MetadataSourcePreferences{Global: defaultMetadataSources()}
	y22, y23 := 2022, 2023
	to := store.LogicalWork{ID: "cloud", LibraryID: "d115_demo", Title: "义妹生活"}
	from := store.LogicalWork{ID: "local", LibraryID: "books", Title: to.Title, MetadataSource: "bangumi", Author: "三河ごーすと", Year: &y23, Genre: "本地题材"}
	a := []store.ComicListItem{{Filename: "01.cbz", FileSize: 8100123, PageCount: 538}}
	b := []store.ComicListItem{{Filename: "01.cbz", FileSize: 8100123, PageCount: 539}}
	public := ComicMetadata{Title: to.Title, Source: "bangumi", Author: "三河ごーすと, 奏ユミカ", Year: &y22}
	if _, ok := prefs.VerifiedLocalMetadata(&to, &from, public, SameMetadataFiles(a, b)); ok {
		t.Fatal("a single provider and a one-page mismatch cannot establish file identity")
	}
	to.Title, to.Author, to.Description, to.Year, to.MetadataSource = "仙子请听我解释", "林岚", "已有简介", &y22, "bangumi"
	from.Title, from.Author, from.Genre = to.Title, to.Author, "古风, 穿越"
	a[0].PageCount, b[0].PageCount = 1839, 1839
	patch, ok := prefs.VerifiedLocalMetadata(&to, &from, ComicMetadata{}, SameMetadataFiles(a, b))
	if !ok || patch.Genre != from.Genre || patch.Author != "" || patch.Description != "" || patch.Year != nil || !LocalMetadataCompletes(&to, patch, true) {
		t.Fatalf("expected only missing genre despite edition date difference: %+v", patch)
	}
}

func TestMetadataMissingAndCoverProtection(t *testing.T) {
	page := 0
	for _, row := range []store.LogicalWork{
		{MetadataSource: "manual"}, {MetadataLocked: true}, {MetadataSource: "test", CoverLocked: true},
		{CoverSource: "uploaded"}, {CoverSource: "manual"}, {CoverSource: "page"}, {CoverPage: &page},
		{CoverSource: "comic", CoverComicID: "chosen", CoverLocked: true}, {CoverSource: "remote", CoverURL: "manual.jpg", CoverLocked: true},
	} {
		if CanApplyWorkCover(&row, false) || CanApplyWorkCover(&row, true) || MetadataWorkMissing(&row, false) == MetadataWorkProtected(&row) {
			t.Fatalf("cover protection must not mask incomplete text: %+v", row)
		}
	}
	for _, source := range []string{"", "ai_scan_rules", "bangumi"} {
		if !MetadataWorkMissing(&store.LogicalWork{MetadataSource: source, Author: "作者", CoverComicID: "file"}, false) {
			t.Fatal("an author and a cover do not complete the description or genre")
		}
	}
	row := &store.LogicalWork{MetadataSource: "test", Author: "作者", Description: "简介", Genre: "日常"}
	if !MetadataWorkMissing(row, false) || MetadataWorkMissing(row, true) {
		t.Fatal("cover-only gap should follow skipCover")
	}
	row.CoverSource = "uploaded"
	if CanApplyWorkCover(row, true) {
		t.Fatal("overwrite allowed replacing an upload")
	}
}
