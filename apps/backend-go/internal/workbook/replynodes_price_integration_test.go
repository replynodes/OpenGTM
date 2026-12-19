//go:build integration

package workbook_test

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providerrun"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/runplan"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wbcrud"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/workbook"
)

func rnColumn(provider string) string {
	return `[{"id":"rn","type":"waterfall","name":"replynodes_test","target_field":"description","waterfall":["` + provider + `"]}]`
}

// A ReplyNodes provider must pass the price check and call the API once:
// through the single-cell run (the "run cell" button, no run plan) and through a
// queued run whose costs come from the run planner. A metered provider
// (replynodes_company, 1 credit) reserves and settles its cost like any paid
// provider. replynodes_brand is not metered in production (priced at a known
// 0), so it must run and book nothing against the workbook budget.
func TestReplyNodesCellRunsThroughPriceCheck(t *testing.T) {
	for _, tc := range []struct {
		provider  string
		wantSpent float64
		wantSpend string // spend attempts, comma-joined by status
	}{
		{"replynodes_company", 0.002, "settled"},
		{"replynodes_brand", 0, ""},
	} {
		for _, mode := range []string{"cell", "queued"} {
			t.Run(tc.provider+"/"+mode, func(t *testing.T) { testReplyNodesRun(t, tc.provider, mode, tc.wantSpent, tc.wantSpend) })
		}
	}
}

func testReplyNodesRun(t *testing.T, provider, mode string, wantSpent float64, wantSpend string) {
	{
		{
			e := setup(t, wsA)
			wb := "wb-rn-" + strings.ReplaceAll(provider, "_", "-") + "-" + mode
			ids := e.seed(wsA, wb, rnColumn(provider), 1, 10)
			vendor := newVendorTLS(t, func(string, map[string]any) string {
				// One body that both the brand route (a single record) and the company
				// search route (a result list) can read; seed rows use acme0.example.com.
				return `{"data":{"description":"Makes anvils","name":"Acme","results":[{"domain":"acme0.example.com","name":"Acme","description":"Makes anvils"}]}}`
			})
			deps := e.deps(newSim(t, nil), nil)
			deps.Runner = providerrun.New(providerrun.Deps{Pool: e.pool, HTTP: vendor.client(),
				Secrets: keySecrets{ws: wsA, keys: map[string]string{"REPLYNODES_API_KEY": "rn_test_0000000000000000"}}})

			if mode == "cell" {
				res, err := workbook.EnrichCell(e.ctx, deps, workbook.CellRequest{WorkspaceID: wsA, WorkbookID: wb, RowID: int64(ids[0]), ColumnID: "rn"})
				if err != nil || !res.Success || res.Value != "Makes anvils" {
					t.Fatalf("%+v err=%v error=%q", res, err, e.str(wsA, `SELECT string_agg(coalesce(error,''), ',') FROM workbook_enrichments`))
				}
			} else {
				goBlock, err := runplan.GoBlockForColumns([]wbcrud.Column{wbcrud.MakeColumn("id", "rn", "type", "waterfall", "name", "replynodes_test",
					"target_field", "description", "waterfall", []any{provider})}, nil, nil, 4, runplan.Config{})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(goBlock), provider) {
					t.Fatalf("go block %s", goBlock)
				}
				payload := `{"workspace_id":"` + wsA + `","workbook_id":"` + wb + `","retry_passes":0,"concurrency":1,"go":` + string(goBlock) + `}`
				res, err := workbook.Run(e.ctx, deps, e.claim(wsA, []byte(payload)))
				if err != nil || res.Completed != 1 || res.Errors != 0 {
					t.Fatalf("%+v err=%v", res, err)
				}
			}

			if n := vendor.count("api.replynodes.com"); n != 1 {
				t.Fatalf("ReplyNodes calls = %d, want 1", n)
			}
			if st := e.str(wsA, `SELECT coalesce(string_agg(status, ','), '') FROM workbook_spend_attempts`); st != wantSpend {
				t.Fatalf("spend attempts %q, want %q", st, wantSpend)
			}
			if got := e.spentUSD(wsA, wb); got != wantSpent {
				t.Fatalf("spent $%v, want $%v", got, wantSpent)
			}
		}
	}
}
