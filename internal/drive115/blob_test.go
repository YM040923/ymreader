package drive115

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const blobTestLink = "https://files.115cdn.net/a?sig=private-test-value"

type blobTestRT func(*http.Request) (*http.Response, error)

func (rt blobTestRT) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func blobTestCache(t *testing.T, root string, limit int64, rt blobTestRT) *Cache {
	t.Helper()
	c := NewCache(root, limit)
	tr := c.client.Transport.(*http.Transport)
	if c.dir == "" || tr.Proxy != nil || tr.DialContext == nil || c.client.Jar != nil {
		t.Fatal("cache initialization or transport policy")
	}
	c.client.Transport = blobTestRT(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.Header.Get("Range") == "" || req.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("expected a single unencoded ranged GET")
		}
		for _, name := range []string{"Referer", "Authorization", "Cookie", "Proxy-Authorization"} {
			if req.Header.Get(name) != "" {
				t.Errorf("unexpected %s", name)
			}
		}
		if rt == nil {
			t.Error("unexpected network request")
			return nil, errors.New("offline")
		}
		return rt(req)
	})
	return c
}

func blobTestSpec(key string, data []byte) FileSpec {
	return FileSpec{
		Key: key, Size: int64(len(data)), SHA1: fmt.Sprintf("%X", sha1.Sum(data)),
		URL: func(context.Context) (string, error) { return blobTestLink, nil },
	}
}

func blobTestOpen(t *testing.T, c *Cache, s FileSpec) *Blob {
	t.Helper()
	b, err := c.Open(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func blobTestResponse(code int, p []byte) *http.Response {
	return &http.Response{
		StatusCode: code, Header: make(http.Header), ContentLength: int64(len(p)),
		Body: io.NopCloser(bytes.NewReader(p)),
	}
}

func blobTestRange(req *http.Request, data []byte) (*http.Response, error) {
	var first, last int
	if _, err := fmt.Sscanf(req.Header.Get("Range"), "bytes=%d-%d", &first, &last); err != nil || first < 0 || first > last || last >= len(data) {
		return nil, errors.New("bad request range")
	}
	resp := blobTestResponse(206, data[first:last+1])
	resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(data)))
	return resp, nil
}

func blobTestLocal(t *testing.T, b *Blob, data []byte) string {
	t.Helper()
	path, err := b.LocalPath()
	if err != nil || !filepath.IsAbs(path) || filepath.Ext(path) != filepath.Ext(b.spec.Key) {
		t.Fatalf("LocalPath: %q, %v", path, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("bad local file: size %d, err %v", len(got), err)
	}
	return path
}

func BenchmarkZIPCachedRange(b *testing.B) {
	data := make([]byte, 8<<20)
	s := blobTestSpec("be.cbz", data)
	s.PageRanges = true
	c := NewCache(b.TempDir(), 16<<20)
	calls := 0
	c.client.Transport = blobTestRT(func(req *http.Request) (*http.Response, error) {
		calls++
		return blobTestRange(req, data)
	})
	buf := make([]byte, 4096)
	read := func() {
		book, err := c.Open(context.Background(), s)
		if err != nil {
			b.Fatal(err)
		}
		defer book.Close()
		for off := 0; off < 1<<20; off += len(buf) {
			if n, err := book.ReadAt(buf, int64(off)); err != nil || n != len(buf) {
				b.Fatal(n, err)
			}
		}
	}
	read()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		read()
	}
	if calls != 1 {
		b.Fatal("unexpected range fetches", calls)
	}
}

func TestPageRangesColdStartAndAssembly(t *testing.T) {
	root := t.TempDir()
	for _, size := range []int{zipFirstBytes + zipTailBytes + 1, 3*blobBlockSize + 350000} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i%239 + i/zipTailBytes)
		}
		s := blobTestSpec("ab21.cbz", data)
		s.PageRanges = true
		var fetched int
		transport := func(r *http.Request) (*http.Response, error) {
			resp, err := blobTestRange(r, data)
			if err == nil {
				fetched += int(resp.ContentLength)
			}
			return resp, err
		}
		check := func(b *Blob, pos, length int) {
			t.Helper()
			buf := make([]byte, length)
			if n, err := b.ReadAt(buf, int64(pos)); err != nil || n != length || !bytes.Equal(buf, data[pos:pos+length]) {
				t.Fatal(pos, n, err)
			}
		}
		c := blobTestCache(t, root, s.Size*2, transport)
		b := blobTestOpen(t, c, s)
		check(b, size-1024, 1024)
		check(b, 0, 128<<10)
		if fetched != zipFirstBytes+zipTailBytes {
			t.Fatalf("cold ZIP directory and first leaf consumed %d bytes", fetched)
		}
		b.Close()
		c = blobTestCache(t, root, s.Size*2, transport)
		b = blobTestOpen(t, c, s)
		check(b, size-1024, 1024)
		check(b, zipFirstBytes-9, 18)
		check(b, size-zipTailBytes-13, 32)
		blobTestLocal(t, b, data)
		if fetched != size {
			t.Fatalf("overlapping download: %d vs %d", fetched, size)
		}
		b.Close()
	}
}

