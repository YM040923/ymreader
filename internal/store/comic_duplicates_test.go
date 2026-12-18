package store

import (
	"reflect"
	"strings"
	"testing"
)

func TestDuplicateIndexVsFullScan(t *testing.T) {
	// 4/5 字插入、首中尾替换、重复片段、非 BMP 字、英文和多次编辑。
	titles := []string{
		"春风又绿", "春风又绿岸", "春风再绿岸", "南风又绿岸", "春风又绿江",
		"星星星星星", "星星月星星", "星星星星", "𠮷野家的猫", "吉野家的猫",
		"abcd", "abxcd", "abcde", "abzde", "starflight", "starlight", "starlights",
		"甲乙丙丁戊己庚辛壬癸", "乙丙丁戊己庚辛壬", "甲乙新丁戊己庚新壬癸",
		"短", "短篇", "短篇集", "abc", "abcdefghi", "abcxyzabcdefghijk",
	}
	for n := 4; n <= 20; n++ {
		base := []rune("天地玄黄宇宙洪荒日月盈昃辰宿列张寒来暑往")[:n]
		titles = append(titles, string(base))
		for p := range base {
			variant := []rune(string(base))
			variant[p] = '风'
			titles = append(titles, string(variant))
		}
	}
	matches := make(map[[2]int]bool)
	seen := make(map[[2]int]bool)
	forEachFuzzyCandidate(titles, func(i, j int) {
		if i > j {
			i, j = j, i
		}
		pair := [2]int{i, j}
		if i == j || seen[pair] {
			t.Fatalf("repeated candidate %v", pair)
		}
		seen[pair] = true
		a, b := titles[i], titles[j]
		if titleSimilarity(a, b) >= 0.80 {
			matches[pair] = true
		}
	})
	for i, a := range titles {
		for j := i + 1; j < len(titles); j++ {
			b := titles[j]
			if want := titleSimilarity(a, b) >= 0.80; matches[[2]int{i, j}] != want {
				t.Fatalf("indexed match differs from full scan for %q / %q, want %v", a, b, want)
			}
		}
	}
}

func TestDuplicateIndexPrunesCommonPrefix(t *testing.T) {
	var titles []string
	for i := 0; i < 1000; i++ {
		titles = append(titles, "共同前缀"+strings.Repeat(string(rune(0x4e00+i)), 6))
	}
	count := 0
	forEachFuzzyCandidate(titles, func(i, j int) { count++ })
	if count != 0 {
		t.Fatalf("expected disjoint suffixes to prune candidates, got %d", count)
	}
}

func TestDuplicateIndexMergesBridgedGroups(t *testing.T) {
	// 先独立形成两组，最后一项同时命中两组中已匹配的成员。
	titles := []string{"aaaaa", "baaaa", "bbbba", "bbbaa", "bbaaa", "other"}
	got := fuzzyTitleGroups(titles)
	if len(got) != 1 || got[0].minSimilarity != 0.80 || !reflect.DeepEqual(got[0].members, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("unexpected components: %+v", got)
	}
}

func TestDuplicateIndexUnitBoundaries(t *testing.T) {
	for _, pair := range [][2]string{
		{"LongSaga01", "LongSaga02"}, {"Long Saga 01", "Long Saga 02"},
		{"雪山之旅（上）", "雪山之旅（下）"}, {"雪山之旅上册", "雪山之旅下册"},
		{"银河冒险物语第１話", "银河冒险物语第１卷"}, {"银河冒险物语01", "银河冒险物语02"},
		{"Lost World Vol.3 Ch.11", "Lost World Vol.3 Ch.12"},
	} {
		a := duplicateUnits(normalizeTitleForSort(toSimplified(pair[0])), "a.cbz")
		b := duplicateUnits(normalizeTitleForSort(toSimplified(pair[1])), "b.cbz")
		if a == b {
			t.Errorf("units collapsed: %q and %q both %q", pair[0], pair[1], a)
		}
	}
}

