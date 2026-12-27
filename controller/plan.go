package controller

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/mapping"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type key struct {
	site string
	r    resource
	name string
}
type operation struct {
	key
	before object
	want   *tree.Node
}

func identityField(r resource) string {
	if r == unifiapi.Settings {
		return "key"
	}
	return "name"
}

func entries(n *tree.Node, globalSite string) (map[string]*tree.Node, map[key]*tree.Node) {
	sites := map[string]*tree.Node{}
	entries := map[key]*tree.Node{}
	for _, coll := range n.Children() {
		if k := mapping.SettingKey(coll.Schema().Name); k != "" {
			entries[key{globalSite, unifiapi.Settings, k}] = coll
			continue
		}
		for _, list := range coll.Children() {
			for _, site := range list.Children() {
				name := site.Keys()["name"]
				sites[name] = site
				for _, coll := range site.Children() {
					if coll.Schema().Name == "settings" {
						for _, g := range coll.Children() {
							entries[key{name, unifiapi.Settings, mapping.SettingKey(g.Schema().Name)}] = g
						}
						continue
					}
					r := mapping.Resource(coll.Schema().Name)
					for _, list := range coll.Children() {
						for _, e := range list.Children() {
							entries[key{name, r, e.Keys()["name"]}] = e
						}
					}
				}
			}
		}
	}
	return sites, entries
}

// Create in dependency order, update, then delete in reverse dependency order.
func rank(op operation) int {
	i := slices.Index(resources, op.r)
	switch {
	case op.want == nil:
		return 2*len(resources) - i
	case op.before == nil:
		return i
	default:
		return len(resources)
	}
}

// Validate references against the final names. No wire ID is needed until
// execution, so names also stand in for IDs of not-yet-created objects.
func (i *inventory) references(site string, entries map[key]*tree.Node) error {
	cat := catalog{}
	for k := range entries {
		if k.site == site && (k.r == unifiapi.Networks || k.r == unifiapi.APGroups || k.r == unifiapi.RadiusProfiles) {
			name, _ := json.Marshal(k.name)
			cat[k.r] = append(cat[k.r], object{"name": name, "_id": name})
		}
	}
	index, err := cat.index(site)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	for k, n := range entries {
		if k.site == site && (k.r == unifiapi.PortProfiles || k.r == unifiapi.WLANs || k.r == unifiapi.Settings) {
			if _, err := i.m.Body(index, k.r, nil, n); err != nil {
				return status.Errorf(codes.InvalidArgument, "site %q, %s %q: %v", site, k.r, k.name, err)
			}
		}
	}
	return nil
}

func (i *inventory) plan(want *tree.Node) ([]operation, error) {
	if want == nil || want.Schema() != models.Controller.Root {
		return nil, status.Error(codes.InvalidArgument, "expected controller configuration")
	}
	was, old := entries(i.root, i.globalSite)
	now, next := entries(want, i.globalSite)
	for name, s := range i.sites {
		if !targetutil.Same(was[name], now[name]) {
			if err := s.writable(); err != nil {
				return nil, err
			}
			if err := i.references(name, next); err != nil {
				return nil, err
			}
		}
	}
	if !maps.EqualFunc(was, now, func(_, _ *tree.Node) bool { return true }) {
		return nil, status.Error(codes.InvalidArgument, "sites cannot be created or deleted")
	}
	all := maps.Clone(old)
	maps.Copy(all, next)
	var ops []operation
	for k := range all {
		if old[k] != nil && next[k] != nil && bytes.Equal(tree.JSON(old[k], false), tree.JSON(next[k], false)) {
			continue
		}
		op := operation{key: k, want: next[k]}
		s := i.sites[k.site]
		if s == nil {
			return nil, status.Error(codes.FailedPrecondition, "no site for setting")
		}
		if err := s.writable(); err != nil {
			return nil, err
		}
		for _, o := range s.objects[k.r] {
			if o.String(identityField(k.r)) == k.name {
				op.before = o
				break
			}
		}
		if op.want == nil && op.before != nil && string(op.before["attr_no_delete"]) == "true" {
			return nil, status.Errorf(codes.FailedPrecondition, "built-in %s %q cannot be deleted", k.r, k.name)
		}
		if k.r == unifiapi.Settings {
			if op.before == nil {
				return nil, status.Errorf(codes.FailedPrecondition, "setting %q is unavailable", k.name)
			}
			if op.want == nil {
				op.want = tree.Empty(old[k].Schema())
			}
		}
		if old[k] != nil && op.want != nil {
			if err := i.m.CheckResets(k.r, old[k], op.want); err != nil {
				return nil, status.Errorf(codes.FailedPrecondition, "%s %q: %v", k.r, k.name, err)
			}
		}
		ops = append(ops, op)
	}
	slices.SortFunc(ops, func(a, b operation) int {
		return cmp.Or(rank(a)-rank(b), cmp.Compare(a.site, b.site), cmp.Compare(a.r, b.r), cmp.Compare(a.name, b.name))
	})
	return ops, nil
}

// Device overrides are outside the controller tree and survive a controller Set.
func (c *Target) checkPortReferences(ctx context.Context, ops []operation) error {
	bySite := map[string][]operation{}
	for _, op := range ops {
		if op.want == nil && (op.r == unifiapi.Networks || op.r == unifiapi.PortProfiles) {
			bySite[op.site] = append(bySite[op.site], op)
		}
	}
	for site, deletions := range bySite {
		devices, err := c.api.List(ctx, site, unifiapi.Devices)
		if err != nil {
			return targetutil.Error(err)
		}
		for _, d := range devices {
			var rows []object
			if raw := d["port_overrides"]; raw != nil && json.Unmarshal(raw, &rows) != nil {
				return status.Error(codes.FailedPrecondition, "cannot read port overrides")
			}
			for _, row := range rows {
				for k, v := range row {
					r := unifiapi.Networks
					var ids []string
					switch {
					case k == "portconf_id" || strings.HasSuffix(k, "networkconf_id"):
						if k == "portconf_id" {
							r = unifiapi.PortProfiles
						}
						var id string
						err = json.Unmarshal(v, &id)
						ids = []string{id}
					case strings.HasSuffix(k, "networkconf_ids"):
						err = json.Unmarshal(v, &ids)
					default:
						continue
					}
					if err != nil {
						return status.Errorf(codes.FailedPrecondition, "cannot read port reference %q", k)
					}
					for _, op := range deletions {
						if op.r == r && slices.Contains(ids, op.before.String("_id")) {
							return status.Errorf(codes.FailedPrecondition, "%s %q is referenced by device %s", r, op.name, d.String("mac"))
						}
					}
				}
			}
		}
	}
	return nil
}
