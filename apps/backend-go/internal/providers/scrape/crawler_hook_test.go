package scrape

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler/crawlertest"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// noDirect fails the test if a provider fetches a site itself.
func noDirect(t *testing.T) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("the built-in crawler fetched %s", r.URL)
		return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
}

func TestDeepScraperThroughReplyNodes(t *testing.T) {
	Configure(Deps{})
	fake := crawlertest.Install(t)
	fake.SiteMap("https://example.org/", "https://example.org/contact/", "https://elsewhere.example/about")
	fake.Serve("Mail [us](mailto:hello@example.org)")
	ctx := crawler.WithWorkspace(context.Background(), "ws-deep")
	lead := map[string]any{"website": "https://example.org"}

	out, err := deepScraper{}.Enrich(ctx, noDirect(t), nil, providers.Input{Lead: lead, Field: "email"})
	if err != nil || out.Value != "hello@example.org" {
		t.Fatalf("email: %+v %v", out, err)
	}
	// only the pages the site map lists on this domain are paid for
	want := []string{"/v1/webcontext/map https://example.org", "/v1/webcontext/scrape https://example.org/", "/v1/webcontext/scrape https://example.org/contact"}
	if got := strings.Join(fake.Calls(), "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", got)
	}
}

func TestDeepScraperShowsTheReplyNodesErrorAndStops(t *testing.T) {
	Configure(Deps{})
	fake := crawlertest.Install(t)
	fake.Fail(402)
	ctx := crawler.WithWorkspace(context.Background(), "ws-deep-402")
	out, err := deepScraper{}.Enrich(ctx, noDirect(t), nil,
		providers.Input{Lead: map[string]any{"website": "https://example.net"}, Field: "email"})
	if err != nil || out.Error != "ReplyNodes crawler: credits exhausted (fake)" {
		t.Fatalf("%+v %v", out, err)
	}
	if got := fake.Calls(); len(got) != 1 {
		t.Fatalf("calls after an account failure: %v", got)
	}
}

func TestWebsiteScraperThroughReplyNodes(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Serve("Write to sales@acme-widgets.io")
	Configure(Deps{Fetch: leadweb.NewFetcher(nil, leadweb.NewRateLimiter(), leadweb.NewProxyPool(""), "test", nil)})
	t.Cleanup(func() { Configure(Deps{}) })
	ctx := crawler.WithWorkspace(context.Background(), "ws-site")

	out, err := websiteScraper{}.Enrich(ctx, noDirect(t), nil,
		providers.Input{Lead: map[string]any{"website": "https://example.com"}, Field: "email"})
	if err != nil || out.Value != "sales@acme-widgets.io" {
		t.Fatalf("email: %+v %v (calls %v)", out, err, fake.Calls())
	}
	fake.Fail(429)
	before := len(fake.Calls())
	out, err = websiteScraper{}.Enrich(ctx, noDirect(t), nil,
		providers.Input{Lead: map[string]any{"website": "https://example.edu"}, Field: "email"})
	if err != nil || out.Error != "ReplyNodes crawler: rate limit reached (fake)" {
		t.Fatalf("failure: %+v %v", out, err)
	}
	if got := fake.Calls()[before:]; len(got) != 1 {
		t.Fatalf("calls after an account failure: %v", got)
	}
}
