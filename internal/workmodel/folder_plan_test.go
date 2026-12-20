package workmodel

import (
	"reflect"
	"strings"
	"testing"
)

func checkPlacement(t *testing.T, plan map[string]Placement, rel, root, label string, standalone bool) {
	t.Helper()
	p, ok := plan[rel]
	if !ok || p.Root != root || p.Label != label || p.Standalone != standalone || strings.TrimSpace(p.Reason) == "" {
		t.Errorf("%q: got %+v, want root=%q label=%q standalone=%v and reason", rel, p, root, label, standalone)
	}
}

func TestReverseChapterMarkerBoundary(t *testing.T) {
	for _, title := range []string{"356套话五品", "套话五品", "取回一切", "画卷三千里", "文章一篇"} {
		if IsChapterUnitLabel(title) {
			t.Errorf("title contains a false chapter marker: %s", title)
		}
	}
	for _, label := range []string{"话五", "卷 02", "作品 - 章十二", "【話3】初见", "第356话 套话五品", "作品第12卷"} {
		if !IsChapterUnitLabel(label) {
			t.Errorf("missed chapter marker: %s", label)
		}
	}
}

func TestPlanFoldersRules(t *testing.T) {
	rules := map[string]string{
		"书架":          "single",
		"书架/散本":       "separate",
		"书架/散本/连载":    "single",
		"书架/散本/连载/散图": "separate",
		"书架/散本/连载/不支持的规则": "unknown",
	}
	cases := []struct {
		rel, root, label string
		standalone       bool
	}{
		{"书架/书架.cbz", "书架", "书架", false},
		{"书架/上部/第一季/ABC.01.PDF", "书架", "上部 / 第一季 / ABC.01", false},
		{"书架/上部/图集", "书架", "上部 / 图集", false},
		{"书架/散本/01/书.zip", "书架/散本/01/书.zip", "全文", true},
		{"书架/散本/01/书.cbz", "书架/散本/01/书.cbz", "全文", true},
		{"书架/散本/连载/Extras/Archive.601.cbz", "书架/散本/连载", "Extras / Archive.601", false},
		{"书架/散本/连载/不支持的规则/第1话", "书架/散本/连载", "不支持的规则 / 第1话", false},
		{"书架/散本/连载/散图", "书架/散本/连载/散图", "全文", true},
		{"书架/散本续/第1话.rar", "书架", "散本续 / 第1话", false},
		{"书架二/散本/第1话.rar", "书架二/散本", "第1话", false},
	}
	var paths []string
	for _, tc := range cases {
		paths = append(paths, tc.rel)
	}
	plan := PlanFolders(paths, 2, rules)
	for _, tc := range cases {
		checkPlacement(t, plan, tc.rel, tc.root, tc.label, tc.standalone)
	}
}

func TestPlanFoldersLegacy(t *testing.T) {
	// 与已有作品、单元 ID 使用的原始根和标签逐项比对，不比较展示层格式。
	paths := []string{
		"大医凌然.pdf", "根目录散图", "作品 Vol.01.cbz", "作品 Vol.02.zip", "作品 Vol.10.cbz",
		"我为邪帝/第001话", "我为邪帝/第002话.zip", "我为邪帝/第010话.cbz",
		"女子学院的男生/第118.1话_你对秦枫是怎么想的？.cbz", "女子学院的男生/第119_新的开始.cbz",
		"败犬女主太多了/Ch.0020.cbz", "败犬女主太多了/Vol.001.cbz", "败犬女主太多了/Extras/Archive.601.cbz",
		"作品/作品.zip", "作品/第一季/第001话", "作品/第二季/第002话", "作品/作品 第3卷.cbz",
		"国漫/大王饶命/番外1 凶许主任.cbz", "外文/Series/Chapter 01.pdf", "外文/Series/Season 2/Ep.02.zip",
		"分类A/书名.cbz", "非标准/无编号的散图册", "非标准/未知.pdf",
		"连载版/某作品 Vol.1.cbz", "连载版/未识别附档.zip",
	}
	for _, depth := range []int{0, 1, 2, 5} {
		plan := PlanFolders(paths, depth, nil)
		for _, rel := range paths {
			title := rel[strings.LastIndexByte(rel, '/')+1:]
			root, label, standalone := SplitAtDepth(rel, title, depth)
			checkPlacement(t, plan, rel, root, label, standalone)
		}
	}
}

