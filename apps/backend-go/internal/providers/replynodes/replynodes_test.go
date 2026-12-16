// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package replynodes

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// testKey is a fake credential; it must never show up in an Output.
const testKey = "rn_test_0000000000000000"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// route answers by request path; unknown paths get 404.
type route map[string]struct {
	status int
	body   string
}

func serve(t *testing.T, routes route, seen *[]*http.Request) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		*seen = append(*seen, r)
		key := r.URL.Path
		if r.URL.Path == "/v1/webcontext/scrape" {
			key += "?" + r.URL.Query().Get("url")
		}
		res, ok := routes[key]
		if !ok {
			res.status, res.body = 404, `{"error":{"code":"not_found"}}`
		}
		return &http.Response{StatusCode: res.status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(res.body)), Request: r}, nil
	})}
}

func run(t *testing.T, name string, routes route, lead map[string]any, field string) (providers.Output, []*http.Request) {
	t.Helper()
	var seen []*http.Request
	p, ok := providers.Get(name)
	if !ok {
		t.Fatalf("provider %s not registered", name)
	}
	out, err := p.Enrich(context.Background(), serve(t, routes, &seen),
		func() (string, error) { return testKey, nil }, providers.Input{Lead: lead, Field: field})
	if err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if strings.Contains(out.Error, testKey) {
		t.Fatal("API key leaked into the error")
	}
	for _, r := range seen {
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Fatalf("missing bearer header on %s", r.URL.Path)
		}
		if strings.Contains(r.URL.RawQuery, testKey) {
			t.Fatal("API key leaked into the URL")
		}
		if r.URL.Host != "api.replynodes.com" || r.URL.Scheme != "https" {
			t.Fatalf("unexpected host %s", r.URL.String())
		}
	}
	return out, seen
}

func get(t *testing.T, out providers.Output, k string) string {
	t.Helper()
	if out.Extra == nil {
		t.Fatalf("no fields (error %q)", out.Error)
	}
	v, _ := out.Extra.Get(k)
	s, _ := v.(string)
	return s
}

func TestEveryActionRegisteredWithSharedKey(t *testing.T) {
	names := Actions()
	if len(names) < 20 {
		t.Fatalf("only %d actions", len(names))
	}
	for _, n := range names {
		p, ok := providers.Get(n)
		if !ok {
			t.Fatalf("%s not registered", n)
		}
		k, ok := p.(providers.Keyed)
		if !ok || len(k.KeyEnv()) != 1 || k.KeyEnv()[0] != EnvKey {
			t.Errorf("%s must read %s", n, EnvKey)
		}
		if len(p.(provider).Capabilities()) == 0 {
			t.Errorf("%s has no capabilities", n)
		}
	}
}

