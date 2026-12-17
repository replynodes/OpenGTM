package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/browserclient"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler/crawlertest"
)

// The Scraper page follows the crawler choice, with no browser service at all.
func TestScrapeThroughReplyNodes(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Serve("# Hello\nWrite to [us](mailto:team@example.com)")
	h := &scrapeRoutes{log: Deps{}.logger(), guard: urlGuard{lookup: scrapePublicLookup}}
	ctx := crawler.WithWorkspace(context.Background(), "ws1")

	res, err := h.scrape(ctx, "https://example.com/")
	if err != nil || res.Method != "replynodes" || res.Title != "Fake page" || len(res.Emails) != 1 || res.Emails[0] != "team@example.com" {
		t.Fatalf("%+v %v", res, err)
	}
	fake.Fail(402)
	_, err = h.scrape(ctx, "https://example.com/about")
	if status, msg := failure(err); status != http.StatusBadGateway || msg != "ReplyNodes crawler: credits exhausted (fake)" {
		t.Fatalf("failure: %d %q (%v)", status, msg, err)
	}
	// switched back, or no workspace to bill: the browser service, which this install does not have
	n := len(fake.Calls())
	if _, err := h.scrape(context.Background(), "https://example.com/"); !errors.Is(err, browserclient.ErrUnavailable) {
		t.Fatalf("no workspace: %v", err)
	}
	fake.Set(crawler.SettingKey, crawler.Builtin)
	if _, err := h.scrape(ctx, "https://example.com/"); !errors.Is(err, browserclient.ErrUnavailable) {
		t.Fatalf("built-in choice: %v", err)
	}
	if len(fake.Calls()) != n {
		t.Fatalf("calls: %v", fake.Calls())
	}
}
