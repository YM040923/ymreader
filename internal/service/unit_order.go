package service

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
	"github.com/nowen-reader/nowen-reader/internal/workmodel"
)

const (
	unitNumerals = `零〇一二两三四五六七八九十百千万`
	unitDigits   = `\d+(?:[.·・]\d+)?`
	unitTrim     = " \t\r\n　-_－—–·:：【[（(「"
)

var (
	// 只在段首、卷号或话号后认标记，不能把正文标题中的普通用词当成番外。
	unitSupplementRe = regexp.MustCompile(`(?i)^(?:附[\s_：:.-]*)?(?:` +
		`(?:卷[内內]番外|番外(?:篇|小剧场)?|外[传傳]|特[别別]篇|特典|附[录錄]|附[赠贈](?:番外|特典)?|作者寄[语語]|[后後][记記]|插[画畫]集|设定集|設定集|おまけ|加[笔筆])(?:$|[^\p{L}]|[` + unitNumerals + `])|` +
		`(?:extras?|specials?|omake|bonus|appendix|sp)(?:$|[^a-z]))`)
	unitGroupRe = regexp.MustCompile(`(?i)^(?:(vol(?:ume)?|season|part)[\s._-]*(` + unitDigits + `)|` +
		`第?\s*(` + unitDigits + `|[` + unitNumerals + `]+)\s*([卷册冊季部篇]))`)
	// 未知的拉丁前缀只用于提取排序号，不据此把原名改写为「第 N 话」。
	unitSequenceRe = regexp.MustCompile(`^(?:正篇\s*)?(?:第\s*|[A-Za-z]+[\s._#:-]*)?(` + unitDigits + `|[` + unitNumerals + `]+[话話章回集])(?:\s*[话話章回集])?`)
)

type unitOrderKey struct {
	section, volume, number, fraction string
	part                              int
	supplement                        bool
}

func isSupplementLabel(label string) bool {
	var key unitOrderKey
	key.readLabel(label, "")
	return key.supplement
}

func (k *unitOrderKey) readLabel(label, workTitle string) {
	for _, segment := range strings.Split(strings.ReplaceAll(label, "\\", "/"), "/") {
		segment = stripUnitWorkPrefix(strings.TrimSpace(segment), workTitle)
		k.readSegment(segment)
	}
}

func (k *unitOrderKey) readSegment(segment string) {
	segment = strings.TrimLeft(segment, unitTrim)
	// 卷/季可能是独立目录，也可能与话号在同一文件名中。
	for m := unitGroupRe.FindStringSubmatch(segment); m != nil; m = unitGroupRe.FindStringSubmatch(segment) {
		kind, number := strings.ToLower(m[1]), m[2]
		if kind == "" {
			kind, number = m[4], m[3]
		}
		switch kind {
		case "vol", "volume", "卷", "册", "冊":
			k.volume = normalizeUnitNumber(number)
		default:
			k.section = normalizeUnitNumber(number)
		}
		segment = strings.TrimLeft(segment[len(m[0]):], unitTrim)
	}
	if unitSupplementRe.MatchString(segment) {
		k.supplement = true
		return
	}
	if m := unitSequenceRe.FindStringSubmatch(segment); m != nil {
		n := strings.TrimRight(m[1], "话話章回集")
		integer, fraction, _ := strings.Cut(strings.ReplaceAll(strings.ReplaceAll(n, "·", "."), "・", "."), ".")
		k.number = normalizeUnitNumber(integer)
		k.fraction = strings.TrimRight(fraction, "0")
		rest := strings.TrimLeft(segment[len(m[0]):], unitTrim)
		k.part = 0
		for i, part := range []string{"上", "中", "下"} {
			if rest == part || strings.HasPrefix(rest, part+" ") || strings.HasPrefix(rest, part+"）") || strings.HasPrefix(rest, part+")") {
				k.part = i + 1
				break
			}
		}
		k.supplement = k.supplement || unitSupplementRe.MatchString(rest)
	}
}

func workUnitOrder(u *WorkUnit, workTitle string) unitOrderKey {
	label := strings.TrimSpace(u.DisplayLabel)
	key := unitOrderKey{supplement: u.Supplement}
	// 归组或回填后展示名可能只有标题。真实文件、分区和包内路径仍可提供
	// 卷号与番外标记；同名书根不是分区，不能把书名本身识别为番外。
	rel := normalizeWorkPath(u.RelativePath)
	if config.IsSupportedArchive(rel) || strings.EqualFold(path.Ext(rel), ".pdf") {
		rel = strings.TrimSuffix(rel, path.Ext(rel))
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == label || strings.EqualFold(part, workTitle) {
			continue
		}
		key.readSegment(stripUnitWorkPrefix(part, workTitle))
	}
	if u.InternalPath != "" {
		key.number, key.fraction, key.part = "", "", 0
		key.readLabel(u.InternalPath, workTitle)
	}
	if u.Title != "" && u.Title != label && !strings.EqualFold(u.Title, workTitle) {
		key.readLabel(u.Title, workTitle)
	}
	key.readLabel(label, workTitle)
	u.Supplement = key.supplement
	return key
}

func (k unitOrderKey) compare(other unitOrderKey) int {
	if k.supplement != other.supplement {
		if k.supplement {
			return 1
		}
		return -1
	}
	if c := workmodel.NaturalCompare(k.section, other.section); c != 0 {
		return c
	}
	if c := workmodel.NaturalCompare(k.volume, other.volume); c != 0 {
		return c
	}
	// 附录的独立编号不和正篇话号比较，同一卷内用原标签自然序。
	if k.supplement {
		return 0
	}
	if c := workmodel.NaturalCompare(k.number, other.number); c != 0 {
		return c
	}
	// 小数部分按位比较（9.05 < 9.1 < 9.5），不按独立整数比较。
	if c := strings.Compare(k.fraction, other.fraction); c != 0 {
		return c
	}
	return k.part - other.part
}

func sortWorkUnits(units []WorkUnit, workTitle string) {
	keys := make([]unitOrderKey, len(units))
	order := make([]int, len(units))
	for i := range units {
		keys[i] = workUnitOrder(&units[i], workTitle)
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if c := keys[a].compare(keys[b]); c != 0 {
			return c < 0
		}
		left, right := &units[a], &units[b]
		if c := workmodel.NaturalCompare(left.DisplayLabel, right.DisplayLabel); c != 0 {
			return c < 0
		}
		if left.StartPage != right.StartPage {
			return left.StartPage < right.StartPage
		}
		return left.ID < right.ID
	})
	// 按置换环搬移，避免复制整部作品的大型 WorkUnit 切片。
	for i, source := range order {
		if source == i {
			continue
		}
		first := units[i]
		j := i
		for order[j] != i {
			next := order[j]
			units[j], order[j] = units[next], j
			j = next
		}
		units[j], order[j] = first, j
	}
}
