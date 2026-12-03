// Package operator serves the operator channel: a read-only,
// JSON-over-UDS surface beside the holder's gRPC socket
// (docs/OP-CHANNEL-SPEC.md §1-§3).
//
// It carries exactly five reads — explain, status, receipts, history
// (all-tier), tick_dry_run — and no write verb by construction: the
// dispatch table in serve.go holds those five names and nothing else.
// tick and resolve keep their existing paths (gRPC / the resolve MCP
// verb); the frozen wire is untouched.
//
// One reader, two transports (owner ruling): the CLI dials this
// channel through Client; the panel calls the same Provider
// in-process and never self-dials.
package operator

import (
	"encoding/json"
	"fmt"
)

const (
	// Version is the channel version carried on every request and
	// response. A peer that sees anything else fails closed — a
	// future wire shape must never be read as today's.
	Version = "v1"

	// MaxLine bounds one request line. Overlong input is a client
	// bug, answered once with invalid_request and then closed —
	// never buffered without bound.
	MaxLine = 1 << 20

	// Method names (SPEC §3). Read-only by construction: this list
	// is the entire dispatch surface.
	MethodExplain    = "explain"
	MethodStatus     = "status"
	MethodReceipts   = "receipts"
	MethodHistory    = "history"
	MethodTickDryRun = "tick_dry_run"
)

// Stable wire error codes (SPEC §2). Failures are loud: a partial or
// invented result is never returned.
const (
	CodeInvalidRequest = "invalid_request"
	CodeUnknownMethod  = "unknown_method"
	CodeInvalidParam   = "invalid_param"
	CodeNotFound       = "not_found"
	CodeInternal       = "internal"
)

// CodedError carries a stable code across the transport. Providers
// return these; Serve reports Code, never a Go error string.
type CodedError struct {
	Code    string
	Message string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.Message }

