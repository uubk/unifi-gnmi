package state

import (
	"context"
	"log/slog"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

// Poller is a gnmi.Source for one area on one target.
type Poller struct {
	data   tree.Published
	cancel context.CancelFunc
	done   chan struct{}
}

const defaultInterval = 30 * time.Second

// Start reads immediately and then every interval after the previous read.
// A nonpositive interval selects 30 seconds. Stop joins the worker.
func (a Area) Start(parent context.Context, client *unifiapi.Client, site, mac string, interval time.Duration, log *slog.Logger) *Poller {
	if interval <= 0 {
		interval = defaultInterval
	}
	ctx, cancel := context.WithCancel(parent)
	p := &Poller{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer p.data.Publish(nil)
		failures := 0
		for ctx.Err() == nil {
			poll, end := context.WithTimeout(ctx, max(interval, defaultInterval))
			n, err := a.Read(poll, client, site, mac)
			end()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				p.data.Publish(&tree.Snapshot{Tree: n, Time: time.Now()})
				failures = 0
			} else {
				failures++
				if failures == 1 && log != nil {
					log.WarnContext(ctx, "cannot read operational state", "module", a.Schema.Module, "site", site, "mac", mac, "error", err)
				}
				if failures == 3 {
					p.data.Publish(nil)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	}()
	return p
}

func (p *Poller) Current() (*tree.Snapshot, <-chan struct{}) { return p.data.Current() }
func (p *Poller) Stop()                                      { p.cancel(); <-p.done }
