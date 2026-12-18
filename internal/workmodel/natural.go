package workmodel

import (
	"strconv"
	"strings"
	"unicode"
)

func NaturalCompare(a, b string) int {
	if a == b {
		return 0
	}
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	for ia, ib := 0, 0; ia < len(ra) && ib < len(rb); {
		na, ja, aIsNumber := readNaturalNumber(ra, ia)
		nb, jb, bIsNumber := readNaturalNumber(rb, ib)
		if aIsNumber && bIsNumber {
			if na < nb {
				return -1
			}
			if na > nb {
				return 1
			}
			ia, ib = ja, jb
			continue
		}
		if ra[ia] != rb[ib] {
			return int(ra[ia] - rb[ib])
		}
		ia++
		ib++
	}
	return len(ra) - len(rb)
}

func readNaturalNumber(value []rune, start int) (uint64, int, bool) {
	if start >= len(value) {
		return 0, start, false
	}
	if unicode.IsDigit(value[start]) {
		end := start
		for end < len(value) && unicode.IsDigit(value[end]) {
			end++
		}
		number, err := strconv.ParseUint(string(value[start:end]), 10, 64)
		return number, end, err == nil
	}
	if !isChineseNumberRune(value[start]) {
		return 0, start, false
	}
	end := start
	for end < len(value) && isChineseNumberRune(value[end]) {
		end++
	}
	number, ok := parseChineseNaturalNumber(string(value[start:end]))
	return number, end, ok
}

func isChineseNumberRune(value rune) bool {
	return strings.ContainsRune("零〇一二两三四五六七八九十百千万", value)
}

func parseChineseNaturalNumber(value string) (uint64, bool) {
	digits := map[rune]uint64{
		'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2,
		'三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	var total, section, current uint64
	seen := false
	for _, char := range value {
		if digit, ok := digits[char]; ok {
			current = digit
			seen = true
			continue
		}
		var unit uint64
		switch char {
		case '十':
			unit = 10
		case '百':
			unit = 100
		case '千':
			unit = 1000
		case '万':
			if current == 0 && section == 0 {
				section = 1
			} else {
				section += current
			}
			total += section * 10000
			section, current = 0, 0
			seen = true
			continue
		default:
			return 0, false
		}
		if current == 0 {
			current = 1
		}
		section += current * unit
		current = 0
		seen = true
	}
	return total + section + current, seen
}
