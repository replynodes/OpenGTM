package crawler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/egress"
)

// Error is a ReplyNodes crawler failure. Its text is safe to show: it never
// carries the key or an upstream body. Fatal failures concern the account or
// the service; the rest concern one page or query.
type Error struct {
	Msg   string
	Fatal bool
}

func (e *Error) Error() string { return "ReplyNodes crawler: " + e.Msg }

// Page is one scraped page. ReplyNodes returns the main content as Markdown,
// not the page's HTML.
type Page struct {
	URL         string
	Title       string
	Description string
	Markdown    string
	Links       []string
}

// Result is one search result.
type Result struct{ Title, URL, Snippet, Source string }

const (
	maxBody     = 4 << 20
	callTimeout = 60 * time.Second
)

var defaultHTTP = &http.Client{
	Timeout:       callTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Page scrapes one URL (3 credits).
func (s *Session) Page(ctx context.Context, target string) (Page, error) {
	if egress.CheckURL(target, true) != nil {
		err := &Error{Msg: "blocked url"}
		record(ctx, err)
		return Page{}, err
	}
	key := s.ws + "\x00" + target
	if p, ok := s.r.cache.get(key); ok {
		record(ctx, nil)
		return p, nil
	}
	var data struct {
		URL      string `json:"url"`
		Title    string `json:"title"`
		Markdown string `json:"markdown"`
		Metadata struct {
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"metadata"`
		Links []string `json:"links"`
	}
	if err := s.get(ctx, "replynodes_markdown", "/v1/webcontext/scrape", url.Values{"url": {target}}, &data); err != nil {
		return Page{}, err
	}
	p := Page{URL: data.URL, Title: data.Title, Description: data.Metadata.Description, Markdown: data.Markdown, Links: data.Links}
	if p.URL == "" {
		p.URL = target
	}
	if p.Title == "" {
		p.Title = data.Metadata.Title
	}
	s.r.cache.put(key, p)
	return p, nil
}

// Map lists a site's URLs (5 credits).
func (s *Session) Map(ctx context.Context, site string) ([]string, error) {
	if egress.CheckURL(site, true) != nil {
		err := &Error{Msg: "blocked url"}
		record(ctx, err)
		return nil, err
	}
	var data struct {
		URLs []string `json:"urls"`
	}
	if err := s.get(ctx, "replynodes_site_map", "/v1/webcontext/map", url.Values{"url": {site}}, &data); err != nil {
		return nil, err
	}
	return data.URLs, nil
}

// Search is a web search (10 credits).
func (s *Session) Search(ctx context.Context, query string, n int) ([]Result, error) {
	if n <= 0 {
		n = 10
	}
	var data struct {
		Data []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet"`
		} `json:"data"`
	}
	q := url.Values{"q": {query}, "limit": {strconv.Itoa(min(n, 50))}}
	if err := s.get(ctx, "replynodes_web_search", "/v1/web/search", q, &data); err != nil {
		return nil, err
	}
	out := make([]Result, 0, len(data.Data))
	for _, r := range data.Data {
		if r.URL != "" && len(out) < n {
			out = append(out, Result{Title: r.Title, URL: r.URL, Snippet: r.Snippet, Source: ReplyNodes})
		}
	}
	return out, nil
}

// Company is one record of the ReplyNodes company catalog.
type Company struct {
	Name         string   `json:"name"`
	Domain       string   `json:"domain"`
	Description  string   `json:"description"`
	Industries   []string `json:"industries"`
	Headquarters struct {
		CountryCode string `json:"country_code"`
		Region      string `json:"region"`
	} `json:"headquarters"`
	Employees *struct {
		Min int  `json:"min"`
		Max *int `json:"max"`
	} `json:"employees"`
	Funding *struct {
		LatestRound *struct {
			Type string `json:"type"`
		} `json:"latest_round"`
	} `json:"funding"`
	Sources []string `json:"sources"`
}

// withMeta asks get to decode the envelope's meta member too.
type withMeta struct{ data, meta any }

// Companies is one page (10) of the company catalog (1 credit; an empty page is free). next is
// the cursor of the following page, "" on the last one.
func (s *Session) Companies(ctx context.Context, q url.Values, cursor string) (page []Company, next string, err error) {
	p := url.Values{}
	for k, v := range q {
		p[k] = v
	}
	if cursor != "" {
		p.Set("cursor", cursor)
	}
	var data struct {
		Results []Company `json:"results"`
	}
	var meta struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := s.get(ctx, "replynodes_company", "/v1/company/search", p, &withMeta{&data, &meta}); err != nil {
		return nil, "", err
	}
	return data.Results, meta.NextCursor, nil
}

// Story is one Hacker News launch, in Hacker News' own item format.
type Story struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Text  string `json:"text"`
	Time  int64  `json:"time"` // Unix seconds
}

