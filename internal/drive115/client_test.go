package drive115

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return f(r)
}

func reply(body string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func mock(dir string, fn roundTrip) *Client {
	c := New(dir)
	c.rt, c.interval = fn, 0
	return c
}

const (
	deviceReply = `{"state":1,"data":{"uid":"fake-uid","qrcode":"official:opaque","sign":"s+&","time":123}}`
	confirmed   = `{"state":"1","data":{"status":2}}`
	tokenReply  = `{"state":1,"data":{"access_token":"fake-access","refresh_token":"fake-refresh","expires_in":"3600"}}`
	userReply   = `{"state":true,"data":{"user_id":18446744073709551617,"user_name":"示例"}}`
	userID      = "18446744073709551617"
	fileID      = "9007199254740993"
)

func form(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		t.Fatal("授权表单格式错误")
	}
	return r.PostForm
}

func TestAuthorizationAndReadOnlyResources(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	var challenge string
	calls := 0
	c := mock(dir, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" {
			t.Fatal("API 必须使用 HTTPS")
		}
		want := ""
		if r.URL.Host == "proapi.115.com" {
			want = "Bearer fake-access"
		}
		if r.Header.Get("Authorization") != want {
			t.Fatal("授权头错误")
		}
		switch r.URL.Host + r.URL.Path {
		case "passportapi.115.com/open/authDeviceCode":
			f := form(t, r)
			challenge = f.Get("code_challenge")
			if len(f) != 3 || f.Get("client_id") != "100195131" || f.Get("code_challenge_method") != "sha256" {
				t.Fatal("PKCE 参数错误")
			}
			return reply(deviceReply)
		case "qrcodeapi.115.com/get/status/":
			if r.Method != "GET" || r.URL.RawQuery != "sign=s%2B%26&time=123&uid=fake-uid" {
				t.Fatal("状态查询参数错误")
			}
			switch calls {
			case 2:
				return reply(`{"state":1}`)
			case 3:
				return reply(`{"state":1,"data":{"status":"1"}}`)
			}
			return reply(confirmed)
		case "passportapi.115.com/open/deviceCodeToToken":
			f := form(t, r)
			v := f.Get("code_verifier")
			digest := sha256.Sum256([]byte(v))
			if len(v) < 43 || len(v) > 128 || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge || f.Get("uid") != "fake-uid" {
				t.Fatal("PKCE 校验失败")
			}
			return reply(tokenReply)
		case "proapi.115.com/open/user/info":
			if r.Method != "GET" {
				t.Fatal("用户信息方法错误")
			}
			return reply(userReply)
		case "proapi.115.com/open/ufile/files":
			if r.Method != "GET" || r.URL.RawQuery != "cid=0&limit=2&offset=3&show_dir=1" {
				t.Fatal("分页参数错误")
			}
			return reply(`{"state":true,"count":"22","offset":3,"limit":2,"data":[
				{"fid":"8","pid":0,"fn":"目录","fc":"0","upt":10},
				{"fid":9007199254740993,"pid":"0","fn":"文件","fc":1,"pc":"fake-pick","sha1":"abc","ico":"zip","fs":"9007199254740993","upt":"20"}]}`)
		case "proapi.115.com/open/ufile/downurl":
			m, err := r.MultipartReader()
			if r.Method != "POST" || err != nil {
				t.Fatal("下载表单格式错误")
			}
			part, err := m.NextPart()
			if err != nil || part.FormName() != "pick_code" {
				t.Fatal("下载表单字段错误")
			}
			if b, err := io.ReadAll(part); err != nil || string(b) != "fake-pick" {
				t.Fatal("提取码错误")
			}
			return reply(`{"state":1,"data":{"9007199254740993":{"pick_code":"fake-pick","file_size":"9007199254740993","sha1":"abc","url":{"url":"https://download.invalid/fake"}}}}`)
		default:
			t.Fatal("出现额外请求")
			return nil, errNetwork
		}
	})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("授权前创建了目录")
	}
	if _, _, err := c.Start(ctx, " "); err == nil {
		t.Fatal("接受了空管理员")
	}
	id, qr, err := c.Start(ctx, "admin")
	if err != nil || id == "" || id == "fake-uid" || qr != "official:opaque" {
		t.Fatal("启动失败", err)
	}
	if _, _, err := c.Start(ctx, "other"); err == nil {
		t.Fatal("其他管理员替换了授权")
	}
	if _, err := c.Poll(ctx, "other", id); err == nil {
		t.Fatal("其他管理员可以轮询")
	}
	if _, err := c.Poll(ctx, "admin", "wrong"); err == nil || calls != 1 {
		t.Fatal("无效会话触发请求")
	}
	for _, want := range []string{"waiting", "scanned", "connected"} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("确认前写入了本地文件")
		}
		if got, err := c.Poll(ctx, "admin", id); err != nil || got != want {
			t.Fatalf("轮询状态 %q，应为 %q：%v", got, want, err)
		}
	}
	if _, _, err := c.Start(ctx, "admin"); err == nil {
		t.Fatal("允许重复绑定")
	}
	if _, err := c.Poll(ctx, "admin", id); err == nil || calls != 6 {
		t.Fatal("已确认的授权被重放")
	}
	st, err := os.Stat(c.path())
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatal("授权文件未正确保存")
	}
	c = mock(dir, c.rt.(roundTrip))
	if a, ok := c.Account(); !ok || a != (Account{userID, "示例"}) || calls != 6 {
		t.Fatal("账号无法从本地恢复")
	}
	if _, _, err := c.List(ctx, "wrong", "0", 3, 2); err == nil {
		t.Fatal("允许跨账号列表")
	}
	if _, err := c.Download(ctx, "wrong", fileID, "fake-pick"); err == nil || calls != 6 {
		t.Fatal("允许跨账号下载")
	}
	rows, total, err := c.List(ctx, userID, "0", 3, 2)
	if err != nil || total != 22 || len(rows) != 2 || !rows[0].Folder || rows[1] != (Entry{fileID, "0", "文件", "fake-pick", "abc", 9007199254740993, 20, false}) {
		t.Fatal("文件或分页解析失败", err)
	}
	d, err := c.Download(ctx, userID, fileID, "fake-pick")
	if err != nil || d != (DownloadInfo{"https://download.invalid/fake", "abc", 9007199254740993}) || calls != 8 {
		t.Fatal("下载信息解析失败", err)
	}
	if err := c.Disconnect(); err != nil || calls != 8 {
		t.Fatal("本地解绑失败", err)
	}
	if _, ok := mock(dir, c.rt.(roundTrip)).Account(); ok {
		t.Fatal("解绑后仍可读取账号")
	}
}

