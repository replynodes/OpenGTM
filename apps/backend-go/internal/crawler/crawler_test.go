package crawler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

const fakeKey = "rn_test_fake_key_000000"

type fakeSecrets struct {
	m   map[string]string
	err error
}

func (f fakeSecrets) Get(_ context.Context, ws, key string) (string, string, error) {
	if f.err != nil {
		return "", "", f.err
	}
	if v, ok := f.m[ws+"/"+key]; ok {
		return v, "workspace", nil
	}
	return f.m["/"+key], "global", nil
}

type call struct {
	ws, provider string
	exposure     int64
	outcome      Outcome
}

type fakeLedger struct {
	mu     sync.Mutex
	calls  []*call
	refuse bool
}

func (l *fakeLedger) Open(_ context.Context, ws, provider string, exposure int64) (func(Outcome), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse {
		return nil, refused("cell_limit")
	}
	c := &call{ws: ws, provider: provider, exposure: exposure}
	l.calls = append(l.calls, c)
	return func(o Outcome) { c.outcome = o }, nil
}

type gateway struct {
	mu     sync.Mutex
	paths  []string
	status int
	body   string
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.paths = append(g.paths, r.URL.Path+"?"+r.URL.RawQuery)
	if r.Header.Get("Authorization") != "Bearer "+fakeKey {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(g.status)
	_, _ = io.WriteString(w, g.body)
}

func (g *gateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.paths)
}

func install(t *testing.T, secrets fakeSecrets) (*gateway, *fakeLedger) {
	t.Helper()
	g := &gateway{status: 200}
	srv := httptest.NewServer(g)
	l := &fakeLedger{}
	Install(&Router{Secrets: secrets, Ledger: l, BaseURL: srv.URL})
	t.Cleanup(func() { srv.Close(); Install(nil) })
	return g, l
}

func keyed() fakeSecrets { return fakeSecrets{m: map[string]string{"/" + KeyEnv: fakeKey}} }

func TestActiveChoosesTheCrawler(t *testing.T) {
	ctx := WithWorkspace(context.Background(), "ws1")
	if s, err := Active(ctx); s != nil || err != nil {
		t.Fatalf("no router: %v %v", s, err)
	}
	for name, c := range map[string]struct {
		m    map[string]string
		want bool
	}{
		"no key":                  {map[string]string{}, false},
		"blank key":               {map[string]string{"/" + KeyEnv: "  "}, false},
		"key, unset setting":      {map[string]string{"/" + KeyEnv: fakeKey}, true},
		"key, replynodes":         {map[string]string{"/" + KeyEnv: fakeKey, "/" + SettingKey: "replynodes"}, true},
		"key, switched back":      {map[string]string{"/" + KeyEnv: fakeKey, "/" + SettingKey: "OpenGTM"}, false},
		"workspace key":           {map[string]string{"ws1/" + KeyEnv: fakeKey}, true},
		"another workspace's key": {map[string]string{"ws2/" + KeyEnv: fakeKey}, false},
	} {
		install(t, fakeSecrets{m: c.m})
		s, err := Active(ctx)
		if err != nil || (s != nil) != c.want {
			t.Errorf("%s: session=%v err=%v", name, s != nil, err)
		}
		st, err := Status(context.Background(), fakeSecrets{m: c.m}, "ws1")
		if err != nil || (st.Active == ReplyNodes) != c.want {
			t.Errorf("%s: status %+v %v", name, st, err)
		}
	}
	install(t, keyed())
	if s, _ := Active(context.Background()); s != nil {
		t.Fatal("a call without a workspace has nobody to bill: built-in")
	}
}

func TestLookupFailureIsAnErrorNotASwitch(t *testing.T) {
	install(t, fakeSecrets{err: errors.New("database down")})
	ctx, report := Track(WithWorkspace(context.Background(), "ws1"))
	s, err := Active(ctx)
	if s != nil || err == nil || !Enabled(ctx) || report.Err() == nil {
		t.Fatalf("session=%v err=%v", s, err)
	}
}

