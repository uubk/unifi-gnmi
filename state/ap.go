package state

import "github.com/uubk/gnxi-kit/v2/schema"

var radioFields = fields{{"name", "name", schema.String}, {"band", "radio", schema.String}, {"channel", "channel", schema.Decimal}, {"width-mhz", "bw", schema.Uint32}, {"transmit-power-dbm", "tx_power", schema.Int32}, {"utilisation-percent", "cu_total", schema.Uint32}}
var broadcastFields = fields{{"bssid", "bssid", schema.String}, {"ssid", "essid", schema.String}, {"band", "radio", schema.String}, {"channel", "channel", schema.Decimal}, {"up", "up", schema.Boolean}}
var wirelessFields = append(clientFields, field{"ssid", "essid", schema.String}, field{"bssid", "bssid", schema.String}, field{"band", "radio", schema.String}, field{"signal-dbm", "signal", schema.Int32})
var AP = Area{module("ap", list("radio", []string{"name"}, radioFields.nodes()...), list("broadcast", []string{"bssid"}, broadcastFields.nodes()...), list("client", []string{"mac"}, wirelessFields.nodes()...), uplinkNode()), deviceRead(readAP)}

func radioRow(f fields, o object) row {
	r := f.read(o)
	switch o.String("radio") {
	case "ng":
		r["band"] = "2.4-ghz"
	case "na":
		r["band"] = "5-ghz"
	case "6e":
		r["band"] = "6-ghz"
	case "ah":
		r["band"] = "sub-ghz"
	case "ad":
		r["band"] = "60-ghz"
	}
	return r
}
func readAP(d object, clients []object) (row, error) {
	root := row{}
	if err := uplink(root, d); err != nil {
		return nil, err
	}
	radios, err := table(d, "radio_table_stats")
	if err != nil {
		return nil, err
	}
	for _, o := range radios {
		if o.String("name") != "" {
			add(root, "radio", radioRow(radioFields, o))
		}
	}
	vaps, err := table(d, "vap_table")
	if err != nil {
		return nil, err
	}
	for _, o := range vaps {
		if o.String("bssid") != "" {
			add(root, "broadcast", radioRow(broadcastFields, o))
		}
	}
	mac := d.String("mac")
	for _, o := range clients {
		if string(o["is_wired"]) == "false" && o.String("ap_mac") == mac && o.String("mac") != "" {
			add(root, "client", radioRow(wirelessFields, o))
		}
	}
	return root, nil
}
