package operator

import "context"

// Reader is the operator read surface (SPEC §5). Client implements
// it over the socket; Provider is the same shape served in-process.
// There is no write method here, and adding one is a spec change,
// not an implementation detail.
type Reader interface {
	Explain(ctx context.Context, req ExplainReq) (ExplainResp, error)
	Status(ctx context.Context, req StatusReq) (StatusResp, error)
	Receipts(ctx context.Context, req ReceiptsReq) (ReceiptsResp, error)
	History(ctx context.Context, req HistoryReq) (HistoryResp, error)
	TickDryRun(ctx context.Context, req TickDryRunReq) (TickDryRunResp, error)
}

// Provider is the daemon side of the same contract. The panel calls
// these methods directly (in-process); Serve exposes them over the
// socket for the CLI.
type Provider interface {
	Reader
}
