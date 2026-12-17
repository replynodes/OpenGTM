package leadweb

import (
	"context"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/config"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler/crawlertest"
)

// countingBrowser is the built-in crawler's browser service; it only counts.
type countingBrowser struct{ renders, searches int }

func (b *countingBrowser) Render(context.Context, browserclient.RenderRequest) (browserclient.RenderResult, error) {
	b.renders++
	return browserclient.RenderResult{Status: 200, HTML: "<html><body>built-in page</body></html>"}, nil
}

func (b *countingBrowser) Search(context.Context, browserclient.SearchRequest) (browserclient.SearchOut, error) {
	b.searches++
	return browserclient.SearchOut{}, nil
}

func TestFetchUsesTheReplyNodesCrawlerWithoutFallback(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Serve("Write to hello@example.com")
	b := &countingBrowser{}
	f := NewFetcher(b, NewRateLimiter(), NewProxyPool(""), "test", nil)
	ctx := crawler.WithWorkspace(context.Background(), "ws1")

	r := f.Fetch(ctx, "https://example.com/contact", FetchOptions{})
	if r.Error != "" || r.StatusCode != 200 || !strings.Contains(r.Text, "hello@example.com") {
		t.Fatalf("remote fetch: %+v", r)
	}
	fake.Fail(402)
	r = f.Fetch(ctx, "https://example.com/about", FetchOptions{})
	if r.Error != "ReplyNodes crawler: credits exhausted (fake)" || r.Text != "" {
		t.Fatalf("remote failure: %+v", r)
	}
	if b.renders != 0 {
		t.Fatalf("the built-in crawler ran %d times", b.renders)
	}
	if got := fake.Priced(); len(got) != 2 || got[0] != "ws1 replynodes_markdown" {
		t.Fatalf("priced: %v", got)
	}

	// switched back: the built-in crawler again, and no ReplyNodes call
	fake.Set(crawler.SettingKey, crawler.Builtin)
	n := len(fake.Calls())
	f.Fetch(ctx, "https://example.com/team", FetchOptions{Tier: 2})
	if len(fake.Calls()) != n || b.renders == 0 {
		t.Fatalf("built-in choice: calls %v, renders %d", fake.Calls(), b.renders)
	}
}

func TestSearchUsesTheReplyNodesCrawlerWithoutFallback(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Result("Acme", "https://acme.example/", "makers")
	b := &countingBrowser{}
	cfg, err := config.LeadwebFrom(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, nil, "test", nil).Search
	s.browser = b
	// the workspace arrives only in the options, as in lead research
	o := SearchOptions{MaxResults: 3, Workspace: "ws1"}
	hits := s.Text(context.Background(), "acme makers", o)
	if len(hits) != 1 || hits[0].Href != "https://acme.example/" || hits[0].Source != crawler.ReplyNodes {
		t.Fatalf("hits: %+v", hits)
	}
	if got := fake.Priced(); len(got) != 1 || got[0] != "ws1 replynodes_web_search" {
		t.Fatalf("priced: %v", got)
	}
	ctx := crawler.WithWorkspace(context.Background(), "ws1")
	fake.Fail(401)
	if _, err := s.WebSearch(ctx, "other", 3, true); err == nil || err.Error() != "ReplyNodes crawler: API key rejected (fake)" {
		t.Fatalf("web search error: %v", err)
	}
	if hits := s.News(ctx, "acme", SearchOptions{Workspace: "ws1"}); len(hits) != 0 {
		t.Fatalf("news: %+v", hits)
	}
	if b.searches != 0 {
		t.Fatalf("the built-in search ran %d times", b.searches)
	}
}
