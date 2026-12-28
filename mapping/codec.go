package mapping

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type object = unifiapi.Object
type record map[string]any

func build(s *schema.Node, r record) (*tree.Node, error) {
	b, err := json.Marshal(record{s.Name: r})
	if err != nil {
		return nil, err
	}
	return tree.Build(s, b)
}
func wanted(n *tree.Node) (record, error) {
	var out record
	d := json.NewDecoder(bytes.NewReader(tree.JSON(n, false)))
	d.UseNumber()
	err := d.Decode(&out)
	return out, err
}

var errUnrepresentable = errors.New("value not representable")

func (m Mapper) scalar(site *Site, k kind, x field, n *schema.Node, v any, write bool) (any, error) {
	s, ok := v.(string)
	if !ok {
		switch val := v.(type) {
		case json.Number:
			s = val.String()
		case bool:
			s = strconv.FormatBool(val)
		default:
			return nil, errUnrepresentable
		}
	}
	if x.ref != "" {
		if !ok {
			return nil, errUnrepresentable
		}
		if !write && s == "" {
			return nil, nil
		}
		if write {
			if o := site.byName[x.ref][s]; o != nil {
				return o.String("_id"), nil
			}
		} else if o := site.byID[x.ref][s]; o != nil {
			return o.String("name"), nil
		}
		return nil, fmt.Errorf("%s: unresolved %s reference %q", x.leaf, x.ref, s)
	}
	if n.Type.Base == schema.Enum {
		for _, val := range n.Type.Enum {
			wire, supported := m.enumWire(k, x.leaf, val)
			if supported {
				if write && s == val {
					return wire, nil
				}
				if !write && s == wire {
					return val, nil
				}
			}
		}
		return nil, errUnrepresentable
	}
	switch x.leaf {
	case "channel", "backup-channel", "transmit-power-dbm":
		if s == "auto" {
			return s, nil
		}
		if x.leaf != "transmit-power-dbm" && !m.channel(x.leaf, s) {
			return nil, errUnrepresentable
		}
		if x.leaf == "transmit-power-dbm" {
			p, err := strconv.ParseUint(s, 10, 32)
			if err != nil {
				return nil, errUnrepresentable
			}
			s = strconv.FormatUint(p, 10)
		}
		if write {
			return json.Number(s), nil
		}
		return s, nil
	case "width-mhz":
		if !slices.Contains([]string{"20", "40", "80", "160", "240", "320", "1080", "2160", "4320"}, s) && !(m.minor() >= 1100 && slices.Contains([]string{"1", "2", "4", "8"}, s)) {
			return nil, errUnrepresentable
		}
	case "speed-mbps":
		if !slices.Contains([]string{"10", "100", "1000", "2500", "5000", "10000", "20000", "25000", "40000", "50000", "100000"}, s) {
			return nil, errUnrepresentable
		}
	}
	c, err := n.Type.Canonical(s)
	if err != nil {
		return nil, errUnrepresentable
	}
	switch n.Type.Base {
	case schema.Int32, schema.Uint32:
		if min, max := x.bounds(); max != 0 {
			i, _ := strconv.ParseInt(c, 10, 64)
			if i < int64(min) || i > int64(max) {
				return nil, errUnrepresentable
			}
		}
		// Network 10.6.109 stores the remote syslog port as text, unlike SMTP.
		if write && k == "rsyslogd" && x.key == "port" {
			return c, nil
		}
		return json.Number(c), nil
	case schema.Boolean:
		return c == "true", nil
	default:
		if !ok {
			return nil, errUnrepresentable
		}
		return c, nil
	}
}

