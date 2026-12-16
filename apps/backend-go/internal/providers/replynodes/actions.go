// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package replynodes

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// action is one ReplyNodes capability exposed as provider "replynodes_<name>".
type action struct {
	name    string
	caps    []string // lead fields this action can fill, first is the main one
	credits string   // ReplyNodes credits per row, for docs and the catalog notes
	conf    float64
	run     func(call caller, in providers.Input) (*fields, error)
}

func noInput(what string) error { return &apiError{msg: "No " + what + " available"} }

// actions is the full ReplyNodes catalog for company rows. The crypto (fomo)
// endpoints and the per-item lookups that need an app, video or post id are
// left out: they do not describe a company.
var actions = []action{
	{name: "brand", caps: append([]string{"description", "brand_name", "logo_url", "favicon_url", "og_image_url", "brand_colors", "brand_fonts"}, socialFields...),
		credits: "5", conf: 0.85, run: runBrand},
	{name: "company", caps: []string{"description", "industry_tags", "company_size", "country", "hq_region", "funding_total_usd", "funding_stage", "funding_date"},
		credits: "1", conf: 0.8, run: runCompany},
	{name: "hiring", caps: []string{"open_roles", "linkedin_url", "careers_url", "hiring_summary", "new_roles_30d", "hiring_functions", "hiring_locations"},
		credits: "see plan", conf: 0.85, run: runHiring},
	{name: "contacts", caps: append([]string{"email", "secondary_emails", "phone", "contact_page_url"}, socialFields...),
		credits: "3-9", conf: 0.8, run: runContacts},
	{name: "linkedin", caps: []string{"linkedin_url"}, credits: "10", conf: 0.75, run: runLinkedIn},
	{name: "site_map", caps: []string{"page_count", "contact_page_url", "about_url", "careers_url", "pricing_url", "blog_url", "docs_url"},
		credits: "5", conf: 0.9, run: runSiteMap},
	{name: "crawl", caps: append([]string{"website_markdown", "pages_crawled", "email", "secondary_emails", "phone"}, socialFields...),
		credits: "15", conf: 0.8, run: runCrawl},
	{name: "markdown", caps: []string{"website_markdown", "description", "website_title"}, credits: "3", conf: 0.85, run: runMarkdown},
	{name: "news", caps: []string{"recent_news", "news_count"}, credits: "10", conf: 0.6, run: runNews},
	{name: "web_search", caps: []string{"web_results", "web_result_count"}, credits: "10", conf: 0.6, run: runWebSearch},
	{name: "styleguide", caps: []string{"brand_styleguide", "brand_colors", "brand_fonts"}, credits: "see plan", conf: 0.8, run: runStyleguide},
	{name: "fonts", caps: []string{"brand_fonts"}, credits: "see plan", conf: 0.8, run: runFonts},
	{name: "logo", caps: []string{"logo_url"}, credits: "see plan", conf: 0.85, run: runLogo},
	{name: "domain", caps: []string{"website", "domain"}, credits: "see plan", conf: 0.6, run: runDomain},
	{name: "research", caps: []string{"description", "company_research", "website_markdown"}, credits: "see plan", conf: 0.75, run: runResearch},
	{name: "intelligence", caps: []string{"pricing_info", "product_info", "integrations_info", "intelligence_coverage"}, credits: "see plan", conf: 0.75, run: runIntelligence},
	{name: "google_maps", caps: []string{"phone", "address", "google_rating", "google_maps_url", "place_id", "maps_website"}, credits: "see plan", conf: 0.85, run: runGoogleMaps},
	{name: "app_store", caps: []string{"ios_app_url", "ios_app_name", "ios_app_rating", "ios_app_id"}, credits: "see plan", conf: 0.7, run: runAppStore},
	{name: "google_play", caps: []string{"android_app_url", "android_app_name", "android_app_rating", "android_app_id"}, credits: "see plan", conf: 0.7, run: runGooglePlay},
	{name: "youtube", caps: []string{"youtube_url", "youtube_channel"}, credits: "see plan", conf: 0.65, run: runYouTube},
	{name: "hackernews", caps: []string{"hn_mentions", "hn_top_story"}, credits: "see plan", conf: 0.7, run: runHackerNews},
	{name: "reddit", caps: []string{"reddit_mentions", "reddit_top_post"}, credits: "see plan", conf: 0.6, run: runReddit},
	{name: "instagram", caps: []string{"instagram_followers", "instagram_bio", "instagram_url"}, credits: "see plan", conf: 0.85, run: runInstagram},
	{name: "tiktok", caps: []string{"tiktok_followers", "tiktok_bio", "tiktok_url"}, credits: "see plan", conf: 0.85, run: runTikTok},
	{name: "shopping", caps: []string{"shopping_top_product", "shopping_result_count"}, credits: "see plan", conf: 0.6, run: runShopping},
}

