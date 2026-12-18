package mapping

import (
	"testing"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

func TestControllerBodies(t *testing.T) {
	m, _ := Select("10.6.109")
	network := obj(t, `{"_id":"opaque:N","name":"Blue"}`)
	group := obj(t, `{"_id":"opaque:G","name":"Upstairs"}`)
	s, err := NewSite("lab", Inventory{Networks: []object{network}, Groups: []object{group}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		r                        unifiapi.Resource
		plural, list, old, entry string
		ok                       bool
	}{
		{unifiapi.Networks, "networks", "network", `{"name":"Blue","purpose":"corporate","enabled":true}`, `{"name":"Blue","purpose":"vlan-only","enabled":false}`, false},
		{unifiapi.Networks, "networks", "network", "", `{"name":"Blue","purpose":"corporate"}`, false},
		{unifiapi.Networks, "networks", "network", "", `{"name":"Blue","purpose":"vlan-only","vlan":42}`, true},
		{unifiapi.WLANs, "ssids", "ssid", `{"_id":"opaque:S","name":"Test","security":"future","x_passphrase":"unchanged","unmapped":99}`, `{"name":"Test","network":"Blue","ap-groups":["Upstairs"],"passphrase":"unchanged","hidden":true}`, true},
	} {
		var original object
		if tc.old != "" {
			original = obj(t, tc.old)
		}
		n, err := tree.Build(models.Controller.Root, []byte(`{"controller":{"sites":{"site":[{"name":"lab","`+tc.plural+`":{"`+tc.list+`":[`+tc.entry+`]}}]}}}`))
		if err != nil {
			t.Fatal(err)
		}
		entry := n.Children()[0].Children()[0].Children()[0].Children()[0].Children()[0].Children()[0]
		out, err := m.Body(s, tc.r, original, entry)
		if !tc.ok {
			if err == nil {
				t.Fatal("non-vlan-only write accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if tc.r == unifiapi.Networks {
			if string(out["vlan"]) != "42" {
				t.Fatal("wrong VLAN")
			}
		} else {
			if out.String("networkconf_id") != "opaque:N" || string(out["ap_group_ids"]) != `["opaque:G"]` || out.String("security") != "future" || string(out["unmapped"]) != "99" || string(out["hide_ssid"]) != "true" || out.String("x_passphrase") != "unchanged" {
				t.Fatal("SSID body lost references, secret or unmodelled fields")
			}
		}
	}
}
