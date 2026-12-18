package handler

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

// ExportHandler 处理数据导出相关的API请求。
type ExportHandler struct{}

// NewExportHandler 创建新的导出处理器。
func NewExportHandler() *ExportHandler {
	return &ExportHandler{}
}

func exportDownload(c *gin.Context, name, contentType string, write func(*bufio.Writer, *store.ReadingExport) error) {
	c.Header("Cache-Control", "private, no-store")
	uid := getUserID(c)
	if uid == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}
	data, err := store.NewReadingExport(uid)
	if err == nil {
		filename := fmt.Sprintf(name, time.Now().Format("2006-01-02"))
		c.Header("Content-Disposition", "attachment; filename="+filename)
		c.Header("Content-Type", contentType+"; charset=utf-8")
		w := bufio.NewWriter(c.Writer)
		if err = write(w, data); err == nil {
			err = w.Flush()
		}
	}
	if err != nil {
		log.Printf("[Export] %v", err)
		// 响应开始后不能再向下载内容追加 JSON 错误。
		if !c.Writer.Written() {
			c.Header("Content-Disposition", "")
			c.Header("Content-Type", "")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "导出失败"})
		}
	}
}

// ExportJSON 保留原摘要，另以 readingSessions 输出全部会话。
func (h *ExportHandler) ExportJSON(c *gin.Context) {
	exportDownload(c, "nowen-reader-export-%s.json", "application/json", writeExportJSON)
}

func writeExportJSON(w *bufio.Writer, data *store.ReadingExport) error {
	now := time.Now()
	stats, err := data.Stats(now)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, `{"exportedAt":%q,"version":"1.0"`, now.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	total := 0
	if err := exportArray(w, "comics", func(emit func(store.ComicListItem) error) error {
		return data.Comics(func(item store.ComicListItem) error {
			total++
			return emit(item)
		})
	}); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, `,"totalComics":%d`, total); err != nil {
		return err
	}
	if err := exportArray(w, "tags", data.Tags); err != nil {
		return err
	}
	if err := exportArray(w, "categories", data.Categories); err != nil {
		return err
	}
	if err := exportArray(w, "bookmarks", data.Bookmarks); err != nil {
		return err
	}
	if err := exportArray(w, "readingSessions", func(emit func(store.RecentSessionItem) error) error {
		return data.Sessions(func(s store.RecentSessionItem) error {
			if s.Duration > 0 && len(stats.RecentSessions) < 50 {
				stats.RecentSessions = append(stats.RecentSessions, s)
			}
			return emit(s)
		})
	}); err != nil {
		return err
	}
	if _, err := w.WriteString(`,"readingStats":`); err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(stats); err != nil {
		return err
	}
	return w.WriteByte('}')
}

func exportArray[T any](w *bufio.Writer, key string, walk func(func(T) error) error) error {
	if _, err := fmt.Fprintf(w, `,%q:[`, key); err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	first := true
	err := walk(func(item T) error {
		if !first {
			if err := w.WriteByte(','); err != nil {
				return err
			}
		}
		first = false
		return enc.Encode(item)
	})
	if err != nil {
		return err
	}
	return w.WriteByte(']')
}

func exportCSV(c *gin.Context, name string, header []string, rows func(*csv.Writer, *store.ReadingExport) error) {
	exportDownload(c, name, "text/csv", func(out *bufio.Writer, data *store.ReadingExport) error {
		// Excel 依靠 BOM 识别 UTF-8。
		if _, err := out.WriteString("\uFEFF"); err != nil {
			return err
		}
		w := csv.NewWriter(out)
		if err := w.Write(header); err != nil {
			return err
		}
		if err := rows(w, data); err != nil {
			return err
		}
		w.Flush()
		return w.Error()
	})
}

// ExportCSV 导出当前账号可见的所有阅读会话。
func (h *ExportHandler) ExportCSV(c *gin.Context) {
	exportCSV(c, "nowen-reader-sessions-%s.csv", []string{
		"会话ID", "漫画ID", "漫画标题", "开始时间", "结束时间", "时长(秒)", "起始页", "结束页",
	}, func(w *csv.Writer, data *store.ReadingExport) error {
		return data.Sessions(func(s store.RecentSessionItem) error {
			return w.Write([]string{
				strconv.Itoa(s.ID), s.ComicID, s.ComicTitle, s.StartedAt, exportValue(s.EndedAt),
				strconv.Itoa(s.Duration), strconv.Itoa(s.StartPage), strconv.Itoa(s.EndPage),
			})
		})
	})
}

func exportValue[T int | string](v *T) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(*v)
}

func exportProgress(item store.ComicListItem) int {
	if item.ReadingStatus == "finished" {
		return 100
	}
	// 页码从零开始；仅收藏、评分或清空进度时的默认 0 不代表读过第一页。
	if item.PageCount <= 0 || item.LastReadPage < 0 || (item.LastReadPage == 0 && item.LastReadAt == nil) {
		return 0
	}
	if item.LastReadPage >= item.PageCount-1 {
		return 100
	}
	return (item.LastReadPage + 1) * 100 / item.PageCount
}

// ExportComicsCSV 导出文件清单和当前账号的个人状态。
func (h *ExportHandler) ExportComicsCSV(c *gin.Context) {
	exportCSV(c, "nowen-reader-comics-%s.csv", []string{
		"ID", "标题", "文件名", "作者", "出版社", "年份",
		"类型", "语言", "页数", "文件大小(bytes)",
		"阅读进度(%)", "总阅读时长(秒)", "评分", "收藏",
		"标签", "分类", "添加时间", "最后阅读时间", "题材", "阅读状态", "书库ID", "相对路径",
	}, func(w *csv.Writer, data *store.ReadingExport) error {
		return data.Comics(func(item store.ComicListItem) error {
			var tags, cats []string
			for _, tag := range item.Tags {
				tags = append(tags, tag.Name)
			}
			for _, cat := range item.Categories {
				cats = append(cats, cat.Name)
			}
			fav := "否"
			if item.IsFavorite {
				fav = "是"
			}
			return w.Write([]string{
				item.ID, item.Title, item.Filename, item.Author, item.Publisher, exportValue(item.Year),
				item.ComicType, item.Language, strconv.Itoa(item.PageCount), strconv.FormatInt(item.FileSize, 10),
				strconv.Itoa(exportProgress(item)), strconv.Itoa(item.TotalReadTime), exportValue(item.Rating), fav,
				strings.Join(tags, "; "), strings.Join(cats, "; "), item.AddedAt, exportValue(item.LastReadAt),
				item.Genre, item.ReadingStatus, item.LibraryID, item.RelativePath,
			})
		})
	})
}