func TestDuplicateIndexDetection(t *testing.T) {
	setupTestDB(t)
	insert := func(id, title, filename string, size, pages int, hash string, seriesIndex int) {
		t.Helper()
		library := "visible"
		if id == "hidden" {
			library = "other"
		}
		_, err := DB().Exec(`INSERT INTO "Comic" ("id", "title", "filename", "fileSize", "pageCount", "md5Hash", "libraryId", "relativePath", "seriesIndex")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, title, filename, size, pages, hash, library, id, seriesIndex)
		if err != nil {
			t.Fatal(err)
		}
	}
	const hash = "0123456789abcdef0123456789abcdef"
	insert("ha", "同一文件第一卷", "第1卷.cbz", 0, 0, hash, 1)
	insert("hb", "同一文件第二卷", "第2卷.pdf", 0, 0, strings.ToUpper(hash), 2)
	insert("hidden", "不可见", "secret.pdf", 0, 0, hash, 0)
	insert("sa", "旧书名", "old.cbz", 54321, 90, "", 0)
	insert("sb", "另一书名", "new.cbz", 54321, 90, "", 0)
	insert("na", "進擊的巨人 第01卷", "a.CBZ", 0, 0, "", 0)
	insert("nb", "进击的巨人第01卷", "b.cbz", 0, 0, "", 0)
	insert("nc", "进击的巨人第02卷", "c.cbz", 0, 0, "", 0)
	insert("fa", "春风又绿岸", "spring.cbz", 0, 0, "", 0)
	insert("fb", "春风再绿岸", "spring-copy.cbz", 0, 0, "", 0)
	insert("ea", "Star Light", "star.cbz", 0, 0, "", 0)
	insert("eb", "STAR-FLIGHT", "star-copy.cbz", 0, 0, "", 0)

	// 非 MD5 的三轮均不得跨话、卷、格式或显式序号；大小和页数相同也不例外。
	insert("va", "海上冒险故事第十二话", "first.cbz", 50000, 30, "", 0)
	insert("vb", "海上冒险故事第十三話", "next.cbz", 50000, 30, "", 0)
	insert("vc", "The Long Journey Vol.01", "left.cbz", 70000, 30, "", 0)
	insert("vd", "The Long Journey Vol.02", "right.cbz", 70000, 30, "", 0)
	insert("ve", "长篇连载故事", "连载/第01卷.cbz", 60000, 70, "", 0)
	insert("vf", "长篇连载故事", "连载/第02卷.cbz", 60000, 70, "", 0)
	insert("vg", "无名系列漫画", "foo.cbz", 0, 0, "", 1)
	insert("vh", "无名系列漫画", "bar.cbz", 0, 0, "", 2)
	insert("pa", "不同格式同一作品", "edition.pdf", 80000, 40, "", 0)
	insert("pb", "不同格式同一作品", "edition.cbz", 80000, 40, "", 0)
	insert("pc", "不同格式同一作战", "edition.epub", 0, 0, "", 0)
	insert("za", "溪流", "river.zip", 0, 10, "", 0)
	insert("zb", "木屋", "house.zip", 0, 10, "", 0)
	insert("zc", "灯塔", "light.zip", 10240, 0, "", 0)
	insert("zd", "帆船", "sail.zip", 10240, 0, "", 0)
	insert("ze", "繁星", "night.zip", 1, 5, "", 0)
	insert("zf", "荒野", "field.zip", 1, 5, "", 0)

	if groups, err := DetectDuplicates("", nil, true); err != nil || groups == nil || len(groups) != 0 {
		t.Fatalf("no access: %v %v", groups, err)
	}
	get := func() []DuplicateGroup {
		t.Helper()
		groups, err := DetectDuplicates("", []string{"visible"}, true)
		if err != nil {
			t.Fatal(err)
		}
		return groups
	}
	groups := get()
	if !reflect.DeepEqual(groups, get()) {
		t.Fatal("unstable group order")
	}
	want := map[string]string{"ha": "sameFile", "hb": "sameFile", "sa": "sameSize", "sb": "sameSize", "na": "sameName", "nb": "sameName", "fa": "fuzzyName", "fb": "fuzzyName", "ea": "fuzzyName", "eb": "fuzzyName"}
	for i, group := range groups {
		if len(group.Comics) != 2 || i > 0 && groups[i-1].Confidence < group.Confidence {
			t.Fatalf("unexpected group: %+v", group)
		}
		if group.Reason == "sameName" && !strings.Contains(group.Details, "第01卷") {
			t.Errorf("volume stripped: %s", group.Details)
		}
		for _, c := range group.Comics {
			if want[c.ID] != group.Reason {
				t.Errorf("unexpected or repeated %s in %s", c.ID, group.Reason)
			}
			delete(want, c.ID)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing matches: %v", want)
	}
}
