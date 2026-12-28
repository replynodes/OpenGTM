// Copyright (C) 2026 ReplyNodes.
// Modifications to OpenGTM, Copyright (C) 2026 Yupcha Softwares Private
// Limited and the OpenGTM contributors. Licensed under the GNU Affero General
// Public License v3.0 (see LICENSE and NOTICE at the repository root).

// Package crawler chooses which crawler fetches web pages and runs searches:
// OpenGTM's own (internal/leadweb and the direct fetchers) or the ReplyNodes
// API. The built-in callers ask Active for a session; nil means "use the
// built-in crawler". There is no fallback between the two: once ReplyNodes is
// the choice, its failures are reported and the built-in crawler is not tried.
//
// ReplyNodes serves a workspace when a REPLYNODES_API_KEY resolves for it
// (workspace, then global settings, then environment) and the operator has not
// set CRAWLER_PROVIDER to "opengtm". Every call is priced from the vendor
// catalog and recorded in the spend ledger before it is sent.
package crawler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/spend"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/vendorcatalog"
)

const (
	// SettingKey is the global setting that selects the crawler.
	SettingKey = "CRAWLER_PROVIDER"
	// KeyEnv is the ReplyNodes credential.
	KeyEnv = "REPLYNODES_API_KEY"

	// Builtin is OpenGTM's own crawler.
	Builtin = "opengtm"
	// ReplyNodes is the ReplyNodes API, the default whenever a key resolves.
	ReplyNodes = "replynodes"

	defaultBaseURL = "https://api.replynodes.com"
)

// Choice reads a stored setting: only "opengtm" keeps the built-in crawler when
// a key is present. An unset or unrecognised value is the default.
func Choice(stored string) string {
	if strings.EqualFold(strings.TrimSpace(stored), Builtin) {
		return Builtin
	}
	return ReplyNodes
}

// Secrets resolves one credential or setting (secrets.Resolver).
type Secrets interface {
	Get(ctx context.Context, ws, key string) (value, source string, err error)
}

// Router resolves the crawler per workspace and makes the ReplyNodes calls.
type Router struct {
	Secrets Secrets
	Pool    *pgxpool.Pool // spend ledger; without it (and without Ledger) calls are refused
	Ledger  Ledger        // tests only; nil uses Pool
	HTTP    *http.Client  // nil: a client with a 60 s timeout that follows no redirects
	BaseURL string        // tests only

	cache pageCache
}

var installed atomic.Pointer[Router]

// Install sets the process's router. Without one every caller uses the built-in crawler.
func Install(r *Router) { installed.Store(r) }

// Installed reports whether a router is wired into this process.
func Installed() bool { return installed.Load() != nil }

type ctxKey int

const (
	cellKey ctxKey = iota
	reportKey
)

// WithWorkspace names the workspace whose key and spend ledger crawler calls
// use. It is the providers' workspace context, so every provider call, however
// it was started, is already covered.
func WithWorkspace(ctx context.Context, ws string) context.Context {
	if ws == "" {
		return ctx
	}
	return providers.WithWorkspace(ctx, ws)
}

// WorkspaceFrom is the workspace WithWorkspace named, "" without one.
func WorkspaceFrom(ctx context.Context) string { return providers.WorkspaceFrom(ctx) }

// Cell is a workbook cell: crawler calls made while filling it are attempts of
// the workbook's spend ledger and count against its budget.
type Cell struct {
	WorkbookID, RunID, RowIdentity, ColumnID string
	Lease                                    *spend.LeaseFence
}

// WithCell attaches the workbook cell being filled.
func WithCell(ctx context.Context, c Cell) context.Context {
	return context.WithValue(ctx, cellKey, c)
}

// Report collects what the ReplyNodes crawler did during one operation, so a
// caller whose parsing code skips failed pages can still show the error.
type Report struct {
	mu     sync.Mutex
	ok     int
	fatal  error
	last   error
	parent *Report
}

// Track returns a context whose crawler calls are collected in the report.
func Track(ctx context.Context) (context.Context, *Report) {
	parent, _ := ctx.Value(reportKey).(*Report)
	r := &Report{parent: parent}
	return context.WithValue(ctx, reportKey, r), r
}

func record(ctx context.Context, err error) {
	r, _ := ctx.Value(reportKey).(*Report)
	for ; r != nil; r = r.parent {
		r.mu.Lock()
		var e *Error
		switch {
		case err == nil:
			r.ok++
		case errors.As(err, &e) && e.Fatal:
			if r.fatal == nil {
				r.fatal = err
			}
		default:
			r.last = err
		}
		r.mu.Unlock()
	}
}

// Failed reports whether any ReplyNodes call failed.
func (r *Report) Failed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatal != nil || r.last != nil
}

