// Operator channel provider (docs/OP-CHANNEL-SPEC.md §5): the
// holder's read-only surface, implemented ONCE and reached two ways —
// the CLI dials the op socket (operator.Serve), the panel calls these
// methods in-process. Nothing here writes: every method reads the
// store/index under the daemon lock and maps engine types onto the
// wire shapes.
//
// Locking: the daemon's mu serializes operator reads against the
// write ports (which hold it for their whole call) so a read can
// never observe a half-applied tick or a swapped index. Lock order is
// rpc server mutex → daemon mu, never the reverse.
package daemon

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"engram/internal/maintenance"
	"engram/internal/operator"
	"engram/internal/processing"
	"engram/internal/query"
	"engram/internal/rpc"
	"engram/internal/truth"
)

// opProvider adapts the daemon to operator.Provider.
type opProvider struct{ d *Daemon }

// Explain runs the recall funnel for one query. The threshold/beta/
// trust weights are the daemon's own (same source the gRPC recall
// uses), never caller-supplied — an operator explains with the
// server's arithmetic, not a different one.
func (p *opProvider) Explain(_ context.Context, req operator.ExplainReq) (operator.ExplainResp, error) {
	if strings.TrimSpace(req.CallerTier) == "" {
		return operator.ExplainResp{}, operator.E(operator.CodeInvalidParam, "caller_tier is required")
	}
	caller := rpc.AclTier(req.CallerTier)
	if processing.Rank(caller) < 0 {
		return operator.ExplainResp{}, operator.E(operator.CodeInvalidParam, "unknown caller tier %q", req.CallerTier)
	}
	if req.Budget <= 0 {
		return operator.ExplainResp{}, operator.E(operator.CodeInvalidParam, "budget must be positive")
	}
	subject := req.Subject
	if subject == "" && len(req.Terms) > 0 {
		// The v1 recall wire joins terms into the subject lane
		// (rpc.RecallSpec); explain follows the same rule so the two
		// surfaces explain the same query.
		subject = strings.Join(req.Terms, " ")
	}
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.cfg
	res, f, err := query.RecallExplain(d.idx, d.store, query.Spec{
		Subject:   subject,
		Predicate: req.Predicate,
		Object:    req.Object,
		Caller:    caller,
		Budget:    req.Budget,
		Threshold: d.srv.Threshold(),
		Beta:      cfg.Beta,
		TrustLow:  cfg.TrustLow,
		TrustUser: cfg.TrustUser,
		TrustSys:  cfg.TrustSystem,
		Now:       time.Now().UnixNano(),
	})
	if err != nil {
		return operator.ExplainResp{}, err
	}
	if !f.SumOK {
		// Belt and braces: the engine already errors on a funnel that
		// does not sum; the channel must never publish one either.
		return operator.ExplainResp{}, operator.E(operator.CodeInternal, "funnel sum mismatch")
	}
	out := operator.ExplainResp{
		Funnel:      funnelOf(f),
		Reasons:     make([]operator.Reason, 0, len(f.Reasons)),
		Records:     make([]operator.RecordView, 0, len(res.Records)),
		Scores:      res.Scores,
		Confidences: res.Confidences,
	}
	for _, r := range f.Reasons {
		out.Reasons = append(out.Reasons, operator.Reason{
			ID: r.ID, Code: r.Code, Raw: r.Raw,
			Score: r.Score, Hits: r.Hits, LostTo: r.LostTo,
		})
	}
	for _, r := range res.Records {
		out.Records = append(out.Records, viewOf(r))
	}
	return out, nil
}

