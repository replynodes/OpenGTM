//go:build integration

package crawler

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
)

// The real ledger: every ReplyNodes call is reserved before it is sent, settled
// from its answer, and refused when the workbook budget cannot cover it.
func TestCrawlerCallsGoThroughTheSpendLedger(t *testing.T) {
	const ws, wb = "ws-crawler", "wb-crawler"
	pool := testpg.NewAppPool(t, 4)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if err := tenancy.InWorkspace(ctx, pool, ws, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, q, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	str := func(q string) (v string) {
		t.Helper()
		if err := tenancy.InWorkspace(ctx, pool, ws, func(tx pgx.Tx) error { return tx.QueryRow(ctx, q).Scan(&v) }); err != nil {
			t.Fatal(err)
		}
		return v
	}
	clean := func() {
		exec(`DELETE FROM workbook_spend_attempts`)
		exec(`DELETE FROM workbooks WHERE id=$1`, wb)
	}
	clean()
	t.Cleanup(clean)
	exec(`INSERT INTO workbooks (id, name, workspace_id, budget_max_usd, budget_spent_usd) VALUES ($1, 'wb', $2, 0.02, 0)`, wb, ws)

	g, _ := install(t, keyed())
	r := installed.Load()
	r.Ledger, r.Pool = nil, pool

	const attempts = `SELECT coalesce(string_agg(status, ',' ORDER BY status), '') FROM workbook_spend_attempts`
	const spentUSD = `SELECT round(budget_spent_usd::numeric, 6)::text FROM workbooks WHERE id='wb-crawler'`
	wsCtx := WithWorkspace(ctx, ws)
	s, err := Active(wsCtx)
	if err != nil || s == nil {
		t.Fatal(err)
	}

	// Outside a workbook: the workspace ledger.
	g.body = `{"data":{"markdown":"x"}}`
	if _, err := s.Page(wsCtx, "https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	if got := str(attempts); got != "settled" {
		t.Fatalf("workspace call: %q", got)
	}

	// Inside a workbook cell: the workbook pays.
	cell := WithCell(wsCtx, Cell{WorkbookID: wb, RunID: "job:1", RowIdentity: "row:1", ColumnID: "c1"})
	if _, err := s.Page(cell, "https://example.com/b"); err != nil {
		t.Fatal(err)
	}
	if got := str(spentUSD); got != "0.006000" {
		t.Fatalf("billed cell call: spent %s", got)
	}

	// A refused page is not charged; an answer of unknown billing keeps its hold.
	g.status, g.body = 502, `{"code":"upstream_blocked"}`
	if _, err := s.Page(cell, "https://example.com/c"); err == nil {
		t.Fatal("want an error")
	}
	if got := str(spentUSD); got != "0.006000" {
		t.Fatalf("unbilled call: spent %s", got)
	}
	g.body = `bad gateway`
	if _, err := s.Page(cell, "https://example.com/d"); err == nil {
		t.Fatal("want an error")
	}
	if got := str(attempts); !strings.Contains(got, "uncertain") {
		t.Fatalf("unknown call: %q", got)
	}

	// The budget cannot cover a search ($0.02): refused, nothing sent.
	sent := g.count()
	g.status, g.body = 200, `{"data":{"data":[]}}`
	_, err = s.Search(cell, "acme", 5)
	if err == nil || !strings.Contains(err.Error(), "refused by the spend check") || g.count() != sent {
		t.Fatalf("over budget: %v, sent %d->%d", err, sent, g.count())
	}
	t.Log(err)
}
