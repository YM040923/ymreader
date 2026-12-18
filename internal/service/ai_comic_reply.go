package service

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

func finalModelText(text string) string {
	for {
		text = strings.TrimSpace(text)
		if !strings.HasPrefix(text, "<think>") {
			return text
		}
		_, rest, closed := strings.Cut(text, "</think>")
		if !closed {
			return ""
		}
		text = rest
	}
}

type modelTextPart struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Thought bool   `json:"thought"`
}

func joinModelText(parts []modelTextPart) string {
	var text strings.Builder
	for _, part := range parts {
		if !part.Thought && (part.Type == "" || part.Type == "text" || part.Type == "output_text") {
			text.WriteString(part.Text)
		}
	}
	return finalModelText(text.String())
}

func chatMessageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return finalModelText(text)
	}
	var parts []modelTextPart
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	return joinModelText(parts)
}

func parseComicMetadataReply(content string) (*AICompletedMetadata, string, error) {
	content = finalModelText(content)
	start, end := strings.IndexByte(content, '{'), strings.LastIndexByte(content, '}')
	if start < 0 || end <= start {
		return nil, "", errors.New("AI 未返回漫画资料")
	}
	var obj map[string]any
	decoder := json.NewDecoder(strings.NewReader(content[start : end+1]))
	decoder.UseNumber()
	if err := decoder.Decode(&obj); err != nil || decoder.InputOffset() != int64(end-start+1) {
		return nil, "", errors.New("AI 返回的漫画资料不完整或存在多个结果")
	}
	for depth := 0; depth < 3; depth++ {
		var nested map[string]any
		for _, key := range []string{"metadata", "result", "data", "comic", "book"} {
			if value, ok := obj[key].(map[string]any); ok {
				nested = value
				break
			}
		}
		if nested == nil {
			break
		}
		obj = nested
	}
	field := func(names ...string) string {
		for _, name := range names {
			var value string
			switch raw := obj[name].(type) {
			case string:
				value = strings.TrimSpace(raw)
			case json.Number:
				if name == "year" || name == "publicationYear" || name == "年份" {
					value = raw.String()
				}
			case []any:
				var items []string
				for _, elem := range raw {
					if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
						items = append(items, strings.TrimSpace(s))
					}
				}
				value = strings.Join(items, ", ")
			}
			switch strings.ToLower(value) {
			case "", "null", "unknown", "n/a", "未知", "不详":
				continue
			}
			return value
		}
		return ""
	}
	meta := &AICompletedMetadata{
		Title:       field("title", "name", "bookTitle", "标题", "书名"),
		Author:      field("author", "authors", "artist", "作者"),
		Genre:       field("genre", "genres", "题材"),
		Description: field("description", "summary", "synopsis", "简介"),
		Language:    field("language", "lang", "语言"),
		Tags:        field("tags", "keywords", "标签"),
	}
	if year, err := strconv.Atoi(field("year", "publicationYear", "年份")); err == nil && year >= 1000 && year <= time.Now().Year()+1 {
		meta.Year = &year
	}
	if meta.Title == "" && meta.Author == "" && meta.Genre == "" && meta.Description == "" && meta.Tags == "" && meta.Year == nil {
		return nil, "", errors.New("AI 未返回可用的漫画资料")
	}
	return meta, field("group", "scanlationGroup", "汉化组"), nil
}
