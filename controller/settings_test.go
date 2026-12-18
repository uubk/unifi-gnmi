package controller_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targettest"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSettingsTransaction(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	rows, err := api.List(ctx, targettest.Site, unifiapi.Settings)
	if err != nil {
		t.Fatal(err)
	}
	var smtp unifiapi.Object
	for _, row := range rows {
		if row.String("key") == "super_smtp" {
			smtp = row
		}
	}
	snap, err := c.Change(ctx, targettest.Update(`{"controller":{"mail":{"host":"test.invalid","password":"synthetic-private"},"sites":{"site":[{"name":"name-2","settings":{"management":{"device-leds":false},"switching":{"fallback-network":"Settings LAN"}},"networks":{"network":[{"name":"Settings LAN","purpose":"vlan-only"}]}}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tree.RootJSON(snap.Tree.WithoutSecrets(), false), []byte("synthetic-private")) {
		t.Fatal("SMTP password is readable")
	}
	other := func() map[unifiapi.Resource][]unifiapi.Object {
		t.Helper()
		result := map[unifiapi.Resource][]unifiapi.Object{}
		for _, r := range []unifiapi.Resource{unifiapi.Networks, unifiapi.PortProfiles, unifiapi.WLANs, unifiapi.APGroups, unifiapi.Devices} {
			var e error
			result[r], e = api.List(ctx, targettest.Site, r)
			if e != nil {
				t.Fatal(e)
			}
		}
		return result
	}
	before := other()
	set := targettest.Update(`{"controller":{"mail":{"host":"another.invalid"}}}`)
	f.LoseReply(unifiapi.Settings, smtp.String("_id"))
	if _, err := c.Change(ctx, set); err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatalf("settings rollback: %v", err)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		if e := f.Change(unifiapi.Settings, smtp.String("_id"), unifiapi.Object{"future": []byte(`42`)}); e != nil {
			return nil, e
		}
		return set(n)
	})
	if status.Code(err) != codes.Aborted {
		t.Fatalf("stale setting write: %v", err)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "mail"}})
		if e != nil {
			return nil, e
		}
		redacted, e := tree.Copy(n, n.WithoutSecrets(), p)
		if e != nil {
			return nil, e
		}
		return set(redacted)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, other()) {
		t.Fatal("settings-only edit changed another resource")
	}
	rows, err = api.List(ctx, targettest.Site, unifiapi.Settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.String("key") == "super_smtp" && row.String("_id") == smtp.String("_id") && row.String("host") == "another.invalid" && row.String("x_password") == "synthetic-private" {
			return
		}
	}
	t.Fatal("mail merge lost password or identity")
}
