package workmodel

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

// Placement 保留原始单元标签，展示格式和排序由调用方处理。
type Placement struct {
	Root, Label, Reason string
	Standalone          bool
}

type folderItem struct {
	rel, stem string
}

// PlanFolders 只在本次传入的单个库内推断。paths 和规则目录均为以 / 分隔的规范相对路径。
func PlanFolders(paths []string, depth int, rules map[string]string) map[string]Placement {
	plan := make(map[string]Placement, len(paths))
	folders := make(map[string][]folderItem)
	for _, rel := range paths {
		if _, seen := plan[rel]; seen {
			continue
		}
		dir, stem := folderParts(rel)
		file := config.IsSupportedArchive(stem)
		if file {
			stem = strings.TrimSuffix(stem, filepath.Ext(stem))
		}
		item := folderItem{rel, stem}
		if len(rules) != 0 {
			start := dir
			if !file { // 散图册自身也是可指定规则的目录。
				start = rel
			}
			if p, ok := item.rulePlacement(start, rules); ok {
				plan[rel] = p
				continue
			}
		}

		root, label, standalone := SplitAtDepth(rel, stem, depth)
		p := Placement{Root: root, Label: label, Standalone: standalone, Reason: "按目录层级"}
		if depth <= 0 {
			p.Reason = "保留原有归组"
			if standalone {
				p.Reason = "独立文件"
			} else if root != dir {
				p.Reason = "原有分组结构"
			} else if file {
				p.Reason = "章节或分卷标记"
			}
			folders[dir] = append(folders[dir], item)
		}
		plan[rel] = p
	}
	for dir, items := range folders {
		inferFolder(dir, items, plan)
	}
	return plan
}

func folderParts(rel string) (dir, base string) {
	i := strings.LastIndexByte(rel, '/')
	if i < 0 {
		return "", rel
	}
	return rel[:i], rel[i+1:]
}

func (item folderItem) rulePlacement(dir string, rules map[string]string) (Placement, bool) {
	for dir != "" {
		switch rules[dir] {
		case "separate":
			return Placement{item.rel, "全文", "用户指定独立成书", true}, true
		case "single":
			if dir == item.rel {
				return Placement{dir, "全文", "用户指定整目录一部", true}, true
			}
			return item.under(dir, "用户指定整目录一部"), true
		}
		dir, _ = folderParts(dir)
	}
	return Placement{}, false
}

func (item folderItem) under(root, reason string) Placement {
	sub, _ := folderParts(item.rel[len(root)+1:])
	label := item.stem
	if sub != "" {
		label = strings.ReplaceAll(sub, "/", " / ") + " / " + label
	}
	return Placement{root, label, reason, false}
}

const unitDigits = `[零〇一二三四五六七八九十百千万两\d]+`

var (
	volumeFolder = regexp.MustCompile(`(?i)^(?:第\s*` + unitDigits + `\s*[卷册冊]|[卷册冊]\s*` + unitDigits + `|vol(?:ume)?\.?\s*\d+)$`)
	// 只认位于开头的标记，不能因为独立书名中有数字就当作一话。
	chapterStart = regexp.MustCompile(`(?i)^(?:scene[\s._-]*\d+|(?:特别篇|特別篇|作者寄[语語]|卷[内內]番外|附\s*番外|番外|特典|后记|後記|设定集|設定集|插画集|插畫集|附[录錄]|外[传傳]|加[笔筆]|おまけ|附[赠贈](?:番外|特典)?|bonus|specials?|omake|sp|appendix)(?:$|[\s._:：\d-])|第\s*` + unitDigits + `\s*[卷册冊话話回章]|\d{1,5}(?:[·.・]\d+|[上中下]|[话話回章卷册冊])(?:$|[\s._:：-]))`)
	// 标题与卷号可以紧邻，如“甲第01卷”，也可以由分隔符连接。
	titledUnit = regexp.MustCompile(`(?i)^(.+?)[\s._-]*((?:第\s*` + unitDigits + `\s*[卷册冊话話回章]|[卷册冊]\s*` + unitDigits + `|\d+\s*[卷册冊]|(?:vol(?:ume)?|ch(?:apter)?|ep(?:isode)?)\.?\s*\d+).*)$`)
	weakNumber = regexp.MustCompile(`^([^0-9]*?)[\s._-]*(\d{1,5})(?:[\s._、:：-]+.*|\p{Han}.*)?$`)
	bookOrCopy = regexp.MustCompile(`(?i)(?:《|【|\[|全一[册冊卷]|完整[版篇]|合订本|典藏版|副本|拷贝|\bcopy\b|[（(]\d+[)）]$)`)
)

func categoryFolder(name string) bool {
	if isCategoryLikeWorkWrapper(name) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "分类", "合集", "漫画合集", "图书", "书籍", "小说", "轻小说", "短篇集", "杂项", "其他", "收藏", "未分类", "单行本", "短篇", "欧美漫画", "日本漫画", "books", "collection", "downloads", "zip", "cbz":
		return true
	}
	return false
}

// 只向上穿过明确的分区，不能把分区外的同名目录当作同一作品。
func sectionRoot(dir string) string {
	for {
		parent, base := folderParts(dir)
		if parent == "" {
			return dir
		}
		switch strings.ToLower(base) {
		case "番外", "番外篇", "卷内番外", "卷內番外", "特典", "附录", "附錄", "花絮", "附赠", "外传", "特別篇", "插画集", "设定集", "bonus", "omake", "specials", "sp", "appendix", "おまけ":
		default:
			if !IsSectionLabel(base) && !volumeFolder.MatchString(base) {
				return dir
			}
		}
		_, name := folderParts(parent)
		if categoryFolder(name) {
			return dir
		}
		dir = parent
	}
}

