package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	"github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/gnmi"
	kitgnoi "github.com/uubk/gnxi-kit/v2/gnoi"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/gnxi-kit/v2/store"
	"github.com/uubk/gnxi-kit/v2/target"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/device"
	"github.com/uubk/unifi-gnmi/discovery"
	"github.com/uubk/unifi-gnmi/gnoi"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/state"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type services struct {
	gnmi pb.GNMIServer
	gnoi kitgnoi.Backend
}

// fleet owns the settings in force and the runtime they build.
type fleet struct {
	places   access.Places
	log      *slog.Logger
	registry *target.Registry[services]
	statuses *statusSet
	sets     *metrics.Targets
	config   tree.Published
	own      *gnmi.Server

	changing sync.Mutex
	current  gatewaySettings
	runtime  *runtime
}

func newFleet(ctx context.Context, places access.Places, registry *target.Registry[services], reg *metrics.Registry, log *slog.Logger) (*fleet, error) {
	current, err := loadSettings(ctx, places)
	if err != nil {
		return nil, err
	}
	f := &fleet{places: places, log: log, registry: registry, current: current, statuses: newStatusSet(log)}
	f.sets = metrics.NewTargets(reg, "unifi_gnmi", f.statuses.metrics)
	f.own = gnmi.NewServer(gnmi.Model{Schema: models.Gateway, Source: countedWriter{Writer: ownConfig{f}, name: metrics.GatewayLabel, sets: f.sets}}, log,
		gnmi.Model{Schema: state.GatewayOper, Source: f.statuses})
	if err := f.publish(current); err != nil {
		return nil, err
	}
	return f, nil
}

func (f *fleet) publish(settings gatewaySettings) error {
	n, err := gatewayTree(settings.doc)
	if err != nil {
		return err
	}
	f.config.Publish(&tree.Snapshot{Tree: n, Time: time.Now()})
	return nil
}

func (f *fleet) start(ctx context.Context) error {
	f.changing.Lock()
	defer f.changing.Unlock()
	r, err := startRuntime(ctx, f, f.current.resolved)
	if err != nil {
		return err
	}
	f.runtime = r
	return nil
}

func (f *fleet) close() {
	f.changing.Lock()
	defer f.changing.Unlock()
	if f.runtime != nil {
		f.runtime.stop()
		f.runtime = nil
	}
}

// secretWrites updates only the changed controller credentials, deleting unset keys.
func secretWrites(was, next gatewaySettings) map[string][]byte {
	values := map[string][]byte{}
	for _, entry := range []struct{ name, old, new string }{
		{APIKeyKey, was.secrets.key, next.secrets.key},
		{PasswordKey, was.secrets.password, next.secrets.password},
	} {
		if entry.old != entry.new {
			if entry.new == "" {
				values[entry.name] = nil
			} else {
				values[entry.name] = []byte(entry.new)
			}
		}
	}
	return values
}

func (f *fleet) apply(next gatewaySettings) error {
	r := f.runtime
	if r == nil {
		return status.Error(codes.Unavailable, "the gateway is stopping")
	}
	if r.settings.Controller != next.resolved.Controller {
		r.stop()
		if next.resolved.Controller.URL == "" {
			f.statuses.retain(nil)
		} else {
			for _, st := range f.statuses.metrics() {
				f.statuses.reset(st.Name)
			}
		}
		started, err := startRuntime(r.ctxParent(), f, next.resolved)
		if err != nil {
			return status.Errorf(codes.Internal, "reconnect the controller: %v", err)
		}
		f.runtime = started
		return nil
	}
	r.apply(next.resolved)
	return nil
}

