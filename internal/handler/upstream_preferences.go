package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// The app and web reader own separate mode/direction keys. Replace only the
// fields in the original client's scope, never reset an entire native layer.
var upstreamLayoutKeys = map[string]string{
	"mode": "appMode", "direction": "appDirection", "fitMode": "fitMode",
	"doubleCoverAlone": "doubleCoverAlone", "doublePageNoGap": "doublePageNoGap",
}

var upstreamNovelKeys = map[string]string{
	"fontSize": "fontSize", "lineHeight": "lineHeight", "theme": "theme",
	"fontFamily": "font", "paddingLevel": "padding", "pageMode": "appPageMode",
}

var upstreamComicKeys = func() map[string]string {
	keys := map[string]string{
		"showPageNumber": "showPageNumber", "autoPageInterval": "autoPageInterval",
		"pageFlipEffect": "pageFlipEffect", "pageFlipSound": "upstreamPageFlipSound",
	}
	for k, v := range upstreamLayoutKeys {
		keys[k] = v
	}
	return keys
}()

func upstreamPreferenceValue(key string, v any) bool {
	if !validSetting(key, v) || v == nil {
		return false
	}
	n, number := v.(float64)
	switch key {
	case "mode":
		return v == "single" || v == "double" || v == "webtoon"
	case "direction":
		return v == "rtl" || v == "ltr" || v == "ttb"
	case "fitMode":
		return v == "width" || v == "height" || v == "container"
	case "pageFlipEffect":
		return v == "none" || v == "realistic"
	case "autoPageInterval":
		return number && n >= 0 && n <= 30 && n == float64(int(n))
	case "fontSize":
		return number && n >= 12 && n <= 32
	case "lineHeight":
		return number && n >= 1.2 && n <= 3
	case "theme":
		return v == "day" || v == "night" || v == "green" || v == "gray" || v == "white"
	case "fontFamily":
		return v == "system" || v == "serif" || v == "sans" || v == "kai" || v == "mono"
	case "paddingLevel":
		return v == "compact" || v == "standard" || v == "wide"
	case "pageMode":
		return v == "scroll" || v == "swipe"
	default:
		_, ok := v.(bool)
		return ok
	}
}

func upstreamPreferences(c *gin.Context) {
	user := readerAccount(c)
	if user == "" {
		return
	}
	if c.Request.Method == http.MethodGet {
		getUpstreamPreferences(c, user)
		return
	}
	var req struct {
		Scope string         `json:"scope"`
		Prefs map[string]any `json:"prefs"`
	}
	if c.Request.Method == http.MethodDelete {
		req.Scope = c.Query("scope")
	} else {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
		if c.ShouldBindJSON(&req) != nil || req.Prefs == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid preferences payload"})
			return
		}
	}
	kind, scope, keys := "comic", "global", upstreamLayoutKeys
	raw := strings.TrimSpace(req.Scope)
	switch {
	case raw == "global_comic":
		keys = upstreamComicKeys
	case raw == "global_novel":
		kind, keys = "novel", upstreamNovelKeys
	case strings.HasPrefix(raw, "series:"):
		scope = "work:" + strings.TrimPrefix(raw, "series:")
	case strings.HasPrefix(raw, "comic:"+upstreamUnitPrefix):
		if _, unit := upstreamChapterByID(c, strings.TrimPrefix(raw, "comic:")); unit != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "A chapter override cannot be applied to the entire file or work"})
		}
		return
	case strings.HasPrefix(raw, "comic:"):
		scope = raw
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid reader preference scope"})
		return
	}
	if !allowPreferenceScope(c, user, scope) {
		return
	}
	values := make(map[string]any, len(keys))
	for _, native := range keys {
		values[native] = nil
	}
	for key, value := range req.Prefs {
		native, ok := keys[key]
		if !ok || !upstreamPreferenceValue(key, value) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "Unsupported reader preference or value", "field": key})
			return
		}
		values[native] = value
	}
	if _, err := store.ReaderPreferences(user, kind, scope, &store.ReaderPreferencePatch{Values: values}); err != nil {
		writeWorkReadError(c, err)
		return
	}
	result := gin.H{"success": true}
	if _, ok := req.Prefs["pageFlipSound"]; ok {
		result["upstreamOnly"] = []string{"pageFlipSound"}
	}
	c.JSON(http.StatusOK, result)
}

func getUpstreamPreferences(c *gin.Context, user string) {
	comic, series := strings.TrimSpace(c.Query("comicId")), strings.TrimSpace(c.Query("seriesId"))
	result := gin.H{"seriesOverride": nil, "comicOverride": nil}
	var unsupported []string
	if strings.HasPrefix(comic, upstreamUnitPrefix) {
		work, unit := upstreamChapterByID(c, comic)
		if unit == nil {
			return
		}
		if series == "" {
			series = work.ID
		}
		comic = ""
		unsupported = append(unsupported, "chapterOverride")
	}
	resolved := make(map[string]any)
	for _, layer := range []struct {
		name, kind, scope string
		keys              map[string]string
	}{
		{"globalComic", "comic", "global", upstreamComicKeys},
		{"globalNovel", "novel", "global", upstreamNovelKeys},
		{"seriesOverride", "comic", "work:" + series, upstreamLayoutKeys},
		{"comicOverride", "comic", "comic:" + comic, upstreamLayoutKeys},
	} {
		if layer.scope == "work:" || layer.scope == "comic:" {
			continue
		}
		if !allowPreferenceScope(c, user, layer.scope) {
			return
		}
		values, err := store.ReaderPreferences(user, layer.kind, layer.scope, nil)
		if err != nil {
			writeWorkReadError(c, err)
			return
		}
		prefs := make(map[string]any)
		for key, native := range layer.keys {
			v := values[native]
			if v == nil && strings.HasPrefix(native, "app") {
				v = values["web"+strings.TrimPrefix(native, "app")]
			}
			if v == nil {
				continue
			}
			if !upstreamPreferenceValue(key, v) {
				unsupported = append(unsupported, layer.name+"."+key)
				continue
			}
			prefs[key] = v
			if layer.kind == "comic" {
				resolved[key] = v
			}
		}
		if layer.scope == "global" || len(prefs) > 0 {
			result[layer.name] = prefs
		}
	}
	result["resolvedComic"] = resolved
	if len(unsupported) != 0 {
		result["unsupported"] = unsupported
	}
	c.JSON(http.StatusOK, result)
}