// Err is what to show when the operation produced nothing: an account-level
// failure (key, credits, limit, spend check, outage), or a page failure when no
// call succeeded. A missing page on a site that otherwise answered is not one.
func (r *Report) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fatal != nil {
		return r.fatal
	}
	if r.ok == 0 {
		return r.last
	}
	return nil
}

// Last is a failure of any kind, account-level first, even when other calls
// succeeded; nil when every call did. Use it to say that results are incomplete.
func (r *Report) Last() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fatal != nil {
		return r.fatal
	}
	return r.last
}

// Fatal is the account-level or service failure, nil without one.
func (r *Report) Fatal() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatal
}

// FatalIn is the account-level or service failure recorded on ctx's report.
func FatalIn(ctx context.Context) error {
	if r, ok := ctx.Value(reportKey).(*Report); ok {
		return r.Fatal()
	}
	return nil
}

// Session is the ReplyNodes crawler bound to one workspace's key.
type Session struct {
	r       *Router
	ws, key string
}

// State is the crawler setting as one workspace sees it. Key values never leave this package.
type State struct {
	Choice string `json:"crawler"`        // the saved setting
	HasKey bool   `json:"replynodes_key"` // a ReplyNodes key resolves for the workspace
	Active string `json:"active"`         // the crawler that serves the workspace
}

// Status reads the setting and whether a ReplyNodes key resolves for ws.
func Status(ctx context.Context, s Secrets, ws string) (State, error) {
	stored, _, err := s.Get(ctx, "", SettingKey)
	if err != nil {
		return State{}, err
	}
	key, _, err := s.Get(ctx, ws, KeyEnv)
	if err != nil {
		return State{}, err
	}
	st := State{Choice: Choice(stored), HasKey: strings.TrimSpace(key) != "", Active: Builtin}
	if st.Choice == ReplyNodes && st.HasKey {
		st.Active = ReplyNodes
	}
	return st, nil
}

// Active returns the ReplyNodes session serving ctx's workspace, or nil when
// the built-in crawler does: no router, no workspace, no key, or the setting
// says "opengtm". A failed lookup is an error, never a switch of crawler.
func Active(ctx context.Context) (*Session, error) {
	r := installed.Load()
	ws := WorkspaceFrom(ctx)
	if r == nil || r.Secrets == nil || ws == "" {
		return nil, nil
	}
	lookupFailed := &Error{Msg: "crawler settings lookup failed", Fatal: true}
	stored, _, err := r.Secrets.Get(ctx, "", SettingKey)
	if err != nil {
		record(ctx, lookupFailed)
		return nil, lookupFailed
	}
	if Choice(stored) == Builtin {
		return nil, nil
	}
	key, _, err := r.Secrets.Get(ctx, ws, KeyEnv)
	if err != nil {
		record(ctx, lookupFailed)
		return nil, lookupFailed
	}
	if key = strings.TrimSpace(key); key == "" {
		return nil, nil
	}
	return &Session{r: r, ws: ws, key: key}, nil
}

// Enabled reports whether ctx's workspace uses ReplyNodes (a lookup error
// counts as yes, so the caller reaches Active and shows it).
func Enabled(ctx context.Context) bool {
	s, err := Active(ctx)
	return s != nil || err != nil
}

// CacheScope separates cached results of the two crawlers: "" for the built-in
// one, otherwise a ReplyNodes prefix bound to the workspace that paid for them.
func CacheScope(ctx context.Context) string {
	if !Enabled(ctx) {
		return ""
	}
	return ReplyNodes + "\x00" + WorkspaceFrom(ctx) + "\x00"
}

func price(provider string) float64 { return vendorcatalog.BaseCost(provider) }

// pageCacheTTL lets providers that walk the same site (website_scraper, then
// deep_scraper) pay for a page once.
const (
	pageCacheTTL = 10 * time.Minute
	pageCacheMax = 256
)

type pageCache struct {
	mu sync.Mutex
	m  map[string]cachedPage
}

type cachedPage struct {
	page Page
	at   time.Time
}

func (c *pageCache) get(k string) (Page, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || time.Since(e.at) > pageCacheTTL {
		return Page{}, false
	}
	return e.page, true
}

func (c *pageCache) put(k string, p Page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= pageCacheMax {
		c.m = map[string]cachedPage{}
	}
	c.m[k] = cachedPage{page: p, at: time.Now()}
}

// Surface puts the crawler's failure in place of an answer that found nothing,
// so it is shown instead of reading as "nothing there". An answer with data is
// kept.
func Surface(r *Report, out providers.Output) providers.Output {
	err := r.Err()
	if err == nil || out.Value != nil || (out.Error == "" && out.Extra != nil && out.Extra.Len() > 0) {
		return out
	}
	return providers.Output{Error: err.Error()}
}
