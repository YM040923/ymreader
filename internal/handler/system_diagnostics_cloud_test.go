package handler

import (
	"errors"
	"strings"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/store"
)

func TestCloudLibraryDiagnosticUsesLocalBindingOnly(t *testing.T) {
	source := store.Drive115Source{LibraryID: "d115_hidden", Account: "12345", Folder: "888", Enabled: true}
	pending, disabled := source, source
	pending.NeedsSync, disabled.Enabled = true, false
	for _, c := range []struct {
		source  store.Drive115Source
		account string
		err     error
		status  string
		label   string
	}{
		{source, source.Account, nil, "ok", "未联网"},
		{disabled, "", nil, "ok", "停用"},
		{source, "", nil, "warning", "绑定"},
		{source, "456", nil, "warning", "不同"},
		{pending, source.Account, nil, "warning", "首次同步"},
		{store.Drive115Source{}, source.Account, nil, "error", "不完整"},
		{source, source.Account, errors.New("secret"), "error", "读取"},
	} {
		item := driveLibraryCheck("日本漫画", 2, c.source, c.account, c.err)
		if item.Status != c.status || !strings.Contains(item.Message, c.label) || item.Name != "115 网盘 · 日本漫画" {
			t.Fatalf("unexpected cloud diagnostic: %+v", item)
		}
		for _, raw := range []string{source.LibraryID, source.Account, "secret", "Docker", "ym115:"} {
			if strings.Contains(item.ID+item.Name+item.Detail+item.Hint+item.Message, raw) {
				t.Fatalf("unexpected detail: %+v", item)
			}
		}
	}
}
