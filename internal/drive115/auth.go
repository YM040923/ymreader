package drive115

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const authorizationTTL = 4 * time.Minute

type authorization struct {
	owner, id, verifier string
	uid, sign, stamp    string
	deadline            time.Time
}

type tokens struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token"`
	Expires time.Time `json:"expires"`
}

type binding struct {
	Account Account `json:"account"`
	tokens
}

func (c *Client) path() string {
	return filepath.Join(c.dir, "drive115.json")
}

func (c *Client) load() (*binding, error) {
	if strings.TrimSpace(c.dir) == "" {
		return nil, errStorage
	}
	data, err := os.ReadFile(c.path())
	if os.IsNotExist(err) {
		return nil, nil
	}
	var b binding
	if err != nil || json.Unmarshal(data, &b) != nil || !digits(b.Account.ID) ||
		b.Access == "" || b.Refresh == "" || b.Expires.IsZero() {
		return nil, errStorage
	}
	return &b, nil
}

// Save only complete bindings. CreateTemp creates a 0600 file; rename in the
// same directory so a failed write never truncates the previous binding.
func (c *Client) save(b *binding) error {
	if os.MkdirAll(c.dir, 0700) != nil {
		return errStorage
	}
	f, err := os.CreateTemp(c.dir, ".drive115-*")
	if err != nil {
		return errStorage
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Rename(f.Name(), c.path()) != nil {
		return errStorage
	}
	return nil
}

// Disconnect does not revoke anything on the server.
func (c *Client) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop != nil {
		c.stop()
	}
	c.pending = nil
	c.bound = nil
	if strings.TrimSpace(c.dir) == "" {
		return errStorage
	}
	if err := os.Remove(c.path()); err != nil && !os.IsNotExist(err) {
		c.loadErr = errStorage
		return errStorage
	}
	c.loadErr = nil
	return nil
}

