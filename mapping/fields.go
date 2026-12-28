package mapping

import (
	"slices"
	"strings"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type kind string

const (
	network kind = "NetworkConf"
	profile kind = "PortConf"
	ssid    kind = "WlanConf"
	group   kind = "APGroup"
	port    kind = "port_overrides"
	radio   kind = "radio_table"
	sw      kind = "switch"
	ap      kind = "ap"
	radius  kind = "RadiusProfile"
)

var resources = map[string]unifiapi.Resource{"networks": unifiapi.Networks, "port-profiles": unifiapi.PortProfiles, "ssids": unifiapi.WLANs, "ap-groups": unifiapi.APGroups, "radius-profiles": unifiapi.RadiusProfiles}

// maintained are fields the controller sets on its own after a write, measured on Network 11.1.65.
var maintained = map[unifiapi.Resource][]string{unifiapi.WLANs: {"broadcasting_aps"}}

// Maintained reports whether the controller sets the field itself, so a change of it is no edit.
func Maintained(r unifiapi.Resource, key string) bool { return slices.Contains(maintained[r], key) }

var kinds = map[unifiapi.Resource]kind{unifiapi.Networks: network, unifiapi.PortProfiles: profile, unifiapi.WLANs: ssid, unifiapi.APGroups: group, unifiapi.RadiusProfiles: radius}

// Resource returns the Network resource for a controller collection, or "" for a non-collection.
func Resource(collection string) unifiapi.Resource { return resources[collection] }

func (k kind) model() *schema.Node {
	if _, ok := settings[k]; ok {
		return k.settingModel()
	}
	switch k {
	case sw:
		return models.Switch.Root
	case ap:
		return models.AP.Root
	case port:
		return models.Switch.Root.Child("ports").Child("port")
	case radio:
		return models.AP.Root.Child("radios").Child("radio")
	default:
		for plural, r := range resources {
			if kinds[r] == k {
				return models.Controller.Root.Child("sites").Child("site").Child(plural).Children[0]
			}
		}
		panic("unknown mapping kind")
	}
}

type field struct {
	leaf, key    string
	ref          unifiapi.Resource
	since, until int
}

func f(leaf, key string) field                        { return field{leaf: leaf, key: key} }
func ref(leaf, key string, r unifiapi.Resource) field { x := f(leaf, key); x.ref = r; return x }
func (x field) from(v int) field                      { x.since = v; return x }
func (x field) before(v int) field                    { x.until = v; return x }

var name = f("name", "name")

const ManagementNetworkKey = "mgmt_network_id"

var deviceFields = []field{name, ref("management-network", ManagementNetworkKey, unifiapi.Networks), f("snmp-contact", "snmp_contact"), f("snmp-location", "snmp_location"), f("led", "led_override"), f("led-color", "led_override_color"), f("led-brightness", "led_override_color_brightness")}
var inheritedFields = []field{f("spanning-tree", "stp_version"), f("jumbo-frames", "jumboframe_enabled"), f("flow-control", "flowctrl_enabled"), f("port-authentication", "dot1x_portctrl_enabled"), ref("fallback-network", "dot1x_fallback_networkconf_id", unifiapi.Networks), ref("radius-profile", "radiusprofile_id", unifiapi.RadiusProfiles)}
var shared = []field{
	f("forward-mode", "forward"), f("tagged-mode", "tagged_vlan_mgmt"),
	ref("native-network", "native_networkconf_id", unifiapi.Networks),
	ref("excluded-networks", "excluded_networkconf_ids", unifiapi.Networks),
	ref("voice-network", "voice_networkconf_id", unifiapi.Networks),
	f("operation", "op_mode"), f("autoneg", "autoneg"), f("speed-mbps", "speed"),
	f("isolation", "isolation"), f("poe-mode", "poe_mode"), f("stp", "stp_port_mode"),
	f("stp-edge", "stp_edge_state").from(1002), f("stp-bpdu-guard", "stp_bpdu_guard_enabled").from(1002),
	f("stp-uplink", "stp_uplink").from(1002), f("storm-control", "stormctrl_type"),
	f("authentication", "dot1x_ctrl"), f("authentication-idle-timeout", "dot1x_idle_timeout"),
}

func fields(k kind) []field {
	if s, ok := settings[k]; ok {
		return s.fields
	}
	switch k {
	case network:
		return []field{name, f("vlan", "vlan"), f("purpose", "purpose"), f("vlan-enabled", "vlan_enabled"), f("enabled", "enabled")}
	case ssid:
		return []field{name, f("enabled", "enabled"), ref("network", "networkconf_id", unifiapi.Networks),
			f("security", "security"), f("wpa-mode", "wpa_mode"), f("wpa3", "wpa3_support"), f("wpa3-transition", "wpa3_transition"),
			f("passphrase", "x_passphrase"), f("hidden", "hide_ssid"), f("bands", "wlan_bands"),
			f("ap-group-mode", "ap_group_mode"), ref("ap-groups", "ap_group_ids", unifiapi.APGroups),
			f("private-keys-enabled", "private_preshared_keys_enabled"), f("private-keys", "private_preshared_keys"),
			ref("radius-profile", "radiusprofile_id", unifiapi.RadiusProfiles), f("radius-mac-authentication", "radius_mac_auth_enabled"), f("radius-mac-format", "radius_macacl_format")}
	case radius:
		return []field{name, f("wired-vlans", "vlan_enabled"), f("wireless-vlans", "vlan_wlan_mode"), f("accounting", "accounting_enabled"), f("authentication-servers", "auth_servers"), f("accounting-servers", "acct_servers")}
	case group:
		return []field{name, f("device-macs", "device_macs")}
	case sw:
		return append(append([]field{f("stp-priority", "stp_priority")}, deviceFields...), inheritedFields...)
	case ap:
		return append([]field{f("outdoor-mode", "outdoor_mode_override"), f("mesh", "mesh_sta_vap_enabled"), f("band-steering", "bandsteering_mode"), f("airtime-fairness", "atf_enabled"), f("green-ap", "green_ap_enabled")}, deviceFields...)
	case radio:
		return []field{name, f("band", "radio"), f("channel", "channel"), f("width-mhz", "ht"), f("transmit-power-mode", "tx_power_mode"), f("transmit-power-dbm", "tx_power"),
			f("dfs", "dfs").from(901), f("backup-channel", "backup_channel").before(905), f("channel-optimization", "channel_optimization_enabled").before(905), f("minimum-rssi-enabled", "min_rssi_enabled"), f("minimum-rssi-dbm", "min_rssi"), f("hard-noise-floor", "hard_noise_floor_enabled"), f("sensitivity-enabled", "sens_level_enabled"), f("sensitivity-dbm", "sens_level"), f("antenna-gain", "antenna_gain"), f("antenna-id", "antenna_id"), f("wireless-uplink", "vwire_enabled"), f("load-balancing", "loadbalance_enabled"), f("maximum-clients", "maxsta"), f("assisted-roaming", "assisted_roaming_enabled").from(902).before(1004), f("assisted-roaming-rssi-dbm", "assisted_roaming_rssi").from(902).before(1004)}
	default:
		out := append([]field{name}, shared...)
		for _, traffic := range []struct{ leaf, key string }{{"unicast", "ucast"}, {"multicast", "mcast"}, {"broadcast", "bcast"}} {
			for _, suffix := range []struct{ leaf, key string }{{"", "enabled"}, {"-rate", "rate"}, {"-level", "level"}} {
				out = append(out, f("storm-"+traffic.leaf+suffix.leaf, "stormctrl_"+traffic.key+"_"+suffix.key))
			}
		}
		if k == port {
			out = append(out, f("index", "port_idx"), ref("profile", "portconf_id", unifiapi.PortProfiles), f("lag-members", "aggregate_num_ports").before(902), f("lag-members", "aggregate_members").from(902))
		}
		return out
	}
}

func (m Mapper) minor() int { return m.selected.major*100 + m.selected.minor }

// These integer intervals are common to the supported minor releases.
func (x field) bounds() (min, max int) {
	switch x.leaf {
	case "vlan":
		return 2, 4018
	case "index", "lag-members":
		return 1, 56
	case "authentication-idle-timeout":
		return 0, 65535
	}
	if strings.HasPrefix(x.leaf, "storm-") {
		if strings.HasSuffix(x.leaf, "-rate") {
			return 0, 14880000
		}
		if strings.HasSuffix(x.leaf, "-level") {
			return 0, 100
		}
	}
	return 0, 0
}
func (m Mapper) active(x field) bool {
	return m.minor() >= x.since && (x.until == 0 || m.minor() < x.until)
}

var spellings = map[string]map[string]string{
	"security":     {"wpa-personal": "wpapsk", "wpa-enterprise": "wpaeap"},
	"forward-mode": {"custom": "customize"}, "poe-mode": {"passive-24v": "pasv24"},
	"band":  {"sub-ghz": "ah", "2.4-ghz": "ng", "5-ghz": "na", "6-ghz": "6e", "60-ghz": "ad"},
	"bands": {"2.4-ghz": "2g", "5-ghz": "5g", "6-ghz": "6g"},
}

// enumWire returns the spelling the selected release accepts for this model value.
func (m Mapper) enumWire(k kind, leaf, v string) (string, bool) {
	switch leaf {
	case "purpose":
		return v, true
	case "operation":
		if strings.HasPrefix(v, "routed") && m.minor() < 1004 {
			return "", false
		}
	case "stp-edge":
		if k == profile && v == "auto" && m.minor() >= 1005 {
			return "", false
		}
	case "transmit-power-mode":
		if v == "disabled" && m.minor() < 901 {
			return "", false
		}
	case "band":
		if v == "sub-ghz" && m.minor() < 1100 {
			return "", false
		}
	}
	if wire, ok := spellings[leaf][v]; ok {
		return wire, true
	}
	return strings.ReplaceAll(v, "-", "_"), true
}
