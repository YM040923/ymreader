// Package drive115 implements the read-only part of the official 115 Open API.
package drive115

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	appID      = "100195131"
	passport   = "https://passportapi.115.com/open/"
	deviceAPI  = passport + "authDeviceCode"
	statusAPI  = "https://qrcodeapi.115.com/get/status/"
	tokenAPI   = passport + "deviceCodeToToken"
	refreshAPI = passport + "refreshToken"
	pro        = "https://proapi.115.com/open/"
	userAPI    = pro + "user/info"
	filesAPI   = pro + "ufile/files"
	downAPI    = pro + "ufile/downurl"
)

var (
	errAccount  = errors.New("未绑定此网盘账号")
	errBusy     = errors.New("正在处理其他请求，请稍后再试")
	errInput    = errors.New("网盘请求参数无效")
	errStorage  = errors.New("本地授权文件读写失败，请检查私有目录")
	errStopped  = errors.New("网盘请求已取消或超时")
	errNetwork  = errors.New("无法连接网盘，请稍后再试")
	errResponse = errors.New("网盘返回的数据无效")
	errDenied   = errors.New("网盘拒绝请求，请检查授权或访问权限")
	errRate     = errors.New("网盘请求过于频繁，请稍后再试")
)

type Account struct {
	ID   string
	Name string
}

type Entry struct {
	ID, Parent, Name, PickCode, SHA1 string
	Size, Updated                    int64
	Folder                           bool
}

// DownloadInfo contains a temporary URL for backend use only.
type DownloadInfo struct {
	URL, SHA1 string
	Size      int64
}

// Client should be shared by all callers using the same private directory.
type Client struct {
	dir string
	rt  http.RoundTripper

	// The gate spans a whole operation, including refresh and token rotation.
	gate     chan struct{}
	interval time.Duration
	next     time.Time
	backoff  time.Time

	// Local account access and cancellation never wait for a long poll.
	mu      sync.Mutex
	stop    context.CancelFunc
	pending *authorization
	bound   *binding
	loadErr error
}

func New(dir string) *Client {
	return NewWithTransport(dir, &http.Transport{DisableKeepAlives: true})
}

func NewWithTransport(dir string, rt http.RoundTripper) *Client {
	c := &Client{
		dir:      dir,
		rt:       rt,
		gate:     make(chan struct{}, 1),
		interval: time.Second,
	}
	c.bound, c.loadErr = c.load()
	return c
}

func (c *Client) Account() (Account, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bound == nil {
		return Account{}, false
	}
	return c.bound.Account, true
}

// Authorizations cannot queue duplicate polls. Resource calls may wait for a
// refresh, then use its saved result. Only the gate holder can install a stop.
func (c *Client) begin(ctx context.Context, wait bool) (context.Context, func(), error) {
	if ctx.Err() != nil {
		return nil, nil, errStopped
	}
	if wait {
		select {
		case c.gate <- struct{}{}:
		case <-ctx.Done():
			return nil, nil, errStopped
		}
	} else {
		select {
		case c.gate <- struct{}{}:
		default:
			return nil, nil, errBusy
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.stop = cancel
	c.mu.Unlock()
	return ctx, func() {
		cancel()
		c.mu.Lock()
		c.stop = nil
		c.mu.Unlock()
		<-c.gate
	}, nil
}

// text preserves numeric identifiers verbatim, including values beyond int64.
type text string

func (s *text) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, (*string)(s))
	}
	var n json.Number
	if json.Unmarshal(b, &n) != nil {
		return errResponse
	}
	*s = text(n)
	return nil
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

type envelope struct {
	State json.RawMessage `json:"state"`
	Code  json.RawMessage `json:"code"`
	Count json.Number     `json:"count"`
	Data  json.RawMessage `json:"data"`
}

