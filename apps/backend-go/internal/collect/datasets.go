package collect

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

// The lead sources that read a list instead of asking a search engine: the ReplyNodes company
// catalog and Hacker News' "Show HN" launches.

const (
	companyLeadCap  = 30 // new companies taken from the catalog per run
	companyPageCap  = 10 // catalog pages read per run (1 credit each)
	launchPageCap   = 25 // launch sites opened per run (3 credits each)
	startupMaxStaff = 50
)

// The sources a run can be limited to (channels.explicit_sources of a workbook source column).
const (
	HackerNewsSource      = "hackernews" // also its id on the Data sources page
	CompanyDatabaseSource = "company_database"
	WebSearchSource       = "web_search"
)

var errNoChosenSource = errors.New("none of the chosen sources can run: Hacker News and the company database need the ReplyNodes crawler, and Hacker News must be on under Data sources")

type sourcesCtx struct{}

type sourceChoice struct {
	names []string
	limit int
}

// WithSources limits the run started under ctx to the named sources, and each list-based one to
// limit leads (0: its own cap). Names other than the ones
// above are ignored: columns made before this choice existed can hold registry source names.
func WithSources(ctx context.Context, names []string, limit int) context.Context {
	known := KnownSources(names)
	if len(known) == 0 {
		return ctx
	}
	return context.WithValue(ctx, sourcesCtx{}, sourceChoice{known, limit})
}

// KnownSources are the names a run can be limited to, without the others.
func KnownSources(names []string) []string {
	var known []string
	for _, n := range names {
		if (n == HackerNewsSource || n == CompanyDatabaseSource || n == WebSearchSource) && !contains(known, n) {
			known = append(known, n)
		}
	}
	return known
}

func (j *job) chosen(source string) bool { return len(j.sources) == 0 || contains(j.sources, source) }

func (j *job) capped(n int) int {
	if j.limit > 0 {
		return min(n, j.limit)
	}
	return n
}

// contactPages reads the lead's own site until it finds an address there: at most three pages, so
// that a run costs little (the general website scan always reads four).
func (j *job) contactPages(ctx context.Context, leads []*Lead) {
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, l := range leads {
		if l.HasEmail() {
			continue
		}
		goSafe(&wg, "contact pages "+l.Website, func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			paths := []string{"", "/contact", "/about"}
			if l.Source == "hacker_news" {
				paths = paths[1:] // launchLead read the home page
			}
			for _, p := range paths {
				page, ok := j.fetch(ctx, l.Website+p, 12*time.Second)
				if !ok {
					continue
				}
				if p == "" && l.Description == "" {
					l.Description = cleanScraped(leadweb.MetaDescription(page), 300)
				}
				if l.Email = ownEmail(page, hostOf(l.Website)); l.Email != "" {
					return
				}
			}
		}, func(error) {})
	}
	wg.Wait()
}

// ownEmail is the first address on page that belongs to host.
func ownEmail(page, host string) string {
	for _, e := range leadweb.EmailsFromHTML(page) {
		if d := emailDomain(e); d == host || strings.HasSuffix(host, "."+d) {
			return e
		}
	}
	return ""
}

// noSearch is a Web that fetches pages but never asks a search engine.
type noSearch struct{ Web }

func (noSearch) Search(context.Context, string, int) []leadweb.Hit { return nil }

// narrow applies the run's source choice. Without web search the later stages may not search either.
func (j *job) narrow(ctx context.Context) {
	c, _ := ctx.Value(sourcesCtx{}).(sourceChoice)
	j.sources, j.limit = c.names, c.limit
	if !j.chosen(WebSearchSource) {
		r := *j.r
		r.Web = noSearch{r.Web}
		j.r = &r
	}
}

// datasetStrategies are the list-based sources this run may use. The Hacker News switch is read
// without the health check, which judges the web search for the same name.
func (j *job) datasetStrategies(ctx context.Context) []strategy {
	ds := j.r.Datasets
	if ds == nil || !ds.Enabled(ctx) {
		return nil
	}
	var out []strategy
	if j.chosen(CompanyDatabaseSource) {
		out = append(out, strategy{"company_database", j.searchCompanies})
	}
	if j.chosen(HackerNewsSource) && j.r.Sources.Enabled(ctx, HackerNewsSource) {
		out = append(out, strategy{"hacker_news", j.searchLaunches})
	}
	return out
}