// Status reports per-status counts, footprint, tick state and holder
// identity. Counts come from the store (the log is the record of
// every version), not the serving index, so tombstoned rows are
// counted at all.
func (p *opProvider) Status(_ context.Context, _ operator.StatusReq) (operator.StatusResp, error) {
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	staged, err := d.store.ListStaged()
	if err != nil {
		return operator.StatusResp{}, err
	}
	counts := map[string]int{
		"active": 0, "scheduled": 0, "tombstoned": 0,
		"quarantined": len(staged), "disputed": 0,
	}
	ids := make(map[string]bool)
	if err := d.store.Scan(0, func(ev truth.Event) error {
		if ev.Kind == truth.EventRecord {
			ids[ev.Record.ID] = true
		}
		return nil
	}); err != nil {
		return operator.StatusResp{}, err
	}
	for id := range ids {
		if staged[id] {
			// Quarantined is its own bucket: a staged record is not
			// "active" to an operator, it is withheld.
			continue
		}
		rec, err := d.store.Get(id)
		if err != nil {
			continue
		}
		if rec.Txn.To != rpc.OpenEnd {
			// A closed version is history, not a current row: counts
			// are per LIVE record, so a superseded version never
			// inflates its successor's bucket.
			continue
		}
		switch rec.Status {
		case rpc.StatusActive:
			counts["active"]++
		case rpc.StatusScheduled:
			counts["scheduled"]++
		case rpc.StatusBoth:
			counts["disputed"]++
		case rpc.StatusTombstoned:
			counts["tombstoned"]++
		}
	}
	reserved, err := dirBytes(d.cfg.DataDir)
	if err != nil {
		return operator.StatusResp{}, err
	}
	last, err := d.store.LastTick()
	if err != nil {
		return operator.StatusResp{}, err
	}
	age := int64(-1)
	if last >= 0 {
		if rs, err := d.store.LastReceipts(1); err == nil && len(rs) == 1 && rs[0].Tick == last {
			age = time.Now().UnixMilli() - rs[0].AtUnixMS
			if age < 0 {
				age = 0
			}
		}
	}
	return operator.StatusResp{
		Counts: counts,
		Bytes:  operator.Bytes{Used: d.store.LogicalSize(), Reserved: reserved},
		Tick:   operator.TickInfo{Last: last, AgeMS: age},
		Holder: operator.HolderInfo{PID: os.Getpid(), Socket: d.cfg.UDSPath},
	}, nil
}

// Receipts returns the newest txn-close receipts.
func (p *opProvider) Receipts(_ context.Context, req operator.ReceiptsReq) (operator.ReceiptsResp, error) {
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	rs, err := d.store.LastReceipts(req.Limit)
	if err != nil {
		return operator.ReceiptsResp{}, err
	}
	out := operator.ReceiptsResp{Receipts: make([]operator.Receipt, 0, len(rs))}
	for _, r := range rs {
		out.Receipts = append(out.Receipts, operator.Receipt{
			Tick: r.Tick, AtUnixMS: r.AtUnixMS,
			Closed: r.Closed, Synthesized: r.Synthesized, Counts: r.Counts,
		})
	}
	return out, nil
}

// History is the all-tier bi-temporal read (SPEC §3.4): the operator
// lane is not caller-bound, unlike the v1 as_of wire.
func (p *opProvider) History(_ context.Context, req operator.HistoryReq) (operator.HistoryResp, error) {
	axis, err := axisOf(req.Axis)
	if err != nil {
		return operator.HistoryResp{}, err
	}
	if strings.TrimSpace(req.Subject) == "" || strings.TrimSpace(req.Predicate) == "" {
		return operator.HistoryResp{}, operator.E(operator.CodeInvalidParam, "subject and predicate are required")
	}
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	recs, err := query.AsOfAll(d.store, req.Subject, req.Predicate, req.T, axis)
	if err != nil {
		return operator.HistoryResp{}, err
	}
	out := operator.HistoryResp{Records: make([]operator.RecordView, 0, len(recs))}
	for _, r := range recs {
		out.Records = append(out.Records, viewOf(r))
	}
	return out, nil
}

