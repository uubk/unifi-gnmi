// Package models describes the configuration of the three UniFi targets.
package models

import "github.com/uubk/gnxi-kit/v2/schema"

//go:generate go run ./generate ../yang

const Organization = "unifi-gnmi"

func All() []*schema.Schema { return []*schema.Schema{Controller, Switch, AP, Gateway} }

func module(name, prefix string, root *schema.Node) *schema.Schema {
	return (&schema.Schema{Module: "unifi-" + name, Namespace: "urn:unifi:" + name, Prefix: prefix, Organization: Organization, Revision: "2026-12-28", Description: "Configuration of a UniFi " + name + ".", Root: root}).Bind()
}
func container(name string, kids ...*schema.Node) *schema.Node {
	return &schema.Node{Name: name, Children: kids}
}
func collection(plural, singular string, key *schema.Node, kids ...*schema.Node) *schema.Node {
	return container(plural, &schema.Node{Name: singular, Kind: schema.List, Keys: []string{key.Name}, Children: append([]*schema.Node{key}, kids...)})
}
func leaf(name string, base schema.Base) *schema.Node {
	return &schema.Node{Name: name, Kind: schema.Leaf, Type: schema.Type{Base: base}}
}
func str(n string) *schema.Node     { return leaf(n, schema.String) }
func uint(n string) *schema.Node    { return leaf(n, schema.Uint32) }
func boolean(n string) *schema.Node { return leaf(n, schema.Boolean) }
func enum(n string, values ...string) *schema.Node {
	x := leaf(n, schema.Enum)
	x.Type.Enum = values
	return x
}
func many(n *schema.Node) *schema.Node { n.Kind = schema.LeafList; return n }
func secret(n string) *schema.Node     { x := str(n); x.Secret = true; return x }

var Controller = module("controller", "uc", controllerConfig(collection("sites", "site", str("name"), siteSettings(),
	collection("networks", "network", str("name"), uint("vlan"), boolean("vlan-enabled"), boolean("enabled"), enum("purpose", "corporate", "guest", "remote-user-vpn", "site-vpn", "vlan-only", "vpn-client", "wan")),
	collection("port-profiles", "port-profile", str("name"), settings(false)...),
	collection("ssids", "ssid", str("name"), boolean("enabled"), str("network"), enum("security", "open", "wpa-personal", "wep", "wpa-enterprise", "osen"), enum("wpa-mode", "auto", "wpa1", "wpa2"), boolean("wpa3"), boolean("wpa3-transition"), secret("passphrase"), boolean("hidden"), many(enum("bands", "2.4-ghz", "5-ghz", "6-ghz")), enum("ap-group-mode", "all", "groups", "devices"), many(str("ap-groups")), boolean("private-keys-enabled"), collection("private-keys", "network", str("name"), many(secret("passphrase"))), str("radius-profile"), boolean("radius-mac-authentication"), enum("radius-mac-format", "none-lower", "hyphen-lower", "colon-lower", "none-upper", "hyphen-upper", "colon-upper")),
	collection("ap-groups", "ap-group", str("name"), many(leaf("device-macs", schema.MACAddress))),
	collection("radius-profiles", "radius-profile", str("name"), boolean("wired-vlans"), enum("wireless-vlans", "disabled", "optional", "required"), boolean("accounting"), radiusServers("authentication-servers"), radiusServers("accounting-servers")),
)))

func radiusServers(name string) *schema.Node {
	address := str("address")
	address.Type.Pattern = `(([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])\.){3}([0-9]|[1-9][0-9]|1[0-9]{2}|2[0-4][0-9]|25[0-5])`
	c := collection(name, "server", address, number("port", 1, 65535), secret("secret"))
	// The controller tries the servers in order (the primary first, per the Terraform and Pulumi providers; Ubiquiti does not document it).
	c.Children[0].UserOrdered = true
	return c
}