func TestBlobLazyTailRandomRestartAndAssembly(t *testing.T) {
	root := t.TempDir()
	data := make([]byte, 3*blobBlockSize+937)
	for i := range data {
		data[i] = byte(i%251 + i/blobBlockSize)
	}
	s := blobTestSpec(strings.Repeat("e", 64)+".cbz", data)
	links := 0
	s.URL = func(context.Context) (string, error) {
		links++
		return blobTestLink, nil
	}
	var ranges []string
	rt := func(r *http.Request) (*http.Response, error) {
		ranges = append(ranges, r.Header.Get("Range"))
		return blobTestRange(r, data)
	}
	c := blobTestCache(t, root, s.Size, rt)
	b := blobTestOpen(t, c, s)
	if n, err := b.ReadAt(nil, s.Size); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err := b.ReadAt(make([]byte, 1), -1); err == nil {
		t.Fatal("negative offset accepted")
	}
	if _, err := b.ReadAt(make([]byte, 1), s.Size); err != io.EOF || links != 0 || len(ranges) != 0 {
		t.Fatal("Open or invalid read did I/O")
	}
	check := func(b *Blob, pos int, size int, wantErr error) {
		t.Helper()
		p := make([]byte, size)
		n, err := b.ReadAt(p, int64(pos))
		if err != wantErr || n != min(size, len(data)-pos) || !bytes.Equal(p[:n], data[pos:pos+n]) {
			t.Fatalf("ReadAt(%d, %d) = %d, %v", pos, size, n, err)
		}
	}
	check(b, len(data)-37, 64, io.EOF)
	check(b, len(data)-127, 127, nil)
	if links != 1 || len(ranges) != 1 || ranges[0] != fmt.Sprintf("bytes=%d-%d", 3*blobBlockSize, len(data)-1) {
		t.Fatalf("tail requests: %d %v", links, ranges)
	}
	b.Close()
	b = blobTestOpen(t, c, s)
	check(b, blobBlockSize+213, 57, nil)
	check(b, blobBlockSize-13, 1024, nil)
	for off := 0; off < 2*blobBlockSize; off += 32768 {
		check(b, off, 32768, nil)
	}
	if len(ranges) != 3 || links != 1 {
		t.Fatalf("sequential reads or reopen repeated URL/GET: %d %v", links, ranges)
	}
	b.Close()
	c = blobTestCache(t, root, s.Size, rt)
	b = blobTestOpen(t, c, s)
	check(b, 0, 32, nil)
	check(b, len(data)-42, 42, nil)
	if links != 1 || len(ranges) != 3 {
		t.Fatal("restart missed persisted blocks")
	}
	path := blobTestLocal(t, b, data)
	if links != 2 || len(ranges) != 4 || ranges[3] != fmt.Sprintf("bytes=%d-%d", 2*blobBlockSize, 3*blobBlockSize-1) || c.used != s.Size {
		t.Fatalf("expected exactly the missing range: %d %v %d", links, ranges, c.used)
	}
	b.Close()
	s.URL = func(context.Context) (string, error) { t.Fatal("warm full file resolved a link"); return "", nil }
	b = blobTestOpen(t, blobTestCache(t, root, s.Size, nil), s)
	if blobTestLocal(t, b, data) != path {
		t.Fatal("restart changed the path")
	}
	check(b, 2*blobBlockSize-4, 32, nil)
}

