package workmodel

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nowen-reader/nowen-reader/internal/config"
)

var (
	chineseChapterPattern        = regexp.MustCompile(`(?i)第\s*[零〇一二三四五六七八九十百千万两\d]+(?:\.\d+)?\s*(?:话|話|卷|回|章|册|冊)`)
	chineseChapterReversePattern = regexp.MustCompile(`(?:^|[\s　._:：·—（(【\[「-])[话話卷回章册冊]\s*[零〇一二三四五六七八九十百千万两\d]+`)
	chineseNumberedUnitPattern   = regexp.MustCompile(`(?i)^第\s*[零〇一二三四五六七八九十百千万两\d]+(?:\.\d+)?(?:\s*(?:话|話|卷|回|章|册|冊).+|[\s._-]+.+)$`)
	englishUnitPattern           = regexp.MustCompile(`(?i)(?:^|[\s._-])(?:ch(?:apter)?|vol(?:ume)?|ep(?:isode)?)\.?\s*\d+`)
	rootLevelUnitPattern         = regexp.MustCompile(`(?i)^(.+?)[\s._-]+((?:第\s*[零〇一二三四五六七八九十百千万两\d]+\s*(?:话|話|卷|回|章|册|冊).*)|(?:(?:ch(?:apter)?|vol(?:ume)?|ep(?:isode)?)\.?\s*\d+.*))$`)
	sectionPattern               = regexp.MustCompile(`(?i)^(?:第\s*[零〇一二三四五六七八九十百千万两\d]+\s*(?:季|部|篇)|season\s*\d+|part\s*\d+|正传|前传|后传|特别篇|special|extras?)$`)
)

func SplitAtDepth(rel, title string, depth int) (root, label string, standalone bool) {
	if depth < 1 {
		return SplitWorkRoot(rel, title)
	}
	parts := strings.Split(rel, "/")
	last := parts[len(parts)-1]
	file := config.IsSupportedArchive(last) || strings.EqualFold(filepath.Ext(last), ".pdf")
	if file {
		parts[len(parts)-1] = strings.TrimSuffix(last, filepath.Ext(last))
	}
	if len(parts) <= depth {
		return strings.Join(parts, "/"), "全文", true
	}
	return strings.Join(parts[:depth], "/"), strings.Join(parts[depth:], " / "), false
}

func SplitWorkRoot(rel, title string) (root, itemLabel string, standaloneFile bool) {
	parts := strings.Split(rel, "/")
	if len(parts) == 0 {
		return "", strings.TrimSpace(title), false
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	isFile := config.IsSupportedArchive(last) || strings.EqualFold(filepath.Ext(last), ".pdf")
	if isFile {
		stem := strings.TrimSuffix(last, filepath.Ext(last))
		if len(parts) == 1 {
			if matches := rootLevelUnitPattern.FindStringSubmatch(stem); len(matches) == 3 {
				return strings.TrimSpace(matches[1]), strings.TrimSpace(matches[2]), false
			}
			return stem, "全文", true
		}
		parentParts := parts[:len(parts)-1]
		if strings.EqualFold(strings.TrimSpace(stem), strings.TrimSpace(parentParts[len(parentParts)-1])) {
			return strings.Join(parentParts, "/"), "全文", true
		}
		if rootParts := trimSectionParents(parentParts); len(rootParts) < len(parentParts) {
			labelParts := append(append([]string(nil), parentParts[len(rootParts):]...), stem)
			return strings.Join(rootParts, "/"), strings.Join(labelParts, " / "), false
		}
		if archiveNameLooksLikeUnit(stem, parentParts[len(parentParts)-1]) {
			rootParts := trimSectionParents(parentParts)
			labelParts := append(append([]string(nil), parentParts[len(rootParts):]...), stem)
			return strings.Join(rootParts, "/"), strings.Join(labelParts, " / "), false
		}
		standaloneParts := append(append([]string(nil), parentParts...), stem)
		return strings.Join(standaloneParts, "/"), "全文", true
	}
	if len(parts) >= 2 {
		parentParts := parts[:len(parts)-1]
		rootParts := trimSectionParents(parentParts)
		labelParts := parts[len(rootParts):]
		return strings.Join(rootParts, "/"), strings.Join(labelParts, " / "), false
	}
	return parts[0], strings.TrimSpace(title), false
}

func trimSectionParents(parts []string) []string {
	end := len(parts)
	for end > 1 && sectionPattern.MatchString(strings.TrimSpace(parts[end-1])) {
		end--
	}
	return parts[:end]
}

func archiveNameLooksLikeUnit(stem, parentBase string) bool {
	if isCategoryLikeWorkWrapper(parentBase) {
		return false
	}
	return LooksLikeUnitLabel(stem)
}

func LooksLikeUnitLabel(value string) bool {
	return IsChapterUnitLabel(value) || IsSectionLabel(value)
}

func IsChapterUnitLabel(value string) bool {
	name := strings.TrimSpace(value)
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	if chineseChapterPattern.MatchString(name) || chineseChapterReversePattern.MatchString(name) || chineseNumberedUnitPattern.MatchString(name) || englishUnitPattern.MatchString(name) {
		return true
	}
	for _, marker := range []string{"序章", "终章", "終章", "番外", "特典", "后记", "後記", "extra", "prologue", "epilogue"} {
		if strings.Contains(lower, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

func IsSectionLabel(value string) bool {
	return sectionPattern.MatchString(strings.TrimSpace(value))
}

func isCategoryLikeWorkWrapper(name string) bool {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, "format-") {
		return true
	}
	switch name {
	case "国漫", "大陆漫画", "日漫", "韩漫", "漫画", "manga", "comic", "comics", "pdf", "nowen":
		return true
	default:
		return false
	}
}
