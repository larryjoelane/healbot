package pipeline

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/larryjoelane/healbot/internal/audit"
	"github.com/larryjoelane/healbot/internal/model"
	"github.com/larryjoelane/healbot/internal/platform"
)

// Poller feeds Log Analytics query results into the pipeline on an interval.
type Poller struct {
	Every    time.Duration
	Lookback time.Duration
	KQL      string
	RT       platform.Runtime
	Pipe     *Pipeline
	Audit    *audit.Log
	Logger   *slog.Logger

	mu        sync.Mutex
	lastError error
}

// LastError is the most recent poll failure. A later successful poll clears it.
func (p *Poller) LastError() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastError
}

// Once runs the configured query and handles each row.
// A query or handling error is logged and stored on LastError. The caller
// still receives the error. Run keeps polling after that.
func (p *Poller) Once(ctx context.Context) (int, error) {
	if p.RT == nil || p.Pipe == nil || p.KQL == "" {
		return 0, nil
	}
	lookback := p.Lookback
	if lookback <= 0 {
		lookback = platform.DefaultQueryLookback
	}
	sigs, err := p.RT.QuerySignals(ctx, p.KQL, lookback)
	if err != nil {
		if ctx.Err() == nil {
			p.note(err)
		}
		return 0, err
	}
	for i := range sigs {
		if sigs[i].Source == "" {
			sigs[i].Source = model.SourceLogAnalytics
		}
		if _, herr := p.Pipe.HandleSignal(ctx, &sigs[i]); herr != nil {
			if ctx.Err() == nil {
				p.note(herr)
			}
			return i, herr
		}
	}
	p.note(nil)
	return len(sigs), nil
}

// Run calls Once immediately and then on Every until ctx is canceled.
// A failed poll is logged and left on LastError. It does not stop the loop.
func (p *Poller) Run(ctx context.Context) {
	every := p.Every
	if every <= 0 {
		every = time.Minute
	}
	_, _ = p.Once(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = p.Once(ctx)
		}
	}
}

func (p *Poller) note(err error) {
	p.mu.Lock()
	prev := p.lastError
	p.lastError = err
	p.mu.Unlock()
	if err == nil {
		if prev != nil {
			p.logger().Info("log analytics poll recovered")
		}
		return
	}
	p.logger().Error("log analytics poll failed", "err", err)
	if p.Audit == nil {
		return
	}
	if prev != nil && prev.Error() == err.Error() {
		return
	}
	p.Audit.RecordSync(model.AuditEvent{
		Kind:    model.AuditPollerFailed,
		Actor:   "poller",
		Message: err.Error(),
	})
}

func (p *Poller) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
}