// change writes a gateway Set and restarts only what its resolved members
// change. The settings hold no credential.
func (f *fleet) change(ctx context.Context, edit func(*tree.Node) (*tree.Node, error)) (*tree.Snapshot, error) {
	f.changing.Lock()
	defer f.changing.Unlock()
	snap, _ := f.config.Current()
	wanted, err := edit(snap.Tree)
	if err != nil {
		return nil, err
	}
	next, err := mergeSettings(f.current, wanted)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	nextTree, err := gatewayTree(next.doc)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	if targetutil.Same(snap.Tree, nextTree) && f.current.resolved.equal(next.resolved) {
		return snap, nil
	}
	raw, err := next.doc.fileJSON()
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	secrets := secretWrites(f.current, next)
	write := context.WithoutCancel(ctx)
	if len(secrets) > 0 {
		if err := f.places.Secrets.Save(write, secrets); err != nil {
			return nil, status.Errorf(codes.Internal, "write the controller credential: %v", err)
		}
	}
	if err := store.SaveJSON(write, f.places.Settings, GatewayFile, json.RawMessage(raw)); err != nil {
		if len(secrets) > 0 {
			// Put the old active credential back and remove a new one's name.
			restore := secretWrites(next, f.current)
			if undo := f.places.Secrets.Save(write, restore); undo != nil {
				err = errors.Join(err, undo)
			}
		}
		return nil, status.Errorf(codes.Internal, "write %s: %v", GatewayFile, err)
	}
	if !f.current.resolved.equal(next.resolved) {
		if err := f.apply(next); err != nil {
			return nil, err
		}
	}
	f.current = next
	snap = &tree.Snapshot{Tree: nextTree, Time: time.Now()}
	f.config.Publish(snap)
	return snap, nil
}

// runtime is one controller connection and the targets it discovers.
type runtime struct {
	fleet     *fleet
	ctx       context.Context
	parent    context.Context
	cancel    context.CancelFunc
	api       *unifiapi.Client
	settings  resolvedSettings
	ctrl      *controller.Target
	ctrlStop  func()
	discovery *discovery.Discovery[services]
	changes   chan time.Duration
	workers   sync.WaitGroup

	reconcile sync.Mutex
	options   map[string]targetOptions
	attempted map[string]bool
}

func (r *runtime) ctxParent() context.Context { return r.parent }

func startRuntime(parent context.Context, f *fleet, settings resolvedSettings) (*runtime, error) {
	ctx, cancel := context.WithCancel(parent)
	r := &runtime{fleet: f, ctx: ctx, parent: parent, cancel: cancel, settings: settings}
	if settings.Controller.URL == "" {
		return r, nil
	}
	api, err := unifiapi.New(settings.Controller.apiConfig())
	if err != nil {
		cancel()
		return nil, err
	}
	r.api = api
	r.changes = make(chan time.Duration, 1)
	r.options = map[string]targetOptions{}
	r.ctrl = controller.New(api, "", f.log)
	r.startController()
	r.discovery = discovery.New(api, f.registry, r.openDevice, f.log)
	if err := r.refreshDiscovery(ctx); err != nil {
		f.log.WarnContext(ctx, "initial device discovery incomplete; retrying", "error", err)
	}
	r.workers.Go(func() { r.runDiscovery(settings.DiscoveryPoll) })
	return r, nil
}

func (r *runtime) startController() {
	opts := r.settings.Defaults
	v, stop := openTarget(r, r.ctx, ControllerName, r.ctrl, models.Controller, state.Controller, "", "", opts, func() string { return r.ctrl.Version().Network })
	old := r.ctrlStop
	r.ctrlStop = stop
	r.options[ControllerName] = opts
	r.fleet.registry.Put(ControllerName, v)
	if old != nil {
		old()
	}
}

func (r *runtime) openDevice(init context.Context, id discovery.Device) (services, func(), error) {
	r.attempted[id.MAC] = true
	r.fleet.statuses.ensure(id.MAC, "")
	opts := r.settings.target(id.MAC)
	s, a := models.Switch, state.Switch
	if id.Type == "uap" {
		s, a = models.AP, state.AP
	}
	d := device.New(r.api, r.ctrl, id.Site, id.MAC, id.ID, device.Options{ProvisionTimeout: opts.ProvisionTimeout, AllowUplink: opts.AllowUplink}, r.fleet.log)
	v, stop := openTarget(r, init, id.MAC, d, s, a, id.Site, id.MAC, opts, func() string { return d.Provisioning().Software })
	v.gnoi = gnoi.New(r.api, id.Site, id.MAC, id.ID)
	r.options[id.MAC] = opts
	return v, stop, nil
}

