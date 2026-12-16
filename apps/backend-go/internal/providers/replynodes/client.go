// Copyright (C) 2026 ReplyNodes.
// Modifications to OpenGTM, Copyright (C) 2026 Yupcha Softwares Private
// Limited and the OpenGTM contributors. Licensed under the GNU Affero General
// Public License v3.0 (see LICENSE and NOTICE at the repository root).

// Package replynodes adds native enrichment providers backed by the
// ReplyNodes data API (https://api.replynodes.com). Every ReplyNodes
// capability that applies to a company row is exposed as its own provider
// ("replynodes_brand", "replynodes_contacts", "replynodes_hiring", ...), so
// each paid call is an explicit workbook choice, the same way the
// CompanyEnrich actions are.
//
// All providers share one credential, REPLYNODES_API_KEY, which is resolved
// lazily from the workspace or global provider settings and is only ever
// sent as an Authorization: Bearer header. It is never placed in a URL,
// an error string or a log line.
package replynodes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// BaseURL is the ReplyNodes production gateway.
const BaseURL = "https://api.replynodes.com"

// EnvKey is the credential every ReplyNodes provider reads.
const EnvKey = "REPLYNODES_API_KEY"

type fields = providers.Obj

func newFields() *fields { return providers.NewObj() }

func fail(msg string) providers.Output { return providers.Output{Error: msg} }

// caller performs one authenticated GET against the ReplyNodes API and
// returns the "data" member of the response envelope.
type caller func(path string, query [][2]string) (any, error)

// apiError is a ReplyNodes failure that becomes Output.Error.
type apiError struct{ msg string }

func (e *apiError) Error() string { return e.msg }

func newCaller(ctx context.Context, c *http.Client, key string) caller {
	return func(path string, query [][2]string) (any, error) {
		resp, err := providers.Do(ctx, c, providers.Req{
			Method: http.MethodGet,
			URL:    BaseURL + path,
			Query:  query,
			Header: [][2]string{{"Authorization", "Bearer " + key}, {"Accept", "application/json"}},
		}, key)
		if err != nil {
			return nil, err
		}
		if resp.Status != http.StatusOK {
			return nil, &apiError{msg: statusMessage(resp.Status, resp.Body)}
		}
		data, err := providers.ParseJSON(resp.Body)
		if err != nil {
			return nil, &apiError{msg: "ReplyNodes returned invalid JSON"}
		}
		if m, ok := data.(map[string]any); ok {
			if d, ok := m["data"]; ok {
				return d, nil
			}
		}
		return data, nil
	}
}

// statusMessage maps a non-200 answer to a short, key-free message. The
// gateway's own error code is appended when present, because it says which
// limit or check failed (for example insufficient_credits).
func statusMessage(status int, body []byte) string {
	var base string
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		base = "ReplyNodes API key rejected"
	case http.StatusPaymentRequired:
		base = "ReplyNodes credits exhausted"
	case http.StatusNotFound:
		base = "Not found on ReplyNodes"
	case http.StatusTooManyRequests:
		base = "ReplyNodes rate limit reached"
	default:
		base = fmt.Sprintf("ReplyNodes API error: %d", status)
	}
	if v, err := providers.ParseJSON(body); err == nil {
		if code := errorCode(v); code != "" {
			return base + " (" + code + ")"
		}
	}
	return base
}

func errorCode(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if e, ok := m["error"].(map[string]any); ok {
		if s, ok := e["code"].(string); ok && isCode(s) {
			return s
		}
	}
	if s, ok := m["code"].(string); ok && isCode(s) {
		return s
	}
	return ""
}

// isCode accepts only short snake_case identifiers, so nothing the server
// echoes back (such as a credential) can reach the error text.
func isCode(s string) bool {
	if s == "" || len(s) > 48 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

// ── lead helpers ─────────────────────────────────────────────────────────

func lead(in providers.Input, k string) string {
	return providers.PyStrip(providers.LeadStr(in.Lead, k))
}

// leadDomain is the bare domain of the row: website, then domain, then the
// domain of a non-free email address.
func leadDomain(in providers.Input) string {
	for _, k := range []string{"website", "domain", "company_domain"} {
		if d := providers.ExtractDomain(lead(in, k)); d != "" && strings.Contains(d, ".") {
			return d
		}
	}
	if e := lead(in, "email"); strings.Contains(e, "@") {
		d := strings.ToLower(e[strings.LastIndex(e, "@")+1:])
		if !freeMail[d] && strings.Contains(d, ".") {
			return d
		}
	}
	return ""
}

// leadURL is the row's homepage URL, built from its domain when the website
// column holds no scheme.
func leadURL(in providers.Input) string {
	w := lead(in, "website")
	if strings.HasPrefix(w, "https://") || strings.HasPrefix(w, "http://") {
		if u, err := url.Parse(w); err == nil && u.Host != "" {
			return w
		}
	}
	if d := leadDomain(in); d != "" {
		return "https://" + d
	}
	return ""
}

var freeMail = map[string]bool{"gmail.com": true, "googlemail.com": true, "yahoo.com": true, "hotmail.com": true,
	"outlook.com": true, "live.com": true, "icloud.com": true, "me.com": true, "aol.com": true, "proton.me": true,
	"protonmail.com": true, "gmx.com": true, "mail.com": true, "yandex.com": true, "qq.com": true, "163.com": true}

// ── JSON helpers ─────────────────────────────────────────────────────────

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func asList(v any) []any { l, _ := v.([]any); return l }

// at walks nested objects by key.
func at(v any, keys ...string) any {
	for _, k := range keys {
		m := asMap(v)
		if m == nil {
			return nil
		}
		v = m[k]
	}
	return v
}

// str renders a JSON scalar as text ("" for null, objects and lists).
func str(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64, int64, int, bool:
		return providers.Str(t)
	}
	return ""
}

// pick returns the first non-empty scalar among keys of m.
func pick(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := str(m[k]); s != "" {
			return s
		}
	}
	return ""
}

// num returns the first numeric value among keys of m.
func num(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if f, ok := toFloat(m[k]); ok {
			return f, true
		}
	}
	return 0, false
}

// toFloat reads a JSON number, which providers.ParseJSON yields as int64 for
// whole numbers and float64 otherwise.
func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int64:
		return float64(t), true
	case int:
		return float64(t), true
	}
	return 0, false
}

// listKeys are the members the ReplyNodes adapters use for result lists.
var listKeys = []string{"results", "data", "items", "places", "apps", "videos", "channels", "posts", "hits",
	"stories", "products", "shopping_results", "organic_results", "local_results", "brands", "urls", "pages", "jobs"}

// results finds the result list in a response: the value itself when it is a
// list, else the first list-valued member among listKeys (one level deep).
func results(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	m := asMap(v)
	if m == nil {
		return nil
	}
	for _, k := range listKeys {
		if l, ok := m[k].([]any); ok {
			return l
		}
	}
	for _, k := range listKeys {
		if inner := asMap(m[k]); inner != nil {
			for _, k2 := range listKeys {
				if l, ok := inner[k2].([]any); ok {
					return l
				}
			}
		}
	}
	return nil
}

func fmtNum(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%.1f", f)
}