// E builds a coded error for provider-side validation.
func E(code, format string, args ...any) error {
	return &CodedError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf maps any error to a wire code. Unknown errors are internal:
// a Go error string never becomes a client-visible code.
func CodeOf(err error) string {
	if ce, ok := err.(*CodedError); ok && ce.Code != "" {
		return ce.Code
	}
	return CodeInternal
}

// Request is one line of the channel (SPEC §2).
type Request struct {
	Op     string          `json:"op"`
	ID     string          `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is one line back. ID echoes the request verbatim so the
// client can correlate; a failure carries Error and never Result.
// Result is carried as raw JSON: the server encodes it exactly once,
// so int64 fields (txn_to is OpenEnd = MaxInt64) never round-trip
// through float64 and lose the low bits.
type Response struct {
	Op     string          `json:"op"`
	ID     string          `json:"id,omitempty"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ErrorBody      `json:"error,omitempty"`
}

// ErrorBody is the stable error shape.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ExplainReq is one recall query from the operator's point of view.
type ExplainReq struct {
	Subject    string   `json:"subject,omitempty"`
	Predicate  string   `json:"predicate,omitempty"`
	Object     string   `json:"object,omitempty"`
	Terms      []string `json:"terms,omitempty"`
	CallerTier string   `json:"caller_tier"`
	Budget     int      `json:"budget,omitempty"`
}

// Reason is one rejected candidate (SPEC §4). Score/Hits are
// populated for below-threshold and the selection drops (the §3.1
// amendment: a funnel that cannot show the number cannot explain
// "0.4233 < 0.5"); LostTo names the winner for shadowed/outranked.
type Reason struct {
	ID     string  `json:"id"`
	Code   string  `json:"code"`
	Raw    string  `json:"raw,omitempty"`
	Score  float64 `json:"score,omitempty"`
	Hits   int     `json:"hits,omitempty"`
	LostTo string  `json:"lost_to,omitempty"`
}

// ACLSplit is the explicit tier breakdown of the candidate pool, so
// the funnel's denominator is never a mystery (SPEC §4.2).
type ACLSplit struct {
	CandidatesByTier map[string]int `json:"candidates_by_tier"`
	RejectedTier     int            `json:"rejected_tier"`
}

// Funnel is the two-claim shape (SPEC §4.5): eligibility rejections
// and selection drops are separate rows, and
// eligibility_total + selection_total + returned == candidates.
type Funnel struct {
	Candidates       int            `json:"candidates"`
	ACL              ACLSplit       `json:"acl"`
	Eligibility      map[string]int `json:"eligibility"`
	EligibilityTotal int            `json:"eligibility_total"`
	Eligible         int            `json:"eligible"`
	Selection        map[string]int `json:"selection"`
	SelectionTotal   int            `json:"selection_total"`
	Returned         int            `json:"returned"`
	Abstained        bool           `json:"abstained"`
	SumOK            bool           `json:"sum_ok"`
}

// RecordView is one record as the channel publishes it: the fields a
// CLI or panel renders, no internal-only state.
type RecordView struct {
	ID             string            `json:"id"`
	Subject        string            `json:"subject"`
	Predicate      string            `json:"predicate"`
	Object         string            `json:"object"`
	ACL            string            `json:"acl"`
	Status         string            `json:"status"`
	Type           string            `json:"type"`
	BaseConfidence float64           `json:"base_confidence"`
	ValidFrom      int64             `json:"valid_from"`
	ValidTo        int64             `json:"valid_to"`
	TxnFrom        int64             `json:"txn_from"`
	TxnTo          int64             `json:"txn_to"`
	Source         string            `json:"source"`
	Session        string            `json:"session"`
	Payload        map[string]string `json:"payload,omitempty"`
}

// ExplainResp carries the funnel, one reason per rejected candidate,
// and the same records recall would return.
type ExplainResp struct {
	Funnel      Funnel       `json:"funnel"`
	Reasons     []Reason     `json:"reasons"`
	Records     []RecordView `json:"records"`
	Scores      []float64    `json:"scores,omitempty"`
	Confidences []float64    `json:"confidences,omitempty"`
}

// StatusReq has no parameters.
type StatusReq struct{}

// Bytes separates what the store uses from what the filesystem
// reserves: badger preallocates, so an empty store is not "162MB
// of facts" (SPEC §3.2).
type Bytes struct {
	Used     int64 `json:"used"`
	Reserved int64 `json:"reserved"`
}

// TickInfo is the tick high-water mark and its age.
type TickInfo struct {
	Last  int64 `json:"last"`
	AgeMS int64 `json:"age_ms"`
}

// HolderInfo identifies the serving process, its gRPC socket, and its
// build (SPEC §3.2 amendment 2026-11-26): Version/Commit/Date are
// field-for-field internal/version.Info, populated by the daemon from
// version.Get() so a client can tell it is talking to yesterday's
// binary after an upgrade. Additive - clients that predate the fields
// ignore them, and an older holder sends them empty.
type HolderInfo struct {
	PID     int    `json:"pid"`
	Socket  string `json:"socket"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// StatusResp is per-status counts plus footprint and tick state.
type StatusResp struct {
	Counts map[string]int `json:"counts"`
	Bytes  Bytes          `json:"bytes"`
	Tick   TickInfo       `json:"tick"`
	Holder HolderInfo     `json:"holder"`
}

// ReceiptsReq selects how many txn-close receipts to return.
type ReceiptsReq struct {
	Limit int `json:"limit,omitempty"`
}

// Receipt is one tick's txn-close record: what it closed, what it
// synthesized, when it ran (SPEC §6).
type Receipt struct {
	Tick        int64          `json:"tick"`
	AtUnixMS    int64          `json:"at_unix_ms"`
	Closed      []string       `json:"closed"`
	Synthesized []string       `json:"synthesized"`
	Counts      map[string]int `json:"counts"`
}

// ReceiptsResp is newest-first.
type ReceiptsResp struct {
	Receipts []Receipt `json:"receipts"`
}

// HistoryReq is one bi-temporal point query across all tiers.
type HistoryReq struct {
	Subject   string `json:"subject"`
	Predicate string `json:"predicate"`
	Axis      string `json:"axis"`
	T         int64  `json:"t"`
}

// HistoryResp is the same record shape as_of returns, unfiltered by
// caller tier (the operator lane is not tier-bound).
type HistoryResp struct {
	Records []RecordView `json:"records"`
}

// TickDryRunReq has no parameters.
type TickDryRunReq struct{}

// TickDryRunResp is maintenance.Preview's read-only projection.
type TickDryRunResp struct {
	ExpiredIDs       []string `json:"expired_ids"`
	ActivatedIDs     []string `json:"activated_ids"`
	RetiredIDs       []string `json:"retired_ids"`
	Calibrated       bool     `json:"calibrated"`
	AbstainThreshold float64  `json:"abstain_threshold"`
	EvictThreshold   float64  `json:"evict_threshold"`
}
