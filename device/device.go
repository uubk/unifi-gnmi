// Package device serves a single adopted switch or AP.
package device

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/mapping"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Options struct {
	AllowUplink      bool
	ProvisionTimeout time.Duration
}
type Provisioning struct {
	Desired, Acknowledged string
	Applied               bool
	Software              string
}
type Target struct {
	tree.Published
	api           *unifiapi.Client
	controller    *controller.Target
	site, mac, id string
	opt           Options
	log           *slog.Logger
	mu            sync.Mutex
	stateMu       sync.RWMutex
	state         Provisioning
	beforeWrite   *string // Until a read observes the first new cfgversion.
	after         func(time.Duration) <-chan time.Time
}

func New(api *unifiapi.Client, c *controller.Target, site, mac, id string, opt Options, log *slog.Logger) *Target {
	return &Target{api: api, controller: c, site: site, mac: mac, id: id, opt: opt, log: log, after: time.After}
}
func (d *Target) Provisioning() Provisioning {
	d.stateMu.RLock()
	defer d.stateMu.RUnlock()
	return d.state
}

type snapshot struct {
	object unifiapi.Object
	node   *tree.Node
	mapper mapping.Mapper
}

func (d *Target) read(ctx context.Context, m mapping.Mapper, s *mapping.Site) (snapshot, error) {
	o, err := d.api.Device(ctx, d.site, d.mac)
	if err != nil {
		return snapshot{}, targetutil.Error(err)
	}
	mac, err := net.ParseMAC(o.String("mac"))
	if err != nil || mac.String() != d.mac || d.id == "" || o.String("_id") != d.id || string(o["adopted"]) != "true" {
		return snapshot{}, status.Error(codes.FailedPrecondition, "device adoption changed")
	}
	if o.String("type") == "usw" {
		settings, err := d.api.List(ctx, d.site, unifiapi.Settings)
		if err != nil {
			return snapshot{}, targetutil.Error(err)
		}
		m, err = m.ForSwitch(d.mac, settings)
		if err != nil {
			return snapshot{}, status.Error(codes.FailedPrecondition, err.Error())
		}
	}
	n, w, err := m.Device(s, o)
	if err != nil {
		return snapshot{}, status.Error(codes.FailedPrecondition, err.Error())
	}
	for _, warning := range w {
		d.log.WarnContext(ctx, "device configuration mapping", "mac", d.mac, "warning", warning)
	}
	d.stateMu.Lock()
	d.state = Provisioning{Desired: o.String("cfgversion"), Acknowledged: o.String("known_cfgversion"), Applied: unifiapi.Applied(o), Software: o.String("version")}
	if d.beforeWrite != nil {
		if d.state.Desired == "" || d.state.Desired == *d.beforeWrite {
			d.state.Applied = false
		} else {
			d.beforeWrite = nil
		}
	}
	d.stateMu.Unlock()
	return snapshot{o, n, m}, nil
}
func (d *Target) Refresh(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, s, err := d.controller.References(ctx, d.site, false)
	if err != nil {
		return err
	}
	snap, err := d.read(ctx, m, s)
	if err == nil {
		targetutil.Publish(&d.Published, snap.node)
	}
	return err
}
func (d *Target) Run(ctx context.Context, interval time.Duration) {
	targetutil.Poll(ctx, interval, d.log, d.Refresh)
}
func delta(old, next unifiapi.Object) unifiapi.Object {
	patch := unifiapi.Object{}
	for k, v := range next {
		if !targetutil.EqualJSON(old[k], v) {
			patch[k] = v
		}
	}
	return patch
}

func (d *Target) Change(ctx context.Context, edit func(*tree.Node) (*tree.Node, error)) (*tree.Snapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, s, err := d.controller.References(ctx, d.site, true)
	if err != nil {
		return nil, err
	}
	old, err := d.read(ctx, m, s)
	if err != nil {
		return nil, err
	}
	targetutil.Publish(&d.Published, old.node)
	want, err := edit(old.node)
	if err != nil {
		return nil, err
	}
	body, err := old.mapper.DeviceBody(s, old.object, want)
	if err != nil {
		if errors.Is(err, mapping.ErrDevicePrecondition) {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	patch := delta(old.object, body)
	if !d.opt.AllowUplink && patch[mapping.ManagementNetworkKey] != nil {
		return nil, status.Error(codes.FailedPrecondition, "management network changes are disabled")
	}
	if !d.opt.AllowUplink && patch["port_overrides"] != nil {
		if err := guard(old.object, body); err != nil {
			return nil, err
		}
	}
	fresh, err := d.read(ctx, m, s)
	if err != nil {
		return nil, err
	}
	if fresh.mapper != old.mapper || !targetutil.Same(fresh.node, old.node) || !targetutil.EqualJSON(old.object["cfgversion"], fresh.object["cfgversion"]) || !targetutil.EqualJSON(old.object["model"], fresh.object["model"]) {
		return nil, status.Error(codes.Aborted, "device changed meanwhile")
	}
	for k := range patch {
		if !targetutil.EqualJSON(old.object[k], fresh.object[k]) {
			return nil, status.Errorf(codes.Aborted, "device field %q changed meanwhile", k)
		}
	}
	if !d.opt.AllowUplink && patch["port_overrides"] != nil {
		if err := guard(fresh.object, body); err != nil {
			return nil, err
		}
	}
	before := fresh.object.String("cfgversion")
	if len(patch) > 0 {
		if _, err := d.api.Update(ctx, d.site, unifiapi.Devices, d.id, patch); err != nil {
			return nil, targetutil.Error(err)
		}
		d.stateMu.Lock()
		d.beforeWrite = &before
		d.state.Applied = false
		d.stateMu.Unlock()
	}
	snap, err := d.readback(ctx, m, s, want, before)
	if err != nil && len(patch) > 0 {
		return nil, status.Errorf(status.Code(err), "controller accepted the change; it was not rolled back or confirmed provisioned: %s", status.Convert(err).Message())
	}
	return snap, err
}

func (d *Target) readback(ctx context.Context, m mapping.Mapper, s *mapping.Site, want *tree.Node, version string) (*tree.Snapshot, error) {
	if d.beforeWrite != nil {
		version = ""
	}
	if d.opt.ProvisionTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.opt.ProvisionTimeout)
		defer cancel()
	}
	for {
		snap, err := d.read(ctx, m, s)
		if err != nil {
			return nil, err
		}
		provision := d.Provisioning()
		if version != "" && provision.Desired != version {
			return nil, status.Error(codes.Aborted, "desired device version changed during readback")
		}
		if d.beforeWrite == nil {
			version = provision.Desired
		}
		if !targetutil.Same(snap.node, want) {
			return nil, status.Error(codes.Aborted, "device readback differs from wanted configuration")
		}
		current := targetutil.Publish(&d.Published, snap.node)
		if d.opt.ProvisionTimeout <= 0 || provision.Applied {
			return current, nil
		}
		select {
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		case <-d.after(time.Second):
		}
	}
}
