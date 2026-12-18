// Package gnoi implements operations on one adopted UniFi device.
package gnoi

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	h "github.com/openconfig/gnoi/healthz"
	o "github.com/openconfig/gnoi/os"
	s "github.com/openconfig/gnoi/system"
	"github.com/openconfig/gnoi/types"
	kit "github.com/uubk/gnxi-kit/v2/gnoi"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type device struct {
	s.UnimplementedSystemServer
	o.UnimplementedOSServer
	h.UnimplementedHealthzServer
	api           *unifiapi.Client
	site, mac, id string
	mu            sync.Mutex
	reboot        time.Time
}

func New(api *unifiapi.Client, site, mac, id string) kit.Backend {
	d := &device{api: api, site: site, mac: mac, id: id}
	return kit.Backend{System: d, OS: d, Healthz: d}
}
func (d *device) read(ctx context.Context) (unifiapi.Object, error) {
	v, err := d.api.Device(ctx, d.site, d.mac)
	if err != nil {
		return nil, targetutil.Error(err)
	}
	if d.id == "" || v.String("_id") != d.id || string(v["adopted"]) != "true" {
		return nil, status.Error(codes.FailedPrecondition, "device adoption changed")
	}
	return v, nil
}
func (d *device) command(ctx context.Context, name string) error {
	mac, _ := json.Marshal(d.mac)
	cmd, _ := json.Marshal(name)
	return targetutil.Error(d.api.Command(ctx, d.site, "devmgr", unifiapi.Object{"cmd": cmd, "mac": mac}))
}

func (d *device) Reboot(ctx context.Context, r *s.RebootRequest) (*s.RebootResponse, error) {
	if r.GetMethod() != s.RebootMethod_COLD || r.GetDelay() != 0 || len(r.GetSubcomponents()) != 0 || r.GetForce() {
		return nil, status.Error(codes.InvalidArgument, "only an immediate whole-device cold restart is supported")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := d.read(ctx); err != nil {
		return nil, err
	}
	start := time.Now()
	if err := d.command(ctx, "restart"); err != nil {
		return nil, err
	}
	d.reboot = start
	return &s.RebootResponse{}, nil
}
func (d *device) RebootStatus(ctx context.Context, r *s.RebootStatusRequest) (*s.RebootStatusResponse, error) {
	if len(r.GetSubcomponents()) != 0 {
		return nil, status.Error(codes.InvalidArgument, "no subcomponents")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	v, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	if d.reboot.IsZero() {
		return &s.RebootStatusResponse{}, nil
	}
	resp := &s.RebootStatusResponse{Active: true, Method: s.RebootMethod_COLD, When: uint64(d.reboot.UnixNano())}
	var seconds *uint64
	if string(v["state"]) == "1" && json.Unmarshal(v["uptime"], &seconds) == nil && seconds != nil && *seconds <= uint64(time.Now().Unix()-d.reboot.Unix()) {
		resp.Active = false
		resp.Status = &s.RebootStatus{Status: s.RebootStatus_STATUS_SUCCESS}
	}
	return resp, nil
}
func (*device) Time(context.Context, *s.TimeRequest) (*s.TimeResponse, error) {
	return &s.TimeResponse{Time: uint64(time.Now().UnixNano())}, nil
}
func (d *device) Verify(ctx context.Context, _ *o.VerifyRequest) (*o.VerifyResponse, error) {
	v, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	version := v.String("version")
	if version == "" {
		return nil, status.Error(codes.FailedPrecondition, "controller reports no running firmware")
	}
	return &o.VerifyResponse{Version: version}, nil
}
func (d *device) checkOffer(ctx context.Context, version string) error {
	v, err := d.read(ctx)
	if err != nil {
		return err
	}
	if version == "" || v.String("upgrade_to_firmware") != version {
		return status.Error(codes.FailedPrecondition, "requested firmware is not offered by the controller")
	}
	return nil
}
func (d *device) Activate(ctx context.Context, r *o.ActivateRequest) (*o.ActivateResponse, error) {
	if r.GetNoReboot() || r.GetStandbySupervisor() || r.GetBootConfig() != nil {
		return nil, status.Error(codes.Unimplemented, "only immediate whole-device upgrade is supported")
	}
	if err := d.checkOffer(ctx, r.GetVersion()); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.checkOffer(ctx, r.GetVersion()); err != nil {
		return nil, err
	}
	if err := d.command(ctx, "upgrade"); err != nil {
		return nil, err
	}
	return &o.ActivateResponse{Response: &o.ActivateResponse_ActivateOk{ActivateOk: &o.ActivateOK{}}}, nil
}

func (d *device) health(ctx context.Context, p *types.Path) (*h.ComponentStatus, error) {
	if len(p.GetElem()) != 0 || p.GetOrigin() != "" {
		return nil, status.Error(codes.NotFound, "only device health is available")
	}
	v, err := d.read(ctx)
	if err != nil {
		return nil, err
	}
	component := func(name string, ok bool) *h.ComponentStatus {
		c := &h.ComponentStatus{Status: h.Status_STATUS_UNHEALTHY}
		if name != "" {
			c.Path = &types.Path{Elem: []*types.PathElem{{Name: name}}}
		}
		if ok {
			c.Status = h.Status_STATUS_HEALTHY
		}
		return c
	}
	connected, applied := string(v["state"]) == "1", unifiapi.Applied(v)
	c := component("", connected && applied)
	c.Subcomponents = []*h.ComponentStatus{component("connected", connected), component("configuration-applied", applied)}
	return c, nil
}
func (d *device) Get(ctx context.Context, r *h.GetRequest) (*h.GetResponse, error) {
	c, err := d.health(ctx, r.GetPath())
	if err != nil {
		return nil, err
	}
	return &h.GetResponse{Component: c}, nil
}
func (d *device) Check(ctx context.Context, r *h.CheckRequest) (*h.CheckResponse, error) {
	if r.GetEventId() != "" {
		return nil, status.Error(codes.NotFound, "no stored health events")
	}
	c, err := d.health(ctx, r.GetPath())
	if err != nil {
		return nil, err
	}
	return &h.CheckResponse{Status: c}, nil
}
func (d *device) List(ctx context.Context, r *h.ListRequest) (*h.ListResponse, error) {
	c, err := d.health(ctx, r.GetPath())
	if err != nil {
		return nil, err
	}
	return &h.ListResponse{Statuses: []*h.ComponentStatus{c}}, nil
}
