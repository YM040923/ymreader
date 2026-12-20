package service

import (
	"encoding/json"
	"testing"
)

func TestComicMetadataReplyPartsAndAliases(t *testing.T) {
	var parts = []modelTextPart{
		{Thought: true, Text: "discard"},
		{Type: "reasoning", Text: "discard"},
		{Type: "text", Text: "```json\n{\"data\":{\"metadata\":{"},
		{Type: "output_text", Text: `"书名":"山海手记","authors":["林岚","鹿川"],"genres":["冒险","奇幻"],"keywords":["山野","日常"],"publicationYear":"2020","scanlationGroup":"排版组"}}}`},
	}
	encoded, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	content := chatMessageText(encoded)
	if content != joinModelText(parts[2:]) {
		t.Fatal("non-answer content mixed into text")
	}
	data, group, err := parseComicMetadataReply(content)
	if err != nil || group != "排版组" || data.Title != "山海手记" || data.Author != "林岚, 鹿川" || data.Year == nil || *data.Year != 2020 || data.Tags != "山野, 日常" || data.Genre != "冒险, 奇幻" {
		t.Fatalf("metadata=%+v group=%s err=%v", data, group, err)
	}
	data, _, err = parseComicMetadataReply(`<think>{"title":"discard"}</think>{"title":"正文","year":2021}`)
	if err != nil || data.Title != "正文" || data.Year == nil || *data.Year != 2021 {
		t.Fatalf("metadata=%+v err=%v", data, err)
	}
}

func TestComicMetadataRejectsEmptyAndPartial(t *testing.T) {
	for _, raw := range []string{"", "{}", "null", `{"title":"未知","year":9999}`, `<think>{"title":"discard"}`, `{"title":"truncated"`, `{"title":"a"}{"title":"b"}`, `{"result":{"title":"missing end"}`} {
		if data, _, err := parseComicMetadataReply(raw); err == nil || data != nil {
			t.Fatalf("accepted invalid metadata %s", raw)
		}
	}
	for _, raw := range []string{`null`, `[]`, `"  "`, `[{"type":"reasoning","text":"discard"}]`} {
		if chatMessageText(json.RawMessage(raw)) != "" {
			t.Fatalf("accepted non-answer: %s", raw)
		}
	}
}