func TestBlobWholeAndIgnoredRange(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefgh"), blobBlockSize/8+9)
	for _, mode := range []string{"cold-full", "tail-200", "mid-assembly-200"} {
		t.Run(mode, func(t *testing.T) {
			s := blobTestSpec("af12.rar", data)
			calls := 0
			c := blobTestCache(t, t.TempDir(), s.Size, func(r *http.Request) (*http.Response, error) {
				calls++
				if mode == "cold-full" {
					if r.Header.Get("Range") != fmt.Sprintf("bytes=0-%d", len(data)-1) {
						t.Error("whole request split up")
					}
					return blobTestRange(r, data)
				}
				if mode == "mid-assembly-200" && calls == 1 {
					return blobTestRange(r, data)
				}
				resp := blobTestResponse(200, data)
				resp.ContentLength = -1
				return resp, nil
			})
			b := blobTestOpen(t, c, s)
			want := 1
			if mode != "cold-full" {
				pos := s.Size - 1
				if mode == "mid-assembly-200" {
					pos, want = 0, 2
				}
				var p [1]byte
				if n, err := b.ReadAt(p[:], pos); err != nil || n != 1 || p[0] != data[pos] {
					t.Fatal(n, err)
				}
			}
			blobTestLocal(t, b, data)
			blobTestLocal(t, b, data)
			if calls != want || c.used != s.Size {
				t.Fatal("fallback repeated GET or leaked space", calls, c.used)
			}
		})
	}
}

type blobTestBody struct {
	*bytes.Reader
	closed bool
}

func (r *blobTestBody) Close() error { r.closed = true; return nil }

func TestBlobBadResponsesNeverPublished(t *testing.T) {
	data := []byte("PK\x03\x04valid-content-for-testing")
	validRange := fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data))
	for _, tc := range []struct {
		name    string
		status  int
		cr      string
		payload string
		header  string
	}{
		{"missing-range", 206, "", "", ""},
		{"wrong-start", 206, strings.Replace(validRange, "0-", "1-", 1), "", ""},
		{"wrong-end", 206, fmt.Sprintf("bytes 0-%d/%d", len(data), len(data)), "", ""},
		{"wrong-total", 206, fmt.Sprintf("bytes 0-%d/*", len(data)-1), "", ""},
		{"trailing-data", 206, validRange + "junk", "", ""},
		{"multiple-ranges", 206, validRange, "", "duplicate"},
		{"short-range", 206, validRange, "short", ""},
		{"long-range", 206, validRange, "long", ""},
		{"short-whole", 200, "", "short", ""},
		{"long-whole", 200, "", "long", ""},
		{"partial-200", 200, validRange, "", ""},
		{"length", 206, validRange, "", "length"},
		{"encoding", 206, validRange, "", "gzip"},
		{"html-header", 206, validRange, "", "text/html; charset=utf-8"},
		{"html-payload", 200, "", "html", "application/octet-stream"},
		{"json-payload", 206, validRange, "json", ""},
		{"bad-206-sha1", 206, validRange, "sha1", ""},
		{"bad-200-sha1", 200, "", "sha1", ""},
		{"denied", 403, "", "", ""},
		{"rate-limit", 429, "", "", ""},
		{"unsatisfiable", 416, "", "", ""},
		{"server-error", 503, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := blobTestSpec("aa.pdf", data)
			p := bytes.Clone(data)
			switch tc.payload {
			case "short":
				p = p[:len(p)-1]
			case "long":
				p = append(p, make([]byte, 65536)...)
			case "html":
				copy(p, "\xef\xbb\xbf \t<HTML>blocked</HTML>")
			case "json":
				copy(p, `{"error":"not allowed"}`)
			case "sha1":
				p[3]++
			}
			if tc.payload != "sha1" {
				s.SHA1 = ""
			}
			calls := 0
			body := &blobTestBody{Reader: bytes.NewReader(p)}
			c := blobTestCache(t, t.TempDir(), s.Size, func(*http.Request) (*http.Response, error) {
				calls++
				r := &http.Response{StatusCode: tc.status, Header: make(http.Header), ContentLength: -1, Body: body}
				if tc.cr != "" {
					r.Header.Set("Content-Range", tc.cr)
				}
				switch tc.header {
				case "duplicate":
					r.Header.Add("Content-Range", tc.cr)
				case "length":
					r.ContentLength = s.Size + 1
				case "gzip":
					r.Header.Set("Content-Encoding", "gzip")
				default:
					r.Header.Set("Content-Type", tc.header)
				}
				return r, nil
			})
			b := blobTestOpen(t, c, s)
			if path, err := b.LocalPath(); path != "" || err == nil || strings.Contains(err.Error(), "private-test-value") {
				t.Fatal("invalid response accepted or disclosed", path, err)
			}
			if n, err := b.ReadAt(make([]byte, 1), 0); err == nil || n != 0 || calls != 1 || !body.closed {
				t.Fatal("response not closed or retried", n, err, calls, body.closed)
			}
			if len(p)-body.Len() > len(data)+1 {
				t.Fatal("read beyond proof of overflow")
			}
			if files, err := os.ReadDir(c.dir); err != nil || len(files) != 0 || c.used != 0 {
				t.Fatal("failed publication left cache data", files, err, c.used)
			}
		})
	}
}