func (m Mapper) convert(site *Site, k kind, x field, o object, v any, write bool) (any, error) {
	n := k.model().Child(x.leaf)
	if x.key == "aggregate_num_ports" {
		var start int
		if err := json.Unmarshal(o["port_idx"], &start); err != nil {
			return nil, fmt.Errorf("aggregation without port index: %w", err)
		}
		if write {
			a, ok := v.([]any)
			if !ok || len(a) < 1 || len(a) > 8 {
				return nil, errUnrepresentable
			}
			indices := make([]int, len(a))
			for i, p := range a {
				j, err := strconv.Atoi(fmt.Sprint(p))
				if err != nil {
					return nil, errUnrepresentable
				}
				indices[i] = j
			}
			slices.Sort(indices)
			for i, p := range indices {
				if p != start+i {
					return nil, fmt.Errorf("legacy LAG needs contiguous ports beginning at %d", start)
				}
			}
			return len(a), nil
		}
		count, err := strconv.Atoi(fmt.Sprint(v))
		if err != nil || count < 1 || count > 8 {
			return nil, errUnrepresentable
		}
		members := make([]any, count)
		for i := range members {
			members[i] = json.Number(strconv.Itoa(start + i))
		}
		return members, nil
	}
	if k == radius && strings.HasSuffix(x.key, "_servers") {
		return radiusServers(v, write)
	}
	if x.key == "private_preshared_keys" {
		return m.privateKeys(site, v, write)
	}
	if n.Kind != schema.LeafList {
		return m.scalar(site, k, x, n, v, write)
	}
	a, ok := v.([]any)
	if !ok {
		return nil, errUnrepresentable
	}
	if len(a) == 0 {
		return nil, nil
	}
	out := make([]any, len(a))
	for i, p := range a {
		value, err := m.scalar(site, k, x, n, p, write)
		if err != nil {
			return nil, err
		}
		if value == nil {
			return nil, errUnrepresentable
		}
		out[i] = value
	}
	return out, nil
}

