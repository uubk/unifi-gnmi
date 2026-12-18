package state

import (
	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/models"
)

// GatewayOper is how the gateway stands with the controller and each
// adopted device it has discovered.
var GatewayOper = (&schema.Schema{
	Module: "unifi-gnmi-gateway-oper", Namespace: "urn:unifi:gnmi-gateway-oper", Prefix: "uggo",
	Organization: models.Organization, Revision: "2026-12-07",
	Description: "The reachability and configuration reads of the gateway's targets.",
	State:       true,
	Root: &schema.Node{Name: "gateway-oper", Children: []*schema.Node{
		list("target", []string{"name"}, leaf("name", schema.String), leaf("reachable", schema.Boolean), dateAndTime("since"),
			leaf("error", schema.String), leaf("software-version", schema.String), dateAndTime("config-time"), leaf("read-failures", schema.Uint64)),
	}},
}).Bind()

func dateAndTime(name string) *schema.Node {
	n := leaf(name, schema.String)
	n.YANGType = "yang:date-and-time;"
	return n
}
