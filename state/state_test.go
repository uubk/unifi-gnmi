package state_test

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/tree"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/internal/yanggen"
	"github.com/uubk/unifi-gnmi/state"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

func TestCapturedState(t *testing.T) {
	f, err := unififake.New("../captures/10.6.109", nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := unifiapi.New(f.SessionConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const sw = "02:00:00:00:00:08"
	const ap = "02:00:00:00:00:0e"
	key := func(n, k, v string) tree.Elem { return tree.Elem{Name: n, Keys: map[string]string{k: v}} }
	for _, tc := range []struct {
		area       state.Area
		mac        string
		path       []tree.Elem
		leaf, want string
	}{
		{state.Controller, "", nil, "network-version", "10.6.109"}, {state.Controller, "", nil, "newer-than-supported", "false"}, {state.Controller, "", []tree.Elem{key("site", "name", "name-2")}, "wireless-clients", "12"}, {state.Controller, "", []tree.Elem{key("site", "name", "name-2"), key("device", "mac", ap)}, "configuration-applied", "true"},
		{state.Switch, sw, []tree.Elem{key("port", "index", "8")}, "poe-power-watts", "9.25"}, {state.Switch, sw, []tree.Elem{key("port", "index", "8")}, "received-bytes", "21373264374"}, {state.Switch, "02:00:00:00:00:04", []tree.Elem{key("port", "index", "6"), key("client", "mac", "02:00:00:00:00:18")}, "mac", "02:00:00:00:00:18"}, {state.Switch, sw, []tree.Elem{key("port", "index", "8"), {Name: "lldp-neighbor", Keys: map[string]string{"chassis-id": ap, "port-id": ap}}}, "chassis-id", ap},
		{state.AP, ap, []tree.Elem{key("radio", "name", "name-19")}, "utilisation-percent", "16"}, {state.AP, ap, []tree.Elem{key("broadcast", "bssid", "02:00:00:00:00:10")}, "ssid", "essid-1"}, {state.AP, ap, []tree.Elem{key("client", "mac", "02:00:00:00:00:19")}, "signal-dbm", "-42"}, {state.AP, ap, []tree.Elem{{Name: "uplink"}}, "remote-mac", sw},
		{state.Switch, "02:00:00:00:00:06", []tree.Elem{key("port", "index", "1")}, "poe-power-watts", ""},
		{state.Switch, sw, []tree.Elem{key("port", "index", "6"), key("client", "mac", "02:00:00:00:00:18")}, "mac", ""},
	} {
		n, err := tc.area.Read(t.Context(), c, "name-2", tc.mac)
		if err != nil {
			t.Fatal(err)
		}
		path := append([]tree.Elem{{Name: tc.area.Schema.Root.Name}}, tc.path...)
		path = append(path, tree.Elem{Name: tc.leaf})
		p, err := tree.Resolve(tc.area.Schema.Root, path)
		if err != nil {
			t.Fatal(err)
		}
		value, ok := tree.Lookup(n, p)
		if tc.want == "" {
			if ok {
				t.Fatalf("%v should be absent", path)
			}
			continue
		}
		if !ok || value.Values()[0] != tc.want {
			t.Fatalf("%v: want %s, got %v", path, tc.want, value)
		}
	}
}

func TestModules(t *testing.T) {
	for _, m := range state.Modules() {
		t.Run(m.Module, func(t *testing.T) {
			buf, err := yanggen.Render(m)
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile("../yang/" + m.Module + ".yang")
			if err != nil || !bytes.Equal(buf, b) || !m.State {
				t.Fatalf("read-only YANG differs: %v", err)
			}
			yanggen.Validate(t, m)
		})
	}
}