func TestBlobOversizeArchiveAndFallbackCap(t *testing.T) {
	data := []byte("12345678abcdefgh")
	s := blobTestSpec("fe.zip", data)
	c := blobTestCache(t, t.TempDir(), 8, func(r *http.Request) (*http.Response, error) {
		return blobTestRange(r, data)
	})
	b := blobTestOpen(t, c, s)
	p := make([]byte, len(data))
	if n, err := b.ReadAt(p, 0); err != nil || n != len(data) || !bytes.Equal(p, data) || c.used > 8 {
		t.Fatal(n, err, c.used)
	}
	if _, err := b.LocalPath(); err == nil {
		t.Fatal("oversize LocalPath accepted")
	}
	b.Close()
	bad := s
	bad.SHA1 = strings.Repeat("0", 40)
	b = blobTestOpen(t, c, bad)
	if n, err := b.ReadAt(p, 0); n != 0 || err != errBlobSHA1 || c.used != 0 {
		t.Fatal("unchecked whole-buffer read", n, err, c.used)
	}
	body := &blobTestBody{Reader: bytes.NewReader(data)}
	calls := 0
	c = blobTestCache(t, t.TempDir(), 8, func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: body, ContentLength: -1}, nil
	})
	b = blobTestOpen(t, c, s)
	for i := 0; i < 2; i++ {
		if _, err := b.ReadAt(p[:1], 0); err == nil || body.Len() != len(data) || !body.closed || c.used != 0 || calls != 1 {
			t.Fatal("oversized ignored-range body consumed, retried or cached")
		}
	}
}

func TestBlobLRUPinsAndDiskIntegrity(t *testing.T) {
	root := t.TempDir()
	data := []byte("pdf-document")
	limit := int64(len(data) * 2)
	calls := 0
	rt := func(r *http.Request) (*http.Response, error) {
		calls++
		return blobTestRange(r, data)
	}
	c := blobTestCache(t, root, limit, rt)
	unrelated := filepath.Join(c.dir, "unrelated.pdf")
	if err := os.WriteFile(unrelated, bytes.Repeat(data, 10), 0600); err != nil {
		t.Fatal(err)
	}
	a, b, d := blobTestSpec("aa.pdf", data), blobTestSpec("bb.pdf", data), blobTestSpec("dd.pdf", data)
	one, two := blobTestOpen(t, c, a), blobTestOpen(t, c, b)
	pa, pb := blobTestLocal(t, one, data), blobTestLocal(t, two, data)
	other := blobTestOpen(t, c, a)
	one.Close()
	three := blobTestOpen(t, c, d)
	if _, err := three.LocalPath(); err == nil || calls != 2 {
		t.Fatal("pinned space was reclaimed or a doomed transfer was started")
	}
	blobTestLocal(t, other, data)
	blobTestLocal(t, two, data)
	two.Close()
	other.Close()
	three.Close()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(pb, old, old); err != nil {
		t.Fatal(err)
	}
	c = blobTestCache(t, root, limit, rt)
	three = blobTestOpen(t, c, d)
	blobTestLocal(t, three, data)
	three.Close()
	if _, err := os.Stat(pb); !os.IsNotExist(err) {
		t.Fatal("oldest key not evicted")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal("unrelated file was removed")
	}
	if _, err := os.Stat(pa); err != nil {
		t.Fatal("more recent key was removed")
	}
	if err := os.WriteFile(pa, bytes.Repeat([]byte{'X'}, len(data)), 0600); err != nil {
		t.Fatal(err)
	}
	c = blobTestCache(t, root, limit, rt)
	blobTestLocal(t, blobTestOpen(t, c, a), data)
	if calls != 4 || c.used != limit {
		t.Fatal("persisted checksum not revalidated or capacity drift", calls, c.used)
	}
}