// An SSID with private keys enabled keeps a placeholder in x_passphrase and admits only its
// private keys (Network 11.1.65), and a WPA Enterprise SSID ignores x_passphrase but cannot
// clear it, so neither has a passphrase of its own that is read or written.
func (m Mapper) read(site *Site, k kind, o object) (record, []string, error) {
	out := record{}
	var warnings []string
	for _, x := range fields(k) {
		raw := o[x.key]
		if !m.active(x) || k == sw && m.inheritsSwitch && slices.Contains(inheritedFields, x) || len(raw) == 0 || string(raw) == "null" || string(raw) == `""` {
			continue
		}
		if k == ssid && x.leaf == "passphrase" && (string(o["private_preshared_keys_enabled"]) == "true" || o.String("security") == "wpaeap") {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var val any
		if err := dec.Decode(&val); err != nil {
			return nil, nil, fmt.Errorf("%s.%s: invalid JSON", k, x.key)
		}
		v, err := m.convert(site, k, x, o, val, false)
		if errors.Is(err, errUnrepresentable) {
			warnings = append(warnings, fmt.Sprintf("%s.%s: %s", k, x.key, errUnrepresentable))
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if v != nil {
			out[x.leaf] = v
		}
	}
	return out, warnings, nil
}

// write compares the projections, not the wire documents: an unrecognised or
// empty wire value omitted on read survives an unrelated edit.
func (m Mapper) write(site *Site, k kind, old object, want record) (object, error) {
	before, _, err := m.read(site, k, old)
	if err != nil {
		return nil, err
	}
	out := maps.Clone(old)
	if out == nil {
		out = object{}
	}
	active := map[string]bool{}
	for _, x := range fields(k) {
		if !m.active(x) {
			continue
		}
		active[x.leaf] = true
		v := want[x.leaf]
		if k == ssid && x.leaf == "passphrase" && want["private-keys-enabled"] == true {
			if v != nil {
				return nil, errors.New("an SSID with private keys has no passphrase of its own; give it as a private key")
			}
			continue
		}
		if k == ssid && x.leaf == "passphrase" && want["security"] == "wpa-enterprise" {
			if v != nil {
				return nil, errors.New("a WPA Enterprise SSID has no passphrase of its own")
			}
			continue
		}
		if reflect.DeepEqual(before[x.leaf], v) {
			continue
		}
		if k == sw || k == ap || k == radio {
			if k == sw && m.inheritsSwitch && slices.Contains(inheritedFields, x) {
				return nil, fmt.Errorf("%w: %s inherits site switching settings", ErrDevicePrecondition, x.leaf)
			}
			if (x.leaf == "led-color" || x.leaf == "led-brightness") && old[x.key] == nil {
				return nil, fmt.Errorf("%w: device does not advertise %s", ErrDevicePrecondition, x.leaf)
			}
			if v == nil {
				switch x.key {
				case "name", "snmp_location", "snmp_contact", "dot1x_fallback_networkconf_id", "radiusprofile_id", "maxsta":
					out[x.key] = json.RawMessage(`""`)
					continue
				default:
					return nil, fmt.Errorf("%w: cannot clear %s", ErrDevicePrecondition, x.leaf)
				}
			}
		}
		if v == nil {
			delete(out, x.key)
			continue
		}
		wire, err := m.convert(site, k, x, old, v, true)
		if err != nil {
			return nil, fmt.Errorf("%s.%s on %s: %w", k, x.leaf, m.Version(), err)
		}
		out[x.key], err = json.Marshal(wire)
		if err != nil {
			return nil, err
		}
	}
	for key := range want {
		if !active[key] {
			return nil, fmt.Errorf("%s.%s unavailable on %s", k, key, m.Version())
		}
	}
	return out, nil
}

// radiusServers translates a RADIUS profile's server array. A server has no
// unmodelled fields, so a write replaces the whole array.
func radiusServers(v any, write bool) (any, error) {
	if write {
		c, ok := v.(map[string]any)
		if !ok {
			return nil, errUnrepresentable
		}
		list, _ := c["server"].([]any)
		out := make([]any, 0, len(list))
		for _, e := range list {
			s, ok := e.(map[string]any)
			if !ok {
				return nil, errUnrepresentable
			}
			wire := map[string]any{"ip": s["address"], "x_secret": s["secret"]}
			if s["secret"] == nil {
				wire["x_secret"] = ""
			}
			if p, ok := s["port"]; ok {
				wire["port"] = p
			}
			out = append(out, wire)
		}
		return out, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errUnrepresentable
	}
	var out []any
	for _, e := range list {
		s, ok := e.(map[string]any)
		if !ok {
			return nil, errUnrepresentable
		}
		ip, ok := s["ip"].(string)
		if !ok || ip == "" {
			return nil, errUnrepresentable
		}
		r := map[string]any{"address": ip}
		switch p := s["port"].(type) {
		case json.Number:
			r["port"] = p
		case string:
			if p != "" {
				if _, err := strconv.ParseUint(p, 10, 16); err != nil {
					return nil, errUnrepresentable
				}
				r["port"] = json.Number(p)
			}
		case nil:
		default:
			return nil, errUnrepresentable
		}
		if secret, _ := s["x_secret"].(string); secret != "" {
			r["secret"] = secret
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return map[string]any{"server": out}, nil
}

// privateKeys groups an SSID's private keys by network. Network entries carry
// only a network and a password, so a key has no identity besides its value.
func (m Mapper) privateKeys(site *Site, v any, write bool) (any, error) {
	network := ref("network", "networkconf_id", unifiapi.Networks)
	if write {
		c, ok := v.(map[string]any)
		if !ok {
			return nil, errUnrepresentable
		}
		list, _ := c["network"].([]any)
		out := []any{}
		for _, e := range list {
			n, ok := e.(map[string]any)
			if !ok {
				return nil, errUnrepresentable
			}
			id, err := m.scalar(site, ssid, network, nil, n["name"], true)
			if err != nil {
				return nil, err
			}
			keys, _ := n["passphrase"].([]any)
			for _, key := range keys {
				out = append(out, map[string]any{"networkconf_id": id, "password": key})
			}
		}
		return out, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errUnrepresentable
	}
	var order []string
	keys := map[string][]any{}
	for _, e := range list {
		w, ok := e.(map[string]any)
		if !ok {
			return nil, errUnrepresentable
		}
		key, _ := w["password"].(string)
		name, err := m.scalar(site, ssid, network, nil, w["networkconf_id"], false)
		if err != nil {
			return nil, err
		}
		if key == "" || name == nil {
			return nil, errUnrepresentable
		}
		n := name.(string)
		if keys[n] == nil {
			order = append(order, n)
		}
		keys[n] = append(keys[n], key)
	}
	if len(order) == 0 {
		return nil, nil
	}
	out := make([]any, len(order))
	for i, n := range order {
		out[i] = map[string]any{"name": n, "passphrase": keys[n]}
	}
	return map[string]any{"network": out}, nil
}