func TestSingleRefreshAndRotation(t *testing.T) {
	var wg sync.WaitGroup
	var serial sync.Mutex
	refreshes := 0
	c := mock(t.TempDir(), func(r *http.Request) (*http.Response, error) {
		if !serial.TryLock() {
			t.Error("API 调用未串行")
			return nil, errNetwork
		}
		defer serial.Unlock()
		switch r.URL.Path {
		case "/open/refreshToken":
			refreshes++
			if form(t, r).Get("refresh_token") != "old-refresh" || r.Header.Get("Authorization") != "" {
				t.Error("刷新请求错误")
			}
			return reply(tokenReply)
		case "/open/ufile/files":
			if r.Header.Get("Authorization") != "Bearer fake-access" {
				t.Error("未使用新令牌")
			}
			return reply(`{"state":true,"count":0,"data":[]}`)
		default:
			t.Error("意外的请求")
			return nil, errNetwork
		}
	})
	c.bound = &binding{Account{userID, "示例"}, tokens{"old-access", "old-refresh", time.Now().Add(10 * time.Second)}}
	if err := c.save(c.bound); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := c.List(context.Background(), userID, "0", 0, 2); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, err := c.load()
	if err != nil || refreshes != 1 || b.Refresh != "fake-refresh" || b.Access != "fake-access" {
		t.Fatal("刷新未单飞或新令牌未保存")
	}
}

func TestDisconnectDuringConfirmation(t *testing.T) {
	started := make(chan struct{})
	dir := filepath.Join(t.TempDir(), "private")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := mock(dir, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/open/authDeviceCode":
			return reply(deviceReply)
		case "/get/status/":
			return reply(confirmed)
		case "/open/deviceCodeToToken":
			close(started)
			<-r.Context().Done()
			return reply(tokenReply)
		default:
			t.Error("解绑后仍有请求")
			return nil, errNetwork
		}
	})
	id, _, err := c.Start(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan string, 1)
	go func() {
		state, err := c.Poll(ctx, "admin", id)
		if err != nil {
			t.Error(err)
		}
		result <- state
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("未开始确认")
	}
	if _, err := c.Poll(ctx, "admin", id); err != errBusy {
		t.Fatal("并发确认未被拒绝")
	}
	if err := c.Disconnect(); err != nil || <-result != "cancelled" {
		t.Fatal("未取消确认")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("取消后仍有写入")
	}
}

func TestExpiredAndCancelled(t *testing.T) {
	for _, want := range []string{"expired", "cancelled"} {
		ctx := context.Background()
		c := mock(t.TempDir(), func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/open/authDeviceCode" {
				return reply(deviceReply)
			}
			if want == "expired" {
				t.Fatal("本地已过期仍发请求")
			}
			return reply(`{"state":1,"data":{"status":"-2"}}`)
		})
		id, _, err := c.Start(ctx, "admin")
		if err != nil || time.Until(c.pending.deadline) > 4*time.Minute {
			t.Fatal("授权时限错误")
		}
		if want == "expired" {
			c.pending.deadline = time.Now()
		}
		if state, err := c.Poll(ctx, "admin", id); err != nil || state != want || c.pending != nil {
			t.Fatal("授权终止状态错误")
		}
	}
}

func TestFailuresStopAndRedact(t *testing.T) {
	for _, status := range []int{0, 200, 302, 401, 403, 429} {
		calls := 0
		c := mock(t.TempDir(), func(r *http.Request) (*http.Response, error) {
			calls++
			if status == 0 {
				return nil, errors.New("https://private.invalid/fake-access")
			}
			resp, _ := reply(`{"state":false,"message":"private fake-access"}`)
			resp.StatusCode = status
			resp.Header = http.Header{"Location": {"https://private.invalid/"}}
			return resp, nil
		})
		c.bound = &binding{Account{userID, "private"}, tokens{"fake-access", "fake-refresh", time.Now().Add(time.Hour)}}
		for i := 0; i < 2; i++ {
			_, _, err := c.List(context.Background(), userID, "0", 0, 1)
			if err == nil || strings.ContainsAny(err.Error(), "/0123456789abcdefghijklmnopqrstuvwxyz") {
				t.Fatal("错误未脱敏")
			}
		}
		if calls != 1 {
			t.Fatal("失败后发生重试、重定向或缺少退避")
		}
	}
}