// Actions lists the provider names, for docs and tests.
func Actions() []string {
	out := make([]string, len(actions))
	for i, a := range actions {
		out[i] = "replynodes_" + a.name
	}
	return out
}

// ── website and brand ────────────────────────────────────────────────────

func domainQuery(in providers.Input) ([][2]string, error) {
	d := leadDomain(in)
	if d == "" {
		return nil, noInput("website or domain")
	}
	return [][2]string{{"domain", d}}, nil
}

func runBrand(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/brand/retrieve", q)
	if err != nil {
		return nil, err
	}
	m := asMap(data)
	f := newFields()
	if v := pick(m, "description"); v != "" {
		f.Set("description", providers.TruncRunes(v, 500))
	}
	if v := pick(m, "name"); v != "" {
		f.Set("brand_name", v)
	}
	logo := pick(m, "primary_logo", "logo_url")
	if logo == "" {
		for _, l := range asList(m["logos"]) {
			if logo = pick(asMap(l), "url"); logo != "" {
				break
			}
		}
	}
	if logo != "" {
		f.Set("logo_url", logo)
	}
	if v := pick(m, "favicon"); v != "" {
		f.Set("favicon_url", v)
	}
	if v := pick(m, "og_image"); v != "" {
		f.Set("og_image_url", v)
	}
	if v := colors(m["colors"]); v != "" {
		f.Set("brand_colors", v)
	}
	if v := fontList(m["fonts"]); v != "" {
		f.Set("brand_fonts", v)
	}
	ci := newContactInfo(leadDomain(in))
	for _, s := range asList(m["social_links"]) {
		switch t := s.(type) {
		case string:
			ci.addLink(t)
		case map[string]any:
			ci.addLink(pick(t, "url", "href"))
		}
	}
	for _, k := range socialFields {
		if v, ok := ci.socials[k]; ok {
			f.Set(k, v)
		}
	}
	return f, nil
}

func colors(v any) string {
	var out []string
	for _, c := range asList(v) {
		switch t := c.(type) {
		case string:
			out = append(out, t)
		case map[string]any:
			if h := pick(t, "hex", "value"); h != "" {
				out = append(out, h)
			}
		}
		if len(out) == 6 {
			break
		}
	}
	return strings.Join(out, ", ")
}