func TestPlanFoldersChapterSamples(t *testing.T) {
	cases := []struct{ rel, label string }{
		{"Scene1 闪闪.zip", "Scene1 闪闪"}, {"scene57 番外.CBZ", "scene57 番外"},
		{"第57话 开开心心.pdf", "第57话 开开心心"}, {"9·5 标题.cbz", "9·5 标题"},
		{"11·5.zip", "11·5"}, {"35上.rar", "35上"}, {"35下.7z", "35下"},
		{"特别篇 租借男友.cbz", "特别篇 租借男友"}, {"作者寄语.pdf", "作者寄语"},
		{"附 番外9.cbz", "附 番外9"}, {"Extras/Archive.601.zip", "Extras / Archive.601"},
		{"卷内番外.cbz", "卷内番外"}, {"第3卷/番外1.cbz", "第3卷 / 番外1"},
		{"卷内番外/未收录短篇.cbz", "卷内番外 / 未收录短篇"},
		{"Vol.02/Extras/Archive.601.cbz", "Vol.02 / Extras / Archive.601"},
	}
	const root = "日漫/租借女友"
	var paths []string
	for _, tc := range cases {
		paths = append(paths, root+"/"+tc.rel)
	}
	plan := PlanFolders(paths, 0, nil)
	for _, tc := range cases {
		checkPlacement(t, plan, root+"/"+tc.rel, root, tc.label, false)
	}
}

func TestPlanFoldersSequences(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
	}{
		{"同前缀", []string{"ABCXYZ1.CBZ", "ABCXYZ2.CBZ", "ABCXYZ3.CBZ"}},
		{"缺一话", []string{"abcXYZ007 新篇.zip", "ABCXYZ008 终点.pdf", "ABCXYZ010 夏天.cbr"}},
		{"编号及标题", []string{"001 初遇.pdf", "002-出发.cbz", "003_重逢.zip"}},
		{"紧邻标题", []string{"01初遇.pdf", "02出发.cbz", "03重逢.zip"}},
		{"散图与归档混排", []string{"01", "02", "03.zip", "04.pdf"}},
		{"少数独立书不跟随", []string{"003.cbz", "004.zip", "005.cbz", "《独立作品》.pdf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			for _, file := range tc.files {
				paths = append(paths, "连载/无名作品/"+file)
			}
			plan := PlanFolders(paths, 0, nil)
			for i, rel := range paths {
				stem, _, _ := strings.Cut(tc.files[i], ".")
				if strings.HasPrefix(stem, "《") {
					checkPlacement(t, plan, rel, "连载/无名作品/"+stem, "全文", true)
				} else {
					checkPlacement(t, plan, rel, "连载/无名作品", stem, false)
				}
			}
		})
	}
}

