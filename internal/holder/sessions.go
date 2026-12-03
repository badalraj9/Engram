package holder

import (
	"context"
	"sync/atomic"

	"google.golang.org/grpc/stats"
)

// sessionCounter counts live gRPC transport connections. Each MCP
// session holds exactly one connection to the memory socket for its
// lifetime, so the count is the session count. ConnBegin/ConnEnd may
// fire from different goroutines; the counter is atomic.
type sessionCounter struct{ n atomic.Int64 }

func (c *sessionCounter) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	return ctx
}

func (c *sessionCounter) HandleRPC(context.Context, stats.RPCStats) {}

func (c *sessionCounter) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}

func (c *sessionCounter) HandleConn(_ context.Context, s stats.ConnStats) {
	switch s.(type) {
	case *stats.ConnBegin:
		c.n.Add(1)
	case *stats.ConnEnd:
		c.n.Add(-1)
	}
}

// live is the number of open sessions, including the holder's own
// stdio client until the holder closes it.
func (c *sessionCounter) live() int64 { return c.n.Load() }
