package crawler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/provcall"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/spend"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

// Outcome is what is known about the charge of a call that was sent.
type Outcome int

const (
	// Unknown: the call may have been charged; the hold stays.
	Unknown Outcome = iota
	// Billed at the catalog price.
	Billed
	// NotBilled: the vendor did not charge.
	NotBilled
)

// Ledger admits one priced call. An error means the call must not be sent;
// otherwise the returned func accounts for it.
type Ledger interface {
	Open(ctx context.Context, ws, provider string, exposureMicroUSD int64) (func(Outcome), error)
}

const (
	crawlerColumn = "crawler"
	spendTimeout  = 10 * time.Second
)

func (r *Router) open(ctx context.Context, ws, provider string) (func(Outcome), error) {
	exposure, err := spend.ExposureFromUSD(price(provider))
	if err != nil || exposure <= 0 {
		return nil, refused("price_unknown")
	}
	l := r.Ledger
	if l == nil {
		if r.Pool == nil {
			return nil, refused("ledger_unavailable")
		}
		l = pgLedger{r.Pool}
	}
	return l.Open(ctx, ws, provider, exposure)
}

func refused(reason string) *Error {
	return &Error{Msg: "refused by the spend check (" + reason + ")", Fatal: true}
}

type pgLedger struct{ pool *pgxpool.Pool }

// reservation builds the attempt: in the workbook ledger inside a cell, in the
// workspace ledger otherwise. Each call is its own attempt. The limit is per
// cell (or per scoped row) for crawler calls alone, under a column of its own,
// so it does not use up the allowance of the cell's paid providers.
func reservation(ctx context.Context, ws, provider string, exposure int64, nonce string) (spend.Reservation, *spend.LeaseFence, error) {
	r := spend.Reservation{WorkspaceID: ws, Provider: provider, ExposureMicroUSD: exposure,
		CostBasis: map[string]any{"kind": "catalog_estimate", "provider": provider},
		Operation: map[string]any{"crawler_call": nonce}}
	limit := provcall.DefaultSpendLimitUSD
	var lease *spend.LeaseFence
	if c, ok := ctx.Value(cellKey).(Cell); ok {
		r.WorkbookID, r.RunID, r.RowIdentity, r.ColumnID, lease = c.WorkbookID, c.RunID, c.RowIdentity, short(c.ColumnID+"#"+crawlerColumn), c.Lease
	} else {
		r.WorkbookID, r.RunID, r.RowIdentity, r.ColumnID = spend.WorkspaceLedger, crawlerColumn+":"+nonce, "call", crawlerColumn
		if s, ok := provcall.SpendScopeFrom(ctx); ok {
			if s.Run != "" {
				r.RunID = short(s.Run)
			}
			if s.Row != "" {
				r.RowIdentity = short(s.Row)
			}
			if s.LimitUSD > 0 {
				limit = s.LimitUSD
			}
		}
	}
	cellLimit, err := spend.ExposureFromUSD(limit)
	if err != nil {
		return r, nil, err
	}
	r.CellLimitMicroUSD = cellLimit
	sum := sha256.Sum256([]byte(ws + "\x00" + r.WorkbookID + "\x00" + provider + "\x00" + nonce))
	r.AttemptKey = hex.EncodeToString(sum[:])
	return r, lease, nil
}

// short keeps an identity within the ledger's 255-character bound.
func short(s string) string {
	if len(s) <= 255 {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (l pgLedger) tx(ctx context.Context, ws string, f func(context.Context, pgx.Tx) error) error {
	return tenancy.InWorkspace(ctx, l.pool, ws, func(tx pgx.Tx) error { return f(ctx, tx) })
}

func (l pgLedger) Open(ctx context.Context, ws, provider string, exposure int64) (func(Outcome), error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, refused("unavailable")
	}
	r, lease, err := reservation(ctx, ws, provider, exposure, hex.EncodeToString(b[:]))
	if err != nil {
		return nil, refused("unavailable")
	}
	workspaceScope := r.WorkbookID == spend.WorkspaceLedger
	var adm spend.Admission
	if err := l.tx(ctx, ws, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		if workspaceScope {
			adm, e = spend.ReserveWorkspace(ctx, tx, r)
		} else {
			adm, e = spend.Reserve(ctx, tx, r)
		}
		return e
	}); err != nil {
		return nil, refused("unavailable")
	}
	if !adm.OK {
		return nil, refused(adm.Reason)
	}
	id := spend.Identity{WorkspaceID: ws, WorkbookID: r.WorkbookID, AttemptID: adm.ID, ContractHash: adm.ContractHash, Lease: lease}
	var dispatched bool
	err = l.tx(ctx, ws, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		dispatched, e = spend.Transition(ctx, tx, id, "dispatch")
		return e
	})
	if err != nil || !dispatched {
		l.transition(ctx, id, "release_before_dispatch")
		return nil, refused("attempt_not_dispatchable")
	}
	return func(o Outcome) { l.settle(ctx, id, provider, exposure, o, workspaceScope) }, nil
}

func (l pgLedger) transition(ctx context.Context, id spend.Identity, action string) {
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), spendTimeout)
	defer cancel()
	_ = l.tx(dctx, id.WorkspaceID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := spend.Transition(ctx, tx, id, action)
		return e
	})
}

// settle accounts a dispatched call; anything that cannot be accounted is uncertain.
func (l pgLedger) settle(ctx context.Context, id spend.Identity, provider string, exposure int64, o Outcome, workspaceScope bool) {
	if o == Unknown {
		l.transition(ctx, id, "mark_uncertain")
		return
	}
	resp := spend.ProviderResponse{"provider": provider, "success": o == Billed}
	if o == NotBilled {
		resp["billing_evidence"] = map[string]any{"charged_microusd": int64(0), "reference": "replynodes_non_200"}
	}
	env, err := spend.AccountingEnvelope(provider, resp, exposure)
	if err != nil {
		l.transition(ctx, id, "mark_uncertain")
		return
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), spendTimeout)
	defer cancel()
	var sr spend.SettleResult
	err = l.tx(dctx, id.WorkspaceID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		if workspaceScope {
			sr, e = spend.SettleWorkspace(ctx, tx, id, env.ChargedMicroUSD, env.AccountingBasis, env.Result)
		} else {
			sr, e = spend.Settle(ctx, tx, id, env.ChargedMicroUSD, env.AccountingBasis, env.Result)
		}
		return e
	})
	if err != nil || !sr.OK {
		l.transition(ctx, id, "mark_uncertain")
	}
}
