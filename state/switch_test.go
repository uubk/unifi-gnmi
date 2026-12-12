package state

import (
	"encoding/json"
	"testing"
)

func TestSwitchObservations(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{"port_table":[{"port_idx":1,"stp_state_change_count":[{"mst":3,"change_count":0},{"change_count":2},{"mst":0,"change_count":5},{"mst":4,"change_count":null}]}]}`,
			`{"port":[{"index":1,"spanning-tree-instance":[{"mst":3,"state-change-count":0},{"mst":0,"state-change-count":5}]}]}`},
		{`{"has_temperature":false,"general_temperature":10,"system-stats":{"cpu":""},"port_table":[{"port_idx":2,"sfp_found":false,"sfp_temperature":"30","link_down_count":null}]}`,
			`{"port":[{"index":2}]}`},
		{`{"total_max_power":120,"total_max_effective_power":95,"total_used_power":0,"system-stats":{"cpu":"0"}}`,
			`{"system":{"cpu-utilisation-percent":"0","poe-effective-budget-watts":95,"poe-max-power-watts":120,"poe-used-power-watts":0}}`},
		{`{"system-stats":{"cpu":"101"},"general_temperature":null,"has_temperature":true,"port_table":[{"port_idx":3,"sfp_found":true,"sfp_temperature":"N/A","sfp_rxpower":null}]}`,
			`{"port":[{"index":3}]}`},
	} {
		var d object
		if err := json.Unmarshal([]byte(tc.input), &d); err != nil {
			t.Fatal(err)
		}
		r, err := readSwitch(d, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(r)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: got %s, %v; want %s", tc.input, got, err, tc.want)
		}
	}
}

func TestSwitchMemory(t *testing.T) {
	for _, tc := range []struct{ stats, want string }{
		{`null`, `{}`},
		{`{"mem_used":10}`, `{}`},
		{`{"mem_total":10}`, `{"system":{"memory-total-bytes":10}}`},
		{`{"mem_total":10,"mem_used":11}`, `{"system":{"memory-total-bytes":10}}`},
		{`{"mem_total":10,"mem_used":10}`, `{"system":{"memory-free-bytes":0,"memory-total-bytes":10}}`},
	} {
		r, err := readSwitch(object{"sys_stats": json.RawMessage(tc.stats)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(r)
		if err != nil || string(got) != tc.want {
			t.Errorf("sys_stats %s: got %s, %v; want %s", tc.stats, got, err, tc.want)
		}
	}
}