func TestPageSendsKeyPricesAndCaches(t *testing.T) {
	g, l := install(t, keyed())
	g.body = `{"data":{"url":"https://example.com/","markdown":"# Hi","metadata":{"title":"T","description":"D"},"links":["https://example.com/about"]}}`
	ctx := WithWorkspace(context.Background(), "ws1")
	s, _ := Active(ctx)
	for range 2 {
		p, err := s.Page(ctx, "https://example.com/")
		if err != nil || p.Title != "T" || p.Description != "D" || p.Markdown != "# Hi" || len(p.Links) != 1 {
			t.Fatalf("%+v %v", p, err)
		}
	}
	if g.count() != 1 || len(l.calls) != 1 {
		t.Fatalf("sent %d, priced %d", g.count(), len(l.calls))
	}
	if c := l.calls[0]; c.ws != "ws1" || c.provider != "replynodes_markdown" || c.exposure != 6000 || c.outcome != Billed {
		t.Fatalf("%+v", *c)
	}
	if !strings.HasPrefix(g.paths[0], "/v1/webcontext/scrape?url=https%3A%2F%2Fexample.com%2F") || strings.Contains(g.paths[0], fakeKey) {
		t.Fatalf("path %s", g.paths[0])
	}
}

func TestMapAndSearch(t *testing.T) {
	g, l := install(t, keyed())
	ctx := WithWorkspace(context.Background(), "ws1")
	s, _ := Active(ctx)
	g.body = `{"data":{"urls":["https://example.com/a"]}}`
	urls, err := s.Map(ctx, "https://example.com")
	if err != nil || len(urls) != 1 {
		t.Fatalf("%v %v", urls, err)
	}
	g.body = `{"data":{"data":[{"title":"A","url":"https://a.example","snippet":"s"},{"title":"no url"},{"title":"B","url":"https://b.example"}],"pagination":{}}}`
	res, err := s.Search(ctx, "acme corp", 1)
	if err != nil || len(res) != 1 || res[0].URL != "https://a.example" || res[0].Source != ReplyNodes {
		t.Fatalf("%v %v", res, err)
	}
	if l.calls[0].provider != "replynodes_site_map" || l.calls[0].exposure != 10000 ||
		l.calls[1].provider != "replynodes_web_search" || l.calls[1].exposure != 20000 {
		t.Fatalf("%+v %+v", *l.calls[0], *l.calls[1])
	}
}

func TestFailures(t *testing.T) {
	for name, c := range map[string]struct {
		status  int
		body    string
		want    string
		fatal   bool
		outcome Outcome
	}{
		"key rejected":   {401, `{}`, "API key rejected", true, NotBilled},
		"no credits":     {402, `{"error":{"code":"topup_required"}}`, "credits exhausted (topup_required)", true, NotBilled},
		"rate limit":     {429, ``, "rate limit reached", true, NotBilled},
		"blocked page":   {502, `{"code":"upstream_blocked"}`, "could not be fetched (502) (upstream_blocked)", false, NotBilled},
		"bare 502":       {502, `<html>bad gateway</html>`, "could not be fetched (502)", false, Unknown},
		"unavailable":    {503, `{"code":"upstream_unavailable"}`, "service unavailable (503)", true, NotBilled},
		"echoed secret":  {400, `{"code":"Bearer ` + fakeKey + `"}`, "could not be fetched (400)", false, NotBilled},
		"bad 200":        {200, `nope`, "invalid JSON", true, Billed},
		"redirect isn't": {302, ``, "could not be fetched (302)", false, NotBilled},
	} {
		g, l := install(t, keyed())
		g.status, g.body = c.status, c.body
		ctx, report := Track(WithWorkspace(context.Background(), "ws1"))
		s, _ := Active(ctx)
		_, err := s.Page(ctx, "https://example.com/")
		var e *Error
		if !errors.As(err, &e) || e.Fatal != c.fatal || !strings.Contains(e.Msg, c.want) || strings.Contains(err.Error(), fakeKey) {
			t.Errorf("%s: %v", name, err)
		}
		if len(l.calls) != 1 || l.calls[0].outcome != c.outcome {
			t.Errorf("%s: outcome %+v", name, l.calls)
		}
		if report.Err() == nil || (report.Fatal() != nil) != c.fatal {
			t.Errorf("%s: report %v", name, report.Err())
		}
		if g.count() != 1 {
			t.Errorf("%s: %d requests", name, g.count())
		}
	}
}

