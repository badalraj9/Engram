package cli

import (
	"context"
	"fmt"
	"os"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	goClient "engram/client/go"
	"engram/internal/config"
	"engram/internal/operator"
)

// unreachableError names the channel and the exact path, so exit 3 is
// actionable: start the holder, or fix the config that points at the
// wrong socket.
type unreachableError struct {
	channel string
	path    string
	err     error
}

func (e *unreachableError) Error() string {
	return fmt.Sprintf("%s unavailable at %s: %v", e.channel, e.path, e.err)
}

func (e *unreachableError) Unwrap() error { return e.err }

// config loads the invocation's config once.
func (a *App) config() (config.Config, error) {
	if a.cfgLoaded {
		return a.cfg, a.cfgErr
	}
	path, err := config.Discover(a.ConfigPath)
	if err == nil {
		a.cfg, err = config.Load(path)
	}
	if err == nil && path != "" {
		info, statErr := os.Stat(a.cfg.DataDir)
		if statErr != nil || !info.IsDir() {
			err = fmt.Errorf("configured memory directory unavailable at %s; restore it or run engram setup to choose a location (history is not recreated automatically)", a.cfg.DataDir)
		}
	}
	a.cfgErr = err
	a.cfgLoaded = true
	return a.cfg, a.cfgErr
}

// callContext is the deadline every call runs under.
func (a *App) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, a.Timeout)
}

// dialMemory connects to the memory socket used by the recall/resolve/
// tick ops. The socket file is checked first: an absent socket is exit
// 3 naming the path, never a gRPC deadline that hides which service is
// missing.
func (a *App) dialMemory(ctx context.Context) (*goClient.Client, context.Context, context.CancelFunc, error) {
	cfg, err := a.config()
	if err != nil {
		return nil, nil, nil, err
	}
	cctx, cancel := a.callContext(ctx)
	if _, err := os.Stat(cfg.UDSPath); err != nil {
		cancel()
		return nil, nil, nil, &unreachableError{channel: "memory socket", path: cfg.UDSPath, err: err}
	}
	c, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		cancel()
		return nil, nil, nil, &unreachableError{channel: "memory socket", path: cfg.UDSPath, err: err}
	}
	return c, cctx, cancel, nil
}

// dialOperator connects to the read-only operator channel. A missing
// socket is exit 3 with the path; the operator channel is auxiliary,
// so callers that do not need it never dial it.
func (a *App) dialOperator(ctx context.Context) (*operator.Client, context.Context, context.CancelFunc, error) {
	cfg, err := a.config()
	if err != nil {
		return nil, nil, nil, err
	}
	cctx, cancel := a.callContext(ctx)
	r, err := operator.Dial(cfg.OpUDSPath)
	if err != nil {
		cancel()
		return nil, nil, nil, &unreachableError{channel: "operator channel", path: cfg.OpUDSPath, err: err}
	}
	return r, cctx, cancel, nil
}

// memoryFailure maps a gRPC transport failure to exit 3 while leaving
// coded engine errors alone: a rejection is exit 1, a missing holder
// is exit 3.
func (a *App) memoryFailure(err error) error {
	if err == nil {
		return nil
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		sock := ""
		if cfg, cfgErr := a.config(); cfgErr == nil {
			sock = cfg.UDSPath
		}
		return &unreachableError{channel: "memory socket", path: sock, err: err}
	}
	return err
}
