package drive115

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	blobBlockSize = 4 << 20
	zipFirstBytes = 1 << 20
	zipTailBytes  = 256 << 10
	blobWhole     = int64(-1) // All other offsets identify blocks.
	blobLinkTTL   = time.Minute
)

var (
	blobKeyName  = regexp.MustCompile(`^[0-9a-fA-F]{1,128}\.[a-z0-9]{1,16}$`)
	blobDiskName = regexp.MustCompile(`^([0-9a-f]{64}\.[a-z0-9]{1,16})(?:\.b(0|[1-9][0-9]{0,18}))?$`)
	blobTempName = regexp.MustCompile(`^\.partial-[0-9]+$`)

	errBlobSpec     = errors.New("drive115: invalid file metadata")
	errBlobStorage  = errors.New("drive115: cache unavailable")
	errBlobCapacity = errors.New("drive115: insufficient cache space")
	errBlobDownload = errors.New("drive115: download unavailable")
	errBlobInvalid  = errors.New("drive115: invalid download")
	errBlobSHA1     = errors.New("drive115: file checksum mismatch")
)

// FileSpec identifies one immutable, account-scoped file. URL is only needed on a miss.
type FileSpec struct {
	Key        string
	Size       int64
	SHA1       string
	URL        func(context.Context) (string, error)
	PageRanges bool
}

// Cache owns a private namespace under dir. Use one Cache per directory.
type Cache struct {
	dir      string
	maxBytes int64
	client   *http.Client
	slots    chan struct{}

	mu      sync.Mutex
	entries map[string]*blobEntry
	used    int64 // published files plus outstanding reservations
	nextGET time.Time
	blocked time.Time
}

type blobPart struct {
	size int64
	used time.Time
}

// mu protects membership, pins, link lifetime and opening a new attempt. The
// cancellable per-entry gate serializes disk access and cold fills, not Open.
// Eviction only looks inside unpinned entries, which have no gate holders.
type blobEntry struct {
	base    string
	refs    int
	gate    chan struct{}
	epoch   uint64
	link    string
	expires time.Time

	parts    map[int64]blobPart
	bytes    int64
	recent   time.Time
	lastPart int64
	verified os.FileInfo
	openPart int64
	reader   *os.File // shared only under gate, closed on eviction or last unpin
}

// Blob is a read-only view pinned until Close. The Open context covers all I/O.
type Blob struct {
	cache  *Cache
	entry  *blobEntry
	spec   FileSpec
	block  int64
	epoch  uint64
	ctx    context.Context
	cancel context.CancelFunc
	life   sync.RWMutex
	closed bool
}

var _ io.ReaderAt = (*Blob)(nil)

func NewCache(dir string, maxBytes int64) *Cache {
	c := &Cache{
		maxBytes: maxBytes,
		entries:  make(map[string]*blobEntry),
		slots:    make(chan struct{}, 3),
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:                  nil,
				DialContext:            blobDial,
				DisableCompression:     true,
				MaxConnsPerHost:        3,
				MaxIdleConns:           6,
				IdleConnTimeout:        45 * time.Second,
				TLSHandshakeTimeout:    10 * time.Second,
				ResponseHeaderTimeout:  30 * time.Second,
				MaxResponseHeaderBytes: 64 << 10,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 3 || !blobAllowedURL(req.URL) {
					return errBlobDownload
				}
				// Never forward a signed URL as Referer, even within the allowlist.
				req.Header.Del("Referer")
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
				return nil
			},
		},
	}
	if strings.TrimSpace(dir) == "" || maxBytes <= 0 {
		return c
	}
	root, err := filepath.Abs(filepath.Join(dir, ".ymreader-115-v1"))
	if err != nil || os.MkdirAll(root, 0700) != nil {
		return c
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return c
	}
	c.dir = root
	if !c.index() {
		c.dir = ""
	}
	return c
}

