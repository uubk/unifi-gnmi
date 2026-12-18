package device

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targettest"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const mac = "02:00:00:00:00:06"
const id = "66f6f7d23464692263ae1388"

func TestDeviceReadInReadOnlySite(t *testing.T) {
	_, api, c := targettest.Setup(t)
	ctx := t.Context()
	d := New(api, c, targettest.Site, mac, id, Options{}, slog.Default())
	if _, err := api.Create(ctx, targettest.Site, unifiapi.WLANs, unifiapi.Object{"name": []byte(`"name-45"`)}); err != nil {
		t.Fatal(err)
	}
	if err := d.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Change(ctx, targettest.Update(`{"switch":{"name":"blocked"}}`)); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}

func TestStaleAdoption(t *testing.T) {
	for _, change := range []unifiapi.Object{{"_id": []byte(`"replaced"`)}, {"adopted": []byte(`false`)}} {
		f, api, c := targettest.Setup(t)
		d := New(api, c, targettest.Site, mac, id, Options{}, slog.Default())
		if err := f.Change(unifiapi.Devices, id, change); err != nil {
			t.Fatal(err)
		}
		_, err := d.Change(t.Context(), targettest.Update(`{"switch":{"name":"stale"}}`))
		if status.Code(err) != codes.FailedPrecondition {
			t.Errorf("%v: %v", change, err)
		}
	}
}

func TestManagementNetworkGuard(t *testing.T) {
	for _, allow := range []bool{false, true} {
		_, api, c := targettest.Setup(t)
		ctx := t.Context()
		d := New(api, c, targettest.Site, mac, id, Options{AllowUplink: allow}, slog.Default())
		_, err := d.Change(ctx, targettest.Update(`{"switch":{"management-network":"name-34"}}`))
		if allow && err != nil || !allow && status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("allow=%v: %v", allow, err)
		}
		o, err := api.Device(ctx, targettest.Site, mac)
		if err != nil || (o.String("mgmt_network_id") == "5fc17cf13464695abc6d554e") != allow {
			t.Fatal("wrong management network", err)
		}
	}
}

func TestSwitchSiteInheritance(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	d := New(api, c, targettest.Site, mac, id, Options{}, slog.Default())
	edit := targettest.Update(`{"switch":{"jumbo-frames":true}}`)
	if err := d.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	snap, _ := d.Current()
	raw := string(tree.JSON(snap.Tree, false))
	if strings.Contains(raw, "jumbo-frames") || !strings.Contains(raw, "stp-priority") {
		t.Fatalf("unexpected inherited switch projection: %s", raw)
	}
	if _, err := d.Change(ctx, edit); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("inherited: %v", err)
	}
	if err := f.Change(unifiapi.Settings, "633072de34646930d6241eb7", unifiapi.Object{"switch_exclusions": []byte(`["` + mac + `"]`)}); err != nil {
		t.Fatal(err)
	}
	snap, err := d.Change(ctx, edit)
	if err != nil || !strings.Contains(string(tree.JSON(snap.Tree, false)), `"jumbo-frames":true`) {
		t.Fatal("local override", err)
	}
}

func TestUplinkMember(t *testing.T) {
	for _, group := range []string{`"aggregate_members":[3,4]`, `"aggregate_num_ports":2`} {
		old := unifiapi.Object{"uplink": []byte(`{"port_idx":3}`), "port_overrides": []byte(`[{"port_idx":3,` + group + `}]`)}
		body := unifiapi.Object{"port_overrides": []byte(`[{"port_idx":3,` + group + `},{"port_idx":4,"name":"change"}]`)}
		if err := guard(old, body); status.Code(err) != codes.FailedPrecondition {
			t.Errorf("%s: %v", group, err)
		}
	}
}

func TestDeviceChange(t *testing.T) {
	for _, allow := range []bool{false, true} {
		f, api, c := targettest.Setup(t)
		d := New(api, c, targettest.Site, mac, id, Options{AllowUplink: allow, ProvisionTimeout: time.Minute}, slog.Default())
		ctx := t.Context()
		if err := d.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		checks := 0
		d.after = func(time.Duration) <-chan time.Time {
			checks++
			if d.Provisioning().Applied {
				t.Fatal("acknowledged too soon")
			}
			f.Advance(time.Second / 2)
			ch := make(chan time.Time, 1)
			ch <- time.Now()
			return ch
		}
		edit := targettest.Update(`{"switch":{"ports":{"port":[{"index":5,"name":"uplink-new"}]}}}`)
		snap, err := d.Change(ctx, edit)
		if !allow {
			if status.Code(err) != codes.FailedPrecondition || checks != 0 {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || snap == nil || !d.Provisioning().Applied || checks != 2 {
			t.Fatalf("waits=%d state=%+v error=%v", checks, d.Provisioning(), err)
		}
		o, err := api.Device(ctx, targettest.Site, mac)
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
			if e := f.Change(unifiapi.Devices, o.String("_id"), unifiapi.Object{"name": []byte(`"concurrent"`)}); e != nil {
				return nil, e
			}
			return targettest.Update(`{"switch":{"name":"local"}}`)(n)
		})
		if status.Code(err) != codes.Aborted {
			t.Fatal(err)
		}
	}
}

func TestUnconfirmedWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change unifiapi.Object
		want   codes.Code
	}{
		{"unchanged version", nil, codes.DeadlineExceeded},
		{"second version", unifiapi.Object{"cfgversion": []byte(`"other"`)}, codes.Aborted},
		{"different tree", unifiapi.Object{"name": []byte(`"other"`)}, codes.Aborted},
		{"adoption lost during readback", unifiapi.Object{"adopted": []byte(`false`)}, codes.FailedPrecondition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, api, c := targettest.Setup(t)
			timeout := time.Minute
			if tc.change == nil {
				timeout = 100 * time.Millisecond
			}
			d := New(api, c, targettest.Site, mac, id, Options{ProvisionTimeout: timeout}, slog.Default())
			ticks := 0
			d.after = func(time.Duration) <-chan time.Time {
				if tc.change == nil {
					return nil
				}
				ticks++
				switch ticks {
				case 1:
					f.Advance(time.Second / 2)
				case 2:
					if err := f.Change(unifiapi.Devices, id, tc.change); err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("conflict not detected")
				}
				ch := make(chan time.Time, 1)
				ch <- time.Now()
				return ch
			}
			_, err := d.Change(t.Context(), targettest.Update(`{"switch":{"name":"accepted"}}`))
			if status.Code(err) != tc.want || !strings.Contains(err.Error(), "not rolled back") {
				t.Fatalf("Set: %v", err)
			}
			if tc.change == nil {
				o, e := api.Device(t.Context(), targettest.Site, mac)
				if e != nil || o.String("name") != "accepted" || d.Provisioning().Applied {
					t.Fatalf("controller value or provisioning state after timeout: %v %+v", e, d.Provisioning())
				}
			}
		})
	}
}
