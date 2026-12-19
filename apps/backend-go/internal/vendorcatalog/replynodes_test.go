// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package vendorcatalog_test

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/replynodes"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/vendorcatalog"
)

// Every ReplyNodes provider is either priced from its credit cost or listed
// here as having no published price; a new action must pick one.
func TestReplyNodesProvidersArePriced(t *testing.T) {
	credits := map[string]int{
		// brand, styleguide, fonts, logo and domain call /v1/brand/*, which the production gateway does not
		// meter: a known 0 (see TestReplyNodesPriceFollowsBrandRoutes).
		"brand": 0, "company": 1, "hiring": 5, "contacts": 9, "linkedin": 10, "site_map": 5, "crawl": 15,
		"markdown": 3, "news": 10, "web_search": 10, "styleguide": 0, "fonts": 0, "logo": 0, "domain": 0,
		"research": 0, "intelligence": 0, "app_store": 3, "google_play": 3, "youtube": 3, "hackernews": 3,
		"reddit": 2,
	}
	unpriced := map[string]bool{"google_maps": true, "instagram": true, "tiktok": true, "shopping": true}

	names := replynodes.Actions()
	if len(names) != len(credits)+len(unpriced) {
		t.Fatalf("%d providers, %d priced + %d unpriced listed", len(names), len(credits), len(unpriced))
	}
	for _, name := range names {
		short := name[len("replynodes_"):]
		if unpriced[short] {
			if vendorcatalog.HasKnownCost(name) {
				t.Errorf("%s: has a price but is listed as unpriced", name)
			}
			continue
		}
		c, ok := credits[short]
		if !ok || !vendorcatalog.HasKnownCost(name) {
			t.Errorf("%s: no price", name)
			continue
		}
		if got, want := vendorcatalog.BaseCost(name), float64(c)*0.002; math.Abs(got-want) > 1e-12 {
			t.Errorf("%s: cost $%v, want $%v (%d credits)", name, got, want, c)
		}
		if !vendorcatalog.IsBYOK(name) {
			t.Errorf("%s: must be billed to the user's own key", name)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The production gateway does not meter /v1/brand/*, so a provider whose calls all go there costs a
// known 0 and every other priced provider must stay paid. The test runs each provider against a fake
// API that records the paths it asks for, so a new or re-routed action cannot keep a wrong price.
func TestReplyNodesPriceFollowsBrandRoutes(t *testing.T) {
	unpriced := map[string]bool{"google_maps": true, "instagram": true, "tiktok": true, "shopping": true}
	freeWant := map[string]bool{"brand": true, "styleguide": true, "fonts": true, "logo": true, "domain": true}
	// research and intelligence are free for another reason (their routes are not metered at all).
	otherFree := map[string]bool{"research": true, "intelligence": true}

	for _, name := range replynodes.Actions() {
		short := name[len("replynodes_"):]
		if unpriced[short] {
			continue
		}
		var paths []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			paths = append(paths, r.URL.Path)
			return &http.Response{StatusCode: 404, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"error":{"code":"not_found"}}`)), Request: r}, nil
		})}
		p, ok := providers.Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		lead := map[string]any{"company": "Acme", "website": "https://acme.io/", "domain": "acme.io"}
		if _, err := p.Enrich(context.Background(), client, func() (string, error) { return "rn_test_0000000000000000", nil },
			providers.Input{Lead: lead}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(paths) == 0 {
			t.Fatalf("%s: made no ReplyNodes call, so its price cannot be checked", name)
		}
		allBrand := true
		for _, path := range paths {
			if !strings.HasPrefix(path, "/v1/brand/") {
				allBrand = false
			}
		}
		if allBrand != freeWant[short] {
			t.Errorf("%s: calls %v; the brand-only providers are %v", name, paths, freeWant)
		}
		if !vendorcatalog.HasKnownCost(name) {
			t.Errorf("%s: a free provider must have a known price of 0, not an unknown one", name)
		}
		free := vendorcatalog.BaseCost(name) == 0
		if free != (allBrand || otherFree[short]) {
			t.Errorf("%s: cost $%v for calls %v", name, vendorcatalog.BaseCost(name), paths)
		}
		if free && vendorcatalog.IsPaid(name) {
			t.Errorf("%s: IsPaid with a zero cost", name)
		}
	}
}
