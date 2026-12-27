package state

import (
	"encoding/json"
	"fmt"

	"github.com/uubk/gnxi-kit/v2/schema"
)

var portFields = fields{
	{"index", "port_idx", schema.Uint32}, {"name", "name", schema.String}, {"enabled", "enabled", schema.Boolean},
	{"link-up", "up", schema.Boolean}, {"speed-mbps", "speed", schema.Uint32}, {"full-duplex", "full_duplex", schema.Boolean},
	{"media", "media", schema.String}, {"link-down-count", "link_down_count", schema.Counter64},
	{"poe-mode", "poe_mode", schema.String}, {"poe-power-watts", "poe_power", schema.Decimal}, {"poe-class", "poe_class", schema.String},
	{"spanning-tree-state", "stp_state", schema.String}, {"spanning-tree-role", "stp_role", schema.String},
	{"spanning-tree-path-cost", "stp_pathcost", schema.Uint32}, {"spanning-tree-edge-port", "stp_edge_port", schema.Boolean},
	{"spanning-tree-bridge-id", "stp_bridge_id", schema.String},
	{"received-bytes", "rx_bytes", schema.Counter64}, {"sent-bytes", "tx_bytes", schema.Counter64},
	{"received-packets", "rx_packets", schema.Counter64}, {"sent-packets", "tx_packets", schema.Counter64},
	{"received-broadcast-packets", "rx_broadcast", schema.Counter64}, {"sent-broadcast-packets", "tx_broadcast", schema.Counter64},
	{"received-multicast-packets", "rx_multicast", schema.Counter64}, {"sent-multicast-packets", "tx_multicast", schema.Counter64},
	{"receive-errors", "rx_errors", schema.Counter64}, {"transmit-errors", "tx_errors", schema.Counter64},
	{"receive-drops", "rx_dropped", schema.Counter64}, {"transmit-drops", "tx_dropped", schema.Counter64},
}
var instanceFields = fields{{"mst", "mst", schema.Uint32}, {"state-change-count", "change_count", schema.Counter64}}
var sfpFields = fields{
	{"sfp-temperature-celsius", "sfp_temperature", schema.Decimal},
	{"sfp-rx-power-dbm", "sfp_rxpower", schema.Decimal}, {"sfp-tx-power-dbm", "sfp_txpower", schema.Decimal},
	{"sfp-rx-fault", "sfp_rxfault", schema.Boolean}, {"sfp-tx-fault", "sfp_txfault", schema.Boolean},
}
var peerFields = fields{{"chassis-id", "chassis_id", schema.String}, {"port-id", "port_id", schema.String}, {"system-name", "system_name", schema.String}, {"port-description", "port_descr", schema.String}}
var clientFields = fields{{"mac", "mac", schema.String}, {"name", "name", schema.String}, {"hostname", "hostname", schema.String}, {"address", "ip", schema.String}, {"network", "network", schema.String}, {"vlan", "vlan", schema.Uint32}}
var Switch = Area{module("switch",
	&schema.Node{Name: "system", Children: []*schema.Node{
		leaf("memory-total-bytes", schema.Uint64), leaf("memory-free-bytes", schema.Uint64), leaf("uptime-seconds", schema.Uint64),
		leaf("cpu-utilisation-percent", schema.Decimal), leaf("temperature-celsius", schema.Decimal),
		leaf("poe-max-power-watts", schema.Decimal), leaf("poe-effective-budget-watts", schema.Decimal), leaf("poe-used-power-watts", schema.Decimal),
	}},
	list("port", []string{"index"}, portFields.nodes(sfpFields.nodes(
		list("spanning-tree-instance", []string{"mst"}, instanceFields.nodes()...),
		list("lldp-neighbor", []string{"chassis-id", "port-id"}, peerFields.nodes()...),
		list("client", []string{"mac"}, clientFields.nodes()...),
	)...)...)), deviceRead(readSwitch)}

