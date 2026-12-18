// Package state serves read-only Network operational data, one module per target kind.
package state

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

//go:generate go run ./generate ../yang

type object = unifiapi.Object
type row map[string]any

type Area struct {
	Schema *schema.Schema
	read   func(context.Context, *unifiapi.Client, string, string) (row, error)
}

func Areas() []Area { return []Area{Controller, Switch, AP} }

// Modules are the schemas of all operational modules.
func Modules() []*schema.Schema {
	out := []*schema.Schema{GatewayOper}
	for _, a := range Areas() {
		out = append(out, a.Schema)
	}
	return out
}

// Read fetches one consistent publication. Device areas use site and mac;
// the controller reads all sites and uses site only for its version probe.
func (a Area) Read(ctx context.Context, c *unifiapi.Client, site, mac string) (*tree.Node, error) {
	r, err := a.read(ctx, c, site, mac)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.Schema.Module, err)
	}
	b, err := json.Marshal(row{a.Schema.Root.Name: r})
	if err != nil {
		return nil, err
	}
	return tree.Build(a.Schema.Root, b)
}

func module(name string, kids ...*schema.Node) *schema.Schema {
	top := name + "-oper"
	return (&schema.Schema{Module: "unifi-" + top, Namespace: "urn:unifi:" + top, Prefix: top, Organization: models.Organization, Revision: "2026-12-03", Description: "Observed state of a UniFi " + name + ".", State: true, Root: &schema.Node{Name: top, Children: kids}}).Bind()
}

// Fields pair an API member with its modeled leaf, preserving raw counter precision.
type field struct {
	name, api string
	base      schema.Base
}
type fields []field

func (f fields) nodes(children ...*schema.Node) []*schema.Node {
	out := make([]*schema.Node, 0, len(f)+len(children))
	for _, v := range f {
		out = append(out, &schema.Node{Name: v.name, Kind: schema.Leaf, Type: schema.Type{Base: v.base}})
	}
	return append(out, children...)
}
func (f fields) read(o object) row {
	r := row{}
	for _, v := range f {
		if raw := o[v.api]; len(raw) > 0 && string(raw) != "null" {
			r[v.name] = raw
		}
	}
	return r
}
func list(name string, keys []string, children ...*schema.Node) *schema.Node {
	return &schema.Node{Name: name, Kind: schema.List, Keys: keys, Children: children}
}
func table(o object, k string) ([]object, error) {
	var result []object
	if raw := o[k]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
	}
	return result, nil
}
func add(r row, name string, item row) { items, _ := r[name].([]row); r[name] = append(items, item) }

var uplinkFields = fields{{"type", "type", schema.String}, {"link-up", "up", schema.Boolean}, {"speed-mbps", "speed", schema.Uint32}, {"local-port", "port_idx", schema.Uint32}, {"remote-mac", "uplink_mac", schema.String}, {"remote-port", "uplink_remote_port", schema.Uint32}, {"remote-name", "uplink_device_name", schema.String}}

func uplinkNode() *schema.Node { return &schema.Node{Name: "uplink", Children: uplinkFields.nodes()} }
func uplink(dst row, src object) error {
	var o object
	if raw := src["uplink"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &o); err != nil {
			return fmt.Errorf("uplink: %w", err)
		}
	}
	if r := uplinkFields.read(o); len(r) > 0 {
		dst["uplink"] = r
	}
	return nil
}

func deviceRead(project func(object, []object) (row, error)) func(context.Context, *unifiapi.Client, string, string) (row, error) {
	return func(ctx context.Context, c *unifiapi.Client, site, mac string) (row, error) {
		d, err := c.Device(ctx, site, mac)
		if err != nil {
			return nil, err
		}
		if mac == "" || d.String("mac") != mac {
			return nil, fmt.Errorf("response does not identify target %q", mac)
		}
		// Network retains the last tables offline. Publish an empty tree so
		// subscribers get deletes without waiting for the clients request.
		if !unifiapi.Connected(d) {
			return row{}, nil
		}
		clients, err := c.List(ctx, site, unifiapi.Clients)
		if err != nil {
			return nil, err
		}
		return project(d, clients)
	}
}
