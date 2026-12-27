package mapping

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

func obj(t *testing.T, s string) object {
	t.Helper()
	var o object
	if err := json.Unmarshal([]byte(s), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestPortEditKeepsUnknownValues(t *testing.T) {
	m, _ := Select("12.0.0")
	s, err := NewSite("lab", Inventory{Networks: []object{obj(t, `{"name":"Blue","_id":"opaque/7"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"type":"usw","port_table":[{"port_idx":1},{"port_idx":2},{"port_idx":5}],"port_overrides":[{"port_idx":2,"poe_mode":"future","autoneg":false,"setting_preference":"manual","lag_idx":1},{"port_idx":1,"name":"leave me"}]}`
	dev := obj(t, raw)
	n, w, err := m.Device(s, dev)
	if err != nil || len(w) != 1 || strings.Contains(string(tree.JSON(n, false)), "poe-mode") {
		t.Fatalf("read: %v %v", w, err)
	}
	want, err := tree.Build(models.Switch.Root, []byte(`{"switch":{"ports":{"port":[{"index":5,"native-network":"Blue"},{"index":2,"isolation":true},{"index":1,"name":"leave me"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.DeviceBody(s, dev, want)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := array(got, "port_overrides")
	expected := []object{obj(t, `{"port_idx":2,"poe_mode":"future","setting_preference":"manual","lag_idx":1,"isolation":true}`), obj(t, `{"port_idx":1,"name":"leave me"}`), obj(t, `{"port_idx":5,"native_networkconf_id":"opaque/7"}`)}
	if !reflect.DeepEqual(rows, expected) || !reflect.DeepEqual(dev, obj(t, raw)) {
		t.Fatal("lost an override, changed its neighbours or mutated input")
	}
}

func TestRadioResets(t *testing.T) {
	m, _ := Select("11.1.61")
	dev := obj(t, `{"type":"uap","radio_table":[{"radio":"na","maxsta":70,"min_rssi_enabled":true,"radio_caps":123}]}`)
	for _, keep := range []bool{false, true} {
		entry := `{"band":"5-ghz"}`
		if keep {
			entry = `{"band":"5-ghz","minimum-rssi-enabled":true}`
		}
		n, err := tree.Build(models.AP.Root, []byte(`{"ap":{"radios":{"radio":[`+entry+`]}}}`))
		if err != nil {
			t.Fatal(err)
		}
		body, err := m.DeviceBody(nil, dev, n)
		if !keep {
			if !errors.Is(err, ErrDevicePrecondition) || !strings.Contains(err.Error(), "minimum-rssi-enabled") {
				t.Fatalf("boolean deletion: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		rows, err := array(body, "radio_table")
		if err != nil || len(rows) != 1 || string(rows[0]["maxsta"]) != `""` || string(rows[0]["radio_caps"]) != "123" {
			t.Fatalf("radio reset: %v, %v", rows, err)
		}
	}
}

func TestHardwareEntriesCannotBeDeleted(t *testing.T) {
	m, _ := Select("10.6.109")
	s, _ := NewSite("lab", Inventory{})
	for _, raw := range []string{`{"type":"usw","port_overrides":[{"port_idx":1,"name":"keep"}]}`, `{"type":"uap","radio_table":[{"radio":"na","channel":36}]}`} {
		o := obj(t, raw)
		n, _, err := m.Device(s, o)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := m.DeviceBody(s, o, tree.Empty(n.Schema())); err == nil || body != nil {
			t.Errorf("hardware deletion produced body %v: %v", body, err)
		}
	}
}

func TestConverters(t *testing.T) {
	s, _ := NewSite("lab", Inventory{})
	for _, tc := range []struct {
		v                      string
		k                      kind
		leaf, key, model, wire string
		ok                     bool
	}{
		{"9.0.122", radio, "transmit-power-mode", "tx_power_mode", `"disabled"`, `"disabled"`, false},
		{"9.0.122", radio, "minimum-rssi-dbm", "min_rssi", `-67`, `-67`, true},
		{"9.0.122", radio, "minimum-rssi-dbm", "min_rssi", `-66`, `-66`, false},
		{"9.0.122", ap, "band-steering", "bandsteering_mode", `"prefer-5g"`, `"prefer_5g"`, true},
		{"9.4.19", radio, "backup-channel", "backup_channel", `"4.5"`, `4.5`, true},
		{"9.4.19", radio, "backup-channel", "backup_channel", `"2.5"`, `2.5`, false},
		{"9.5.21", radio, "backup-channel", "backup_channel", `"4.5"`, `4.5`, false},
		{"10.3.58", radio, "assisted-roaming-rssi-dbm", "assisted_roaming_rssi", `-80`, `-80`, true},
		{"10.4.57", radio, "assisted-roaming-rssi-dbm", "assisted_roaming_rssi", `-80`, `-80`, false},
		{"10.6.109", network, "vlan", "vlan", `1`, `1`, false},
		{"10.6.109", network, "vlan", "vlan", `4018`, `4018`, true},
		{"10.6.109", network, "vlan", "vlan", `4019`, `4019`, false},
		{"10.6.109", port, "lag-members", "aggregate_members", `[56,57]`, `[56,57]`, false},
		{"10.6.109", profile, "storm-unicast-rate", "stormctrl_ucast_rate", `14880001`, `14880001`, false},
		{"10.6.109", profile, "storm-unicast-level", "stormctrl_ucast_level", `101`, `101`, false},
		{"10.6.109", profile, "authentication-idle-timeout", "dot1x_idle_timeout", `65536`, `65536`, false},
		{"9.1.120", radio, "transmit-power-mode", "tx_power_mode", `"disabled"`, `"disabled"`, true},
		{"9.1.120", port, "lag-members", "aggregate_num_ports", `[3,4,5]`, `3`, true},
		{"9.1.120", port, "lag-members", "aggregate_num_ports", `[3,5]`, `2`, false},
		{"9.2.87", port, "lag-members", "aggregate_members", `[3,5]`, `[3,5]`, true},
		{"9.3.45", radio, "channel", "channel", `"2.5"`, `2.5`, false},
		{"9.4.19", radio, "channel", "channel", `"2.5"`, `2.5`, true},
		{"10.1.89", port, "stp-edge", "stp_edge_state", `"auto"`, `"auto"`, false},
		{"10.2.105", profile, "stp-edge", "stp_edge_state", `"auto"`, `"auto"`, true},
		{"10.3.58", port, "operation", "op_mode", `"routed"`, `"routed"`, false},
		{"10.4.57", port, "operation", "op_mode", `"routed-aggregate"`, `"routed_aggregate"`, true},
		{"10.5.67", profile, "stp-edge", "stp_edge_state", `"auto"`, `"auto"`, false},
		{"10.5.67", port, "stp-edge", "stp_edge_state", `"auto"`, `"auto"`, true},
		{"10.6.109", radio, "band", "radio", `"sub-ghz"`, `"ah"`, false},
		{"11.0.104", radio, "band", "radio", `"sub-ghz"`, `"ah"`, true},
		{"11.0.104", radio, "width-mhz", "ht", `4`, `4`, true},
		{"11.0.104", port, "authentication", "dot1x_ctrl", `"identity"`, `"identity"`, false},
		{"11.1.61", port, "authentication", "dot1x_ctrl", `"identity"`, `"identity"`, false},
	} {
		t.Run(tc.v+"/"+string(tc.k)+"/"+tc.leaf, func(t *testing.T) {
			m, _ := Select(tc.v)
			old := object{}
			want := record{}
			if tc.k == port {
				old["port_idx"] = json.RawMessage(`3`)
				want["index"] = json.Number("3")
			}
			d := json.NewDecoder(strings.NewReader(tc.model))
			d.UseNumber()
			var v any
			if err := d.Decode(&v); err != nil {
				t.Fatal(err)
			}
			want[tc.leaf] = v
			out, err := m.write(s, tc.k, old, want)
			if !tc.ok {
				if err == nil {
					t.Fatal("unsupported write accepted")
				}
				return
			}
			if err != nil || string(out[tc.key]) != tc.wire {
				t.Fatalf("write %s: got %s, %v", tc.key, out[tc.key], err)
			}
			r, w, err := m.read(s, tc.k, out)
			if err != nil || len(w) != 0 || !reflect.DeepEqual(r, want) {
				t.Fatalf("read %v; want %v: %v / %v", r, want, w, err)
			}
		})
	}
}

func TestReferenceAndNetworkGuards(t *testing.T) {
	m, _ := Select("11.1.61")
	o := obj(t, `{"_id":"opaque:X","name":"Main","purpose":"corporate"}`)
	if _, err := NewSite("lab", Inventory{Networks: []object{o, o}}); err == nil {
		t.Fatal("duplicate accepted")
	}
	s, _ := NewSite("lab", Inventory{Networks: []object{o}})
	if _, err := m.Body(s, unifiapi.Networks, o, nil); err == nil {
		t.Fatal("corporate deletion accepted")
	}
	if _, _, err := m.Device(s, obj(t, `{"type":"usw","port_overrides":[{"port_idx":1,"portconf_id":"missing"}]}`)); err == nil {
		t.Fatal("dangling ID accepted")
	}
	for _, p := range []string{"Main", "missing"} {
		got, err := m.write(s, profile, nil, record{"native-network": p})
		if p == "missing" {
			if err == nil {
				t.Fatal("dangling name accepted")
			}
			continue
		}
		if err != nil || got.String("native_networkconf_id") != "opaque:X" {
			t.Fatalf("reference write: %v", err)
		}
	}
}

func TestVersionFloor(t *testing.T) {
	for _, tc := range []struct {
		in, out string
		newer   bool
	}{{"8.9.99", "", false}, {"bad", "", false}, {"9.0.1", "9.0.0", false}, {"10.1.88", "10.1.85", false}, {"10.8.1", "10.6.109", false}, {"11.1.61", "11.1.61", false}, {"11.1.62", "11.1.61", false}, {"11.1.65", "11.1.65", false}, {"11.1.66", "11.1.65", true}} {
		t.Run(tc.in, func(t *testing.T) {
			m, err := Select(tc.in)
			if tc.out == "" {
				if err == nil {
					t.Fatal("accepted unsupported version")
				}
				return
			}
			if err != nil || m.Version() != tc.out || m.Newer != tc.newer {
				t.Fatal(fmt.Sprint(m, err))
			}
		})
	}
}

func TestIdentityPortSurvivesEdit(t *testing.T) {
	m, _ := Select("11.1.61")
	s, _ := NewSite("lab", Inventory{})
	o := obj(t, `{"type":"usw","port_overrides":[{"port_idx":1,"dot1x_ctrl":"identity","dot1x_identity_ulp_user_ids":["unknown"]}]}`)
	n, w, err := m.Device(s, o)
	if err != nil || len(w) != 1 || strings.Contains(string(tree.JSON(n, false)), "authentication") {
		t.Fatalf("identity projection: %v %v", w, err)
	}
	want, err := tree.Build(models.Switch.Root, []byte(`{"switch":{"ports":{"port":[{"index":1,"name":"changed"}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := m.DeviceBody(s, o, want)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := array(out, "port_overrides")
	if err != nil || rows[0].String("dot1x_ctrl") != "identity" || string(rows[0]["dot1x_identity_ulp_user_ids"]) != `["unknown"]` {
		t.Fatal("lost identity fields")
	}
}
