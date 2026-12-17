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

const brandCol = `[{"id":"rn","type":"waterfall","name":"replynodes_test","target_field":"description","waterfall":["replynodes_brand"]}]`

// A ReplyNodes provider must pass the price check, call the API once and record
// its cost: through the single-cell run (the "run cell" button, no run plan) and
// through a queued run whose costs come from the run planner.
func TestReplyNodesCellRunsThroughPriceCheck(t *testing.T) {
	for _, mode := range []string{"cell", "queued"} {
		t.Run(mode, func(t *testing.T) {
			e := setup(t, wsA)
			wb := "wb-rn-" + mode
			ids := e.seed(wsA, wb, brandCol, 1, 10)
			vendor := newVendorTLS(t, func(string, map[string]any) string {
				return `{"data":{"description":"Makes anvils","name":"Acme"}}`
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
					"target_field", "description", "waterfall", []any{"replynodes_brand"})}, nil, nil, 4, runplan.Config{})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(goBlock), "replynodes_brand") {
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
			// 5 credits at $0.002 each, reserved and settled like any paid provider.
			if st := e.str(wsA, `SELECT string_agg(status, ',') FROM workbook_spend_attempts`); st != "settled" {
				t.Fatalf("spend attempts %q, want settled", st)
			}
			if got := e.spentUSD(wsA, wb); got != 0.01 {
				t.Fatalf("spent $%v, want $0.01", got)
			}
		})
	}
}
