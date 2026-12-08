package state

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uubk/unifi-gnmi/unifiapi"
)

func TestPollerLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		a := Controller
		a.read = func(ctx context.Context, _ *unifiapi.Client, _, _ string) (row, error) {
			if age := time.Since(start); age >= time.Second && age < 4*time.Second {
				return nil, errors.New("offline")
			}
			return row{"network-version": "10.6.109"}, nil
		}
		p := a.Start(t.Context(), nil, "", "", time.Second, nil)
		defer p.Stop()
		synctest.Wait()
		first, changed := p.Current()
		if first == nil {
			t.Fatal("first poll did not publish")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if snap, _ := p.Current(); snap != first {
			t.Fatal("transient failure replaced snapshot")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		select {
		case <-changed:
		default:
			t.Fatal("withdrawal did not notify readers")
		}
		if snap, _ := p.Current(); snap != nil {
			t.Fatal("stale snapshot remained")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		next, _ := p.Current()
		if next == nil || !next.Time.After(first.Time) {
			t.Fatal("no fresh snapshot after recovery")
		}
		p.Stop()
		if snap, _ := p.Current(); snap != nil {
			t.Fatal("stopped poller still serves data")
		}
	})
}