// excludedDataset marks catalog text that must not be reused: Y Combinator's terms forbid copying
// its directory. A record built only from it is skipped; in a merged one the description, which
// may be Y Combinator's, is left out.
const excludedDataset = "ycombinator"

// datasetScore rates a lead of these sources, 0 for any other: it already names the wanted product,
// so it is worth keeping; a launch of the last days and a way to write to it make it better.
func datasetScore(l *Lead) int {
	score := 0
	switch l.Source {
	case "company_database":
		score = 40
	case "hacker_news":
		score = 55
	default:
		return 0
	}
	if l.HasEmail() {
		score += 20
	}
	return score
}

// ── what to look for ────────────────────────────────────────────────────────

var (
	topicWordRe = regexp.MustCompile(`[a-z0-9][a-z0-9+#.&/-]*`)
	// topicStop ends the part of a query that names what the companies do.
	topicStop = setOf("who", "that", "which", "with", "needing", "need", "needs", "in", "based", "from", "near", "having", "using", "where")
	// topicFiller are words that say "companies", not which ones.
	topicFiller = setOf("a", "an", "the", "find", "me", "some", "new", "newly", "launched", "launching", "recent", "recently",
		"early", "stage", "early-stage", "small", "tiny", "young", "best", "top", "startup", "startups", "start-up", "start-ups",
		"company", "companies", "business", "businesses", "firm", "firms", "vendor", "vendors", "agency", "agencies", "founder",
		"founders", "team", "teams", "building", "build", "builder", "builders", "making", "and", "or", "of", "for", "list")
	startupWords = setOf("startup", "startups", "start-up", "start-ups", "early-stage", "founder", "founders", "small", "newly")
)

