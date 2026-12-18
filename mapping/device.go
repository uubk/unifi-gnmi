package mapping

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type deviceShape struct {
	root, child          kind
	container, list, key string
}

var ErrDevicePrecondition = errors.New("device configuration precondition")

func (m Mapper) ForSwitch(mac string, settings []unifiapi.Object) (Mapper, error) {
	for _, o := range settings {
		if o.String("key") != "global_switch" {
			continue
		}
		var exclusions []string
		if raw := o["switch_exclusions"]; raw != nil {
			if err := json.Unmarshal(raw, &exclusions); err != nil {
				return m, fmt.Errorf("switch exclusions: %w", err)
			}
		}
		m.inheritsSwitch = true
		for _, excluded := range exclusions {
			if strings.EqualFold(mac, excluded) {
				m.inheritsSwitch = false
				break
			}
		}
		break
	}
	return m, nil
}

func shape(o object) (deviceShape, error) {
	switch o.String("type") {
	case "usw":
		return deviceShape{sw, port, "ports", "port", "index"}, nil
	case "uap":
		return deviceShape{ap, radio, "radios", "radio", "band"}, nil
	default:
		return deviceShape{}, fmt.Errorf("unsupported device type %q", o.String("type"))
	}
}
func array(o object, key string) ([]object, error) {
	if o[key] == nil {
		return nil, nil
	}
	var a []object
	if err := json.Unmarshal(o[key], &a); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return a, nil
}

type row struct {
	wire   object
	model  record
	stored bool
}

func (m Mapper) rows(s *Site, d deviceShape, o object) ([]row, []string, error) {
	a, err := array(o, string(d.child))
	if err != nil {
		return nil, nil, err
	}
	var rows []row
	var warnings []string
	seen := map[string]bool{}
	for _, wire := range a {
		r, w, err := m.read(s, d.child, wire)
		if err != nil {
			return nil, nil, err
		}
		warnings = append(warnings, w...)
		if key := r[d.key]; key != nil {
			v := fmt.Sprint(key)
			if seen[v] {
				return nil, nil, fmt.Errorf("duplicate %s %s", d.list, v)
			}
			seen[v] = true
		} else if len(w) == 0 {
			return nil, nil, fmt.Errorf("missing %s in %s", d.key, d.child)
		}
		rows = append(rows, row{wire, r, true})
	}
	if d.child == port {
		hardware, err := array(o, "port_table")
		if err != nil {
			return nil, nil, err
		}
		for _, p := range hardware {
			wire := object{"port_idx": p["port_idx"]}
			r, _, err := m.read(s, port, wire)
			if err != nil || r[d.key] == nil {
				return nil, nil, fmt.Errorf("invalid port_table index")
			}
			v := fmt.Sprint(r[d.key])
			if !seen[v] {
				rows = append(rows, row{wire, r, false})
				seen[v] = true
			}
		}
	}
	return rows, warnings, nil
}

func (m Mapper) Device(site *Site, o unifiapi.Object) (*tree.Node, []string, error) {
	d, err := shape(o)
	if err != nil {
		return nil, nil, err
	}
	root, warnings, err := m.read(site, d.root, o)
	if err != nil {
		return nil, nil, err
	}
	rows, w, err := m.rows(site, d, o)
	if err != nil {
		return nil, nil, err
	}
	warnings = append(warnings, w...)
	var entries []record
	for _, row := range rows {
		if row.model[d.key] != nil {
			entries = append(entries, row.model)
		}
	}
	if len(entries) > 0 {
		root[d.container] = record{d.list: entries}
	}
	n, err := build(d.root.model(), root)
	return n, warnings, err
}

func (m Mapper) DeviceBody(site *Site, o unifiapi.Object, n *tree.Node) (unifiapi.Object, error) {
	d, err := shape(o)
	if err != nil {
		return nil, err
	}
	if n == nil || n.Schema() != d.root.model() {
		return nil, fmt.Errorf("expected %s tree", d.root)
	}
	want, err := wanted(n)
	if err != nil {
		return nil, err
	}
	entries := map[string]record{}
	if container, ok := want[d.container].(map[string]any); ok {
		if a, ok := container[d.list].([]any); ok {
			for _, v := range a {
				r := v.(map[string]any)
				entries[fmt.Sprint(r[d.key])] = r
			}
		}
	}
	delete(want, d.container)
	out, err := m.write(site, d.root, o, want)
	if err != nil {
		return nil, err
	}
	rows, _, err := m.rows(site, d, o)
	if err != nil {
		return nil, err
	}
	var all []object
	changed := false
	for _, row := range rows {
		if row.model[d.key] == nil {
			all = append(all, row.wire)
			continue
		}
		key := fmt.Sprint(row.model[d.key])
		r := entries[key]
		delete(entries, key)
		if r == nil {
			return nil, fmt.Errorf("cannot delete hardware %s %s", d.list, key)
		}
		body, err := m.write(site, d.child, row.wire, r)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", d.list, key, err)
		}
		edited := !reflect.DeepEqual(body, row.wire)
		changed = changed || edited
		if edited || row.stored {
			all = append(all, body)
		}
	}
	if len(entries) > 0 {
		return nil, fmt.Errorf("cannot configure a %s absent from this device", d.list)
	}
	if changed {
		out[string(d.child)], err = json.Marshal(all)
	}
	return out, err
}
