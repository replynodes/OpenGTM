package collect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler/crawlertest"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
)

func TestPlainTopic(t *testing.T) {
	for query, want := range map[string]string{
		"10 new AI agent startups":                    "ai agent",
		"AI agents companies in Berlin":               "ai agents",
		"small startups building voice agents in USA": "voice agents",
		"accounting software for dentists":            "accounting software dentists",
		"new startups":                                "",
		"We sell a web data API and look for founders whose product depends on fresh public data": "",
	} {
		if got := plainTopic(query); got != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
}

// A model's phrases count only when the description really has them.
func TestTopicsFromALongDescription(t *testing.T) {
	j := &job{r: &Runner{NewLLM: func() LLM {
		return cannedLLM{"topics": []any{"AI agents", "blockchain", "...", 7}}
	}}, query: "We sell a web data API. Our customers are founders of small teams shipping AI agents to production and they love fresh data"}
	if got := j.topics(context.Background()); !slices.Equal(got, []string{"ai agents"}) {
		t.Fatalf("topics %q", got)
	}
}

type sites map[string]string

func (sites) Search(context.Context, string, int) []leadweb.Hit { return nil }
func (p sites) Fetch(_ context.Context, u string, _ int, _ time.Duration) (string, bool) {
	return p[u], p[u] != ""
}

func leadNames(ls []*Lead) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Company)
	}
	slices.Sort(out)
	return out
}

func datasetJob(t *testing.T, query string, existing ...string) *job {
	h := newHarness(t, nil, false, fakeSources{}, nil)
	h.runner.Datasets = LiveDatasets{WS: "ws1"}
	return &job{r: h.runner, id: "job1", ws: "ws1", query: query, em: h.em, store: &fakeStore{existing: existing}}
}

func TestSearchCompanies(t *testing.T) {
	fake := crawlertest.Install(t)
	const path = "/v1/company/search"
	fake.Body(path, "cursor=c2", `{"data":{"results":[
		{"name":"Third","domain":"third.ai","description":"d3","industries":[],"headquarters":{"country_code":null,"region":null},"employees":null,"funding":null,"sources":["pdl"]}]},"meta":{}}`)
	fake.Body(path, "employees_max=50&query=\"ai agent\"", `{"data":{"results":[
		{"name":"Known","domain":"known.ai","sources":["pdl"]},
		{"name":"OnlyYC","domain":"onlyyc.ai","sources":["ycombinator"]},
		{"name":"Merged","domain":"merged.ai","description":"copied text","sources":["pdl","ycombinator"]},
		{"name":"First","domain":"first.ai","description":"d1","industries":["software"],"headquarters":{"country_code":"US","region":"California"},
		 "employees":{"min":1,"max":10},"funding":{"total_usd":1,"latest_round":{"type":"seed","date":null}},"sources":["pdl","bigpicture"]}
		]},"meta":{"next_cursor":"c2"}}`)
	leads := datasetJob(t, "AI agent startups", "known").searchCompanies(context.Background())
	if got := leadNames(leads); !slices.Equal(got, []string{"First", "Merged", "Third"}) {
		t.Fatalf("leads %v, calls %v", got, fake.Calls())
	}
	for _, l := range leads {
		switch l.Company {
		case "First":
			if l.Website != "https://first.ai" || l.CompanySize != "1-10" || l.FundingStage != "seed" || l.State != "California" || l.Description != "d1" {
				t.Errorf("First: %+v", l)
			}
		case "Merged":
			if l.Description != "" {
				t.Errorf("a description that may be Y Combinator's was kept: %q", l.Description)
			}
		}
	}
	if got := fake.Priced(); !slices.Equal(got, []string{"ws1 replynodes_company", "ws1 replynodes_company"}) {
		t.Errorf("priced %v", got)
	}
}

