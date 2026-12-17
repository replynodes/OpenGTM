// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package vendorcatalog_test

import (
	"math"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers/replynodes"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/vendorcatalog"
)

// Every ReplyNodes provider is either priced from its credit cost or listed
// here as having no published price; a new action must pick one.
func TestReplyNodesProvidersArePriced(t *testing.T) {
	credits := map[string]int{
		"brand": 5, "company": 1, "hiring": 5, "contacts": 9, "linkedin": 10, "site_map": 5, "crawl": 15,
		"markdown": 3, "news": 10, "web_search": 10, "styleguide": 8, "fonts": 5, "logo": 5, "domain": 2,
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
