// Package github is the bot's GitHub client, authenticated as a GitHub App
// (bot/docs/DESIGN.md §8.1). Raw REST over net/http, like the Telegram client: an
// RS256 JWT for the App, exchanged for a 1-hour installation token (cached, refreshed
// early). Actions done with an installation token trigger workflows, which is what
// starts claude.yml when the bot labels an issue.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Client struct {
	AppID string
	Key   *rsa.PrivateKey
	Repo  string // owner/name
	Base  string // API base, default https://api.github.com
	HTTP  *http.Client
	Now   func() time.Time

	mu      sync.Mutex
	instID  int64
	token   string
	tokenAt time.Time // expiry
}

// ParseKey reads the App's private key (PKCS#1 as GitHub issues it, or PKCS#8).
func ParseKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("no PEM block in GitHub App private key")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse GitHub App private key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("GitHub App private key is not RSA")
	}
	return rk, nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) base() string {
	if c.Base != "" {
		return strings.TrimSuffix(c.Base, "/")
	}
	return "https://api.github.com"
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// JWT is the App's own credential: iat 60 s in the past (clock skew), 9-minute expiry.
func (c *Client) JWT() (string, error) {
	now := c.now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": c.AppID})
	signing := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(nil, c.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// APIError is a non-2xx response. Message is GitHub's "message" field.
type APIError struct {
	Method, Path string
	Status       int
	Message      string
	RateLimited  bool
}

func (e *APIError) Error() string {
	return fmt.Sprintf("github %s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
}

// Retryable: rate limits, server errors and network trouble are worth retrying;
// other 4xx (bad credentials, missing permission, validation) are not.
func Retryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.RateLimited || ae.Status == http.StatusTooManyRequests || ae.Status >= 500
	}
	return true
}

func (c *Client) do(ctx context.Context, method, path, auth string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", auth)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var m struct {
			Message string `json:"message"`
		}
		json.Unmarshal(raw, &m)
		return &APIError{Method: method, Path: path, Status: resp.StatusCode, Message: m.Message,
			RateLimited: resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0"}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// installationToken returns a cached token, or finds the App's installation on Repo
// and mints a new one.
func (c *Client) installationToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Before(c.tokenAt.Add(-5*time.Minute)) {
		return c.token, nil
	}
	jwt, err := c.JWT()
	if err != nil {
		return "", err
	}
	if c.instID == 0 {
		var inst struct {
			ID int64 `json:"id"`
		}
		if err := c.do(ctx, http.MethodGet, "/repos/"+c.Repo+"/installation", "Bearer "+jwt, nil, &inst); err != nil {
			return "", fmt.Errorf("find the App's installation on %s (is it installed?): %w", c.Repo, err)
		}
		c.instID = inst.ID
	}
	var tok struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", c.instID), "Bearer "+jwt, nil, &tok); err != nil {
		return "", err
	}
	c.token, c.tokenAt = tok.Token, tok.ExpiresAt
	return c.token, nil
}

func (c *Client) api(ctx context.Context, method, path string, in, out any) error {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return err
	}
	err = c.do(ctx, method, path, "token "+tok, in, out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		c.mu.Lock()
		c.token = "" // revoked or expired early: mint a fresh one next time
		c.mu.Unlock()
	}
	return err
}

type Issue struct {
	Number int64  `json:"number"`
	URL    string `json:"html_url"`
	Body   string `json:"body"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (i Issue) HasLabel(name string) bool {
	for _, l := range i.Labels {
		if l.Name == name {
			return true
		}
	}
	return false
}

// FindIssue looks for an issue (any state) with label whose body contains marker. It is
// the idempotency check for issue creation across crashes: the search API lags, the
// issue list doesn't.
func (c *Client) FindIssue(ctx context.Context, label, marker string) (Issue, bool, error) {
	for page := 1; page <= 10; page++ {
		var issues []Issue
		path := fmt.Sprintf("/repos/%s/issues?state=all&labels=%s&per_page=100&page=%d", c.Repo, url.QueryEscape(label), page)
		if err := c.api(ctx, http.MethodGet, path, nil, &issues); err != nil {
			return Issue{}, false, err
		}
		for _, is := range issues {
			if strings.Contains(is.Body, marker) {
				return is, true, nil
			}
		}
		if len(issues) < 100 {
			break
		}
	}
	return Issue{}, false, nil
}

func (c *Client) CreateIssue(ctx context.Context, title, body string, labels []string) (Issue, error) {
	var is Issue
	err := c.api(ctx, http.MethodPost, "/repos/"+c.Repo+"/issues", map[string]any{"title": title, "body": body, "labels": labels}, &is)
	return is, err
}

func (c *Client) AddLabels(ctx context.Context, number int64, labels ...string) error {
	return c.api(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/labels", c.Repo, number), map[string]any{"labels": labels}, nil)
}

// Label is a repo label to make sure exists.
type Label struct{ Name, Color, Description string }

// EnsureLabel creates a label if the repo doesn't have it.
func (c *Client) EnsureLabel(ctx context.Context, l Label) error {
	err := c.api(ctx, http.MethodGet, "/repos/"+c.Repo+"/labels/"+url.PathEscape(l.Name), nil, nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
		return err
	}
	err = c.api(ctx, http.MethodPost, "/repos/"+c.Repo+"/labels", map[string]string{"name": l.Name, "color": l.Color, "description": l.Description}, nil)
	if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity {
		return nil // created meanwhile
	}
	return err
}
