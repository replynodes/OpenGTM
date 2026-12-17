//go:build integration

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler"
)

func TestCrawlerSetting(t *testing.T) {
	e := newSettingsEnv(t)
	clean := func() {
		_, _ = e.pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key = ANY($1)`,
			[]string{crawler.SettingKey, crawler.KeyEnv})
	}
	clean()
	t.Cleanup(clean)
	_, admin := e.seedAdmin(t, "crawler-admin")
	w := e.wsInteg(t, "crawl") // reading needs a workspace; writing needs a global admin

	get := func(hdr map[string]string) string {
		t.Helper()
		w, _ := e.do("GET", "/api/settings/crawler", "application/json", "", hdr)
		if w.Code != http.StatusOK {
			t.Fatalf("get: %d %s", w.Code, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	if got := get(w.editor); got != `{"crawler":"replynodes","replynodes_key":false,"active":"opengtm"}` {
		t.Fatalf("no key: %s", got)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO app_settings (key, value) VALUES ($1, $2)`,
		crawler.KeyEnv, "rn_test_fake_key_000000"); err != nil {
		t.Fatal(err)
	}
	keyed := get(w.view)
	if keyed != `{"crawler":"replynodes","replynodes_key":true,"active":"replynodes"}` || strings.Contains(keyed, "rn_test") {
		t.Fatalf("keyed: %s", keyed)
	}

	if rec, _ := e.put(t, w.owner, "/api/settings/crawler", `{"crawler":"opengtm"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("workspace owner put: %d", rec.Code)
	}
	for _, body := range []string{`{}`, `{"crawler":"other"}`, `{"crawler":1}`} {
		if rec, _ := e.put(t, admin, "/api/settings/crawler", body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("put %s: %d", body, rec.Code)
		}
	}
	if rec, _ := e.put(t, admin, "/api/settings/crawler", `{"crawler":"opengtm"}`); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	if got := get(w.editor); got != `{"crawler":"opengtm","replynodes_key":true,"active":"opengtm"}` {
		t.Fatalf("switched back: %s", got)
	}
}