func NewCacheWithTransport(dir string, maxBytes int64, rt http.RoundTripper) *Cache {
	cache := NewCache(dir, maxBytes)
	cache.client.Transport = rt
	return cache
}

func (c *Cache) entry(name string) *blobEntry {
	e := c.entries[name]
	if e == nil {
		e = &blobEntry{base: filepath.Join(c.dir, name), gate: make(chan struct{}, 1), parts: make(map[int64]blobPart)}
		c.entries[name] = e
	}
	return e
}

func (e *blobEntry) path(off int64) string {
	if off == blobWhole {
		return e.base
	}
	return e.base + ".b" + strconv.FormatInt(off, 10)
}

func (e *blobEntry) add(off, size int64, used time.Time) {
	e.parts[off] = blobPart{size, used}
	e.bytes += size
	if used.After(e.recent) {
		e.recent, e.lastPart = used, off
	}
}

func (e *blobEntry) closeReader() {
	if e.reader != nil {
		e.reader.Close()
		e.reader = nil
	}
}

// The caller reconciles the reservation with e.bytes after removal.
func (e *blobEntry) remove(off int64) bool {
	if e.openPart == off {
		e.closeReader()
	}
	path := e.path(off)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		err = os.Remove(path)
		if err != nil && !os.IsNotExist(err) {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	e.bytes -= e.parts[off].size
	delete(e.parts, off)
	if off == blobWhole {
		e.verified = nil
	}
	return true
}

// Only our exact names in the private directory participate in accounting.
// A crash can leave a staging file, but never a partially published block.
func (c *Cache) index() bool {
	files, err := os.ReadDir(c.dir)
	if err != nil {
		return false
	}
	for _, file := range files {
		name := file.Name()
		match := blobDiskName.FindStringSubmatch(name)
		if match == nil && !blobTempName.MatchString(name) {
			continue
		}
		info, err := file.Info()
		if err != nil {
			return false
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if match == nil || info.Size() == 0 {
			if os.Remove(filepath.Join(c.dir, name)) != nil {
				return false
			}
			continue
		}
		off := blobWhole
		if match[2] != "" {
			off, err = strconv.ParseInt(match[2], 10, 64)
			if err != nil {
				continue
			}
		}
		c.entry(match[1]).add(off, info.Size(), info.ModTime())
		c.used += info.Size()
	}
	return c.reserve(0)
}

// reserve charges before writing, including concurrent fills. Reclaim entire
// idle keys in LRU order; LocalPath remains valid until the last pin is gone.
func (c *Cache) reserve(n int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n < 0 || n > c.maxBytes {
		return false
	}
	if c.used > c.maxBytes-n {
		var idle []*blobEntry
		pinned := c.used
		for _, e := range c.entries {
			if e.refs == 0 {
				idle = append(idle, e)
				pinned -= e.bytes
			}
		}
		if pinned > c.maxBytes-n {
			return false
		}
		sort.Slice(idle, func(i, j int) bool { return idle[i].recent.Before(idle[j].recent) })
		for _, e := range idle {
			before := e.bytes
			for off := range e.parts {
				e.remove(off)
			}
			c.used -= before - e.bytes
			if len(e.parts) == 0 {
				delete(c.entries, filepath.Base(e.base))
			}
			if c.used <= c.maxBytes-n {
				break
			}
		}
		if c.used > c.maxBytes-n {
			return false
		}
	}
	c.used += n
	return true
}

func (c *Cache) release(n int64) {
	c.mu.Lock()
	c.used -= n
	c.mu.Unlock()
}

func (c *Cache) Open(ctx context.Context, s FileSpec) (*Blob, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !blobKeyName.MatchString(s.Key) || s.Size <= 0 {
		return nil, errBlobSpec
	}
	if s.SHA1 != "" {
		if len(s.SHA1) != sha1.Size*2 {
			return nil, errBlobSpec
		}
		if _, err := hex.DecodeString(s.SHA1); err != nil {
			return nil, errBlobSpec
		}
		s.SHA1 = strings.ToLower(s.SHA1)
	}
	if c.dir == "" {
		return nil, errBlobStorage
	}
	block := min(int64(blobBlockSize), c.maxBytes, s.Size)
	// A different block layout cannot share partial files with old releases.
	key := fmt.Sprintf("%s:%d:%s:%d", s.Key, s.Size, s.SHA1, block)
	name := fmt.Sprintf("%x%s", sha256.Sum256([]byte(key)), filepath.Ext(s.Key))
	c.mu.Lock()
	s.PageRanges = s.PageRanges && block >= zipFirstBytes && s.Size > zipFirstBytes+zipTailBytes && c.entries[name] == nil
	if s.PageRanges {
		name = fmt.Sprintf("%x%s", sha256.Sum256([]byte(key+":zip-1m-256k")), filepath.Ext(s.Key))
	}
	e := c.entry(name)
	e.refs++
	epoch := e.epoch
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	return &Blob{cache: c, entry: e, ctx: ctx, cancel: cancel, spec: s, block: block, epoch: epoch}, nil
}

func (b *Blob) enter() error {
	b.life.RLock()
	if b.closed {
		b.life.RUnlock()
		return os.ErrClosed
	}
	select {
	case b.entry.gate <- struct{}{}:
		if b.ctx.Err() == nil {
			return nil
		}
		<-b.entry.gate
	case <-b.ctx.Done():
	}
	b.life.RUnlock()
	return b.ctx.Err()
}

func (b *Blob) leave() {
	<-b.entry.gate
	b.life.RUnlock()
}

func (b *Blob) Close() error {
	b.cancel()
	b.life.Lock()
	defer b.life.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	c, e := b.cache, b.entry
	c.mu.Lock()
	defer c.mu.Unlock()
	e.refs--
	if e.refs == 0 {
		e.closeReader()
		if len(e.parts) == 0 {
			delete(c.entries, filepath.Base(e.base))
		} else if _, ok := e.parts[e.lastPart]; ok {
			e.persistUse()
		}
	}
	return nil
}

// Persist the key's last use once, not on every small ZIP read.
func (e *blobEntry) persistUse() {
	path := e.path(e.lastPart)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if e.verified != nil && (!os.SameFile(info, e.verified) || !info.ModTime().Equal(e.verified.ModTime())) {
		e.verified = nil
	}
	if os.Chtimes(path, e.recent, e.recent) == nil && e.verified != nil {
		e.verified, _ = os.Lstat(path)
	}
}

func (b *Blob) ReadAt(p []byte, off int64) (int, error) {
	if err := b.enter(); err != nil {
		return 0, err
	}
	defer b.leave()
	if off < 0 {
		return 0, errBlobSpec
	}
	n := 0
	for n < len(p) {
		if off >= b.spec.Size {
			return n, io.EOF
		}
		start, _ := b.rangeAt(off)
		if off == 0 && int64(len(p)) >= b.spec.Size && b.spec.Size <= b.cache.maxBytes {
			start = blobWhole
		}
		e := b.entry
		if e.reader == nil || e.openPart != start && e.openPart != blobWhole {
			e.closeReader()
			part, err := b.ensure(start)
			if err != nil {
				return n, err
			}
			e.openPart = part
			e.reader, err = os.Open(e.path(part))
			if err != nil {
				return n, errBlobStorage
			}
		} else if err := b.ctx.Err(); err != nil {
			return n, err
		}
		pos := off - max(e.openPart, 0)
		want := min(int64(len(p)-n), e.parts[e.openPart].size-pos)
		got, err := e.reader.ReadAt(p[n:n+int(want)], pos)
		n += got
		off += int64(got)
		if err != nil || int64(got) != want {
			e.closeReader()
			return n, errBlobStorage
		}
		// A caller may supply a whole-file buffer larger than the disk budget.
		// In this case the rolling blocks never passed through LocalPath.
		if int64(n) == b.spec.Size && b.spec.Size > b.cache.maxBytes && b.spec.SHA1 != "" {
			sum := sha1.Sum(p[:n])
			if hex.EncodeToString(sum[:]) != b.spec.SHA1 {
				b.stopAttempt()
				for pos := range b.entry.parts {
					if err := b.discard(pos); err != nil {
						return 0, err
					}
				}
				return 0, errBlobSHA1
			}
		}
	}
	return n, nil
}

// LocalPath materializes a complete, checked file. The path is borrowed until Close.
func (b *Blob) LocalPath() (string, error) {
	if err := b.enter(); err != nil {
		return "", err
	}
	defer b.leave()
	b.entry.closeReader()
	if _, err := b.ensure(blobWhole); err != nil {
		return "", err
	}
	return b.entry.base, nil
}

// ZIP opens touch the directory at EOF and the first leaf before sequential reads.
func (b *Blob) rangeAt(off int64) (start, size int64) {
	base, end := int64(0), b.spec.Size
	if b.spec.PageRanges {
		end -= zipTailBytes
		if off >= end {
			return end, zipTailBytes
		}
		if off < zipFirstBytes {
			return 0, zipFirstBytes
		}
		base = zipFirstBytes
	}
	start = base + (off-base)/b.block*b.block
	return start, min(b.block, end-start)
}

func (b *Blob) partSize(off int64) int64 {
	if off == blobWhole {
		return b.spec.Size
	}
	if off < 0 || off >= b.spec.Size {
		return 0
	}
	start, size := b.rangeAt(off)
	if start != off {
		return 0
	}
	return size
}

func (b *Blob) discard(off int64) error {
	e := b.entry
	n := e.parts[off].size
	if !e.remove(off) {
		return errBlobStorage
	}
	b.cache.release(n)
	return nil
}

func (b *Blob) ensure(off int64) (int64, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	e := b.entry
	if _, ok := e.parts[blobWhole]; ok {
		off = blobWhole
	}
	if part, ok := e.parts[off]; ok {
		info, err := os.Lstat(e.path(off))
		valid := err == nil && info.Mode().IsRegular() && info.Size() == part.size && part.size == b.partSize(off)
		if valid && off == blobWhole && b.spec.SHA1 != "" {
			valid, err = b.verify(info)
			if err != nil {
				return 0, err
			}
		}
		if valid {
			part.used = time.Now()
			e.parts[off] = part
			e.recent, e.lastPart = part.used, off
			return off, nil
		}
		if err := b.discard(off); err != nil {
			return 0, err
		}
	}
	if b.epoch != e.epoch {
		return 0, errBlobDownload
	}
	// If this is the last hole, verify the complete file before publishing it.
	if off != blobWhole && b.spec.Size <= b.cache.maxBytes && e.bytes == b.spec.Size-b.partSize(off) {
		off = blobWhole
	}
	part, err := b.fill(off)
	if b.ctx.Err() != nil {
		return 0, b.ctx.Err()
	}
	if err == errBlobDownload || err == errBlobInvalid || err == errBlobSHA1 {
		b.stopAttempt()
	}
	return part, err
}

// Stop the current readers after a denial or bad response. A subsequent Open
// gets a fresh attempt without resurrecting the old link.
func (b *Blob) stopAttempt() {
	b.cache.mu.Lock()
	if b.entry.epoch == b.epoch {
		b.entry.link = ""
		b.entry.epoch++
	}
	b.cache.mu.Unlock()
}

// A persisted whole file with a supplied digest is rechecked on first use
// after restart, or if the file has changed since its last verification.
func (b *Blob) verify(info os.FileInfo) (bool, error) {
	e := b.entry
	if e.verified != nil && os.SameFile(e.verified, info) && e.verified.ModTime() == info.ModTime() {
		return true, nil
	}
	f, err := os.Open(e.base)
	if err != nil {
		return false, errBlobStorage
	}
	defer f.Close()
	h := sha1.New()
	n, err := io.Copy(h, blobReader{b.ctx, f})
	if b.ctx.Err() != nil {
		return false, b.ctx.Err()
	}
	if err != nil {
		return false, errBlobStorage
	}
	if n != b.spec.Size || hex.EncodeToString(h.Sum(nil)) != b.spec.SHA1 {
		return false, nil
	}
	e.verified = info
	return true, nil
}

type blobReader struct {
	ctx context.Context
	r   io.Reader
}

func (r blobReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// A stage owns a reservation for the final footprint of the key. Existing
// blocks transfer their space to the staging file as they are consumed.
type blobStage struct {
	b      *Blob
	file   *os.File
	out    io.Writer
	sum    hash.Hash
	off    int64
	budget int64
}

func (b *Blob) fill(off int64) (int64, error) {
	c, e := b.cache, b.entry
	if off == blobWhole {
		if b.spec.Size > c.maxBytes {
			return 0, errBlobCapacity
		}
		for pos, part := range e.parts {
			if part.size != b.partSize(pos) {
				if err := b.discard(pos); err != nil {
					return 0, err
				}
			}
		}
	}
	need := b.partSize(off)
	if off == blobWhole {
		need -= e.bytes
	}
	// For an archive larger than the cache, rotate only this reader's own
	// internal blocks under its gate. No externally visible path is removed.
	for e.bytes > c.maxBytes-need {
		var oldest int64
		var when time.Time
		for pos, part := range e.parts {
			if when.IsZero() || part.used.Before(when) {
				oldest, when = pos, part.used
			}
		}
		if err := b.discard(oldest); err != nil {
			return 0, err
		}
	}
	if !c.reserve(need) {
		return 0, errBlobCapacity
	}
	st := &blobStage{b: b, off: off, budget: e.bytes + need}
	defer func() { c.release(st.budget - e.bytes) }()
	f, err := os.CreateTemp(c.dir, ".partial-*")
	if err != nil {
		return 0, errBlobStorage
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	st.file, st.out = f, f
	if b.spec.SHA1 != "" {
		st.sum = sha1.New()
		st.out = io.MultiWriter(f, st.sum)
	}
	if off == blobWhole {
		err = st.assemble()
	} else {
		_, err = st.fetch(off, off+need)
	}
	if err != nil {
		return 0, err
	}
	if st.off == blobWhole && st.sum != nil && hex.EncodeToString(st.sum.Sum(nil)) != b.spec.SHA1 {
		return 0, errBlobSHA1
	}
	if f.Sync() != nil || f.Close() != nil {
		return 0, errBlobStorage
	}
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	path := e.path(st.off)
	if _, err := os.Lstat(path); !os.IsNotExist(err) || os.Rename(f.Name(), path) != nil {
		return 0, errBlobStorage
	}
	e.add(st.off, b.partSize(st.off), time.Now())
	if st.off == blobWhole {
		e.verified, _ = os.Lstat(path)
	}
	return st.off, nil
}

// Fetch one contiguous range per hole, not one request per block. With a
// cold PDF/RAR this is a single GET. No URL is needed for cached bytes.
func (st *blobStage) assemble() error {
	b, e := st.b, st.b.entry
	offsets := make([]int64, 0, len(e.parts)+1)
	for off := range e.parts {
		offsets = append(offsets, off)
	}
	sort.Slice(offsets, func(i, j int) bool { return offsets[i] < offsets[j] })
	var pos int64
	var buf []byte
	for _, off := range append(offsets, b.spec.Size) {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if off > pos {
			whole, err := st.fetch(pos, off)
			if err != nil || whole {
				return err
			}
		}
		if off == b.spec.Size {
			break
		}
		n := e.parts[off].size
		if int64(cap(buf)) < n {
			buf = make([]byte, n)
		}
		buf = buf[:n]
		path := e.path(off)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() != n {
			e.remove(off)
			return errBlobStorage
		}
		f, err := os.Open(path)
		if err != nil {
			return errBlobStorage
		}
		_, err = io.ReadFull(f, buf)
		f.Close()
		if err != nil || !e.remove(off) {
			return errBlobStorage
		}
		if _, err := st.out.Write(buf); err != nil {
			return errBlobStorage
		}
		pos = off + n
	}
	return nil
}

// A server ignoring Range must supply the entire file on this very response.
func (st *blobStage) switchToWhole() error {
	b, e := st.b, st.b.entry
	if !b.cache.reserve(b.spec.Size - st.budget) {
		return errBlobCapacity
	}
	st.off, st.budget = blobWhole, b.spec.Size
	for pos := range e.parts {
		if !e.remove(pos) {
			return errBlobStorage
		}
	}
	if st.file.Truncate(0) != nil {
		return errBlobStorage
	}
	if _, err := st.file.Seek(0, io.SeekStart); err != nil {
		return errBlobStorage
	}
	if st.sum != nil {
		st.sum.Reset()
	}
	return nil
}

func (b *Blob) downloadURL(ctx context.Context) (string, error) {
	c, e := b.cache, b.entry
	c.mu.Lock()
	if e.link != "" && time.Now().Before(e.expires) {
		link := e.link
		c.mu.Unlock()
		return link, nil
	}
	c.mu.Unlock()
	if b.spec.URL == nil {
		return "", errBlobDownload
	}
	link, err := b.spec.URL(ctx)
	if errors.Is(err, errRate) || errors.Is(err, errDenied) || errors.Is(err, errBusy) {
		c.pauseDownloads()
	}
	if err != nil || ctx.Err() != nil {
		return "", errBlobDownload
	}
	u, err := url.Parse(link)
	if err != nil || !blobAllowedURL(u) {
		return "", errBlobDownload
	}
	until := time.Now().Add(blobLinkTTL)
	c.mu.Lock()
	e.link, e.expires = link, until
	c.mu.Unlock()
	time.AfterFunc(blobLinkTTL, func() {
		c.mu.Lock()
		if e.expires == until {
			e.link = ""
		}
		c.mu.Unlock()
	})
	return link, nil
}

func (c *Cache) pauseDownloads() {
	c.mu.Lock()
	c.blocked = time.Now().Add(time.Minute)
	c.mu.Unlock()
}

func (c *Cache) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.blocked)
}

func (c *Cache) acquire(ctx context.Context) error {
	if c.Paused() {
		return errRate
	}
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	c.mu.Lock()
	start := time.Now()
	if c.nextGET.After(start) {
		start = c.nextGET
	}
	c.nextGET = start.Add(100 * time.Millisecond)
	c.mu.Unlock()
	timer := time.NewTimer(time.Until(start))
	defer timer.Stop()
	select {
	case <-timer.C:
		if c.Paused() {
			<-c.slots
			return errRate
		}
		return nil
	case <-ctx.Done():
		<-c.slots
		return ctx.Err()
	}
}

// fetch takes a half-open interval. A true result means this response replaced
// the entire stage, including any bytes previously assembled from disk.
func (st *blobStage) fetch(start, end int64) (bool, error) {
	b, c := st.b, st.b.cache
	if err := c.acquire(b.ctx); err != nil {
		return false, err
	}
	defer func() { <-c.slots }()
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Minute)
	defer cancel()
	link, err := b.downloadURL(ctx)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return false, errBlobDownload
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	req.Header.Set("Accept-Encoding", "identity")
	if c.Paused() {
		return false, errRate
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false, errBlobDownload
	}
	defer resp.Body.Close()
	want := end - start
	whole := resp.StatusCode == http.StatusOK
	switch resp.StatusCode {
	case http.StatusPartialContent:
		ranges := resp.Header.Values("Content-Range")
		expected := fmt.Sprintf("bytes %d-%d/%d", start, end-1, b.spec.Size)
		if len(ranges) != 1 || !strings.EqualFold(strings.TrimSpace(ranges[0]), expected) {
			return false, errBlobInvalid
		}
	case http.StatusOK:
		if len(resp.Header.Values("Content-Range")) != 0 {
			return false, errBlobInvalid
		}
		want = b.spec.Size
		if want > c.maxBytes {
			// Unlike a LocalPath preflight failure this server cannot serve
			// the requested range. Do not repeat the GET for each waiter.
			return false, errBlobDownload
		}
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		c.pauseDownloads()
		return false, errBlobDownload
	default:
		return false, errBlobDownload
	}
	if !blobValidHeaders(resp, want) {
		return false, errBlobInvalid
	}
	// One lookahead byte proves EOF; it can never reach the staging file.
	r := bufio.NewReader(io.LimitReader(blobReader{ctx, resp.Body}, want+1))
	prefix, _ := r.Peek(int(min(want, 512)))
	if blobErrorBody(prefix) {
		return false, errBlobInvalid
	}
	if whole {
		if err := st.switchToWhole(); err != nil {
			return false, err
		}
	}
	n, err := io.Copy(st.out, io.LimitReader(r, want))
	if err != nil || n != want {
		return false, errBlobInvalid
	}
	if _, err := r.Peek(1); err != io.EOF {
		return false, errBlobInvalid
	}
	return whole, nil
}

func blobValidHeaders(resp *http.Response, want int64) bool {
	if resp.Uncompressed || (resp.ContentLength >= 0 && resp.ContentLength != want) {
		return false
	}
	if v := resp.Header.Values("Content-Length"); len(v) > 1 || len(v) == 1 && v[0] != strconv.FormatInt(want, 10) {
		return false
	}
	if v := resp.Header.Values("Content-Encoding"); len(v) > 1 || len(v) == 1 && !strings.EqualFold(v[0], "identity") {
		return false
	}
	for _, v := range resp.Header.Values("Content-Type") {
		kind, _, _ := strings.Cut(strings.ToLower(v), ";")
		if strings.HasPrefix(kind, "text/") || strings.HasPrefix(kind, "multipart/") || strings.Contains(kind, "json") || strings.Contains(kind, "xml") || strings.Contains(kind, "html") {
			return false
		}
	}
	return true
}

func blobErrorBody(prefix []byte) bool {
	p := bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(prefix), []byte("\xef\xbb\xbf")))
	kind := http.DetectContentType(p)
	return strings.HasPrefix(kind, "text/html") || strings.HasPrefix(kind, "text/xml") ||
		bytes.HasPrefix(p, []byte(`{"`)) || bytes.HasPrefix(p, []byte(`[{"`))
}

func blobAllowedURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" || !blobAllowedHost(u.Hostname()) {
		return false
	}
	if u.Host != u.Hostname() && u.Host != u.Hostname()+":443" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key := range q {
		switch strings.ToLower(key) {
		case "access_token", "refresh_token", "oauth_token", "authorization", "cookie":
			return false
		}
	}
	return true
}

func blobAllowedHost(host string) bool {
	host = strings.ToLower(host)
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	for _, suffix := range []string{"115.com", "115cdn.com", "115cdn.net"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

var blobReservedIPs = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

func blobPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.Is6() && ip.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, prefix := range blobReservedIPs {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// Resolve once and dial only a vetted literal IP. Transport still verifies the
// TLS certificate against the original official hostname, not the dial address.
func blobDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" || !blobAllowedHost(host) {
		return nil, errBlobDownload
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, errBlobDownload
	}
	var dialer net.Dialer
	for _, ip := range ips {
		if blobPublicIP(ip) {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
	}
	return nil, errBlobDownload
}