type numberSeries struct {
	title   string
	items   []folderItem
	stems   int
	numbers map[int]bool
}

// 至少两个不同编号；同号不同标题不能超过四分之一。允许少量缺号，
// 但要求至少一半的间隔连续，且总跨度不能被一两个孤立的大数拉长。
func (s *numberSeries) convincing() bool {
	count := len(s.numbers)
	if count < 2 || count*4 < s.stems*3 {
		return false
	}
	low, high, adjacent := 100000, 0, 0
	for n := range s.numbers {
		if n < low {
			low = n
		}
		if n > high {
			high = n
		}
		if s.numbers[n+1] {
			adjacent++
		}
	}
	return adjacent*2 >= count-1 && high-low <= 2*(count-1)
}

// 包内连续编号必须由同级目录共同佐证，不能仅凭一个标题里的数字推断。
func NumberedChapterSeries(names []string) bool {
	s := numberSeries{stems: len(names), numbers: make(map[int]bool)}
	for _, name := range names {
		m := weakNumber.FindStringSubmatch(name)
		if m == nil || !strings.HasPrefix(name, m[2]) || bookOrCopy.MatchString(name) || volumeFolder.MatchString(name) {
			return false
		}
		n, _ := strconv.Atoi(m[2])
		if n >= 1800 && n <= 2199 {
			return false
		}
		s.numbers[n] = true
	}
	return s.convincing()
}

func inferFolder(dir string, items []folderItem, plan map[string]Placement) {
	_, base := folderParts(dir)
	category := dir == "" || categoryFolder(base)
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	section := sectionRoot(dir)
	if section != dir {
		for _, item := range items {
			if !strings.EqualFold(item.stem, base) {
				plan[item.rel] = item.under(section, "作品分区或卷内章节")
			}
		}
		return
	}

	named := make(map[string][]folderItem)
	sequences := make(map[string]*numberSeries)
	unknown := make(map[string]bool)
	for _, item := range items {
		stem := strings.TrimSpace(item.stem)
		if strings.EqualFold(stem, base) {
			continue
		}
		if dir != "" && category && plan[item.rel].Root == dir {
			plan[item.rel] = Placement{prefix + item.stem, "全文", "分类目录内独立成书", true}
		}
		if chapterStart.MatchString(stem) {
			if !category {
				plan[item.rel] = item.under(dir, "章节或附篇标记")
			}
			continue
		}
		if m := titledUnit.FindStringSubmatch(stem); m != nil {
			title := strings.TrimSpace(m[1])
			named[title] = append(named[title], folderItem{item.rel, m[2]})
			continue
		}
		if LooksLikeUnitLabel(stem) {
			continue
		}
		key := strings.ToLower(stem)
		seen := unknown[key]
		unknown[key] = true
		m := weakNumber.FindStringSubmatch(stem)
		if m == nil || bookOrCopy.MatchString(stem) {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		if n >= 1800 && n <= 2199 {
			continue
		}
		title := strings.TrimSpace(m[1])
		group := strings.ToLower(title)
		s := sequences[group]
		if s == nil {
			s = &numberSeries{title: title, numbers: make(map[int]bool)}
			sequences[group] = s
		}
		if title < s.title { // 同一前缀大小写不一时取固定写法，与扫描顺序无关。
			s.title = title
		}
		if !seen {
			s.stems++
		}
		s.numbers[n] = true
		s.items = append(s.items, item)
	}

	// 只有一个明确书名时，未知文件不能单独推翻原有归组。
	// 只有可信序列之间才存在竞争；少量孤立编号不构成另一部书。
	for key, s := range sequences {
		if !s.convincing() {
			delete(sequences, key)
		}
	}
	for title, units := range named {
		if strings.EqualFold(title, base) || (!category && len(named) == 1 && len(sequences) == 0) {
			continue
		}
		for _, unit := range units {
			if dir == "" && !plan[unit.rel].Standalone && plan[unit.rel].Root != unit.rel {
				continue // 根目录已有明确的书名和卷号拆分。
			}
			plan[unit.rel] = Placement{prefix + title, unit.stem, "按书名和卷章标记拆分", false}
		}
	}

	for _, s := range sequences {
		switch {
		case len(sequences) > 1 && s.title != "" && !strings.EqualFold(s.title, base):
			for _, item := range s.items {
				stem := strings.TrimSpace(item.stem)
				label := stem[strings.IndexAny(stem, "0123456789"):]
				plan[item.rel] = Placement{prefix + s.title, label, "多组书名连续编号", false}
			}
		case !category && s.stems*3 >= len(unknown)*2:
			for _, item := range s.items {
				plan[item.rel] = item.under(dir, "同目录同结构连续编号")
			}
		}
	}
	if category || len(sequences) > 1 || len(named) > 1 || len(items) < 5 {
		return
	}
	known, cbz := 0, 0
	for _, item := range items {
		if plan[item.rel].Root == dir && !plan[item.rel].Standalone {
			known++
		}
		if strings.EqualFold(filepath.Ext(item.rel), ".cbz") {
			cbz++
		}
	}
	// A matching extension alone must never make a collection a single book.
	if known*10 < len(items)*8 || cbz*10 < len(items)*9 {
		return
	}
	for _, item := range items {
		if plan[item.rel].Standalone && !bookOrCopy.MatchString(item.stem) && !weakNumber.MatchString(item.stem) && !strings.EqualFold(item.stem, base) && strings.EqualFold(filepath.Ext(item.rel), ".cbz") {
			plan[item.rel] = item.under(dir, "同目录绝大多数为已识别的分话 CBZ")
		}
	}
}
