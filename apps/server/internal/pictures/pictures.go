// Package pictures keeps the profile pictures of chats on disk, so each is downloaded from WhatsApp or Telegram
// once in a while instead of on every page view. The browser loads them from Fidus, since the CSP only allows 'self'.
package pictures

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MaxBytes bounds a picture; chat pictures are small previews.
const MaxBytes = 1 << 20

// ErrNone means the chat has no picture, or the account may not see it.
var ErrNone = errors.New("pictures: no picture")

type Fetch func(ctx context.Context) ([]byte, error)

type Cache struct {
	Dir string
	TTL time.Duration
	Now func() time.Time
}

func (c *Cache) path(sourceID int64, ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return filepath.Join(c.Dir, strconv.FormatInt(sourceID, 10), hex.EncodeToString(sum[:16]))
}

// Get returns the cached picture, or fetches and stores it. An empty file records that the chat has none;
// a failed fetch is not stored, so it is tried again next time.
func (c *Cache) Get(ctx context.Context, sourceID int64, ref string, fetch Fetch) ([]byte, error) {
	path := c.path(sourceID, ref)
	if info, err := os.Stat(path); err == nil && c.Now().Sub(info.ModTime()) < c.TTL {
		data, err := os.ReadFile(path)
		if err == nil {
			if len(data) == 0 {
				return nil, ErrNone
			}
			return data, nil
		}
	}
	data, err := fetch(ctx)
	if err != nil && !errors.Is(err, ErrNone) {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("pictures: %d bytes is too large", len(data))
	}
	if serr := c.store(path, data); serr != nil {
		return nil, serr
	}
	if errors.Is(err, ErrNone) {
		return nil, ErrNone
	}
	return data, nil
}

func (c *Cache) store(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".picture-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	now := c.Now()
	if err := os.Chtimes(tmp.Name(), now, now); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Download fetches a picture over HTTPS from a host ending in one of the given suffixes, such as ".whatsapp.net".
func Download(ctx context.Context, client *http.Client, link string, hosts ...string) ([]byte, error) {
	if link == "" {
		return nil, ErrNone
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !allowed(u.Hostname(), hosts) {
		return nil, fmt.Errorf("pictures: refusing to download from %q", u.Host)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		return nil, ErrNone
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("pictures: download answered %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
}

func allowed(host string, suffixes []string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}