func TestBrandFromCapturedShape(t *testing.T) {
	body := `{"data":{"domain":"stripe.com","url":"https://stripe.com","name":"Stripe",
		"description":"Financial infrastructure to grow your revenue.","favicon":"https://stripe.com/favicon.ico",
		"og_image":"https://images.stripeassets.com/og.png","primary_logo":"https://stripe.com/logo.svg",
		"logos":[{"kind":"svg","url":"https://stripe.com/logo.svg"}],
		"colors":[{"hex":"#635bff","usage":"accent","count":12},{"hex":"#0a2540","usage":"text","count":9}],
		"fonts":["sohne-var"],
		"social_links":["https://github.com/stripe","https://www.linkedin.com/company/stripe/","https://twitter.com/share?u=x"]},
		"meta":{"request_id":"req_1"}}`
	out, seen := run(t, "replynodes_brand", route{"/v1/brand/retrieve": {200, body}},
		map[string]any{"company": "Stripe", "website": "https://www.stripe.com/"}, "description")
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	if q := seen[0].URL.Query().Get("domain"); q != "stripe.com" {
		t.Errorf("domain query = %q", q)
	}
	if out.Value != "Financial infrastructure to grow your revenue." || out.Confidence != 0.85 {
		t.Errorf("value = %v conf = %v", out.Value, out.Confidence)
	}
	for k, want := range map[string]string{"logo_url": "https://stripe.com/logo.svg", "brand_colors": "#635bff, #0a2540",
		"brand_fonts": "sohne-var", "linkedin_url": "https://www.linkedin.com/company/stripe",
		"github_url": "https://github.com/stripe", "twitter_url": ""} {
		if got := get(t, out, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestContactsFollowsContactPage(t *testing.T) {
	home := `{"data":{"url":"https://acme.io","title":"Acme","markdown":"Welcome. Write to press@acme.io or logo@2x.png",
		"links":["https://acme.io/contact","https://acme.io/about","mailto:hello@acme.io?subject=hi","tel:+1 (415) 555-0100",
		"https://www.linkedin.com/company/acme-io/","https://x.com/acme","https://facebook.com/sharer.php?u=1"]}}`
	contact := `{"data":{"url":"https://acme.io/contact","markdown":"Sales: sales@acme.io. Partner: bob@gmail.com","links":[]}}`
	about := `{"data":{"url":"https://acme.io/about","markdown":"About us","links":["https://www.instagram.com/acme/"]}}`
	out, seen := run(t, "replynodes_contacts", route{
		"/v1/webcontext/scrape?https://acme.io":         {200, home},
		"/v1/webcontext/scrape?https://acme.io/contact": {200, contact},
		"/v1/webcontext/scrape?https://acme.io/about":   {200, about},
	}, map[string]any{"company": "Acme", "website": "acme.io"}, "email")
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	if len(seen) != 3 {
		t.Errorf("requests = %d, want 3", len(seen))
	}
	if out.Value != "hello@acme.io" {
		t.Errorf("email = %v", out.Value)
	}
	if got := get(t, out, "secondary_emails"); got != "sales@acme.io, press@acme.io, bob@gmail.com" {
		t.Errorf("secondary = %q", got)
	}
	for k, want := range map[string]string{"phone": "+1 (415) 555-0100", "linkedin_url": "https://www.linkedin.com/company/acme-io",
		"twitter_url": "https://x.com/acme", "instagram_url": "https://www.instagram.com/acme",
		"contact_page_url": "https://acme.io/contact", "facebook_url": ""} {
		if got := get(t, out, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestLinkedInFromWebSearch(t *testing.T) {
	body := `{"data":{"data":[
		{"rank":1,"title":"Stripe Press","url":"https://www.linkedin.com/company/stripe-press/","domain":"linkedin.com"},
		{"rank":2,"title":"Stripe | LinkedIn","url":"https://www.linkedin.com/company/stripe/","domain":"linkedin.com"}]}}`
	out, seen := run(t, "replynodes_linkedin", route{"/v1/web/search": {200, body}},
		map[string]any{"company": "Stripe", "website": "stripe.com"}, "linkedin_url")
	if q := seen[0].URL.Query().Get("q"); !strings.Contains(q, `"Stripe"`) {
		t.Errorf("q = %q", q)
	}
	// "Stripe Press" also contains every word of "Stripe"; the first matching
	// company page wins, which mirrors how the search engine ranks them.
	if out.Value != "https://www.linkedin.com/company/stripe-press" {
		t.Errorf("linkedin = %v", out.Value)
	}
}

func TestHiringSignals(t *testing.T) {
	body := `{"data":{"coverage":"full","domain":"acme.io","company":{"name":"Acme","linkedin_url":"https://www.linkedin.com/company/acme-io",
		"careers_urls":["https://jobs.ashbyhq.com/acme"]},"signals":{"open_roles":12,"new_roles_30d":4,
		"by_function":{"engineering":7,"sales":3,"design":2},"top_locations":[{"location":"Remote","count":5}],
		"signal_summary":"Hiring engineers fast."}}}`
	out, _ := run(t, "replynodes_hiring", route{"/v1/jobs/company": {200, body}}, map[string]any{"website": "acme.io"}, "open_roles")
	if out.Value != "12" {
		t.Errorf("open_roles = %v (%s)", out.Value, out.Error)
	}
	if got := get(t, out, "hiring_functions"); got != "engineering: 7, sales: 3, design: 2" {
		t.Errorf("functions = %q", got)
	}
	if got := get(t, out, "linkedin_url"); got != "https://www.linkedin.com/company/acme-io" {
		t.Errorf("linkedin = %q", got)
	}
}

func TestCompanySearchMatchesDomain(t *testing.T) {
	body := `{"data":{"results":[{"name":"Other","domain":"other.com"},
		{"name":"Acme","domain":"acme.io","description":"Widgets","industries":["Software","Retail"],
		"headquarters":{"country_code":"US","region":"CA"},"employees":{"min":51,"max":200},
		"funding":{"total_usd":12000000,"latest_round":{"type":"series_a","date":"2025-03-01"}}}]}}`
	out, _ := run(t, "replynodes_company", route{"/v1/company/search": {200, body}}, map[string]any{"website": "https://acme.io"}, "company_size")
	if out.Value != "51-200" {
		t.Errorf("size = %v (%s)", out.Value, out.Error)
	}
	for k, want := range map[string]string{"industry_tags": "Software, Retail", "country": "US", "funding_total_usd": "12000000", "funding_stage": "series_a"} {
		if got := get(t, out, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestErrorsAreKeyFree(t *testing.T) {
	out, _ := run(t, "replynodes_brand", route{"/v1/brand/retrieve": {402, `{"error":{"code":"insufficient_credits","message":"` + testKey + `"}}`}},
		map[string]any{"website": "acme.io"}, "")
	if out.Error != "ReplyNodes credits exhausted (insufficient_credits)" {
		t.Errorf("error = %q", out.Error)
	}
	out, _ = run(t, "replynodes_brand", route{"/v1/brand/retrieve": {401, `{"error":{"code":"` + testKey + `"}}`}},
		map[string]any{"website": "acme.io"}, "")
	if !strings.HasPrefix(out.Error, "ReplyNodes API key rejected") {
		t.Errorf("error = %q", out.Error)
	}
	out, seen := run(t, "replynodes_brand", nil, map[string]any{"company": "Acme"}, "")
	if out.Error != "No website or domain available" || len(seen) != 0 {
		t.Errorf("error = %q, requests = %d", out.Error, len(seen))
	}
	out, _ = run(t, "replynodes_brand", nil, map[string]any{"website": "acme.io"}, "phone")
	if out.Error != "Unsupported ReplyNodes target field" {
		t.Errorf("error = %q", out.Error)
	}
}

func TestMissingKey(t *testing.T) {
	p, _ := providers.Get("replynodes_contacts")
	out, err := p.Enrich(context.Background(), http.DefaultClient, func() (string, error) { return "", nil },
		providers.Input{Lead: map[string]any{"website": "acme.io"}})
	if err != nil || out.Error != "No ReplyNodes API key configured" {
		t.Fatalf("out = %+v err = %v", out, err)
	}
}

func TestSocialField(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.linkedin.com/company/acme/about/": "linkedin_url https://www.linkedin.com/company/acme",
		"https://linkedin.com/in/jane":                 "",
		"https://twitter.com/acme":                     "twitter_url https://x.com/acme",
		"https://twitter.com/intent/tweet":             "",
		"https://www.youtube.com/@acme":                "youtube_url https://www.youtube.com/@acme",
		"https://www.tiktok.com/@acme/video/1":         "tiktok_url https://www.tiktok.com/@acme",
		"https://www.instagram.com/p/abc":              "",
		"javascript:void(0)":                           "",
	} {
		f, u := socialField(in)
		if got := strings.TrimSpace(f + " " + u); got != want {
			t.Errorf("%s -> %q, want %q", in, got, want)
		}
	}
}

func TestSiteMapKeyPages(t *testing.T) {
	body := `{"data":{"url":"https://acme.io","count":40,"urls":["https://acme.io/","https://acme.io/pricing",
		"https://acme.io/careers","https://acme.io/blog/post-1","https://acme.io/contact-us","https://other.com/about"]}}`
	out, _ := run(t, "replynodes_site_map", route{"/v1/webcontext/map": {200, body}}, map[string]any{"website": "acme.io"}, "page_count")
	if out.Value != "40" {
		t.Errorf("page_count = %v (%s)", out.Value, out.Error)
	}
	for k, want := range map[string]string{"pricing_url": "https://acme.io/pricing", "careers_url": "https://acme.io/careers",
		"blog_url": "https://acme.io/blog/post-1", "contact_page_url": "https://acme.io/contact-us", "about_url": ""} {
		if got := get(t, out, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestInstagramNeedsHandle(t *testing.T) {
	out, seen := run(t, "replynodes_instagram", route{"/v1/instagram/profile": {200, `{"data":{"username":"acme","follower_count":1200,"bio":"We make widgets"}}`}},
		map[string]any{"instagram_url": "https://www.instagram.com/acme/"}, "instagram_followers")
	if out.Value != "1200" || seen[0].URL.Query().Get("username") != "acme" {
		t.Errorf("followers = %v (%s)", out.Value, out.Error)
	}
}
