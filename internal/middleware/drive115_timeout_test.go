package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestDrive115Deadlines(t *testing.T) {
	const ordinary = 30 * time.Second
	for _, tc := range []struct {
		route, path string
		want        time.Duration
	}{
		{"/api/admin/drive115/authorize/check", "/api/admin/drive115/authorize/check", 2 * time.Minute},
		{"/nas/api/admin/drive115/status", "/nas/api/admin/drive115/status", ordinary},
		{"/api/comics/:id/pages", "/api/comics/c115_32/pages", 2 * time.Minute},
		{"/nas/upstream/api/comics/:id/page/:pageIndex", "/nas/upstream/api/comics/c115_1/page/0", 2 * time.Minute},
		{"/api/comics/:id/pages", "/api/comics/local/pages", ordinary},
		{"/api/comics/:id/favorite", "/api/comics/c115_32/favorite", ordinary},
		{"/api/comics/:id/thumbnail", "/api/comics/c115_32/thumbnail", ordinary},
	} {
		t.Run(tc.path, func(t *testing.T) {
			r := gin.New()
			r.Use(RequestTimeout(ordinary))
			r.POST(tc.route, func(c *gin.Context) {
				deadline, ok := c.Request.Context().Deadline()
				if left := time.Until(deadline); !ok || left > tc.want || left < tc.want-time.Second {
					t.Errorf("deadline: %v, want %v", left, tc.want)
				}
				c.Status(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, nil))
			if w.Code != http.StatusNoContent {
				t.Fatal(w.Code)
			}
		})
	}
}