func request(ctx context.Context, endpoint string, args url.Values, bearer string) (*http.Request, error) {
	method, contentType := http.MethodGet, ""
	var body io.Reader
	switch endpoint {
	case deviceAPI, tokenAPI, refreshAPI:
		method, contentType = http.MethodPost, "application/x-www-form-urlencoded"
		body = strings.NewReader(args.Encode())
	case downAPI:
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		if w.WriteField("pick_code", args.Get("pick_code")) != nil || w.Close() != nil {
			return nil, errInput
		}
		method, contentType, body = http.MethodPost, w.FormDataContentType(), &buf
	case statusAPI, filesAPI:
		endpoint += "?" + args.Encode()
	case userAPI:
	default:
		return nil, errInput
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errInput
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return req, nil
}

// call runs under the gate. A single RoundTrip never follows redirects. Do not
// propagate transport, parsing or provider errors: any of them may hold secrets.
func (c *Client) call(ctx context.Context, endpoint string, args url.Values, bearer string) (out envelope, err error) {
	if time.Now().Before(c.backoff) {
		return envelope{}, errBusy
	}
	if d := time.Until(c.next); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return envelope{}, errStopped
		case <-timer.C:
		}
	}
	if ctx.Err() != nil {
		return envelope{}, errStopped
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := request(ctx, endpoint, args, bearer)
	if err != nil {
		return envelope{}, err
	}
	defer func() {
		c.next = time.Now().Add(c.interval)
		switch err {
		case errRate, errDenied:
			c.backoff = time.Now().Add(time.Minute)
		case errNetwork, errResponse:
			c.backoff = time.Now().Add(5 * time.Second)
		}
	}()
	resp, err := c.rt.RoundTrip(req)
	if err != nil {
		if ctx.Err() != nil {
			return envelope{}, errStopped
		}
		return envelope{}, errNetwork
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return envelope{}, errDenied
	case http.StatusTooManyRequests:
		return envelope{}, errRate
	case http.StatusOK:
	default:
		return envelope{}, errNetwork
	}
	const maxBody = 8 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if ctx.Err() != nil {
		return envelope{}, errStopped
	}
	if err != nil || len(b) > maxBody || json.Unmarshal(b, &out) != nil {
		return envelope{}, errResponse
	}
	switch string(out.State) {
	case "1", `"1"`, "true":
		return out, nil
	case "0", `"0"`, "false":
		if string(out.Code) == "429" || string(out.Code) == `"429"` {
			return envelope{}, errRate
		}
		return envelope{}, errDenied
	default:
		return envelope{}, errResponse
	}
}

func (c *Client) resource(ctx context.Context, accountID, endpoint string, args url.Values) (envelope, error) {
	c.mu.Lock()
	b, loadErr := c.bound, c.loadErr
	c.mu.Unlock()
	if loadErr != nil {
		return envelope{}, loadErr
	}
	if b == nil || accountID != b.Account.ID {
		return envelope{}, errAccount
	}
	ctx, done, err := c.begin(ctx, true)
	if err != nil {
		return envelope{}, err
	}
	defer done()
	c.mu.Lock()
	current := c.bound == b
	c.mu.Unlock()
	if !current {
		return envelope{}, errAccount
	}
	if !time.Now().Add(time.Minute).Before(b.Expires) {
		if err := c.refresh(ctx, b); err != nil {
			return envelope{}, err
		}
	}
	return c.call(ctx, endpoint, args, b.Access)
}

func (c *Client) List(ctx context.Context, accountID, folderID string, offset, limit int) ([]Entry, int, error) {
	if !digits(folderID) || offset < 0 || limit < 1 {
		return nil, 0, errInput
	}
	out, err := c.resource(ctx, accountID, filesAPI, url.Values{
		"cid": {folderID}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}, "show_dir": {"1"},
	})
	if err != nil {
		return nil, 0, err
	}
	var rows []struct {
		FID, PID, FC text
		FN, PC, SHA1 string
		FS, UPT      json.Number
	}
	total, err := strconv.Atoi(out.Count.String())
	if err != nil || total < 0 || json.Unmarshal(out.Data, &rows) != nil || rows == nil {
		return nil, 0, errResponse
	}
	entries := make([]Entry, 0, len(rows))
	for _, row := range rows {
		size, sizeErr := row.FS.Int64()
		updated, timeErr := row.UPT.Int64()
		if !digits(string(row.FID)) || !digits(string(row.PID)) || (row.FC != "0" && row.FC != "1") ||
			(sizeErr != nil && (row.FC != "0" || row.FS != "")) || size < 0 || timeErr != nil {
			return nil, 0, errResponse
		}
		entries = append(entries, Entry{
			ID: string(row.FID), Parent: string(row.PID), Name: row.FN, PickCode: row.PC,
			SHA1: row.SHA1, Size: size, Updated: updated, Folder: row.FC == "0",
		})
	}
	return entries, total, nil
}

func (c *Client) Download(ctx context.Context, accountID, fileID, pickCode string) (DownloadInfo, error) {
	if !digits(fileID) || strings.TrimSpace(pickCode) == "" {
		return DownloadInfo{}, errInput
	}
	out, err := c.resource(ctx, accountID, downAPI, url.Values{"pick_code": {pickCode}})
	if err != nil {
		return DownloadInfo{}, err
	}
	var files map[string]struct {
		Size json.Number `json:"file_size"`
		Pick string      `json:"pick_code"`
		SHA1 string
		URL  struct{ URL string }
	}
	if json.Unmarshal(out.Data, &files) != nil {
		return DownloadInfo{}, errResponse
	}
	file, ok := files[fileID]
	size, sizeErr := file.Size.Int64()
	u, parseErr := url.Parse(file.URL.URL)
	if !ok || file.Pick != pickCode || sizeErr != nil || size < 0 || parseErr != nil || u.Hostname() == "" ||
		u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return DownloadInfo{}, errResponse
	}
	return DownloadInfo{URL: file.URL.URL, SHA1: file.SHA1, Size: size}, nil
}
