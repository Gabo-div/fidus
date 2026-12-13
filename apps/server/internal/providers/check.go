package providers

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

type CheckResult struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status"`
	Error     string `json:"error,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
}

// Checker makes one cheap authenticated call to tell whether an agent is reachable with its key.
type Checker struct {
	store   *Store
	client  *http.Client
	timeout time.Duration
}

func NewChecker(store *Store, client *http.Client) *Checker {
	return &Checker{store: store, client: client, timeout: 10 * time.Second}
}

func (c *Checker) Check(ctx context.Context, id int64) (CheckResult, error) {
	p, err := c.store.Get(ctx, id)
	if err != nil {
		return CheckResult{}, err
	}
	key, err := c.store.APIKey(ctx, id)
	if err != nil {
		return CheckResult{}, err
	}
	path := "/models"
	if p.Kind == KindClaudeCode {
		path = "/health"
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+path, nil)
	if err != nil {
		return CheckResult{Error: "invalid url"}, nil
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	resp, err := c.client.Do(req)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return CheckResult{Error: "unreachable", LatencyMS: elapsed}, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if p.Kind == KindClaudeCode && key == "" && resp.StatusCode/100 == 2 {
		return CheckResult{Status: http.StatusServiceUnavailable, LatencyMS: elapsed}, nil
	}
	return CheckResult{OK: resp.StatusCode/100 == 2, Status: resp.StatusCode, LatencyMS: elapsed}, nil
}
