// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package replynodes

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// contactInfo is what one or more scraped pages say about how to reach a
// company: emails, phone numbers and official social profiles.
type contactInfo struct {
	domain  string
	emails  []string
	phones  []string
	socials map[string]string
	seen    map[string]bool
}

func newContactInfo(domain string) *contactInfo {
	return &contactInfo{domain: domain, socials: map[string]string{}, seen: map[string]bool{}}
}

var (
	emailRe = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,24}`)
	telRe   = regexp.MustCompile(`(?i)^tel:([+0-9 ().\-]{6,24})`)
)

// junkEmail drops addresses that are not a way to reach the company: image
// names that look like emails, placeholders and error-tracking DSNs.
func junkEmail(e string) bool {
	l := strings.ToLower(e)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".avif", ".css", ".js"} {
		if strings.HasSuffix(l, ext) {
			return true
		}
	}
	for _, bad := range []string{"example.com", "example.org", "domain.com", "email.com", "yourcompany", "sentry",
		"wixpress.com", "@2x", "noreply", "no-reply", "u00"} {
		if strings.Contains(l, bad) {
			return true
		}
	}
	return false
}

func (c *contactInfo) addEmail(e string) {
	e = strings.Trim(strings.ToLower(e), ".,;:()<>[]\"' ")
	if e == "" || junkEmail(e) || c.seen["e:"+e] {
		return
	}
	c.seen["e:"+e] = true
	c.emails = append(c.emails, e)
}

func (c *contactInfo) addPhone(p string) {
	p = strings.TrimSpace(p)
	digits := 0
	for _, r := range p {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	if digits < 7 || digits > 15 || c.seen["p:"+p] {
		return
	}
	c.seen["p:"+p] = true
	c.phones = append(c.phones, p)
}

// addText collects emails from page text (markdown).
func (c *contactInfo) addText(s string) {
	for _, e := range emailRe.FindAllString(s, -1) {
		c.addEmail(e)
	}
}

// addLink classifies one link found on a page.
func (c *contactInfo) addLink(raw string) {
	raw = strings.TrimSpace(raw)
	low := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(low, "mailto:"):
		addr := raw[len("mailto:"):]
		addr, _, _ = strings.Cut(addr, "?")
		if dec, err := url.PathUnescape(addr); err == nil {
			addr = dec
		}
		for _, e := range strings.Split(addr, ",") {
			c.addEmail(e)
		}
	case strings.HasPrefix(low, "tel:"):
		if m := telRe.FindStringSubmatch(raw); m != nil {
			c.addPhone(m[1])
		}
	default:
		if field, u := socialField(raw); field != "" {
			if _, ok := c.socials[field]; !ok {
				c.socials[field] = u
			}
		}
	}
}

// socialField maps a profile URL to its lead field. Share, intent and post
// links are not profiles and are ignored.
func socialField(raw string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = strings.TrimPrefix(host, "m.")
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	if len(segs) == 0 {
		return "", ""
	}
	first := strings.ToLower(segs[0])
	clean := "https://" + strings.TrimPrefix(strings.ToLower(u.Hostname()), "m.") + "/" + strings.Join(segs[:min(len(segs), 2)], "/")
	switch {
	case host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com"):
		if (first == "company" || first == "school" || first == "showcase") && len(segs) >= 2 {
			return "linkedin_url", "https://www.linkedin.com/" + first + "/" + segs[1]
		}
	case host == "twitter.com" || host == "x.com":
		if !oneOf(first, "share", "intent", "home", "hashtag", "search", "i") && len(segs) == 1 {
			return "twitter_url", "https://x.com/" + segs[0]
		}
	case host == "facebook.com" || host == "fb.com":
		if !oneOf(first, "sharer", "sharer.php", "share", "dialog", "plugins", "tr") {
			return "facebook_url", clean
		}
	case host == "instagram.com":
		if !oneOf(first, "p", "reel", "explore", "accounts") {
			return "instagram_url", "https://www.instagram.com/" + segs[0]
		}
	case host == "youtube.com":
		if strings.HasPrefix(first, "@") || oneOf(first, "channel", "c", "user") {
			return "youtube_url", clean
		}
	case host == "tiktok.com":
		if strings.HasPrefix(first, "@") {
			return "tiktok_url", "https://www.tiktok.com/" + segs[0]
		}
	case host == "github.com":
		if len(segs) == 1 && !oneOf(first, "features", "pricing", "about", "login", "sponsors") {
			return "github_url", "https://github.com/" + segs[0]
		}
	}
	return "", ""
}

func oneOf(s string, opts ...string) bool {
	for _, o := range opts {
		if s == o {
			return true
		}
	}
	return false
}

// bestEmails orders emails so the company's own domain comes first, then
// generic role inboxes, then the rest.
func (c *contactInfo) bestEmails() []string {
	out := append([]string(nil), c.emails...)
	rank := func(e string) int {
		r := 2
		if c.domain != "" && (strings.HasSuffix(e, "@"+c.domain) || strings.HasSuffix(e, "."+c.domain)) {
			r = 0
		}
		local, _, _ := strings.Cut(e, "@")
		if r == 0 && oneOf(local, "hello", "info", "contact", "sales", "team", "support", "hi") {
			r = -1
		}
		return r
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// fill writes the collected contact fields.
func (c *contactInfo) fill(f *fields) {
	if em := c.bestEmails(); len(em) > 0 {
		f.Set("email", em[0])
		if len(em) > 1 {
			f.Set("secondary_emails", strings.Join(em[1:min(len(em), 6)], ", "))
		}
	}
	if len(c.phones) > 0 {
		f.Set("phone", c.phones[0])
	}
	for _, k := range socialFields {
		if v, ok := c.socials[k]; ok {
			f.Set(k, v)
		}
	}
}

var socialFields = []string{"linkedin_url", "twitter_url", "facebook_url", "instagram_url", "youtube_url", "tiktok_url", "github_url"}

// pageLinks returns a scraped page's links as strings, whether the adapter
// sends plain URLs or objects with an url/href member.
func pageLinks(page any) []string {
	var out []string
	for _, l := range asList(at(page, "links")) {
		switch t := l.(type) {
		case string:
			out = append(out, t)
		case map[string]any:
			if s := pick(t, "url", "href"); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func pageMarkdown(page any) string {
	m := asMap(page)
	if m == nil {
		return ""
	}
	if s := pick(m, "markdown", "content", "text"); s != "" {
		return s
	}
	return str(at(m, "markdown", "content"))
}

// keyPagePatterns name the site pages worth surfacing, in field order.
var keyPagePatterns = []struct{ field, words string }{
	{"contact_page_url", "contact,contact-us,contactus,get-in-touch,impressum,kontakt"},
	{"about_url", "about,about-us,company,team,our-story,who-we-are"},
	{"careers_url", "careers,career,jobs,join-us,work-with-us,hiring"},
	{"pricing_url", "pricing,plans,price"},
	{"blog_url", "blog,news,insights,articles"},
	{"docs_url", "docs,documentation,developers,api,help"},
}

// sameSite reports whether link is on domain (or one of its subdomains).
func sameSite(link, domain string) (*url.URL, bool) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	d := strings.TrimPrefix(domain, "www.")
	return u, h == d || strings.HasSuffix(h, "."+d)
}

// keyPages picks the first URL for each key page type among links on domain.
func keyPages(links []string, domain string) map[string]string {
	out := map[string]string{}
	for _, l := range links {
		u, ok := sameSite(l, domain)
		if !ok {
			continue
		}
		segs := strings.FieldsFunc(strings.ToLower(u.Path), func(r rune) bool { return r == '/' })
		if len(segs) == 0 || len(segs) > 2 {
			continue
		}
		for _, p := range keyPagePatterns {
			if _, done := out[p.field]; done {
				continue
			}
			for _, w := range strings.Split(p.words, ",") {
				if segs[0] == w {
					u.RawQuery, u.Fragment = "", ""
					out[p.field] = u.String()
					break
				}
			}
		}
	}
	return out
}

// nameTokens lowercases s and splits it into significant words.
func nameTokens(s string) []string {
	stop := map[string]bool{"the": true, "and": true, "of": true, "inc": true, "llc": true, "ltd": true, "limited": true,
		"corp": true, "corporation": true, "co": true, "company": true, "gmbh": true, "ag": true, "sa": true, "plc": true,
		"llp": true, "pvt": true, "pte": true, "group": true, "holdings": true}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if len([]rune(w)) > 1 && !stop[w] {
			out = append(out, w)
		}
	}
	return out
}

// matchesName requires every significant word of company in text.
func matchesName(company, text string) bool {
	want := nameTokens(company)
	if len(want) == 0 {
		return false
	}
	have := map[string]bool{}
	for _, w := range nameTokens(text) {
		have[w] = true
	}
	for _, w := range want {
		if !have[w] {
			return false
		}
	}
	return true
}

// handleFrom extracts a profile handle from a profile URL or a bare handle.
func handleFrom(v, host string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.Contains(v, "/") {
		return strings.TrimPrefix(v, "@")
	}
	u, err := url.Parse(v)
	if err != nil {
		return ""
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if h != host {
		return ""
	}
	segs := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	if len(segs) == 0 {
		return ""
	}
	return strings.TrimPrefix(segs[0], "@")
}
