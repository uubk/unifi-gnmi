package unifiapi_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

const captureDir = "../captures/10.6.109"

func TestRestartCommand(t *testing.T) {
	f, err := unififake.New(captureDir, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := unifiapi.New(f.SessionConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := t.Context()
	const site = "name-2"
	const mac = "02:00:00:00:00:06"
	body := unifiapi.Object{"cmd": json.RawMessage(`"restart"`), "mac": json.RawMessage(`"02:00:00:00:00:06"`)}
	if err := c.Command(ctx, site, "devmgr", body); err != nil {
		t.Fatal(err)
	}
	d, err := c.Device(ctx, site, mac)
	if err != nil || string(d["state"]) != "5" {
		t.Fatalf("restart: state=%s err=%v", d["state"], err)
	}
	f.Advance(time.Second)
	d, err = c.Device(ctx, site, mac)
	if err != nil || string(d["state"]) != "1" || string(d["uptime"]) != "0" {
		t.Fatalf("recovery: state=%s uptime=%s err=%v", d["state"], d["uptime"], err)
	}
}

func field(t *testing.T, o unifiapi.Object, key string) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(o[key], &s); err != nil {
		t.Fatal(err)
	}
	return s
}
func TestController(t *testing.T) {
	f, err := unififake.New(captureDir, nil, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := unifiapi.New(f.SessionConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := t.Context()
	sites, err := c.Sites(ctx)
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites: %v", err)
	}
	s := field(t, sites[0], "name")
	v, err := c.Version(ctx, s)
	if err != nil || v != "10.6.109" {
		t.Fatalf("version %q %v", v, err)
	}
	devs, err := c.List(ctx, s, unifiapi.Devices)
	if err != nil || len(devs) != 4 {
		t.Fatalf("devices: %v", err)
	}
	o := devs[0]
	mac, id := field(t, o, "mac"), field(t, o, "_id")
	before := field(t, o, "cfgversion")
	overrides := json.RawMessage(`[{"port_idx":3,"lag_idx":7}]`)
	o, err = c.Update(ctx, s, unifiapi.Devices, id, unifiapi.Object{"port_overrides": overrides})
	if err != nil || field(t, o, "known_cfgversion") != before || field(t, o, "cfgversion") != before || string(o["port_overrides"]) != string(overrides) || field(t, o, "mac") != mac {
		t.Fatalf("partial update or version transition: %v", err)
	}
	for _, tc := range []struct {
		advance time.Duration
		state   string
		applied bool
	}{{time.Second, "5", false}, {8 * time.Second, "5", false}, {time.Second, "1", true}} {
		f.Advance(tc.advance)
		d, err := c.Device(ctx, s, mac)
		if err != nil || field(t, d, "cfgversion") == before || string(d["state"]) != tc.state || unifiapi.Applied(d) != tc.applied {
			t.Fatalf("advance %s state %s applied %v: %v", tc.advance, d["state"], unifiapi.Applied(d), err)
		}
	}
	basic, err := c.List(ctx, s, unifiapi.DeviceBasic)
	if err != nil || len(basic) != len(devs) {
		t.Fatalf("basic: %v", err)
	}
	clients, err := c.List(ctx, s, unifiapi.Clients)
	if err != nil || len(clients) == 0 {
		t.Fatalf("clients: %d, %v", len(clients), err)
	}
	if _, err := c.Update(ctx, s, unifiapi.Clients, field(t, clients[0], "_id"), unifiapi.Object{}); err == nil {
		t.Fatal("clients accept updates")
	}
	settings, err := c.List(ctx, s, unifiapi.Settings)
	if err != nil || len(settings) == 0 {
		t.Fatalf("settings: %v", err)
	}
	set := settings[0]
	if _, err := c.UpdateSetting(ctx, s, field(t, set, "key"), field(t, set, "_id"), unifiapi.Object{"unmodeled": json.RawMessage(`true`)}); err != nil {
		t.Fatal(err)
	}
}

func TestCRUDAndHooks(t *testing.T) {
	f, err := unififake.New(captureDir, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := unifiapi.New(f.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := t.Context()
	sites, err := c.Sites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site := field(t, sites[0], "name")
	for _, r := range []unifiapi.Resource{unifiapi.Networks, unifiapi.PortProfiles, unifiapi.WLANs, unifiapi.APGroups} {
		t.Run(string(r), func(t *testing.T) {
			rows, err := c.List(ctx, site, r)
			if err != nil {
				t.Fatal(err)
			}
			created, err := c.Create(ctx, site, r, unifiapi.Object{"unknown": json.RawMessage(`9007199254740993`)})
			if err != nil {
				t.Fatal(err)
			}
			id := field(t, created, "_id")
			f.FailNext(r, id, 409, "conflict")
			if err := c.Delete(ctx, site, r, id); err == nil {
				t.Fatal("delete succeeded")
			} else {
				var e *unifiapi.Error
				if !errors.As(err, &e) || e.Status != 409 || e.RC != "" {
					t.Fatal(err)
				}
			}
			patch := unifiapi.Object{"name": json.RawMessage(`"other admin"`)}
			if err := f.Change(r, id, patch); err != nil {
				t.Fatal(err)
			}
			rows2, err := c.List(ctx, site, r)
			if err != nil || len(rows2) != len(rows)+1 {
				t.Fatalf("list after create: %v", err)
			}
			var edited unifiapi.Object
			for _, row := range rows2 {
				if field(t, row, "_id") == id {
					edited = row
				}
			}
			if field(t, edited, "name") != "other admin" {
				t.Fatal("change not visible")
			}
			edited["name"] = json.RawMessage(`"renamed"`)
			o, err := c.Update(ctx, site, r, id, edited)
			if err != nil || string(o["unknown"]) != "9007199254740993" {
				t.Fatalf("update dropped raw field: %v", err)
			}
			if err := c.Delete(ctx, site, r, id); err != nil {
				t.Fatal(err)
			}
			rows2, err = c.List(ctx, site, r)
			if err != nil || len(rows2) != len(rows) {
				t.Fatalf("list after delete: %v", err)
			}
		})
	}
}
