package mapping

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

func capture(t *testing.T, file string) []unifiapi.Object {
	t.Helper()
	data, err := os.ReadFile("../captures/10.6.109/" + file + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var a []unifiapi.Object
	if file == "apgroups" {
		err = json.Unmarshal(data, &a)
	} else {
		var env struct{ Data []unifiapi.Object }
		err = json.Unmarshal(data, &env)
		a = env.Data
	}
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCaptureRoundTrip(t *testing.T) {
	m, err := Select("10.6.109")
	if err != nil {
		t.Fatal(err)
	}
	site, err := NewSite("default", Inventory{Networks: capture(t, "networkconf"), Profiles: capture(t, "portconf"), SSIDs: capture(t, "wlanconf"), Groups: capture(t, "apgroups")})
	if err != nil {
		t.Fatal(err)
	}
	controller, w, err := m.Controller(site)
	if err != nil || len(w) > 0 {
		t.Fatalf("%v: %v", err, w)
	}
	count := 0
	for _, coll := range controller.Children()[0].Children()[0].Children()[0].Children() {
		for _, entry := range coll.Children()[0].Children() {
			count++
			r := resources[coll.Schema().Name]
			name := entry.Keys()["name"]
			old := site.byName[r][name]
			body, err := m.Body(site, r, old, entry)
			if err != nil || !reflect.DeepEqual(body, old) {
				t.Fatalf("%s %s: round trip changed the body: %v", r, name, err)
			}
		}
	}
	if count != 9+6+2+len(capture(t, "apgroups")) {
		t.Fatalf("projected %d controller objects", count)
	}
	for _, dev := range capture(t, "device") {
		node, w, err := m.Device(site, dev)
		if err != nil || len(w) > 0 {
			t.Fatalf("device: %v %v", err, w)
		}
		body, err := m.DeviceBody(site, dev, node)
		if err != nil || !reflect.DeepEqual(body, dev) {
			t.Fatalf("device changed: %s: %v", tree.JSON(node, false), err)
		}
	}
}