func TestPlanFoldersConservative(t *testing.T) {
	for _, tc := range []struct {
		dir   string
		files []string
	}{
		{"", []string{"01.zip", "02.zip", "03.cbz", "作者寄语.pdf"}},
		{"漫画/", []string{"01.cbz", "02.cbz", "03.cbz", "第1话.zip"}},
		{"分类/", []string{"01.pdf", "02.pdf", "03.pdf", "Scene1 闪闪.cbz"}},
		{"作者/", []string{"甲.cbz", "乙.cbz", "丙.cbz", "丁.cbz"}},
		{"文库/", []string{"年鉴2021.zip", "年鉴2022.cbz", "2023.pdf", "2024.pdf"}},
		{"杂志/", []string{"2021 甲.pdf", "2022 乙.pdf", "2023 丙.pdf"}},
		{"疑似/", []string{"ABC1.zip", "ABC1.zip", "ABC1.CBZ", "ABC01.pdf", "ABC001.cbz"}},
		{"副本/", []string{"书 (1).cbz", "书 (2).cbz", "书 (3).cbz"}},
		{"零散/", []string{"X1.pdf", "X40.pdf", "X98.pdf"}},
		{"孤立大号/", []string{"X1.pdf", "X2.pdf", "X9000.pdf"}},
		{"多格式副本/", []string{"A1.pdf", "A1.cbz", "A1.zip", "A2.zip", "甲.cbz", "乙.cbz"}},
		{"冲突/", []string{"01 甲.zip", "01 乙.zip", "02 丙.zip", "02 丁.zip"}},
		{"弱证据/", []string{"ABC1.cbz", "ABC2.zip", "无关甲.pdf", "无关乙.zip", "无关丙.zip"}},
		{"收藏/", []string{"01 《独立甲》.cbz", "02 《独立乙》.zip", "03 《独立丙》.pdf"}},
	} {
		var paths []string
		for _, file := range tc.files {
			paths = append(paths, tc.dir+file)
		}
		plan := PlanFolders(paths, 0, nil)
		for _, rel := range paths {
			checkPlacement(t, plan, rel, rel[:strings.LastIndexByte(rel, '.')], "全文", true)
		}
	}
}

func TestPlanFoldersIndependentSeries(t *testing.T) {
	for _, dir := range []string{"", "漫画/", "我的收藏/"} {
		var paths []string
		cases := []struct{ file, title, label string }{
			{"甲 第1卷.cbz", "甲", "第1卷"}, {"甲 第2卷.pdf", "甲", "第2卷"},
			{"乙第01卷.zip", "乙", "第01卷"}, {"乙第02卷.zip", "乙", "第02卷"},
			{"Book C Vol.1.cbz", "Book C", "Vol.1"}, {"Book C Vol.2.cbz", "Book C", "Vol.2"},
			{"东海01.cbz", "东海", "01"}, {"东海02.cbz", "东海", "02"},
			{"西山 01.zip", "西山", "01"}, {"西山 02.pdf", "西山", "02"},
		}
		for _, tc := range cases {
			paths = append(paths, dir+tc.file)
		}
		plan := PlanFolders(paths, 0, nil)
		for _, tc := range cases {
			checkPlacement(t, plan, dir+tc.file, dir+tc.title, tc.label, false)
		}
	}
}

func TestPlanFolderCorroboration(t *testing.T) {
	paths := []string{"作品/Scene1.cbz", "作品/Scene2.cbz", "作品/Scene3.cbz", "作品/第4话.cbz", "作品/告别.cbz"}
	checkPlacement(t, PlanFolders(paths, 0, nil), paths[4], "作品", "告别", false)
	paths[4] = "作品/《别的书》.cbz"
	checkPlacement(t, PlanFolders(paths, 0, nil), paths[4], "作品/《别的书》", "全文", true)
}

func TestPlanFoldersDeterministicAndLibraryLocal(t *testing.T) {
	paths := []string{"甲/连载/ABC1.cbz", "甲/连载/ABC2.zip", "乙/连载/ABC3.cbz", "甲/连载/ABC1.cbz"}
	before := append([]string(nil), paths...)
	plan := PlanFolders(paths, 0, nil)
	if !reflect.DeepEqual(before, paths) || len(plan) != 3 {
		t.Fatal("paths modified or duplicate keys not collapsed")
	}
	checkPlacement(t, plan, paths[0], "甲/连载", "ABC1", false)
	checkPlacement(t, plan, paths[2], "乙/连载/ABC3", "全文", true)
	other := PlanFolders(paths[:1], 0, nil)
	checkPlacement(t, other, paths[0], "甲/连载/ABC1", "全文", true)
	if !reflect.DeepEqual(plan, PlanFolders([]string{paths[2], paths[1], paths[0]}, 0, nil)) {
		t.Fatal("plan depends on order or duplicate count")
	}
}