func TestUnreachableIsUnknownAndHidesTheURL(t *testing.T) {
	l := &fakeLedger{}
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	Install(&Router{Secrets: keyed(), Ledger: l, BaseURL: srv.URL})
	t.Cleanup(func() { Install(nil) })
	ctx := WithWorkspace(context.Background(), "ws1")
	s, _ := Active(ctx)
	_, err := s.Page(ctx, "https://example.com/?token=private")
	if err == nil || err.Error() != "ReplyNodes crawler: could not reach api.replynodes.com" || l.calls[0].outcome != Unknown {
		t.Fatalf("%v %+v", err, l.calls)
	}
}

func TestRefusedSpendSendsNothing(t *testing.T) {
	g, l := install(t, keyed())
	ctx := WithWorkspace(context.Background(), "ws1")
	s, _ := Active(ctx)
	l.refuse = true
	if _, err := s.Page(ctx, "https://example.com/"); err == nil || !strings.Contains(err.Error(), "spend check (cell_limit)") {
		t.Fatal(err)
	}
	// No database and no ledger: refused, not free.
	Install(&Router{Secrets: keyed(), BaseURL: "http://127.0.0.1:1"})
	s, _ = Active(ctx)
	if _, err := s.Search(ctx, "q", 1); err == nil || !strings.Contains(err.Error(), "ledger_unavailable") {
		t.Fatal(err)
	}
	if g.count() != 0 {
		t.Fatalf("%d requests", g.count())
	}
}

func TestPrivateTargetsAreNeverSent(t *testing.T) {
	g, l := install(t, keyed())
	ctx := WithWorkspace(context.Background(), "ws1")
	s, _ := Active(ctx)
	for _, u := range []string{"http://127.0.0.1/", "http://169.254.169.254/latest", "file:///etc/passwd"} {
		if _, err := s.Page(ctx, u); err == nil {
			t.Errorf("%s was fetched", u)
		}
		if _, err := s.Map(ctx, u); err == nil {
			t.Errorf("%s was mapped", u)
		}
	}
	if g.count() != 0 || len(l.calls) != 0 {
		t.Fatalf("sent %d priced %d", g.count(), len(l.calls))
	}
}

func TestReportAndSurface(t *testing.T) {
	ctx, outer := Track(context.Background())
	inner, r := Track(ctx)
	record(inner, &Error{Msg: "page"})
	if r.Err() == nil || outer.Err() == nil || FatalIn(inner) != nil {
		t.Fatal("a lone page failure is reported")
	}
	record(inner, nil)
	if r.Err() != nil || !r.Failed() {
		t.Fatal("a missing page on a site that answered is not an error")
	}
	record(inner, &Error{Msg: "credits exhausted", Fatal: true})
	if got := Surface(r, providers.Output{Error: "not found"}); got.Error != "ReplyNodes crawler: credits exhausted" {
		t.Fatalf("%+v", got)
	}
	v := "kept"
	if got := Surface(r, providers.Output{Value: &v}); got.Value == nil || got.Error != "" {
		t.Fatalf("an answer with data is kept: %+v", got)
	}
}

func TestHTMLKeepsWhatExtractorsRead(t *testing.T) {
	doc := Page{Title: "A <b>", Description: `say "hi"`, Markdown: "# Team\n\n**Jane Doe**, CEO ![x](https://cdn/x.png)\n[jane@acme.test](mailto:jane@acme.test) <https://www.linkedin.com/company/acme>\n<script>alert(1)</script>\n[x](javascript:alert\\(1\\))\nfull\\_name@acme.test",
		Links: []string{"https://twitter.com/acme", `https://x.test/"><script>`}}.HTML()
	for _, want := range []string{"<title>A &lt;b&gt;</title>", `<meta name="description" content="say &#34;hi&#34;">`, "<p>Team</p>", "<p>Jane Doe, CEO </p>",
		`<a href="mailto:jane@acme.test">jane@acme.test</a>`, `<a href="https://www.linkedin.com/company/acme">`, `<a href="https://twitter.com/acme">`, "full_name@acme.test"} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %q in %s", want, doc)
		}
	}
	if strings.Contains(doc, "<script>") || strings.Contains(doc, "cdn/x.png") {
		t.Errorf("unsafe or noisy: %s", doc)
	}
}
