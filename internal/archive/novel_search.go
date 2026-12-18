package archive

import (
	"errors"
	"strings"
)

// NovelSearchText reads a virtual chapter in ListEntries order. TXT and MOBI
// already have dense chapter indexes; looking up every name would be quadratic.
// The caller holds the reader for the entire scan.
func NovelSearchText(reader Reader, index int) (string, error) {
	switch r := reader.(type) {
	case *txtReader:
		if index >= 0 && index < len(r.chapters) {
			m := r.chapters[index]
			return strings.TrimSpace(r.text[m.byteOffset : m.byteOffset+m.byteLength]), nil
		}
	case *mobiReader:
		if index >= 0 && index < len(r.chapters) {
			return r.chapters[index].textContent, nil
		}
	case *epubReader:
		if index >= 0 && index < len(r.chapters) {
			ch, err := r.loadChapter(index)
			if err != nil {
				return "", err
			}
			return ch.content, nil
		}
	case *htmlReader:
		if index == 0 {
			return extractTextFromXHTML(extractHtmlBody(r.content)), nil
		}
	}
	return "", errors.New("invalid novel chapter")
}
