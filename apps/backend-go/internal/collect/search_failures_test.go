package collect

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/crawler/crawlertest"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/llm"
)

type cannedLLM map[string]any

func (c cannedLLM) ExtractJSON(context.Context, string, string, int) (map[string]any, error) {
	return c, nil
}
func (cannedLLM) Usage() llm.TokenUsage { return llm.TokenUsage{} }

// A small model can answer with the prompt's own example; those are not queries.
func TestExpandQueryRejectsTheEchoedExample(t *testing.T) {
	const q = "AI agent startups"
	for name, c := range map[string]struct {
		queries []any
		want    []string
	}{
		"echo":         {[]any{"query1", "query2", "query3", "query4"}, ExpandQuery(q)},
		"spaced echo":  {[]any{"Query 1", "query 2"}, ExpandQuery(q)},
		"partial echo": {[]any{"ai agent company", "query2"}, ExpandQuery(q)},
		"real":         {[]any{"query1 analytics company", "sql query 2 agency"}, []string{"query1 analytics company", "sql query 2 agency"}},
	} {
		if got := AIExpandQuery(context.Background(), cannedLLM{"queries": c.queries}, q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The caller here tracks nothing, like a workbook source column: a run whose searches all failed
// must end with the error, and one whose searches worked must still end as done.
func TestRunWithOnlyFailedSearchesFails(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		want   string
	}{
		"upstream down": {502, "could not be fetched (502)"},
		"no credits":    {402, "credits exhausted"},
		"nothing found": {200, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake := crawlertest.Install(t)
			fake.Fail(c.status)
			h := newHarness(t, nil, false, fakeSources{enabled: setOf("directories", "linkedin")}, nil)
			h.runner.Web = LiveWeb{W: &leadweb.Web{Search: &leadweb.Searcher{}}, WS: "ws1"}
			ledger := newFakeLedger(0)
			err := h.runner.Process(context.Background(), Job{ID: "job1", Query: "AI agent startups", WorkspaceID: "ws1",
				Ledger: ledger, Store: &fakeStore{}})
			if len(fake.Calls()) == 0 {
				t.Fatal("no search was sent")
			}
			if c.want == "" {
				if err != nil || ledger.job["status"] != "done" {
					t.Fatalf("err %v, job %v", err, ledger.job)
				}
				return
			}
			// The ledger keeps a failed run with attempts left pending, with its error.
			msg, _ := ledger.job["error"].(string)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(msg, c.want) || ledger.job["status"] == "done" {
				t.Fatalf("err %v, job %v", err, ledger.job)
			}
		})
	}
}
