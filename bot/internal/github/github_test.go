package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestParseKey(t *testing.T) {
	k := testKey(t)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	for _, p := range [][]byte{pkcs1, pkcs8} {
		got, err := ParseKey(p)
		if err != nil || !got.Equal(k) {
			t.Fatalf("parse: %v", err)
		}
	}
	if _, err := ParseKey([]byte("nope")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestJWT(t *testing.T) {
	k := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	c := &Client{AppID: "12345", Key: k, Now: func() time.Time { return now }}
	jwt, err := c.JWT()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatal(jwt)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if err := rsa.VerifyPKCS1v15(&k.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatal("bad signature")
	}
	var claims map[string]any
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	if claims["iss"] != "12345" || claims["iat"].(float64) != float64(now.Unix()-60) || claims["exp"].(float64) != float64(now.Add(9*time.Minute).Unix()) {
		t.Fatalf("claims %v", claims)
	}
}

// fakeGH serves the endpoints the client uses and records calls.
type fakeGH struct {
	mu        sync.Mutex
	calls     []string
	tokens    int
	issues    []map[string]any
	labels    map[string]bool
	failIssue int // status to return on POST /issues
}

func (f *fakeGH) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	auth := r.Header.Get("Authorization")
	switch {
	case r.URL.Path == "/repos/o/r/installation":
		if !strings.HasPrefix(auth, "Bearer ") {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"id":77}`))
	case r.URL.Path == "/app/installations/77/access_tokens":
		f.tokens++
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"token": "ghs_tok", "expires_at": time.Now().Add(time.Hour)})
	case auth != "token ghs_tok":
		w.WriteHeader(401)
		w.Write([]byte(`{"message":"Bad credentials"}`))
	case r.URL.Path == "/repos/o/r/issues" && r.Method == http.MethodGet:
		json.NewEncoder(w).Encode(f.issues)
	case r.URL.Path == "/repos/o/r/issues" && r.Method == http.MethodPost:
		if f.failIssue != 0 {
			w.WriteHeader(f.failIssue)
			w.Write([]byte(`{"message":"nope"}`))
			return
		}
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		n := len(f.issues) + 1
		is := map[string]any{"number": n, "html_url": "https://github.com/o/r/issues/" + string(rune('0'+n)), "body": in["body"],
			"labels": []map[string]string{{"name": "from-client"}}}
		f.issues = append(f.issues, is)
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(is)
	case strings.HasPrefix(r.URL.Path, "/repos/o/r/issues/") && strings.HasSuffix(r.URL.Path, "/labels"):
		w.Write([]byte(`[]`))
	case strings.HasPrefix(r.URL.Path, "/repos/o/r/labels/"):
		if f.labels[strings.TrimPrefix(r.URL.Path, "/repos/o/r/labels/")] {
			w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(404)
	case r.URL.Path == "/repos/o/r/labels":
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		f.labels[in["name"]] = true
		w.WriteHeader(201)
	default:
		w.WriteHeader(404)
	}
}

func TestIssueFlow(t *testing.T) {
	f := &fakeGH{labels: map[string]bool{"from-client": true}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := &Client{AppID: "1", Key: testKey(t), Repo: "o/r", Base: srv.URL}
	ctx := context.Background()

	if err := c.EnsureLabel(ctx, Label{Name: "ready-for-claude", Color: "7057ff"}); err != nil || !f.labels["ready-for-claude"] {
		t.Fatalf("ensure label: %v", err)
	}
	if err := c.EnsureLabel(ctx, Label{Name: "from-client"}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := c.FindIssue(ctx, "from-client", "<!-- gopal-bot:request=3 -->"); err != nil || found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	is, err := c.CreateIssue(ctx, "[bot] T", "body\n<!-- gopal-bot:request=3 -->", []string{"from-client"})
	if err != nil || is.Number != 1 || !is.HasLabel("from-client") {
		t.Fatalf("%+v %v", is, err)
	}
	if err := c.AddLabels(ctx, is.Number, "ready-for-claude"); err != nil {
		t.Fatal(err)
	}
	got, found, err := c.FindIssue(ctx, "from-client", "<!-- gopal-bot:request=3 -->")
	if err != nil || !found || got.Number != 1 {
		t.Fatalf("find after create: %+v %v %v", got, found, err)
	}
	if f.tokens != 1 {
		t.Fatalf("installation token minted %d times, want 1 (cached)", f.tokens)
	}
}

func TestErrors(t *testing.T) {
	f := &fakeGH{labels: map[string]bool{}, failIssue: 422}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := &Client{AppID: "1", Key: testKey(t), Repo: "o/r", Base: srv.URL}
	_, err := c.CreateIssue(context.Background(), "t", "b", nil)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 422 || ae.Message != "nope" || Retryable(err) {
		t.Fatalf("422: %v", err)
	}
	f.failIssue = 502
	if _, err := c.CreateIssue(context.Background(), "t", "b", nil); !Retryable(err) {
		t.Fatalf("502 must be retryable: %v", err)
	}
	notInstalled := &Client{AppID: "1", Key: testKey(t), Repo: "x/y", Base: srv.URL}
	if _, err := notInstalled.CreateIssue(context.Background(), "t", "b", nil); err == nil || !strings.Contains(err.Error(), "is it installed?") {
		t.Fatalf("missing installation: %v", err)
	}
}

func TestNextPatchTag(t *testing.T) {
	cases := []struct {
		tags []string
		want string
	}{
		{[]string{"v0.15.1", "v0.15.0", "v0.14.0"}, "v0.15.2"},
		{[]string{"v1.2.9", "v1.2.10", "v1.3.0-rc1", "bot-v9.9.9"}, "v1.2.11"},
		{[]string{"v0.9.0", "v0.10.0"}, "v0.10.1"},
		{[]string{"latest", "bot-v1.0.0"}, "v0.0.1"},
		{nil, "v0.0.1"},
	}
	for _, c := range cases {
		if got := NextPatchTag(c.tags); got != c.want {
			t.Errorf("NextPatchTag(%v) = %s, want %s", c.tags, got, c.want)
		}
	}
}
