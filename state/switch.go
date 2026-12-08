package state

import "github.com/uubk/gnxi-kit/schema"

var portFields = fields{
	{"index", "port_idx", schema.Uint32}, {"name", "name", schema.String},
	{"link-up", "up", schema.Boolean}, {"speed-mbps", "speed", schema.Uint32}, {"full-duplex", "full_duplex", schema.Boolean},
	{"poe-mode", "poe_mode", schema.String}, {"poe-power-watts", "poe_power", schema.Decimal}, {"poe-class", "poe_class", schema.String},
	{"spanning-tree-state", "stp_state", schema.String},
	{"received-bytes", "rx_bytes", schema.Counter64}, {"sent-bytes", "tx_bytes", schema.Counter64},
	{"received-packets", "rx_packets", schema.Counter64}, {"sent-packets", "tx_packets", schema.Counter64},
	{"receive-errors", "rx_errors", schema.Counter64}, {"transmit-errors", "tx_errors", schema.Counter64},
	{"receive-drops", "rx_dropped", schema.Counter64}, {"transmit-drops", "tx_dropped", schema.Counter64},
}
var peerFields = fields{{"chassis-id", "chassis_id", schema.String}, {"port-id", "port_id", schema.String}, {"system-name", "system_name", schema.String}, {"port-description", "port_descr", schema.String}}
var clientFields = fields{{"mac", "mac", schema.String}, {"name", "name", schema.String}, {"hostname", "hostname", schema.String}, {"address", "ip", schema.String}}
var Switch = Area{module("switch", list("port", []string{"index"}, portFields.nodes(list("lldp-neighbor", []string{"chassis-id", "port-id"}, peerFields.nodes()...), list("client", []string{"mac"}, clientFields.nodes()...))...)), deviceRead(readSwitch)}

func readSwitch(d object, clients []object) (row, error) {
	root := row{}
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