func topicWords(s string) []string {
	var out []string
	for _, w := range topicWordRe.FindAllString(pyLower(s), -1) {
		if w = strings.TrimRight(w, ".-/&"); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// singular folds the plural "s" so that "AI agents" and "AI agent" compare equal.
func singular(w string) string {
	if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		return w[:len(w)-1]
	}
	return w
}

// hasPhrase reports whether text contains phrase's words next to each other, plural or not.
func hasPhrase(text, phrase string) bool {
	t, p := topicWords(text), topicWords(phrase)
	if len(p) == 0 {
		return false
	}
	for i := 0; i+len(p) <= len(t); i++ {
		if slices.EqualFunc(t[i:i+len(p)], p, func(a, b string) bool { return singular(a) == singular(b) }) {
			return true
		}
	}
	return false
}

// plainTopic is the topic of a short query such as "10 new AI agent startups in Berlin": the words
// before the first qualifier, without fillers. "" when what is left is not a short phrase.
func plainTopic(query string) string {
	var out []string
	for _, w := range topicWords(query) {
		if topicStop[w] {
			break
		}
		if _, err := strconv.Atoi(w); err == nil || topicFiller[w] {
			continue
		}
		out = append(out, w)
	}
	if len(out) == 0 || len(out) > 4 {
		return ""
	}
	return strings.Join(out, " ")
}

const topicSystem = "You extract search phrases. Copy words from the text; never invent any."

func topicPrompt(query string) string {
	return `Which product or activity must a company have to match this customer description?

"` + query + `"

Copy one to three short phrases (1 to 4 words each) from the text that name it. Leave out words
such as startup, company, new or small, and leave out what the companies need or buy.

Return JSON: {"topics": ["..."]}`
}

// topics are the phrases that name what the wanted companies do. A long description goes to the
// LLM, whose phrases count only when they are really in the description.
func (j *job) topics(ctx context.Context) []string {
	if t := plainTopic(j.query); t != "" {
		return []string{t}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out []string
	got, _ := extract(ctx, j.r.NewLLM(), topicPrompt(j.query), topicSystem, 100)["topics"].([]any)
	for _, g := range slice2(got, 3) {
		s, _ := g.(string)
		t := plainTopic(s)
		if t != "" && hasPhrase(j.query, t) && !contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// wantsStartups reports whether the query asks for small, young companies.
func wantsStartups(query string) bool {
	return slices.ContainsFunc(topicWords(query), func(w string) bool { return startupWords[w] })
}

var queryCountries = []struct{ word, code string }{
	{"united states", "US"}, {"usa", "US"}, {"u.s.", "US"}, {"united kingdom", "GB"}, {"uk", "GB"}, {"canada", "CA"},
	{"germany", "DE"}, {"france", "FR"}, {"netherlands", "NL"}, {"spain", "ES"}, {"india", "IN"}, {"singapore", "SG"},
	{"australia", "AU"},
}

// ── company catalog ─────────────────────────────────────────────────────────

func (j *job) searchCompanies(ctx context.Context) []*Lead {
	topics := j.topics(ctx)
	if len(topics) == 0 {
		j.progress("company_database", "🏢 Company database skipped: the query names no product or activity")
		return nil
	}
	q := url.Values{"query": {`"` + strings.Join(topics, `" OR "`) + `"`}}
	if wantsStartups(j.query) {
		q.Set("employees_max", strconv.Itoa(startupMaxStaff))
	}
	var codes []string
	for _, c := range queryCountries {
		if containsWord(pyLower(j.query), c.word) && !contains(codes, c.code) {
			codes = append(codes, c.code)
		}
	}
	if len(codes) > 0 {
		q.Set("countries", strings.Join(codes, ","))
	}
	// The catalog always answers in the same order, so a repeated run pages past what it has.
	known, _ := j.store.ExistingCompanies(ctx)
	limit := j.capped(companyLeadCap)
	var leads []*Lead
	cursor := ""
	for range companyPageCap {
		page, next, err := j.r.Datasets.Companies(ctx, q, cursor)
		if err != nil {
			j.progress("company_database", "⚠️ Company database: "+err.Error())
			break
		}
		for _, c := range page {
			if l := companyLead(c, j.query); l != nil && !known[pyStrip(pyLower(l.Company))] && len(leads) < limit {
				leads = append(leads, l)
				j.discovered("company_database", "company", l.Company)
			}
		}
		if cursor = next; cursor == "" || len(leads) >= limit || ctx.Err() != nil {
			break
		}
	}
	j.progress("company_database", fmt.Sprintf("🏢 Company database: %d new companies for %s", len(leads), strings.Join(topics, ", ")))
	return leads
}

func companyLead(c crawler.Company, query string) *Lead {
	excluded := contains(c.Sources, excludedDataset)
	if c.Domain == "" || c.Name == "" || (excluded && len(c.Sources) == 1) || IsSkipDomain(c.Domain) {
		return nil
	}
	l := NewLead(Lead{Company: cleanScraped(c.Name, capCompany), Website: "https://" + c.Domain, Description: cleanScraped(c.Description, 300),
		IndustryTags: strings.Join(c.Industries, ", "), State: c.Headquarters.Region, Specialization: query,
		Source: "company_database"})
	if excluded {
		l.Description = ""
	}
	if e := c.Employees; e != nil && e.Max != nil {
		l.CompanySize = fmt.Sprintf("%d-%d", e.Min, *e.Max)
	}
	if c.Funding != nil && c.Funding.LatestRound != nil {
		l.FundingStage = c.Funding.LatestRound.Type
	}
	return l
}

// ── Hacker News launches ────────────────────────────────────────────────────

// sharedHosts are sites where many projects live under one domain, so the launch has no own site.
var sharedHosts = []string{"github.com", "github.io", "gitlab.com", "codeberg.org", "huggingface.co", "vercel.app", "netlify.app",
	"pages.dev", "workers.dev", "fly.dev", "onrender.com", "replit.app", "lovable.app", "streamlit.app", "web.app", "herokuapp.com",
	"npmjs.com", "pypi.org", "crates.io", "apple.com", "google.com", "microsoft.com", "producthunt.com", "substack.com", "dev.to",
	"notion.site", "arxiv.org", "x.com", "youtu.be", "loom.com", "ycombinator.com", "steampowered.com", "itch.io"}

func sharedHost(host string) bool {
	return slices.ContainsFunc(sharedHosts, func(h string) bool { return host == h || strings.HasSuffix(host, "."+h) })
}

// businessRe is the vocabulary of a product with customers, as opposed to a hobby project.
var businessRe = regexp.MustCompile(`(?i)\b(pricing|book a demo|get a demo|request a demo|contact sales|start (your )?free|free trial|sign ?up|get started|join the waitlist|per month|/mo(nth)?)\b`)

type launch struct {
	crawler.Story
	host string
}

func (j *job) searchLaunches(ctx context.Context) []*Lead {
	topics := j.topics(ctx)
	if len(topics) == 0 {
		j.progress("hacker_news", "🚀 Hacker News skipped: the query names no product or activity")
		return nil
	}
	known, _ := j.store.ExistingCompanies(ctx)
	seen := map[string]bool{}
	var found []launch
	total := 0
	for page := 1; page <= 2; page++ {
		stories, more, err := j.r.Datasets.ShowHN(ctx, page)
		if err != nil {
			j.progress("hacker_news", "⚠️ Hacker News: "+err.Error())
			break
		}
		total += len(stories)
		for _, s := range stories {
			host := strings.TrimPrefix(hostOf(s.URL), "www.")
			if host == "" || seen[host] || sharedHost(host) || IsSkipDomain(host) || !mentions(s.Title+" "+s.Text, topics) ||
				known[pyLower(launchName(s.Title, host))] {
				continue
			}
			seen[host] = true
			found = append(found, launch{s, host})
		}
		if !more {
			break
		}
	}
	found = slice2(found, launchPageCap)
	out := make([]*Lead, len(found))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, l := range found {
		goSafe(&wg, "launch "+l.host, func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = j.launchLead(ctx, l, topics)
		}, func(error) { out[i] = nil })
	}
	wg.Wait()
	var leads []*Lead
	for _, l := range out {
		if l != nil && len(leads) < j.capped(launchPageCap) {
			leads = append(leads, l)
			j.discovered("hacker_news", "company", l.Company, "email", l.Email)
		}
	}
	j.progress("hacker_news", fmt.Sprintf("🚀 Hacker News: %d launches read, %d on topic, %d look like businesses", total, len(found), len(leads)))
	return leads
}

// mentions is a loose first look at a launch post: it names the main (last) word of a topic. The
// site itself must then contain the whole phrase.
func mentions(text string, topics []string) bool {
	return slices.ContainsFunc(topics, func(t string) bool {
		w := topicWords(t)
		return hasPhrase(text, w[len(w)-1])
	})
}

func (j *job) launchLead(ctx context.Context, l launch, topics []string) *Lead {
	site := "https://" + l.host
	page, ok := j.fetch(ctx, site, 15*time.Second)
	if !ok || !businessRe.MatchString(page) ||
		!slices.ContainsFunc(topics, func(t string) bool { return hasPhrase(page+" "+l.Title, t) }) {
		return nil
	}
	name := launchName(l.Title, l.host)
	if name == "" {
		return nil
	}
	_, pitch, _ := strings.Cut(l.Title, ":")
	lead := NewLead(Lead{Company: cleanScraped(name, capCompany), Website: site, Description: cleanScraped(pyStrip(pitch), 300), Specialization: j.query,
		Source: "hacker_news", SourceURL: "https://news.ycombinator.com/item?id=" + strconv.FormatInt(l.ID, 10)})
	if l.Time > 0 {
		lead.Notes = "Launched on Hacker News on " + time.Unix(l.Time, 0).UTC().Format(time.DateOnly)
	}
	lead.Email = ownEmail(page, l.host) // a launch page can quote other people's addresses
	return lead
}

var titleBreakRe = regexp.MustCompile(`\s+[–—-]\s+|[:,(|]\s*`)

// launchName is the product name in "Show HN: Name – pitch" when it matches the site's domain,
// else the name the domain gives.
func launchName(title, host string) string {
	_, rest, _ := strings.Cut(title, ":")
	name := pyStrip(titleBreakRe.Split(pyStrip(rest), 2)[0])
	if key := strings.Join(topicWords(name), ""); runeLen(name) >= 3 && key != "" &&
		strings.Contains(strings.NewReplacer("-", "", ".", "").Replace(host), strings.NewReplacer("-", "", ".", "").Replace(key)) {
		return name
	}
	return CompanyFromDomainExtended(host)
}
