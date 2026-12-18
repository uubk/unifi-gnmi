// Package discovery reconciles adopted devices with a gateway's target registry.
package discovery

import (
	"context"
	"log/slog"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/target"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Device struct{ Site, MAC, Type, Model, ID string }

// Open builds a target and returns its cleanup function. The context bounds
// initialization; cleanup stops and joins any pollers owned by the target.
type Open[T any] func(context.Context, Device) (T, func(), error)
type generation struct {
	Device
	stop func()
}
type Discovery[T any] struct {
	api      *unifiapi.Client
	registry *target.Registry[T]
	open     Open[T]
	log      *slog.Logger
	mu       sync.Mutex
	live     map[string]generation
}

func New[T any](api *unifiapi.Client, r *target.Registry[T], open Open[T], log *slog.Logger) *Discovery[T] {
	return &Discovery[T]{api: api, registry: r, open: open, log: log, live: map[string]generation{}}
}
func (d *Discovery[T]) scan(ctx context.Context) (map[string]Device, error) {
	sites, err := d.api.Sites(ctx)
	if err != nil {
		return nil, targetutil.Error(err)
	}
	devices := map[string]Device{}
	for _, s := range sites {
		name := s.String("name")
		rows, err := d.api.List(ctx, name, unifiapi.Devices)
		if err != nil {
			return nil, targetutil.Error(err)
		}
		for _, o := range rows {
			kind := o.String("type")
			if string(o["adopted"]) != "true" || (kind != "usw" && kind != "uap") {
				continue
			}
			mac, err := net.ParseMAC(o.String("mac"))
			if err != nil || len(mac) != 6 {
				return nil, status.Errorf(codes.FailedPrecondition, "site %q has an adopted %s without a valid MAC", name, kind)
			}
			key := mac.String()
			if _, dup := devices[key]; dup {
				return nil, status.Errorf(codes.FailedPrecondition, "duplicate adopted MAC %q", key)
			}
			id := o.String("_id")
			if id == "" {
				return nil, status.Errorf(codes.FailedPrecondition, "adopted device %q has no ID", key)
			}
			devices[key] = Device{name, key, kind, o.String("model"), id}
		}
	}
	return devices, nil
}
func (d *Discovery[T]) remove(mac string, g generation) {
	d.registry.Remove(mac)
	delete(d.live, mac)
	if g.stop != nil {
		g.stop()
	}
}
func (d *Discovery[T]) Refresh(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	devices, err := d.scan(ctx)
	if err != nil {
		return err
	}
	for mac, g := range d.live {
		if devices[mac] != g.Device {
			d.remove(mac, g)
		}
	}
	var first error
	for _, mac := range slices.Sorted(maps.Keys(devices)) {
		if _, ok := d.live[mac]; ok {
			continue
		}
		v, stop, err := d.open(ctx, devices[mac])
		if err != nil {
			if first == nil {
				first = err
				if status.Code(err) == codes.Unknown {
					first = targetutil.Error(err)
				}
			}
			continue
		}
		d.registry.Put(mac, v)
		d.live[mac] = generation{devices[mac], stop}
	}
	return first
}

// Restart replaces one live target after its settings change. A target
// that is not live is left for the next discovery to open.
func (d *Discovery[T]) Restart(ctx context.Context, mac string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	g, ok := d.live[mac]
	if !ok {
		return nil
	}
	d.remove(mac, g)
	v, stop, err := d.open(ctx, g.Device)
	if err != nil {
		if status.Code(err) == codes.Unknown {
			err = targetutil.Error(err)
		}
		return err
	}
	d.registry.Put(mac, v)
	d.live[mac] = generation{g.Device, stop}
	return nil
}

func (d *Discovery[T]) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for mac, g := range d.live {
		d.remove(mac, g)
	}
}
func (d *Discovery[T]) Run(ctx context.Context, interval time.Duration) {
	defer d.Close()
	targetutil.Poll(ctx, interval, d.log, d.Refresh)
}
