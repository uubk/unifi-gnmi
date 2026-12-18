package state

import (
	"context"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/mapping"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

var deviceFields = fields{{"mac", "mac", schema.String}, {"name", "name", schema.String}, {"model", "model", schema.String}, {"type", "type", schema.String}, {"firmware-version", "version", schema.String}, {"state", "state", schema.Int32}, {"adopted", "adopted", schema.Boolean}, {"desired-configuration-version", "cfgversion", schema.String}, {"acknowledged-configuration-version", "known_cfgversion", schema.String}}
var siteFields = fields{{"name", "name", schema.String}, {"id", "_id", schema.String}, {"description", "desc", schema.String}}

func leaf(name string, b schema.Base) *schema.Node {
	return &schema.Node{Name: name, Kind: schema.Leaf, Type: schema.Type{Base: b}}
}

var Controller = Area{module("controller",
	leaf("network-version", schema.String), leaf("mapping-version", schema.String), leaf("newer-than-supported", schema.Boolean),
	list("site", []string{"name"}, siteFields.nodes(
		leaf("clients", schema.Uint32), leaf("wired-clients", schema.Uint32), leaf("wireless-clients", schema.Uint32),
		list("device", []string{"mac"}, deviceFields.nodes(leaf("configuration-applied", schema.Boolean), uplinkNode())...),
	)...)), readController}

func readController(ctx context.Context, c *unifiapi.Client, site, _ string) (row, error) {
	sites, err := c.Sites(ctx)
	if err != nil {
		return nil, err
	}
	root := row{}
	for _, s := range sites {
		name := s.String("name")
		if name == "" {
			continue
		}
		if site == "" {
			site = name
		}
		r := siteFields.read(s)
		ds, err := c.List(ctx, name, unifiapi.Devices)
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			if d.String("mac") == "" {
				continue
			}
			v := deviceFields.read(d)
			if v["state"] != nil && v["desired-configuration-version"] != nil && v["acknowledged-configuration-version"] != nil {
				v["configuration-applied"] = unifiapi.Applied(d)
			}
			if err := uplink(v, d); err != nil {
				return nil, err
			}
			add(r, "device", v)
		}
		clients, err := c.List(ctx, name, unifiapi.Clients)
		if err != nil {
			return nil, err
		}
		wired, wireless := 0, 0
		for _, client := range clients {
			switch string(client["is_wired"]) {
			case "true":
				wired++
			case "false":
				wireless++
			}
		}
		r["clients"], r["wired-clients"], r["wireless-clients"] = len(clients), wired, wireless
		add(root, "site", r)
	}
	if site == "" {
		site = "default"
	}
	version, err := c.Version(ctx, site)
	if err != nil {
		return nil, err
	}
	m, err := mapping.Select(version)
	if err != nil {
		return nil, err
	}
	root["network-version"], root["mapping-version"], root["newer-than-supported"] = version, m.Version(), m.Newer
	return root, nil
}