var Switch = module("switch", "usw", container("switch", append(deviceLeaves(), enum("spanning-tree", "stp", "rstp", "disabled"), switchPriority(), boolean("jumbo-frames"), boolean("flow-control"), boolean("port-authentication"), str("fallback-network"), str("radius-profile"), collection("ports", "port", uint("index"), append([]*schema.Node{str("name"), str("profile")}, settings(true)...)...))...))

func switchPriority() *schema.Node {
	n := uint("stp-priority")
	for p := int64(0); p <= 61440; p += 4096 {
		n.Type.Ranges = append(n.Type.Ranges, schema.Range{Min: p, Max: p})
	}
	return n
}

var AP = module("ap", "uap", container("ap", append(deviceLeaves(), enum("outdoor-mode", "default", "on", "off"), boolean("mesh"), enum("band-steering", "off", "equal", "prefer-5g"), boolean("airtime-fairness"), boolean("green-ap"), radios())...))

func radios() *schema.Node {
	signed := func(name string, min, max int64) *schema.Node {
		n := leaf(name, schema.Int32)
		n.Type.Ranges = []schema.Range{{Min: min, Max: max}}
		return n
	}
	return collection("radios", "radio", enum("band", "2.4-ghz", "5-ghz", "6-ghz", "60-ghz", "sub-ghz"), str("name"), str("channel"), uint("width-mhz"), enum("transmit-power-mode", "auto", "medium", "high", "low", "custom", "disabled"), str("transmit-power-dbm"),
		boolean("dfs"), str("backup-channel"), boolean("channel-optimization"), boolean("minimum-rssi-enabled"), signed("minimum-rssi-dbm", -90, -67), boolean("hard-noise-floor"), boolean("sensitivity-enabled"), signed("sensitivity-dbm", -90, -50), signed("antenna-gain", -99, 99), signed("antenna-id", -1, 9), boolean("wireless-uplink"), boolean("load-balancing"), number("maximum-clients", 1, 200), boolean("assisted-roaming"), signed("assisted-roaming-rssi-dbm", -80, -60))
}

func deviceLeaves() []*schema.Node {
	pattern := func(n, p string) *schema.Node { x := str(n); x.Type.Pattern = p; return x }
	brightness := uint("led-brightness")
	brightness.Type.Ranges = []schema.Range{{Min: 0, Max: 100}}
	return []*schema.Node{str("name"), str("management-network"), pattern("snmp-contact", ".{0,255}"), pattern("snmp-location", ".{0,255}"), enum("led", "default", "on", "off"), pattern("led-color", "#([0-9a-fA-F]{3}){1,2}"), brightness}
}

func settings(port bool) []*schema.Node {
	poe := []string{"auto", "off"}
	mode := []string{"switch"}
	if port {
		poe = append(poe, "passive-24v", "passthrough")
		mode = append(mode, "mirror", "aggregate", "routed", "routed-aggregate")
	}
	out := []*schema.Node{enum("forward-mode", "all", "native", "custom", "disabled"), str("native-network"), enum("tagged-mode", "auto", "block-all", "custom"), many(str("excluded-networks")), str("voice-network"), enum("operation", mode...), enum("poe-mode", poe...), uint("speed-mbps"), boolean("autoneg"), boolean("isolation"), boolean("stp"), boolean("stp-bpdu-guard"), boolean("stp-uplink"), enum("stp-edge", "auto", "enabled", "disabled"), enum("storm-control", "level", "rate"), enum("authentication", "auto", "force-authorized", "force-unauthorized", "mac-based", "multi-host"), uint("authentication-idle-timeout")}
	for _, traffic := range []string{"broadcast", "multicast", "unicast"} {
		out = append(out, boolean("storm-"+traffic), uint("storm-"+traffic+"-level"), uint("storm-"+traffic+"-rate"))
	}
	if port {
		out = append(out, many(uint("lag-members")))
	}
	return out
}