func TestBlobConcurrentFillAndCancellableWaiter(t *testing.T) {
	data := []byte("a shared response")
	s := blobTestSpec("11.cbz", data)
	var calls, links atomic.Int32
	s.URL = func(context.Context) (string, error) { links.Add(1); return blobTestLink, nil }
	started, release := make(chan struct{}), make(chan struct{})
	c := blobTestCache(t, t.TempDir(), s.Size, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			return blobTestRange(r, data)
		}
	})
	b1, b2 := blobTestOpen(t, c, s), blobTestOpen(t, c, s)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i%3 == 0 {
				if _, err := b1.LocalPath(); err != nil {
					t.Error(err)
				}
				return
			}
			buf := make([]byte, 3)
			if _, err := b2.ReadAt(buf, 2); err != nil || !bytes.Equal(buf, data[2:5]) {
				t.Error("concurrent read", err)
			}
		}()
	}
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	waiter, err := c.Open(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := waiter.LocalPath(); !errors.Is(err, context.Canceled) {
		t.Error("canceled waiter", err)
	}
	waiter.Close()
	close(release)
	wg.Wait()
	if calls.Load() != 1 || links.Load() != 1 {
		t.Fatal("same-key fill was not coalesced")
	}
}

func TestBlobCloseCancelsAndReopenRecovers(t *testing.T) {
	data := []byte("fresh bytes")
	s := blobTestSpec("12.zip", data)
	started := make(chan struct{})
	var calls, links int
	s.URL = func(context.Context) (string, error) {
		links++
		return fmt.Sprintf("%s-%d", blobTestLink, links), nil
	}
	c := blobTestCache(t, t.TempDir(), s.Size, func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		case 2:
			return blobTestResponse(403, nil), nil
		default:
			return blobTestRange(r, data)
		}
	})
	b := blobTestOpen(t, c, s)
	done := make(chan error, 1)
	go func() { _, err := b.LocalPath(); done <- err }()
	<-started
	if b.Close() != nil || b.Close() != nil || !errors.Is(<-done, context.Canceled) {
		t.Fatal("Close must cancel and release the reader")
	}
	if _, err := b.LocalPath(); !errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
	old, peer := blobTestOpen(t, c, s), blobTestOpen(t, c, s)
	if _, err := old.LocalPath(); err == nil {
		t.Fatal("denied response accepted")
	}
	if _, err := peer.LocalPath(); err == nil || calls != 2 {
		t.Fatal("other active reader retried an expired link")
	}
	if _, err := blobTestOpen(t, c, blobTestSpec("13.zip", data)).LocalPath(); !errors.Is(err, errRate) || calls != 2 || !c.Paused() {
		t.Fatal("a second book requested the CDN during cooldown")
	}
	c.mu.Lock()
	c.blocked = time.Now().Add(-time.Second)
	c.mu.Unlock()
	blobTestLocal(t, blobTestOpen(t, c, s), data)
	if calls != 3 || links != 3 {
		t.Fatal("fresh Open did not resolve a fresh link", calls, links)
	}
}

func TestBlobPauseAfterProviderRefusal(t *testing.T) {
	for _, refusal := range []error{errRate, errDenied, errBusy} {
		cache := blobTestCache(t, t.TempDir(), 1024, nil)
		calls := 0
		for _, key := range []string{"a1.zip", "a2.zip"} {
			spec := blobTestSpec(key, []byte("abc"))
			spec.URL = func(context.Context) (string, error) {
				calls++
				return "", refusal
			}
			if _, err := blobTestOpen(t, cache, spec).LocalPath(); err == nil || !cache.Paused() || calls != 1 {
				t.Fatalf("expected no further link lookups: %v, %d", err, calls)
			}
		}
	}
}