func fontList(v any) string {
	var out []string
	seen := map[string]bool{}
	for _, c := range asList(v) {
		name := str(c)
		if name == "" {
			name = pick(asMap(c), "family", "name", "font")
		}
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

func runStyleguide(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/brand/styleguide", q)
	if err != nil {
		return nil, err
	}
	f := newFields()
	if data != nil {
		f.Set("brand_styleguide", compact(data, 4000))
	}
	m := asMap(data)
	if v := colors(firstOf(m, "colors", "palette")); v != "" {
		f.Set("brand_colors", v)
	}
	if v := fontList(firstOf(m, "fonts", "typography")); v != "" {
		f.Set("brand_fonts", v)
	}
	return f, nil
}

func runFonts(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/brand/fonts", q)
	if err != nil {
		return nil, err
	}
	f := newFields()
	fonts := fontList(data)
	if fonts == "" {
		fonts = fontList(firstOf(asMap(data), "fonts", "families"))
	}
	if fonts != "" {
		f.Set("brand_fonts", fonts)
	}
	return f, nil
}

func runLogo(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/brand/logo", q)
	if err != nil {
		return nil, err
	}
	f := newFields()
	m := asMap(data)
	if v := pick(m, "logo_url", "url", "primary_logo", "src"); v != "" {
		f.Set("logo_url", v)
	} else if s := str(data); strings.HasPrefix(s, "http") {
		f.Set("logo_url", s)
	}
	return f, nil
}

// runDomain finds a company's website from its name with brand search.
func runDomain(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/brand/search", [][2]string{{"query", company}, {"limit", "5"}})
	if err != nil {
		return nil, err
	}
	f := newFields()
	for _, r := range results(data) {
		m := asMap(r)
		d := providers.ExtractDomain(pick(m, "domain", "url", "website"))
		if d == "" || !matchesName(company, pick(m, "name", "title", "brand")+" "+strings.ReplaceAll(d, ".", " ")) {
			continue
		}
		f.Set("website", "https://"+d)
		f.Set("domain", d)
		break
	}
	return f, nil
}

// ── firmographics and hiring ─────────────────────────────────────────────

func runCompany(call caller, in providers.Input) (*fields, error) {
	d := leadDomain(in)
	company := lead(in, "company")
	query := d
	if query == "" {
		query = company
	}
	if query == "" {
		return nil, noInput("website, domain or company name")
	}
	data, err := call("/v1/company/search", [][2]string{{"query", query}})
	if err != nil {
		return nil, err
	}
	var hit map[string]any
	for _, r := range results(data) {
		m := asMap(r)
		rd := providers.ExtractDomain(pick(m, "domain"))
		if (d != "" && rd == d) || (d == "" && matchesName(company, pick(m, "name"))) {
			hit = m
			break
		}
	}
	f := newFields()
	if hit == nil {
		return f, nil
	}
	if v := pick(hit, "description"); v != "" {
		f.Set("description", providers.TruncRunes(v, 500))
	}
	var inds []string
	for _, i := range asList(hit["industries"]) {
		if s := str(i); s != "" {
			inds = append(inds, s)
		}
	}
	if len(inds) > 0 {
		f.Set("industry_tags", strings.Join(inds, ", "))
	}
	if emp := asMap(hit["employees"]); emp != nil {
		lo, okLo := num(emp, "min")
		hi, okHi := num(emp, "max")
		switch {
		case okLo && okHi && hi > lo:
			f.Set("company_size", fmtNum(lo)+"-"+fmtNum(hi))
		case okLo:
			f.Set("company_size", fmtNum(lo)+"+")
		}
	}
	if hq := asMap(hit["headquarters"]); hq != nil {
		if v := pick(hq, "country_code", "country"); v != "" {
			f.Set("country", v)
		}
		if v := pick(hq, "region", "state"); v != "" {
			f.Set("hq_region", v)
		}
	}
	if fu := asMap(hit["funding"]); fu != nil {
		if v, ok := num(fu, "total_usd"); ok && v > 0 {
			f.Set("funding_total_usd", fmtNum(v))
		}
		if lr := asMap(fu["latest_round"]); lr != nil {
			if v := pick(lr, "type"); v != "" {
				f.Set("funding_stage", v)
			}
			if v := pick(lr, "date"); v != "" {
				f.Set("funding_date", v)
			}
		}
	}
	return f, nil
}

func runHiring(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/jobs/company", append(q, [2]string{"sample_jobs", "3"}))
	if err != nil {
		return nil, err
	}
	m := asMap(data)
	f := newFields()
	sig := asMap(m["signals"])
	if v, ok := num(sig, "open_roles"); ok {
		f.Set("open_roles", fmtNum(v))
	}
	co := asMap(m["company"])
	if v := pick(co, "linkedin_url"); v != "" {
		if field, u := socialField(v); field == "linkedin_url" {
			f.Set("linkedin_url", u)
		}
	}
	for _, c := range asList(co["careers_urls"]) {
		if s := str(c); s != "" {
			f.Set("careers_url", s)
			break
		}
	}
	if v := pick(sig, "signal_summary"); v != "" {
		f.Set("hiring_summary", providers.TruncRunes(v, 500))
	} else if v := pick(m, "message"); v != "" {
		f.Set("hiring_summary", providers.TruncRunes(v, 500))
	}
	if v, ok := num(sig, "new_roles_30d"); ok {
		f.Set("new_roles_30d", fmtNum(v))
	}
	if v := topCounts(asMap(sig["by_function"]), 5); v != "" {
		f.Set("hiring_functions", v)
	}
	var locs []string
	for _, l := range asList(sig["top_locations"]) {
		lm := asMap(l)
		if s := pick(lm, "location", "country_iso"); s != "" {
			locs = append(locs, s)
		}
		if len(locs) == 3 {
			break
		}
	}
	if len(locs) > 0 {
		f.Set("hiring_locations", strings.Join(locs, "; "))
	}
	return f, nil
}

// topCounts renders the n largest "name: count" pairs of a count map.
func topCounts(m map[string]any, n int) string {
	type kv struct {
		k string
		v float64
	}
	var all []kv
	for k, v := range m {
		if f, ok := toFloat(v); ok && f > 0 {
			all = append(all, kv{k, f})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].v != all[j].v {
			return all[i].v > all[j].v
		}
		return all[i].k < all[j].k
	})
	var parts []string
	for _, e := range all[:min(len(all), n)] {
		parts = append(parts, e.k+": "+fmtNum(e.v))
	}
	return strings.Join(parts, ", ")
}

// ── website content ──────────────────────────────────────────────────────

func homepage(in providers.Input) (string, error) {
	u := leadURL(in)
	if u == "" {
		return "", noInput("website or domain")
	}
	return u, nil
}

func scrape(call caller, u string, maxChars int) (any, error) {
	return call("/v1/webcontext/scrape", [][2]string{{"url", u}, {"max_chars", strconv.Itoa(maxChars)}})
}

// runContacts scrapes the homepage, then up to two contact or about pages it
// links to, and collects emails, phone numbers and official social profiles.
func runContacts(call caller, in providers.Input) (*fields, error) {
	home, err := homepage(in)
	if err != nil {
		return nil, err
	}
	page, err := scrape(call, home, 20000)
	if err != nil {
		return nil, err
	}
	domain := leadDomain(in)
	ci := newContactInfo(domain)
	collect := func(p any) []string {
		links := pageLinks(p)
		for _, l := range links {
			ci.addLink(l)
		}
		ci.addText(pageMarkdown(p))
		return links
	}
	links := collect(page)
	key := keyPages(links, domain)
	f := newFields()
	for _, field := range []string{"contact_page_url", "about_url"} {
		u, ok := key[field]
		if !ok || u == home || u == home+"/" {
			continue
		}
		if p, err := scrape(call, u, 20000); err == nil {
			collect(p)
		}
	}
	ci.fill(f)
	if u, ok := key["contact_page_url"]; ok {
		f.Set("contact_page_url", u)
	}
	return f, nil
}

func runMarkdown(call caller, in providers.Input) (*fields, error) {
	home, err := homepage(in)
	if err != nil {
		return nil, err
	}
	page, err := scrape(call, home, 8000)
	if err != nil {
		return nil, err
	}
	f := newFields()
	if md := pageMarkdown(page); md != "" {
		f.Set("website_markdown", providers.TruncRunes(md, 8000))
	}
	meta := asMap(at(page, "metadata"))
	if v := pick(meta, "description"); v != "" {
		f.Set("description", providers.TruncRunes(v, 500))
	}
	if v := pick(asMap(page), "title"); v != "" {
		f.Set("website_title", v)
	} else if v := pick(meta, "title", "site_name"); v != "" {
		f.Set("website_title", v)
	}
	return f, nil
}

func runSiteMap(call caller, in providers.Input) (*fields, error) {
	home, err := homepage(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/webcontext/map", [][2]string{{"url", home}})
	if err != nil {
		return nil, err
	}
	var urls []string
	for _, u := range asList(firstOf(asMap(data), "urls", "links")) {
		if s := str(u); s != "" {
			urls = append(urls, s)
		} else if s := pick(asMap(u), "url", "loc"); s != "" {
			urls = append(urls, s)
		}
	}
	f := newFields()
	count := float64(len(urls))
	if c, ok := num(asMap(data), "count", "total"); ok && c > count {
		count = c
	}
	if count > 0 {
		f.Set("page_count", fmtNum(count))
	}
	key := keyPages(urls, leadDomain(in))
	for _, p := range keyPagePatterns {
		if u, ok := key[p.field]; ok {
			f.Set(p.field, u)
		}
	}
	return f, nil
}

func runCrawl(call caller, in providers.Input) (*fields, error) {
	home, err := homepage(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/webcontext/crawl", [][2]string{{"url", home}, {"max_pages", "5"}, {"max_depth", "1"}})
	if err != nil {
		return nil, err
	}
	ci := newContactInfo(leadDomain(in))
	var md strings.Builder
	pages := asList(firstOf(asMap(data), "pages", "results"))
	for _, p := range pages {
		text := pageMarkdown(p)
		ci.addText(text)
		for _, l := range pageLinks(p) {
			ci.addLink(l)
		}
		if text != "" && md.Len() < 6000 {
			md.WriteString("## " + pick(asMap(p), "url") + "\n\n" + text + "\n\n")
		}
	}
	f := newFields()
	if md.Len() > 0 {
		f.Set("website_markdown", providers.TruncRunes(md.String(), 6000))
	}
	if len(pages) > 0 {
		f.Set("pages_crawled", strconv.Itoa(len(pages)))
	}
	ci.fill(f)
	return f, nil
}

func runResearch(call caller, in providers.Input) (*fields, error) {
	q, err := domainQuery(in)
	if err != nil {
		return nil, err
	}
	data, err := call("/v1/company-research", q)
	if err != nil {
		return nil, err
	}
	f := newFields()
	targets := asList(at(data, "targets"))
	if len(targets) == 0 {
		return f, nil
	}
	t := asMap(targets[0])
	if v := pick(asMap(t["brand"]), "description"); v != "" {
		f.Set("description", providers.TruncRunes(v, 500))
	}
	f.Set("company_research", compact(t, 4000))
	if md := str(at(t, "markdown", "content")); md != "" {
		f.Set("website_markdown", providers.TruncRunes(md, 8000))
	}
	return f, nil
}

func runIntelligence(call caller, in providers.Input) (*fields, error) {
	d := leadDomain(in)
	if d == "" {
		return nil, noInput("website or domain")
	}
	data, err := call("/v1/intelligence/"+url.PathEscape(d), nil)
	if err != nil {
		return nil, err
	}
	f := newFields()
	topics := asMap(at(data, "topics"))
	for _, t := range []struct{ topic, field string }{{"pricing", "pricing_info"}, {"product", "product_info"}, {"integrations", "integrations_info"}} {
		if st := at(topics, t.topic, "state"); st != nil {
			f.Set(t.field, compact(st, 2000))
		}
	}
	if v := str(at(data, "coverage", "state")); v != "" {
		f.Set("intelligence_coverage", v)
	}
	return f, nil
}

// ── web search ───────────────────────────────────────────────────────────

func search(call caller, q string, extra ...[2]string) ([]map[string]any, error) {
	data, err := call("/v1/web/search", append([][2]string{{"q", q}}, extra...))
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, r := range results(data) {
		if m := asMap(r); m != nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// runLinkedIn finds the company's LinkedIn page through web search, keeping
// the first company page whose title or slug matches the company.
func runLinkedIn(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	d := leadDomain(in)
	if company == "" && d == "" {
		return nil, noInput("company name or website")
	}
	name := company
	if name == "" {
		name = strings.SplitN(d, ".", 2)[0]
	}
	res, err := search(call, `"`+name+`" LinkedIn company page`, [2]string{"limit", "10"})
	if err != nil {
		return nil, err
	}
	f := newFields()
	for _, r := range res {
		field, u := socialField(pick(r, "url"))
		if field != "linkedin_url" {
			continue
		}
		slug := u[strings.LastIndex(u, "/")+1:]
		text := pick(r, "title") + " " + strings.ReplaceAll(slug, "-", " ")
		if matchesName(name, text) || (d != "" && strings.Contains(pick(r, "snippet"), d)) {
			f.Set("linkedin_url", u)
			break
		}
	}
	return f, nil
}

func runNews(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	res, err := search(call, `"`+company+`"`, [2]string{"time_range", "month"}, [2]string{"limit", "10"})
	if err != nil {
		return nil, err
	}
	own := leadDomain(in)
	var lines []string
	for _, r := range res {
		u := pick(r, "url")
		if own != "" {
			if _, same := sameSite(u, own); same {
				continue
			}
		}
		if t := pick(r, "title"); t != "" && u != "" {
			lines = append(lines, t+" - "+u)
		}
	}
	f := newFields()
	if len(lines) > 0 {
		f.Set("recent_news", strings.Join(lines[:min(len(lines), 3)], "\n"))
		f.Set("news_count", strconv.Itoa(len(lines)))
	}
	return f, nil
}

func runWebSearch(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	q := company
	if d := leadDomain(in); d != "" {
		q = strings.TrimSpace(company + " " + d)
	}
	if q == "" {
		return nil, noInput("company name or website")
	}
	res, err := search(call, q, [2]string{"limit", "10"})
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, r := range res {
		if t, u := pick(r, "title"), pick(r, "url"); t != "" && u != "" {
			lines = append(lines, t+" - "+u)
		}
	}
	f := newFields()
	if len(lines) > 0 {
		f.Set("web_results", strings.Join(lines[:min(len(lines), 5)], "\n"))
		f.Set("web_result_count", strconv.Itoa(len(lines)))
	}
	return f, nil
}

// ── maps, apps and social ────────────────────────────────────────────────

func runGoogleMaps(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	query := company
	if city := lead(in, "city"); city != "" {
		query += " " + city
	}
	data, err := call("/v1/googlemaps/search", [][2]string{{"query", query}})
	if err != nil {
		return nil, err
	}
	f := newFields()
	list := results(data)
	for _, r := range list[:min(len(list), 3)] {
		m := asMap(r)
		if !matchesName(company, pick(m, "title", "name")) {
			continue
		}
		if v := pick(m, "phone", "phone_number", "international_phone_number"); v != "" {
			f.Set("phone", v)
		}
		if v := pick(m, "address", "formatted_address", "full_address"); v != "" {
			f.Set("address", v)
		}
		if rating, ok := num(m, "rating"); ok && rating > 0 {
			rev, _ := num(m, "reviews", "reviews_count", "user_ratings_total", "review_count")
			f.Set("google_rating", fmtNum(rating)+"/5 ("+fmtNum(rev)+" reviews)")
		}
		id := pick(m, "place_id", "id")
		if v := pick(m, "url", "maps_url", "google_maps_url"); strings.HasPrefix(v, "https://") {
			f.Set("google_maps_url", v)
		} else if id != "" {
			f.Set("google_maps_url", "https://www.google.com/maps/place/?q=place_id:"+url.QueryEscape(id))
		}
		if id != "" {
			f.Set("place_id", id)
		}
		if v := pick(m, "website", "site"); v != "" {
			f.Set("maps_website", v)
		}
		break
	}
	return f, nil
}

// appMatch accepts an app whose developer or title names the company, or
// whose developer site is the company's domain.
func appMatch(m map[string]any, company, domain string) bool {
	dev := pick(m, "developer", "developerName", "seller", "sellerName", "artistName", "dev_name")
	if dm := asMap(m["developer"]); dm != nil {
		dev = pick(dm, "name", "devName")
	}
	if company != "" && (matchesName(company, dev) || matchesName(company, pick(m, "title", "name", "trackName"))) {
		return true
	}
	site := providers.ExtractDomain(pick(m, "developerWebsite", "developer_website", "sellerUrl", "website"))
	return domain != "" && site != "" && (site == domain || strings.HasSuffix(site, "."+domain))
}

func runAppStore(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/appstore/search", [][2]string{{"term", company}, {"num", "10"}})
	if err != nil {
		return nil, err
	}
	f := newFields()
	d := leadDomain(in)
	for _, r := range results(data) {
		m := asMap(r)
		if !appMatch(m, company, d) {
			continue
		}
		if v := pick(m, "url", "trackViewUrl", "app_url"); v != "" {
			f.Set("ios_app_url", v)
		}
		if v := pick(m, "title", "name", "trackName"); v != "" {
			f.Set("ios_app_name", v)
		}
		if v, ok := num(m, "score", "rating", "averageUserRating"); ok && v > 0 {
			f.Set("ios_app_rating", fmtNum(v))
		}
		if v := pick(m, "id", "appId", "trackId"); v != "" {
			f.Set("ios_app_id", v)
		}
		break
	}
	return f, nil
}

func runGooglePlay(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/googleplay/search", [][2]string{{"term", company}, {"limit", "10"}})
	if err != nil {
		return nil, err
	}
	f := newFields()
	d := leadDomain(in)
	for _, r := range results(data) {
		m := asMap(r)
		if !appMatch(m, company, d) {
			continue
		}
		id := pick(m, "appId", "app_id", "id", "package")
		if v := pick(m, "url", "app_url"); v != "" {
			f.Set("android_app_url", v)
		} else if id != "" {
			f.Set("android_app_url", "https://play.google.com/store/apps/details?id="+url.QueryEscape(id))
		}
		if v := pick(m, "title", "name"); v != "" {
			f.Set("android_app_name", v)
		}
		if v, ok := num(m, "score", "rating"); ok && v > 0 {
			f.Set("android_app_rating", fmtNum(v))
		}
		if id != "" {
			f.Set("android_app_id", id)
		}
		break
	}
	return f, nil
}

func runYouTube(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/youtube/search", [][2]string{{"term", company}, {"limit", "10"}})
	if err != nil {
		return nil, err
	}
	f := newFields()
	for _, r := range results(data) {
		m := asMap(r)
		ch := asMap(firstOf(m, "channel", "author"))
		name := pick(ch, "name", "title")
		chURL := pick(ch, "url", "link")
		if strings.EqualFold(pick(m, "type", "kind"), "channel") {
			name, chURL = pick(m, "title", "name"), pick(m, "url", "link")
		}
		if name == "" || !matchesName(company, name) {
			continue
		}
		if id := pick(ch, "id", "channel_id"); chURL == "" && id != "" {
			chURL = "https://www.youtube.com/channel/" + url.PathEscape(id)
		}
		if chURL != "" {
			f.Set("youtube_url", chURL)
		}
		f.Set("youtube_channel", name)
		break
	}
	return f, nil
}

func runHackerNews(call caller, in providers.Input) (*fields, error) {
	q := leadDomain(in)
	if q == "" {
		q = lead(in, "company")
	}
	if q == "" {
		return nil, noInput("website or company name")
	}
	data, err := call("/v1/hackernews/search", [][2]string{{"q", q}, {"limit", "20"}})
	if err != nil {
		return nil, err
	}
	list := results(data)
	f := newFields()
	total := float64(len(list))
	if n, ok := num(asMap(data), "nbHits", "total", "total_hits", "count"); ok && n > total {
		total = n
	}
	f.Set("hn_mentions", fmtNum(total))
	best, bestPts := map[string]any(nil), -1.0
	for _, r := range list {
		m := asMap(r)
		pts, _ := num(m, "points", "score")
		if pick(m, "title") != "" && pts > bestPts {
			best, bestPts = m, pts
		}
	}
	if best != nil {
		link := pick(best, "url")
		if id := pick(best, "objectID", "id"); id != "" {
			link = "https://news.ycombinator.com/item?id=" + url.QueryEscape(id)
		}
		f.Set("hn_top_story", strings.TrimSpace(pick(best, "title")+" ("+fmtNum(bestPts)+" points) "+link))
	}
	return f, nil
}

func runReddit(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/reddit/search_posts", [][2]string{{"query", `"` + company + `"`}, {"limit", "25"}, {"sort", "relevance"}})
	if err != nil {
		return nil, err
	}
	list := results(data)
	f := newFields()
	f.Set("reddit_mentions", strconv.Itoa(len(list)))
	best, bestScore := map[string]any(nil), -1.0
	for _, r := range list {
		m := asMap(r)
		s, _ := num(m, "score", "ups")
		if mm := asMap(m["metrics"]); mm != nil {
			s, _ = num(mm, "likes", "score")
		}
		if pick(m, "title", "text") != "" && s > bestScore {
			best, bestScore = m, s
		}
	}
	if best != nil {
		link := pick(best, "url", "permalink")
		if strings.HasPrefix(link, "/") {
			link = "https://www.reddit.com" + link
		}
		f.Set("reddit_top_post", strings.TrimSpace(providers.TruncRunes(pick(best, "title", "text"), 200)+" "+link))
	}
	return f, nil
}

func runInstagram(call caller, in providers.Input) (*fields, error) {
	h := handleFrom(lead(in, "instagram_url"), "instagram.com")
	if h == "" {
		h = handleFrom(lead(in, "instagram"), "instagram.com")
	}
	if h == "" {
		return nil, noInput("Instagram profile")
	}
	data, err := call("/v1/instagram/profile", [][2]string{{"username", h}})
	if err != nil {
		return nil, err
	}
	m := asMap(data)
	if p := asMap(m["profile"]); p != nil {
		m = p
	}
	f := newFields()
	if v, ok := num(m, "follower_count", "followers", "followers_count", "edge_followed_by"); ok {
		f.Set("instagram_followers", fmtNum(v))
	}
	if v := pick(m, "bio", "biography", "description"); v != "" {
		f.Set("instagram_bio", providers.TruncRunes(v, 300))
	}
	f.Set("instagram_url", "https://www.instagram.com/"+h)
	return f, nil
}

func runTikTok(call caller, in providers.Input) (*fields, error) {
	h := handleFrom(lead(in, "tiktok_url"), "tiktok.com")
	if h == "" {
		h = handleFrom(lead(in, "tiktok"), "tiktok.com")
	}
	if h == "" {
		return nil, noInput("TikTok profile")
	}
	data, err := call("/v1/tiktok/user/"+url.PathEscape(h), nil)
	if err != nil {
		return nil, err
	}
	m := asMap(data)
	for _, k := range []string{"user", "profile", "author"} {
		if p := asMap(m[k]); p != nil {
			m = p
			break
		}
	}
	f := newFields()
	stats := asMap(asMap(data)["stats"])
	if v, ok := num(m, "follower_count", "followers", "followerCount"); ok {
		f.Set("tiktok_followers", fmtNum(v))
	} else if v, ok := num(stats, "followerCount", "follower_count"); ok {
		f.Set("tiktok_followers", fmtNum(v))
	}
	if v := pick(m, "bio", "signature", "description"); v != "" {
		f.Set("tiktok_bio", providers.TruncRunes(v, 300))
	}
	f.Set("tiktok_url", "https://www.tiktok.com/@"+h)
	return f, nil
}

func runShopping(call caller, in providers.Input) (*fields, error) {
	company := lead(in, "company")
	if company == "" {
		return nil, noInput("company name")
	}
	data, err := call("/v1/googleshopping/search", [][2]string{{"text", company}, {"limit", "10"}})
	if err != nil {
		return nil, err
	}
	list := results(data)
	f := newFields()
	f.Set("shopping_result_count", strconv.Itoa(len(list)))
	for _, r := range list {
		m := asMap(r)
		title := pick(m, "title", "name")
		if title == "" {
			continue
		}
		price := pick(m, "price", "extracted_price")
		if pm := asMap(m["price"]); pm != nil {
			price = strings.TrimSpace(pick(pm, "value", "amount") + " " + pick(pm, "currency"))
		}
		f.Set("shopping_top_product", strings.TrimSpace(title+" "+price))
		break
	}
	return f, nil
}

// ── misc ─────────────────────────────────────────────────────────────────

func firstOf(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// compact renders v as compact JSON, truncated to n runes.
func compact(v any, n int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return providers.TruncRunes(string(b), n)
}
