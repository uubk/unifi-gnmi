package device

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Protect both the uplink override and any aggregation that includes it.
func guard(old, body unifiapi.Object) error {
	var uplink struct {
		Port int `json:"port_idx"`
	}
	if err := json.Unmarshal(old["uplink"], &uplink); err != nil || uplink.Port <= 0 {
		return status.Error(codes.FailedPrecondition, "cannot identify the uplink; port edits are disabled")
	}
	protected := func(raw json.RawMessage) (map[int]unifiapi.Object, error) {
		var rows []unifiapi.Object
		if raw != nil {
			if err := json.Unmarshal(raw, &rows); err != nil {
				return nil, err
			}
		}
		out := map[int]unifiapi.Object{}
		rowsByPort := map[int]unifiapi.Object{}
		protectedPorts := map[int]bool{uplink.Port: true}
		for _, o := range rows {
			var idx int
			if err := json.Unmarshal(o["port_idx"], &idx); err != nil {
				return nil, err
			}
			var members []int
			if b := o["aggregate_members"]; b != nil {
				if err := json.Unmarshal(b, &members); err != nil {
					return nil, err
				}
			}
			var count int
			if b := o["aggregate_num_ports"]; b != nil {
				if err := json.Unmarshal(b, &count); err != nil {
					return nil, err
				}
			}
			rowsByPort[idx] = o
			if idx == uplink.Port || slices.Contains(members, uplink.Port) || (idx <= uplink.Port && uplink.Port-idx < count) {
				protectedPorts[idx] = true
				for _, member := range members {
					protectedPorts[member] = true
				}
				if count > 8 {
					return nil, status.Error(codes.FailedPrecondition, "invalid legacy LAG size")
				}
				for offset := range count {
					protectedPorts[idx+offset] = true
				}
			}
		}
		for port := range protectedPorts {
			out[port] = rowsByPort[port]
		}
		return out, nil
	}
	a, e := protected(old["port_overrides"])
	b, f := protected(body["port_overrides"])
	if e != nil || f != nil || !maps.EqualFunc(a, b, targetutil.EqualObject) {
		return status.Errorf(codes.FailedPrecondition, "port %d is the device uplink", uplink.Port)
	}
	return nil
}