func TestSearchLaunches(t *testing.T) {
	const list = `[
		{"id":1,"title":"Show HN: Vespin – a workspace for coding agents","url":"https://www.vespin.dev/hn","time":1797760800},
		{"id":2,"title":"Show HN: My agent toy","url":"https://hobby.dev","text":null},
		{"id":3,"title":"Show HN: Agent lib","url":"https://github.com/x/y"},
		{"id":4,"title":"Show HN: A chess clock","url":"https://chess.example"},
		{"id":5,"title":"Show HN: Travel agents directory","url":"https://trips.example"},
		{"id":6,"title":"Show HN: Old agent","url":"https://oldco.dev"}]`
	// The first page is short because deleted posts are left out; has_more decides.
	for name, pages := range map[string][]string{
		"one page":  {`{"data":{"stories":` + list + `,"pagination":{"limit":100,"page":1,"has_more":false}},"meta":{}}`},
		"two pages": {`{"data":{"stories":[],"pagination":{"has_more":true}}}`, `{"data":{"stories":` + list + `,"pagination":{"has_more":false}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			fake := crawlertest.Install(t)
			var priced []string
			for i, body := range pages {
				fake.Body("/v1/hackernews/stories_show", fmt.Sprintf("limit=100&page=%d", i+1), body)
				priced = append(priced, "ws1 replynodes_hackernews")
			}
			j := datasetJob(t, "AI agent startups", "oldco")
			j.r.Web = sites{
				"https://vespin.dev":    `<p>AI agents for teams. Pricing: $9. <a href="mailto:hi@vespin.dev">hi@vespin.dev</a> press@other.com</p>`,
				"https://hobby.dev":     `<p>An AI agent I wrote for fun</p>`,
				"https://trips.example": `<p>Find travel agents. Pricing</p>`,
				"https://chess.example": `<p>AI agent pricing</p>`,
			}
			leads := j.searchLaunches(context.Background())
			if got := leadNames(leads); !slices.Equal(got, []string{"Vespin"}) {
				t.Fatalf("leads %v", got)
			}
			l := leads[0]
			if l.Email != "hi@vespin.dev" || l.Website != "https://vespin.dev" || l.Description != "Vespin – a workspace for coding agents" ||
				l.SourceURL != "https://news.ycombinator.com/item?id=1" || !strings.Contains(l.Notes, "2026-12-20") {
				t.Errorf("lead %+v", l)
			}
			if got := fake.Priced(); !slices.Equal(got, priced) {
				t.Errorf("priced %v", got)
			}
		})
	}
}

// The point of these sources: a run delivers leads while every web search fails.
func TestRunDeliversLeadsWithoutWebSearch(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Body("/v1/company/search", "employees_max=50&query=", `{"data":{"results":[{"name":"First","domain":"first.ai","sources":["pdl"]}]},"meta":{}}`)
	fake.Body("/v1/hackernews/stories_show", "limit=100&page=1", `{"data":{"stories":[]}}`)
	h := newHarness(t, nil, true, fakeSources{enabled: setOf("directories", "linkedin", "hackernews")}, nil)
	h.runner.Web = LiveWeb{W: &leadweb.Web{Search: &leadweb.Searcher{}}, WS: "ws1"} // the fake gateway has no results
	h.runner.Datasets = LiveDatasets{WS: "ws1"}
	ledger, store := newFakeLedger(0), &fakeStore{}
	if err := h.runner.Process(context.Background(), Job{ID: "job1", Query: "AI agent startups", WorkspaceID: "ws1", Ledger: ledger, Store: store}); err != nil {
		t.Fatal(err)
	}
	for _, l := range store.upserts {
		if l.Company == "First" && (l.Score != 40 || l.ScoreTier != "cold") {
			t.Errorf("score %d %s", l.Score, l.ScoreTier)
		}
	}
	if got := leadNames(store.upserts); ledger.job["status"] != "done" || !slices.Contains(got, "First") {
		t.Fatalf("job %v, leads %v", ledger.job, got)
	}
}

// Without a ReplyNodes key the pipeline is what it was: no new stages, no calls.
func TestDatasetsNeedReplyNodes(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Set("REPLYNODES_API_KEY", "")
	if (LiveDatasets{WS: "ws1"}).Enabled(context.Background()) {
		t.Fatal("enabled without a key")
	}
	if len(fake.Calls()) != 0 {
		t.Fatalf("calls %v", fake.Calls())
	}
}

// A run limited to the lists asks no search engine, at any stage, and spends nothing on one.
func TestRunWithChosenSources(t *testing.T) {
	const company, launch = "ws1 replynodes_company", "ws1 replynodes_hackernews"
	for _, c := range []struct {
		name    string
		sources []string
		off     bool // Hacker News is off under Data sources
		want    []string
		fails   bool
	}{
		{"both", []string{"hackernews", "company_database"}, false, []string{company, launch}, false},
		{"launches", []string{"hackernews"}, false, []string{launch}, false},
		{"database", []string{"company_database"}, false, []string{company}, false},
		{"switched off", []string{"hackernews"}, true, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := crawlertest.Install(t)
			fake.Body("/v1/company/search", "employees_max=50&query=", `{"data":{"results":[{"name":"First","domain":"first.ai","sources":["pdl"]}]},"meta":{}}`)
			fake.Body("/v1/hackernews/stories_show", "limit=100&page=1", `{"data":{"stories":[]}}`)
			enabled := setOf("directories", "linkedin", "linkedin_companies", "duckduckgo", "hackernews")
			enabled["hackernews"] = !c.off
			h := newHarness(t, nil, true, fakeSources{enabled: enabled}, nil)
			web := &countingWeb{}
			h.runner.Web, h.runner.Datasets = web, LiveDatasets{WS: "ws1"}
			ledger := newFakeLedger(0)
			err := h.runner.Process(WithSources(context.Background(), c.sources, 5),
				Job{ID: "job1", Query: "AI agent startups", WorkspaceID: "ws1", Ledger: ledger, Store: &fakeStore{}})
			if (err != nil) != c.fails || (c.fails && !errors.Is(err, errNoChosenSource)) {
				t.Fatalf("err %v", err)
			}
			got := fake.Priced()
			slices.Sort(got)
			if !slices.Equal(got, c.want) || web.n.Load() != 0 {
				t.Errorf("priced %v, web searches %d", got, web.n.Load())
			}
			for _, s := range ledger.stages {
				if n := s["stage"]; n == "web" || n == "linkedin" || n == "decision_makers" || n == "crosslinked" || n == "hiring_signals" {
					t.Errorf("stage %v ran", n)
				}
			}
		})
	}
}

// A list in a shape we do not know is an error, never "no launches".
func TestShowHNUnknownShape(t *testing.T) {
	fake := crawlertest.Install(t)
	fake.Body("/v1/hackernews/stories_show", "limit=100&page=1", `{"data":{"items":[]}}`)
	if _, _, err := (LiveDatasets{WS: "ws1"}).ShowHN(context.Background(), 1); err == nil {
		t.Fatal("no error")
	}
}

type countingWeb struct{ n atomic.Int32 }

func (w *countingWeb) Search(context.Context, string, int) []leadweb.Hit { w.n.Add(1); return nil }
func (*countingWeb) Fetch(context.Context, string, int, time.Duration) (string, bool) {
	return "", false
}

func TestWithSourcesIgnoresOtherNames(t *testing.T) {
	j := &job{r: &Runner{}}
	j.narrow(WithSources(context.Background(), []string{"indiamart"}, 5))
	if !j.chosen(WebSearchSource) || !j.chosen(HackerNewsSource) {
		t.Fatal("an older column's registry names limited the run")
	}
}

// An address on the first page ends the reading; another company's address does not count.
func TestContactPagesStopsAtTheFirstEmail(t *testing.T) {
	w := &pathWeb{pages: map[string]string{
		"https://a.ai":         `<meta name="description" content="Agents for A"><p>hi@a.ai</p>`,
		"https://b.ai":         `<p>press@news.com</p>`,
		"https://b.ai/contact": `<p>team@b.ai</p>`,
	}}
	j := &job{r: &Runner{Web: w}}
	a, b := &Lead{Website: "https://a.ai"}, &Lead{Website: "https://b.ai"}
	c := &Lead{Website: "https://c.ai", Email: "x@c.ai"}
	j.contactPages(context.Background(), []*Lead{a, b, c})
	if a.Email != "hi@a.ai" || a.Description != "Agents for A" || b.Email != "team@b.ai" || w.n.Load() != 3 {
		t.Fatalf("a %+v b %+v, %d pages", a, b, w.n.Load())
	}
}

type pathWeb struct {
	pages map[string]string
	n     atomic.Int32
}

func (*pathWeb) Search(context.Context, string, int) []leadweb.Hit { return nil }
func (w *pathWeb) Fetch(_ context.Context, u string, _ int, _ time.Duration) (string, bool) {
	w.n.Add(1)
	return w.pages[u], w.pages[u] != ""
}