// Network 10.6.109 mixes numeric readings and decimal strings. Skip unavailable
// sensor values without losing the rest of the switch publication.
func reading(raw json.RawMessage) (float64, bool) {
	var n json.Number
	if len(raw) == 0 || json.Unmarshal(raw, &n) != nil || n == "" {
		return 0, false
	}
	v, err := n.Float64()
	return v, err == nil
}

func switchSensors(system row, d object) {
	var stats object
	if json.Unmarshal(d["system-stats"], &stats) == nil {
		if cpu, ok := reading(stats["cpu"]); ok && cpu >= 0 && cpu <= 100 {
			system["cpu-utilisation-percent"] = stats["cpu"]
		}
	}
	if string(d["has_temperature"]) == "true" {
		if _, ok := reading(d["general_temperature"]); ok {
			system["temperature-celsius"] = d["general_temperature"]
		}
	}
	// Network 10.6.109 reports total_max_power=0 even on non-PoE switches.
	if maxPower, ok := reading(d["total_max_power"]); ok && maxPower > 0 {
		system["poe-max-power-watts"] = d["total_max_power"]
	}
	if budget, ok := reading(d["total_max_effective_power"]); ok && budget >= 0 {
		system["poe-effective-budget-watts"] = d["total_max_effective_power"]
	}
	if used, ok := reading(d["total_used_power"]); ok && used >= 0 {
		system["poe-used-power-watts"] = d["total_used_power"]
	}
}

func readSwitch(d object, clients []object) (row, error) {
	root := row{}
	system := row{}
	switchSensors(system, d)
	if raw := d["uptime"]; len(raw) > 0 && string(raw) != "null" {
		system["uptime-seconds"] = raw
	}
	if raw := d["sys_stats"]; len(raw) > 0 {
		var stats struct {
			Total *uint64 `json:"mem_total"`
			Used  *uint64 `json:"mem_used"`
		}
		if err := json.Unmarshal(raw, &stats); err != nil {
			return nil, fmt.Errorf("sys_stats: %w", err)
		}
		// Network 10.6.109 reports bytes, not the rounded system-stats.mem percentage.
		if stats.Total != nil && *stats.Total > 0 {
			system["memory-total-bytes"] = *stats.Total
			if stats.Used != nil && *stats.Used <= *stats.Total {
				system["memory-free-bytes"] = *stats.Total - *stats.Used
			}
		}
	}
	if len(system) > 0 {
		root["system"] = system
	}
	ports, err := table(d, "port_table")
	if err != nil {
		return nil, err
	}
	byPort := map[string]row{}
	for _, p := range ports {
		r := portFields.read(p)
		if r["index"] == nil {
			continue
		}
		instances, err := table(p, "stp_state_change_count")
		if err != nil {
			return nil, fmt.Errorf("port %s: %w", p["port_idx"], err)
		}
		for _, instance := range instances {
			if item := instanceFields.read(instance); item["mst"] != nil && item["state-change-count"] != nil {
				add(r, "spanning-tree-instance", item)
			}
		}
		if string(p["sfp_found"]) == "true" {
			for _, f := range sfpFields {
				raw := p[f.api]
				value := string(raw)
				if len(raw) > 0 && raw[0] == '"' {
					value = p.String(f.api)
				}
				if _, err := (schema.Type{Base: f.base}).Canonical(value); err == nil {
					r[f.name] = raw
				}
			}
		}
		byPort[string(p["port_idx"])] = r
		add(root, "port", r)
	}
	peers, err := table(d, "lldp_table")
	if err != nil {
		return nil, err
	}
	for _, o := range peers {
		if p := byPort[string(o["local_port_idx"])]; p != nil && o.String("chassis_id") != "" && o.String("port_id") != "" {
			add(p, "lldp-neighbor", peerFields.read(o))
		}
	}
	mac := d.String("mac")
	for _, o := range clients {
		if string(o["is_wired"]) != "true" || o.String("sw_mac") != mac || o.String("mac") == "" {
			continue
		}
		if p := byPort[string(o["sw_port"])]; p != nil {
			add(p, "client", clientFields.read(o))
		}
	}
	return root, nil
}