func nonce() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", errors.New("生成授权随机数失败")
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// Start binds an opaque local handle to the authenticated administrator. The
// verifier and the provider's polling parameters never leave the client.
func (c *Client) Start(ctx context.Context, owner string) (id string, qrcode string, err error) {
	if strings.TrimSpace(owner) == "" {
		return "", "", errInput
	}
	ctx, done, err := c.begin(ctx, false)
	if err != nil {
		return "", "", err
	}
	defer done()
	c.mu.Lock()
	b, p, loadErr := c.bound, c.pending, c.loadErr
	c.mu.Unlock()
	if loadErr != nil {
		return "", "", loadErr
	}
	if b != nil {
		return "", "", errors.New("已有绑定账号，请先解绑")
	}
	if p != nil && time.Now().Before(p.deadline) && p.owner != owner {
		return "", "", errors.New("另一名管理员正在授权，请稍后再试")
	}
	id, err = nonce()
	if err != nil {
		return "", "", err
	}
	verifier, err := nonce()
	if err != nil {
		return "", "", err
	}
	digest := sha256.Sum256([]byte(verifier))
	deadline := time.Now().Add(authorizationTTL)
	out, err := c.call(ctx, deviceAPI, url.Values{
		"client_id":             {appID},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method": {"sha256"},
	}, "")
	if err != nil {
		return "", "", err
	}
	var code struct {
		UID, Time    text
		QRCode, Sign string
	}
	if json.Unmarshal(out.Data, &code) != nil || code.UID == "" || code.Sign == "" ||
		!digits(string(code.Time)) || strings.TrimSpace(code.QRCode) == "" {
		return "", "", errResponse
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || !time.Now().Before(deadline) {
		return "", "", errStopped
	}
	c.pending = &authorization{
		owner: owner, id: id, verifier: verifier, deadline: deadline,
		uid: string(code.UID), stamp: string(code.Time), sign: code.Sign,
	}
	return id, code.QRCode, nil
}

// Poll makes at most one status request. Confirmation consumes the handle even
// on failure: a single-use authorization code must never be replayed.
func (c *Client) Poll(ctx context.Context, owner, id string) (state string, err error) {
	ctx, done, err := c.begin(ctx, false)
	if err != nil {
		return "", err
	}
	defer done()
	c.mu.Lock()
	p := c.pending
	c.mu.Unlock()
	if p == nil || p.owner != owner || p.id != id {
		return "", errors.New("授权会话无效或不属于当前管理员")
	}
	ctx, cancel := context.WithDeadline(ctx, p.deadline)
	defer cancel()
	var result *binding
	if time.Now().Before(p.deadline) {
		state, result, err = c.pollOnce(ctx, p)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.pending != p:
		return "cancelled", nil
	case !time.Now().Before(p.deadline):
		c.pending = nil
		return "expired", nil
	case state == "waiting" || state == "scanned":
		return state, nil
	case state == "" && err != errDenied && err != errRate:
		// A cancelled long poll did not attempt a code exchange.
		return "", err
	}
	c.pending = nil
	if err != nil || result == nil {
		return state, err
	}
	if ctx.Err() != nil {
		return "cancelled", errStopped
	}
	if err := c.save(result); err != nil {
		return "cancelled", err
	}
	c.bound = result
	return "connected", nil
}

func (c *Client) pollOnce(ctx context.Context, p *authorization) (string, *binding, error) {
	out, err := c.call(ctx, statusAPI, url.Values{
		"uid": {p.uid}, "time": {p.stamp}, "sign": {p.sign},
	}, "")
	if err != nil {
		return "", nil, err
	}
	var data struct{ Status text }
	if len(out.Data) != 0 && string(out.Data) != "[]" && json.Unmarshal(out.Data, &data) != nil {
		return "", nil, errResponse
	}
	switch data.Status {
	case "", "0":
		return "waiting", nil, nil
	case "1":
		return "scanned", nil, nil
	case "-1":
		return "expired", nil, nil
	case "-2":
		return "cancelled", nil, nil
	case "2":
	default:
		return "", nil, errResponse
	}
	t, err := c.exchange(ctx, tokenAPI, url.Values{"uid": {p.uid}, "code_verifier": {p.verifier}})
	if err != nil {
		return "cancelled", nil, err
	}
	out, err = c.call(ctx, userAPI, nil, t.Access)
	if err != nil {
		return "cancelled", nil, err
	}
	var user struct {
		ID   text   `json:"user_id"`
		Name string `json:"user_name"`
	}
	if json.Unmarshal(out.Data, &user) != nil || !digits(string(user.ID)) || user.ID == "0" {
		return "cancelled", nil, errResponse
	}
	return "connected", &binding{Account: Account{ID: string(user.ID), Name: user.Name}, tokens: t}, nil
}

func (c *Client) exchange(ctx context.Context, endpoint string, args url.Values) (tokens, error) {
	out, err := c.call(ctx, endpoint, args, "")
	if err != nil {
		return tokens{}, err
	}
	var data struct {
		Access  string      `json:"access_token"`
		Refresh string      `json:"refresh_token"`
		Seconds json.Number `json:"expires_in"`
	}
	if json.Unmarshal(out.Data, &data) != nil || data.Access == "" || data.Refresh == "" {
		return tokens{}, errResponse
	}
	seconds, err := data.Seconds.Int64()
	if err != nil || seconds <= 0 || seconds > (1<<63-1)/int64(time.Second) {
		return tokens{}, errResponse
	}
	return tokens{data.Access, data.Refresh, time.Now().Add(time.Duration(seconds) * time.Second)}, nil
}

func (c *Client) refresh(ctx context.Context, b *binding) error {
	t, err := c.exchange(ctx, refreshAPI, url.Values{"refresh_token": {b.Refresh}})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bound != b {
		return errStopped
	}
	// Store the rotated refresh token even if the caller stopped waiting.
	if err := c.save(&binding{Account: b.Account, tokens: t}); err != nil {
		c.bound, c.loadErr = nil, err
		return err
	}
	b.tokens = t
	return nil
}