func (r *runtime) refreshDiscovery(ctx context.Context) error {
	r.reconcile.Lock()
	defer r.reconcile.Unlock()
	r.attempted = map[string]bool{}
	err := r.discovery.Refresh(ctx)
	if err == nil {
		names := r.fleet.registry.Names()
		for name := range r.attempted {
			names = append(names, name)
		}
		r.fleet.statuses.retain(names)
		for name := range r.options {
			if name == ControllerName {
				continue
			}
			if _, _, lookup := r.fleet.registry.Lookup(name); lookup != nil {
				delete(r.options, name)
			}
		}
	}
	return err
}

func (r *runtime) runDiscovery(interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case interval = <-r.changes:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(interval)
		case <-timer.C:
			if err := r.refreshDiscovery(r.ctx); err != nil && r.ctx.Err() == nil {
				r.fleet.log.WarnContext(r.ctx, "device discovery incomplete; retrying", "error", err)
			}
			timer.Reset(interval)
		}
	}
}

// apply restarts targets whose effective options change. A discovery
// interval change only retimes its worker.
func (r *runtime) apply(next resolvedSettings) {
	r.reconcile.Lock()
	defer r.reconcile.Unlock()
	old := r.settings
	r.settings = next
	if r.api == nil {
		return
	}
	if old.DiscoveryPoll != next.DiscoveryPoll {
		select {
		case <-r.changes:
		default:
		}
		r.changes <- next.DiscoveryPoll
	}
	if old.Defaults.Reread != next.Defaults.Reread || old.Defaults.StatePoll != next.Defaults.StatePoll {
		r.startController()
	}
	for name, was := range r.options {
		if name == ControllerName {
			continue
		}
		want := next.target(name)
		if was != want {
			if err := r.discovery.Restart(r.ctx, name); err != nil {
				r.fleet.log.WarnContext(r.ctx, "cannot reopen a device after its settings changed", "target", name, "error", err)
			}
			r.options[name] = want
		}
	}
}

func (r *runtime) stop() {
	for _, name := range r.fleet.registry.Names() {
		r.fleet.registry.Remove(name)
	}
	r.cancel()
	r.workers.Wait()
	if r.discovery != nil {
		r.discovery.Close()
	}
	if r.ctrlStop != nil {
		r.ctrlStop()
	}
	if r.api != nil {
		r.api.Close()
	}
}

type configTarget interface {
	gnmi.Writer
	Refresh(context.Context) error
}

type observedTarget struct {
	configTarget
	name    string
	version func() string
	status  *statusSet
}

func (t observedTarget) Refresh(ctx context.Context) error {
	err := t.configTarget.Refresh(ctx)
	snap, _ := t.Current()
	t.status.read(t.name, t.version(), err, snap)
	return err
}

// openTarget starts a target even when its first read fails, leaving its
// status not ready and its configuration unavailable until a read succeeds.
func openTarget(r *runtime, init context.Context, name string, target configTarget, config *schema.Schema, area state.Area, site, mac string, opts targetOptions, version func() string) (services, func()) {
	f := r.fleet
	f.statuses.ensure(name, "")
	t := observedTarget{configTarget: target, name: name, version: version, status: f.statuses}
	if err := t.Refresh(init); err != nil && init.Err() == nil {
		f.log.WarnContext(r.ctx, "initial configuration read failed; retrying", "target", name, "error", err)
	}
	life, end := context.WithCancel(r.ctx)
	poller := area.Start(life, r.api, site, mac, opts.StatePoll, f.log)
	var worker sync.WaitGroup
	worker.Go(func() {
		ticker := time.NewTicker(opts.Reread)
		defer ticker.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-ticker.C:
				if err := t.Refresh(life); err != nil && life.Err() == nil {
					f.log.WarnContext(life, "configuration poll failed", "target", name, "error", err)
				}
			}
		}
	})
	writer := countedWriter{Writer: t, name: name, sets: f.sets}
	server := gnmi.NewServer(gnmi.Model{Schema: config, Source: writer}, f.log, gnmi.Model{Schema: area.Schema, Source: poller})
	v := services{gnmi: server}
	if mac != "" {
		v.gnmi = deviceServer{server}
	}
	return v, func() { end(); poller.Stop(); worker.Wait() }
}