// ShowHN is one page (up to 100, from page 1) of Hacker News' current "Show HN" list, which
// reaches back a few days (3 credits), and whether there is another page.
func (s *Session) ShowHN(ctx context.Context, page int) (stories []Story, more bool, err error) {
	var data struct {
		Stories    *[]Story `json:"stories"`
		Pagination struct {
			HasMore bool `json:"has_more"`
		} `json:"pagination"`
	}
	q := url.Values{"limit": {"100"}, "page": {strconv.Itoa(page)}}
	if err := s.get(ctx, "replynodes_hackernews", "/v1/hackernews/stories_show", q, &data); err != nil {
		return nil, false, err
	}
	if data.Stories == nil { // another shape must not pass for "no launches"
		err := &Error{Msg: "returned an unknown Hacker News list", Fatal: true}
		record(ctx, err)
		return nil, false, err
	}
	return *data.Stories, data.Pagination.HasMore, nil
}

// get makes one priced call and decodes the envelope's data member into out.
func (s *Session) get(ctx context.Context, provider, path string, q url.Values, out any) (err error) {
	defer func() {
		// A cancelled operation is the caller's doing, not the crawler's.
		if ctx.Err() == nil {
			record(ctx, err)
		}
	}()
	settle, err := s.r.open(ctx, s.ws, provider)
	if err != nil {
		return err
	}
	outcome := Unknown // until the answer says otherwise, the call may have been billed
	defer func() { settle(outcome) }()

	base := s.r.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
	if err != nil {
		outcome = NotBilled
		return &Error{Msg: "invalid request"}
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Accept", "application/json")
	client := s.r.HTTP
	if client == nil {
		client = defaultHTTP
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Msg: "could not reach api.replynodes.com", Fatal: true}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if resp.StatusCode != http.StatusOK {
		code := errorCode(body)
		// The gateway charges only HTTP 200. A 5xx without its error envelope did
		// not necessarily come from the gateway, so it stays unknown.
		if resp.StatusCode < 500 || code != "" {
			outcome = NotBilled
		}
		return statusError(resp.StatusCode, code)
	}
	outcome = Billed
	if err != nil || len(body) > maxBody {
		return &Error{Msg: "response could not be read", Fatal: true}
	}
	env := struct {
		Data any `json:"data"`
		Meta any `json:"meta"`
	}{Data: out}
	if m, ok := out.(*withMeta); ok {
		env.Data, env.Meta = m.data, m.meta
	}
	if json.Unmarshal(body, &env) != nil {
		return &Error{Msg: "returned invalid JSON", Fatal: true}
	}
	return nil
}

func statusError(status int, code string) *Error {
	e := &Error{}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		e.Msg, e.Fatal = "API key rejected", true
	case http.StatusPaymentRequired:
		e.Msg, e.Fatal = "credits exhausted", true
	case http.StatusTooManyRequests:
		e.Msg, e.Fatal = "rate limit reached", true
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		e.Msg, e.Fatal = "service unavailable ("+strconv.Itoa(status)+")", true
	default:
		e.Msg = "the page could not be fetched (" + strconv.Itoa(status) + ")"
	}
	if code != "" {
		e.Msg += " (" + code + ")"
	}
	return e
}

// errorCode is the gateway's short snake_case code, so nothing the server
// echoes back (such as a credential) can reach the error text.
func errorCode(body []byte) string {
	var v struct {
		Code  string          `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	var nested struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(v.Error, &nested)
	for _, c := range []string{nested.Code, v.Code} {
		if c != "" && len(c) <= 48 && strings.Trim(c, "abcdefghijklmnopqrstuvwxyz0123456789_.-") == "" {
			return c
		}
	}
	return ""
}