func TestBlobRateLimitKeepsLocalReads(t *testing.T) {
	data := []byte("cached chapter")
	calls := 0
	c := blobTestCache(t, t.TempDir(), int64(len(data))*3, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return blobTestRange(r, data)
		}
		return blobTestResponse(http.StatusTooManyRequests, nil), nil
	})
	a := blobTestSpec("a1.cbz", data)
	blobTestLocal(t, blobTestOpen(t, c, a), data)
	if _, err := blobTestOpen(t, c, blobTestSpec("a2.cbz", data)).LocalPath(); err == nil || !c.Paused() {
		t.Fatal("429 did not pause cold requests")
	}
	blobTestLocal(t, blobTestOpen(t, c, a), data)
	if _, err := blobTestOpen(t, c, blobTestSpec("a3.cbz", data)).LocalPath(); !errors.Is(err, errRate) || calls != 2 {
		t.Fatalf("unexpected request after rate limit: calls=%d err=%v", calls, err)
	}
}

func TestBlobDownloadPolicyAndRedaction(t *testing.T) {
	for _, raw := range []string{
		"http://115.com/a", "https://115.com.evil.test/", "https://fake115cdn.net/", "https://broken..115.com/",
		"https://115.com:444/", "https://a@115.com/", "https://115.com@other.test/", "https://127.0.0.1/",
		"https://[::1]/", "https://10.0.0.1/", "https://115.com/?access_token=x", "https://115cdn.com/?%63ookie=y",
	} {
		u, err := url.Parse(raw)
		if err == nil && blobAllowedURL(u) {
			t.Errorf("accepted forbidden URL: %q", raw)
		}
	}
	for _, ip := range []string{"0.0.0.0", "127.0.0.1", "10.1.2.3", "172.17.0.1", "192.168.5.2", "169.254.169.254", "100.64.0.1", "198.18.0.1", "::1", "::ffff:127.0.0.1", "fd00::1", "fe80::1", "64:ff9b::a00:1", "2002:a00:1::"} {
		if blobPublicIP(netip.MustParseAddr(ip)) {
			t.Error("nonpublic address allowed", ip)
		}
	}
	if !blobPublicIP(netip.MustParseAddr("8.8.8.8")) || !blobPublicIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("public IP disallowed")
	}
	data := []byte("public data")
	for _, mode := range []string{"resolver", "invalid-url", "transport", "bad-redirect", "accepted-redirect"} {
		t.Run(mode, func(t *testing.T) {
			s := blobTestSpec("de.pdf", data)
			secret := errors.New("private-test-value: internal failure")
			if mode == "resolver" {
				s.URL = func(context.Context) (string, error) { return "", secret }
			} else if mode == "invalid-url" {
				s.URL = func(context.Context) (string, error) { return "https://other.test/private-test-value", nil }
			}
			calls := 0
			c := blobTestCache(t, t.TempDir(), s.Size, func(r *http.Request) (*http.Response, error) {
				calls++
				if mode == "transport" {
					return nil, secret
				}
				if calls == 1 {
					resp := blobTestResponse(302, nil)
					resp.Header.Set("Set-Cookie", "uid=test; Secure")
					target := "https://n.115cdn.com:443/path"
					if mode == "bad-redirect" {
						target = "https://private.test/private-test-value"
					}
					resp.Header.Set("Location", target)
					return resp, nil
				}
				return blobTestRange(r, data)
			})
			b := blobTestOpen(t, c, s)
			if mode == "accepted-redirect" {
				blobTestLocal(t, b, data)
				if calls != 2 {
					t.Fatal("official redirect not followed")
				}
				return
			}
			_, err := b.LocalPath()
			if err == nil || errors.Is(err, secret) || strings.Contains(err.Error(), "private-test-value") || strings.Contains(err.Error(), "internal failure") {
				t.Fatal("unsafe error", err)
			}
			if calls > 1 || (mode == "invalid-url" || mode == "resolver") && calls != 0 {
				t.Fatal("disallowed destination reached transport")
			}
		})
	}
}

func TestBlobMetadata(t *testing.T) {
	c := blobTestCache(t, t.TempDir(), 256, nil)
	for _, s := range []FileSpec{
		{Key: "ff.zip", Size: -1}, {Key: "ff.zip", Size: 0}, {Key: "ff.zip", Size: 1, SHA1: "bad"},
		{Key: "../ff.zip", Size: 1}, {Key: `..\ff.zip`, Size: 1}, {Key: "C:/ff.zip", Size: 1},
		{Key: "/ff.zip", Size: 1}, {Key: "ff.ZIP", Size: 1}, {Key: "a.b.zip", Size: 1}, {Key: "file.zip", Size: 1},
	} {
		if _, err := c.Open(context.Background(), s); err == nil {
			t.Errorf("accepted invalid metadata: %q", s.Key)
		}
	}
}
