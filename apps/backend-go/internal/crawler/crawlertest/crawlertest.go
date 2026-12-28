// Package crawlertest installs a ReplyNodes crawler over a fake gateway, key
// and ledger, for tests of the code that uses internal/crawler.
package crawlertest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
)

// Key is the fake ReplyNodes credential the gateway accepts.
const Key = "rn_test_fake_key_000000"

// Fake is the gateway, the settings and the ledger.
type Fake struct {
	mu       sync.Mutex
	settings map[string]string
	calls    []string
	ledger   []string
	status   int
	markdown string
	links    []string
	siteURLs []string
	results  []map[string]string
	bodies   map[string]string
}

// Install wires a router with the fake key and removes it after the test.
func Install(t testing.TB) *Fake {
	t.Helper()
	f := &Fake{settings: map[string]string{crawler.KeyEnv: Key}, status: http.StatusOK}
	srv := httptest.NewServer(f)
	crawler.Install(&crawler.Router{Secrets: f, Ledger: f, BaseURL: srv.URL})
	t.Cleanup(func() { crawler.Install(nil); srv.Close() })
	return f
}

// Set stores one setting ("" removes it).
func (f *Fake) Set(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings[key] = value
}

// Fail makes every gateway call answer status.
func (f *Fake) Fail(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

// Serve sets what a page scrape returns.
func (f *Fake) Serve(markdown string, links ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markdown, f.links = markdown, links
}

// SiteMap sets what a site map returns.
func (f *Fake) SiteMap(urls ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.siteURLs = urls
}

// Result adds one search result.
func (f *Fake) Result(title, url, snippet string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, map[string]string{"title": title, "url": url, "snippet": snippet})
}

// Body sets the whole response body of path, for calls whose decoded query (keys sorted) starts with match.
func (f *Fake) Body(path, match, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bodies == nil {
		f.bodies = map[string]string{}
	}
	f.bodies[path+" "+match] = body
}

// Calls lists the gateway requests as "path target-or-query".
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// Priced lists the ledger admissions as "workspace provider".
func (f *Fake) Priced() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ledger...)
}

// Get implements crawler.Secrets.
func (f *Fake) Get(_ context.Context, _, key string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings[key], "global", nil
}

// Open implements crawler.Ledger.
func (f *Fake) Open(_ context.Context, ws, provider string, _ int64) (func(crawler.Outcome), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ledger = append(f.ledger, ws+" "+provider)
	return func(crawler.Outcome) {}, nil
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	f.calls = append(f.calls, r.URL.Path+" "+q.Get("url")+q.Get("q")+q.Get("query"))
	if r.Header.Get("Authorization") != "Bearer "+Key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != http.StatusOK {
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, `{"error":{"code":"fake"}}`)
		return
	}
	raw, _ := url.QueryUnescape(r.URL.RawQuery)
	for k, body := range f.bodies {
		if path, match, _ := strings.Cut(k, " "); path == r.URL.Path && strings.HasPrefix(raw, match) {
			_, _ = io.WriteString(w, body)
			return
		}
	}
	var data any
	switch r.URL.Path {
	case "/v1/webcontext/scrape":
		data = map[string]any{"url": q.Get("url"), "title": "Fake page", "markdown": f.markdown, "links": f.links}
	case "/v1/webcontext/map":
		data = map[string]any{"urls": f.siteURLs}
	case "/v1/web/search":
		data = map[string]any{"data": f.results}
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}
