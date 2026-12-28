package mapping

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type Inventory struct{ Networks, Profiles, SSIDs, Groups, RadiusProfiles, Settings []unifiapi.Object }
type Site struct {
	name         string
	settings     []object
	byID, byName map[unifiapi.Resource]map[string]object
}

func NewSite(name string, i Inventory) (*Site, error) {
	s := &Site{name: name, byID: map[unifiapi.Resource]map[string]object{}, byName: map[unifiapi.Resource]map[string]object{}}
	s.settings = i.Settings
	for r, objs := range map[unifiapi.Resource][]object{unifiapi.Networks: i.Networks, unifiapi.PortProfiles: i.Profiles, unifiapi.WLANs: i.SSIDs, unifiapi.APGroups: i.Groups, unifiapi.RadiusProfiles: i.RadiusProfiles} {
		s.byID[r], s.byName[r] = map[string]object{}, map[string]object{}
		for _, o := range objs {
			id, n := o.String("_id"), o.String("name")
			if id == "" || n == "" {
				return nil, fmt.Errorf("site %s: %s needs an ID and name", name, r)
			}
			if s.byID[r][id] != nil || s.byName[r][n] != nil {
				return nil, fmt.Errorf("site %s: duplicate %s name %q or ID %q", name, r, n, id)
			}
			s.byID[r][id], s.byName[r][n] = o, o
		}
	}
	return s, nil
}

func (m Mapper) Controller(sites ...*Site) (*tree.Node, []string, error) {
	var entries []record
	var warnings []string
	root := record{}
	for siteIndex, s := range sites {
		entry := record{"name": s.name}
		local := record{}
		for _, o := range s.settings {
			k := kind(o.String("key"))
			definition, ok := settings[k]
			if !ok || k.global() && siteIndex != 0 {
				continue
			}
			v, w, err := m.read(s, k, o)
			if err != nil {
				return nil, nil, err
			}
			warnings = append(warnings, w...)
			if len(v) > 0 {
				dest := local
				if k.global() {
					dest = root
				}
				dest[definition.container] = v
			}
		}
		if len(local) > 0 {
			entry["settings"] = local
		}
		for plural, r := range resources {
			k := kinds[r]
			var objects []record
			for _, n := range slices.Sorted(maps.Keys(s.byName[r])) {
				o, w, err := m.read(s, k, s.byName[r][n])
				if err != nil {
					return nil, nil, fmt.Errorf("site %s, %s %q: %w", s.name, r, n, err)
				}
				warnings = append(warnings, w...)
				objects = append(objects, o)
			}
			if len(objects) > 0 {
				entry[plural] = record{k.model().Name: objects}
			}
		}
		entries = append(entries, entry)
	}
	if len(entries) > 0 {
		root["sites"] = record{"site": entries}
	}
	n, err := build(models.Controller.Root, root)
	return n, warnings, err
}

// MergeBody supplies explicit resets because a PUT preserves every omitted field.
func (m Mapper) MergeBody(r unifiapi.Resource, from, to unifiapi.Object) (unifiapi.Object, error) {
	if from == nil || to == nil {
		return to, nil
	}
	k := kinds[r]
	if r == unifiapi.Settings {
		k = kind(from.String("key"))
	}
	return m.merge(k, from, to)
}

func (m Mapper) merge(k kind, from, to object) (object, error) {
	out := maps.Clone(to)
	for key := range from {
		if _, ok := out[key]; ok {
			continue
		}
		for _, x := range fields(k) {
			if x.key != key || !m.active(x) {
				continue
			}
			n := k.model().Child(x.leaf)
			switch {
			case len(n.Defaults) > 0:
				v, e := m.scalar(nil, k, x, n, n.Defaults[0], true)
				if e != nil {
					return nil, e
				}
				out[key], e = json.Marshal(v)
				if e != nil {
					return nil, e
				}
			case n.Kind == schema.LeafList, k == radius && strings.HasSuffix(key, "_servers"), key == "private_preshared_keys":
				out[key] = json.RawMessage(`[]`)
			case x.ref != "" || x.leaf == "vlan" || k == profile && x.leaf == "name" || settingAllowsEmpty(k, n):
				out[key] = json.RawMessage(`""`)
			}
			break
		}
		if out[key] == nil {
			return nil, fmt.Errorf("cannot clear field %q", key)
		}
	}
	return out, nil
}

// CheckResets validates removals before any operation in the Set takes effect.
func (m Mapper) CheckResets(r unifiapi.Resource, before, after *tree.Node) error {
	_, deletes := tree.Leaves(before, after, tree.Top(before.Schema()))
	if len(deletes) == 0 {
		return nil
	}
	removed := object{}
	k := kinds[r]
	if r == unifiapi.Settings {
		k = kind(SettingKey(before.Schema().Name))
	}
	for _, p := range deletes {
		if k == ssid && p.Schema() == ssid.model().Child("passphrase") && noOwnPassphrase(after) {
			continue
		}
		for _, x := range fields(k) {
			if m.active(x) && x.leaf == p.Schema().Name {
				removed[x.key] = nil
				break
			}
		}
	}
	_, err := m.merge(k, removed, object{})
	return err
}

func noOwnPassphrase(entry *tree.Node) bool {
	if entry == nil {
		return false
	}
	w, err := wanted(entry)
	return err == nil && (w["private-keys-enabled"] == true || w["security"] == "wpa-enterprise")
}

// Body translates one controller list entry. A nil original is a create, a nil
// entry is a delete. Call again with refreshed references after dependent creates.
func (m Mapper) Body(site *Site, r unifiapi.Resource, old unifiapi.Object, entry *tree.Node) (unifiapi.Object, error) {
	if r == unifiapi.Settings {
		if entry == nil {
			return nil, fmt.Errorf("setting containers cannot be deleted")
		}
		k := kind(SettingKey(entry.Schema().Name))
		if k == "" {
			return nil, fmt.Errorf("unknown setting container")
		}
		w, err := wanted(entry)
		if err != nil {
			return nil, err
		}
		return m.write(site, k, old, w)
	}
	k, ok := kinds[r]
	if !ok {
		return nil, fmt.Errorf("unsupported resource %s", r)
	}
	var out object
	if entry != nil {
		if entry.Schema() != k.model() || entry.Keys()["name"] == "" {
			return nil, fmt.Errorf("expected a %s entry", r)
		}
		if old != nil && old.String("name") != entry.Keys()["name"] {
			return nil, fmt.Errorf("a rename requires delete and create")
		}
		w, err := wanted(entry)
		if err != nil {
			return nil, err
		}
		out, err = m.write(site, k, old, w)
		if err != nil {
			return nil, err
		}
	}
	if k == network && !reflect.DeepEqual(old, out) && ((old != nil && old.String("purpose") != "vlan-only") || (out != nil && out.String("purpose") != "vlan-only")) {
		return nil, fmt.Errorf("only vlan-only networks are writable")
	}
	return out, nil
}