// TickDryRun reports what the next tick would collect. Zero writes —
// maintenance.Preview shares the real sweep's classification.
func (p *opProvider) TickDryRun(_ context.Context, _ operator.TickDryRunReq) (operator.TickDryRunResp, error) {
	d := p.d
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, err := maintenance.Preview(d.store, d.idx, time.Now().UnixNano())
	if err != nil {
		return operator.TickDryRunResp{}, err
	}
	return operator.TickDryRunResp{
		ExpiredIDs:       prev.ExpiredIDs,
		ActivatedIDs:     prev.ActivatedIDs,
		RetiredIDs:       prev.RetiredIDs,
		Calibrated:       prev.Calibrated,
		AbstainThreshold: prev.AbstainThreshold,
		EvictThreshold:   prev.EvictThreshold,
	}, nil
}

// funnelOf maps the engine funnel onto the wire shape.
func funnelOf(f query.Funnel) operator.Funnel {
	elig := make(map[string]int, len(f.Eligibility))
	for k, v := range f.Eligibility {
		elig[k] = v
	}
	sel := make(map[string]int, len(f.Selection))
	for k, v := range f.Selection {
		sel[k] = v
	}
	tiers := make(map[string]int, len(f.CandidatesByTier))
	for k, v := range f.CandidatesByTier {
		tiers[k] = v
	}
	return operator.Funnel{
		Candidates: f.Candidates,
		ACL: operator.ACLSplit{
			CandidatesByTier: tiers,
			RejectedTier:     f.Eligibility[query.ReasonTier],
		},
		Eligibility:      elig,
		EligibilityTotal: f.EligibilityTotal,
		Eligible:         f.Eligible,
		Selection:        sel,
		SelectionTotal:   f.SelectionTotal,
		Returned:         f.Returned,
		Abstained:        f.Abstained,
		SumOK:            f.SumOK,
	}
}

// viewOf maps a stored record onto the wire's record shape.
func viewOf(r rpc.Record) operator.RecordView {
	return operator.RecordView{
		ID:             r.ID,
		Subject:        r.Subject,
		Predicate:      r.Predicate,
		Object:         r.Object,
		ACL:            string(r.ACL),
		Status:         string(r.Status),
		Type:           string(r.Type),
		BaseConfidence: r.BaseConfidence,
		ValidFrom:      r.ValidTime.From,
		ValidTo:        r.ValidTime.To,
		TxnFrom:        r.Txn.From,
		TxnTo:          r.Txn.To,
		Source:         r.Provenance.Source,
		Session:        r.Provenance.Session,
		Payload:        r.Payload,
	}
}

// axisOf validates the history axis (SPEC §3.4).
func axisOf(s string) (rpc.Axis, error) {
	switch rpc.Axis(s) {
	case rpc.AxisValid, rpc.AxisTransaction:
		return rpc.Axis(s), nil
	}
	return "", operator.E(operator.CodeInvalidParam, "axis must be %q or %q", rpc.AxisValid, rpc.AxisTransaction)
}

// dirBytes is the data dir's on-disk footprint: what the filesystem
// has actually allocated (badger preallocates, so this is the
// RESERVED half of the footprint report).
func dirBytes(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// OperatorServer is a running operator listener.
type OperatorServer struct {
	l    net.Listener
	path string
	done chan struct{}
}

// ServeOperator binds the operator socket and serves the read-only
// provider. The caller owns Stop.
func (d *Daemon) ServeOperator(path string) (*OperatorServer, error) {
	l, err := operator.Listen(path)
	if err != nil {
		return nil, err
	}
	s := &OperatorServer{l: l, path: path, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		if err := operator.Serve(l, &opProvider{d: d}); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("engram: operator channel stopped: %v", err)
		}
	}()
	return s, nil
}

// Stop closes the listener, unlinks the socket and waits for the
// accept loop to return.
func (s *OperatorServer) Stop() {
	_ = s.l.Close()
	<-s.done
	_ = os.Remove(s.path)
}
