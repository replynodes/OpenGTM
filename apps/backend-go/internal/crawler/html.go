package crawler

import (
	"html"
	"regexp"
	"strings"
)

var (
	mdImage  = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdLink   = regexp.MustCompile(`\[((?:\\.|[^\[\]\\])*)\]\(\s*<?([^\s<>()]*(?:\([^\s()]*\))?[^\s<>()]*)>?(?:\s+"[^"]*")?\s*\)`)
	mdAuto   = regexp.MustCompile(`<((?:https?://|mailto:|tel:)[^\s<>]+)>`)
	mdEscape = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!@~>|])")
	mdPrefix = regexp.MustCompile(`^\s*(?:#{1,6}\s+|>\s?|[-*+]\s+)`)
)

// HTML renders the page as the small document OpenGTM's extractors parse:
// title, meta description, one paragraph per Markdown line with its links, and
// the page's link list. It is not the site's HTML: structured data, CSS
// classes, scripts and whatever ReplyNodes drops as page chrome are absent.
func (p Page) HTML() string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><title>")
	b.WriteString(html.EscapeString(p.Title))
	b.WriteString("</title>")
	if p.Description != "" {
		d := html.EscapeString(p.Description)
		b.WriteString(`<meta name="description" content="` + d + `">`)
		b.WriteString(`<meta property="og:description" content="` + d + `">`)
	}
	b.WriteString("</head><body>\n")
	seen := map[string]bool{}
	anchor := func(href, label string) string {
		seen[href] = true
		return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + "</a>"
	}
	text := func(s string) string {
		return html.EscapeString(mdEscape.ReplaceAllString(strings.ReplaceAll(strings.ReplaceAll(s, "**", ""), "__", ""), "$1"))
	}
	for _, line := range strings.Split(p.Markdown, "\n") {
		line = mdPrefix.ReplaceAllString(mdImage.ReplaceAllString(line, ""), "")
		line = mdAuto.ReplaceAllString(line, "[$1]($1)")
		if strings.TrimSpace(line) == "" {
			continue
		}
		b.WriteString("<p>")
		at := 0
		for _, m := range mdLink.FindAllStringSubmatchIndex(line, -1) {
			b.WriteString(text(line[at:m[0]]))
			label := mdEscape.ReplaceAllString(line[m[2]:m[3]], "$1")
			href := mdEscape.ReplaceAllString(line[m[4]:m[5]], "$1")
			b.WriteString(anchor(href, strings.TrimPrefix(strings.TrimPrefix(label, "mailto:"), "tel:")))
			at = m[1]
		}
		b.WriteString(text(line[at:]))
		b.WriteString("</p>\n")
	}
	for _, l := range p.Links {
		if !seen[l] {
			b.WriteString(anchor(l, ""))
		}
	}
	b.WriteString("</body></html>")
	return b.String()
}
