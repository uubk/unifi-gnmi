package models

import "github.com/uubk/gnxi-kit/v2/schema"

// Gateway is the configuration of the gateway itself, served beside the
// controller configuration at the empty target.
var Gateway = (&schema.Schema{
	Module: "unifi-gnmi-gateway", Namespace: "urn:unifi:gnmi-gateway", Prefix: "ugg",
	Organization: Organization, Revision: "2026-12-07",
	Description: "The UniFi controller and the polling of its adopted devices.",
	Root: container("gateway",
		container("controller", str("url"), str("username"), str("cert-sha256"), str("ca"),
			&schema.Node{Name: "api-key", Kind: schema.Leaf, Type: schema.Type{Base: schema.String}, Help: "The controller API key, stored as api-key.controller in the secrets and read as redacted"},
			&schema.Node{Name: "password", Kind: schema.Leaf, Type: schema.Type{Base: schema.String}, Help: "The password of username, stored as password.controller in the secrets and read as redacted"}),
		str("discovery-poll"),
		container("defaults", pollingLeaves()...),
		&schema.Node{Name: "target", Kind: schema.List, Keys: []string{"name"}, Children: append([]*schema.Node{leaf("name", schema.MACAddress)}, pollingLeaves()...)},
	),
}).Bind()

func pollingLeaves() []*schema.Node {
	return []*schema.Node{str("reread"), str("state-poll"), str("provision-timeout"), boolean("allow-uplink-edits")}
}
