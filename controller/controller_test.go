package controller_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targettest"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRefresh(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	before, ch := c.Current()
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	now, _ := c.Current()
	if now != before || now == nil {
		t.Fatal("identical inventory republished")
	}
	select {
	case <-ch:
		t.Fatal("unchanged notification")
	default:
	}
	if info := c.Version(); info.Network != "10.6.109" || info.Mapping != info.Network || info.Newer {
		t.Fatal(info)
	}
	_, err := api.Create(ctx, "name-2", unifiapi.Networks, unifiapi.Object{"name": []byte(`"name-33"`), "purpose": []byte(`"vlan-only"`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) { return tree.Empty(n.Schema()), nil })
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if !strings.Contains(err.Error(), "name-33") {
		t.Fatal(err)
	}
	if err := f.Change("sysinfo", "", unifiapi.Object{"version": []byte(`"12.0.0"`)}); err != nil {
		t.Fatal(err)
	}
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if !c.Version().Newer || c.Version().Mapping != "11.1.65" {
		t.Fatal(c.Version())
	}
}

func TestOrderedChanges(t *testing.T) {
	const changes = `{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"New WLAN","network":"New LAN","ap-groups":["New group"],"radius-profile":"New RADIUS","radius-mac-authentication":true}]},"radius-profiles":{"radius-profile":[{"name":"New RADIUS","authentication-servers":{"server":[{"address":"192.0.2.30","port":1812,"secret":"s"}]}}]},"port-profiles":{"port-profile":[{"name":"New profile","native-network":"New LAN"}]},"ap-groups":{"ap-group":[{"name":"New group"}]},"networks":{"network":[{"name":"New LAN","purpose":"vlan-only","vlan":505}]}}]}}}`
	for _, failure := range []bool{false, true} {
		f, api, c := targettest.Setup(t)
		if failure {
			f.FailNext(unifiapi.WLANs, "", 503, "offline")
		}
		_, err := c.Change(t.Context(), targettest.Update(changes))
		if failure {
			if status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "rollback succeeded") {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		for _, r := range []unifiapi.Resource{unifiapi.WLANs, unifiapi.PortProfiles, unifiapi.Networks, unifiapi.APGroups, unifiapi.RadiusProfiles} {
			rows, e := api.List(t.Context(), targettest.Site, r)
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, o := range rows {
				found = found || strings.HasPrefix(o.String("name"), "New ")
			}
			if found == failure {
				t.Fatalf("after failure=%t, %s exists=%t", failure, r, found)
			}
		}
	}
}

func TestUnclearableField(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	o, err := api.Create(ctx, targettest.Site, unifiapi.Networks, unifiapi.Object{"name": []byte(`"draft"`), "purpose": []byte(`"vlan-only"`)})
	if err != nil {
		t.Fatal(err)
	}
	f.LoseReply(unifiapi.Networks, o.String("_id"))
	_, err = c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","networks":{"network":[{"name":"draft","enabled":true}]}}]}}}`))
	if err == nil || !strings.Contains(err.Error(), "rollback incomplete") || !strings.Contains(err.Error(), "enabled") {
		t.Fatal(err)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "networks"}, {Name: "network", Keys: map[string]string{"name": "draft"}}, {Name: "enabled"}})
		if e != nil {
			return nil, e
		}
		return tree.Delete(n, p)
	})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "enabled") {
		t.Fatal(err)
	}
}

func TestConcurrentControllerEdit(t *testing.T) {
	f, api, c := targettest.Setup(t)
	rows, err := api.List(t.Context(), targettest.Site, unifiapi.Networks)
	if err != nil {
		t.Fatal(err)
	}
	o := rows[1]
	_, err = c.Change(t.Context(), func(n *tree.Node) (*tree.Node, error) {
		if err := f.Change(unifiapi.Networks, o.String("_id"), unifiapi.Object{"future": []byte(`1`)}); err != nil {
			return nil, err
		}
		return targettest.Update(fmt.Sprintf(`{"controller":{"sites":{"site":[{"name":"name-2","networks":{"network":[{"name":%s,"vlan":505}]}}]}}}`, o["name"]))(n)
	})
	if status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
}

func TestClearProfileReference(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	p, err := api.Create(ctx, targettest.Site, unifiapi.PortProfiles, unifiapi.Object{"name": []byte(`"draft"`)})
	if err != nil {
		t.Fatal(err)
	}
	set := targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","port-profiles":{"port-profile":[{"name":"draft","voice-network":"name-34"}]}}]}}}`)
	f.LoseReply(unifiapi.PortProfiles, p.String("_id"))
	if _, err := c.Change(ctx, set); err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Fatal(err)
	}
	if _, err := c.Change(ctx, set); err != nil {
		t.Fatal(err)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		path, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "port-profiles"}, {Name: "port-profile", Keys: map[string]string{"name": "draft"}}, {Name: "voice-network"}})
		if e != nil {
			return nil, e
		}
		return tree.Delete(n, path)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := api.List(ctx, targettest.Site, unifiapi.PortProfiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.String("name") == "draft" && string(row["voice_networkconf_id"]) == `""` {
			return
		}
	}
	t.Fatal("reference not explicitly cleared")
}

func TestAppliedWriteWithUnreadableReply(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	rows, err := api.List(ctx, targettest.Site, unifiapi.Networks)
	if err != nil {
		t.Fatal(err)
	}
	o := rows[1]
	f.LoseReply(unifiapi.Networks, o.String("_id"))
	_, err = c.Change(ctx, targettest.Update(fmt.Sprintf(`{"controller":{"sites":{"site":[{"name":"name-2","networks":{"network":[{"name":%s,"vlan":505}]}}]}}}`, o["name"])))
	if err == nil || !strings.Contains(err.Error(), "rollback succeeded") {
		t.Errorf("%v", err)
	}
	rows, err = api.List(ctx, targettest.Site, unifiapi.Networks)
	if err != nil || !targetutil.EqualObject(o, rows[1]) {
		t.Fatal("applied write not restored", err)
	}
}

func TestDeleteReferencedNetwork(t *testing.T) {
	_, api, c := targettest.Setup(t)
	ctx := t.Context()
	_, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, err := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "networks"}, {Name: "network", Keys: map[string]string{"name": "name-34"}}})
		if err != nil {
			return nil, err
		}
		return tree.Delete(n, p)
	})
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "name-34") {
		t.Fatalf("expected unresolved reference, got %v", err)
	}
	rows, err := api.List(ctx, targettest.Site, unifiapi.Networks)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.String("name") == "name-34" && row.String("_id") == "5fc17cf13464695abc6d554e" {
			return
		}
	}
	t.Fatal("referenced network lost its identity")
}

func TestDeletePortReferences(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	lan, err := api.Create(ctx, targettest.Site, unifiapi.Networks, unifiapi.Object{"name": []byte(`"Used LAN"`), "purpose": []byte(`"vlan-only"`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Change(unifiapi.Devices, "66f6f7d23464692263ae1388", unifiapi.Object{"port_overrides": []byte(fmt.Sprintf(`[{"port_idx":1,"excluded_networkconf_ids":[%s],"portconf_id":"66f7e7b034646939166ca09c"}]`, lan["_id"]))}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ coll, list, name string }{{"port-profiles", "port-profile", "name-31"}, {"networks", "network", "Used LAN"}} {
		_, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
			p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: tc.coll}, {Name: tc.list, Keys: map[string]string{"name": tc.name}}})
			if e != nil {
				return nil, e
			}
			return tree.Delete(n, p)
		})
		if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), tc.name) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestRadiusProfile(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	servers := func() (string, string) {
		rows, err := api.List(ctx, targettest.Site, unifiapi.RadiusProfiles)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range rows {
			if o.String("name") == "NAC" {
				return string(o["auth_servers"]), string(o["acct_servers"])
			}
		}
		t.Fatal("profile missing")
		return "", ""
	}
	profile := func(auth string) func(*tree.Node) (*tree.Node, error) {
		return targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","settings":{"switching":{"port-authentication":true,"radius-profile":"NAC"}},"radius-profiles":{"radius-profile":[{"name":"NAC","wired-vlans":true,"accounting":true,` + auth + `"accounting-servers":{"server":[{"address":"192.0.2.31","port":1813,"secret":"acct"}]}}]}}]}}}`)
	}
	if _, err := c.Change(ctx, profile(`"authentication-servers":{"server":[{"address":"192.0.2.30","port":1812,"secret":"one"},{"address":"192.0.2.40","port":11812,"secret":"two"}]},`)); err != nil {
		t.Fatal(err)
	}
	auth, acct := servers()
	if auth != `[{"ip":"192.0.2.30","port":1812,"x_secret":"one"},{"ip":"192.0.2.40","port":11812,"x_secret":"two"}]` || acct != `[{"ip":"192.0.2.31","port":1813,"x_secret":"acct"}]` {
		t.Fatal(auth, acct)
	}
	authServers := func(n *tree.Node) (tree.Path, error) {
		return tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "radius-profiles"}, {Name: "radius-profile", Keys: map[string]string{"name": "NAC"}}, {Name: "authentication-servers"}})
	}
	order := func(servers string) func(*tree.Node) (*tree.Node, error) {
		return func(n *tree.Node) (*tree.Node, error) {
			p, e := authServers(n)
			if e != nil {
				return nil, e
			}
			v, e := tree.ParseJSON(p, []byte(`{"server":[`+servers+`]}`))
			if e != nil {
				return nil, e
			}
			return tree.Replace(n, p, v)
		}
	}
	const first, second = `{"address":"192.0.2.30","port":1812,"secret":"one"}`, `{"address":"192.0.2.40","port":11812,"secret":"two"}`
	if _, err := c.Change(ctx, order(second+","+first)); err != nil {
		t.Fatal(err)
	}
	if auth, _ := servers(); auth != `[{"ip":"192.0.2.40","port":11812,"x_secret":"two"},{"ip":"192.0.2.30","port":1812,"x_secret":"one"}]` {
		t.Fatal(auth)
	}
	// A controller that stores the servers in another order fails the readback.
	if _, err := c.Change(ctx, order(first+","+second)); err != nil {
		t.Fatal(err)
	}
	rows, err := api.List(ctx, targettest.Site, unifiapi.RadiusProfiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rows {
		if o.String("name") == "NAC" {
			f.RewriteAfterReply(unifiapi.RadiusProfiles, o.String("_id"), unifiapi.Object{"auth_servers": []byte(`[{"ip":"192.0.2.30","port":1812,"x_secret":"one"},{"ip":"192.0.2.40","port":11812,"x_secret":"two"}]`)})
		}
	}
	_, err = c.Change(ctx, order(second+","+first))
	if status.Code(err) != codes.Aborted || !strings.Contains(err.Error(), "controller readback differs from wanted configuration at /controller/sites/site[name=name-2]/radius-profiles/radius-profile[name=NAC]/authentication-servers/server") {
		t.Fatal(err)
	}
	if _, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := authServers(n)
		if e != nil {
			return nil, e
		}
		return tree.Delete(n, p)
	}); err != nil {
		t.Fatal(err)
	}
	if auth, _ := servers(); auth != `[]` {
		t.Fatal(auth)
	}
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "radius-profiles"}, {Name: "radius-profile", Keys: map[string]string{"name": "Default"}}})
		if e != nil {
			return nil, e
		}
		return tree.Delete(n, p)
	})
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "built-in") {
		t.Fatal(err)
	}
}

func TestEnterpriseHasNoPassphrase(t *testing.T) {
	_, api, c := targettest.Setup(t)
	ctx := t.Context()
	stored := func() unifiapi.Object {
		rows, err := api.List(ctx, targettest.Site, unifiapi.WLANs)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range rows {
			if o.String("name") == "name-46" {
				return o
			}
		}
		t.Fatal("SSID missing")
		return nil
	}
	before := stored().String("x_passphrase")
	path := []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "ssids"}, {Name: "ssid", Keys: map[string]string{"name": "name-46"}}, {Name: "passphrase"}}
	// The controller cannot clear x_passphrase, so a switch to WPA Enterprise that drops the passphrase leaves it stored and unread.
	snap, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), path)
		if e != nil {
			return nil, e
		}
		if n, e = tree.Delete(n, p); e != nil {
			return nil, e
		}
		return targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","security":"wpa-enterprise"}]}}]}}}`)(n)
	})
	if err != nil {
		t.Fatal(err)
	}
	if o := stored(); o.String("security") != "wpaeap" || o.String("x_passphrase") != before {
		t.Fatal("security not switched or passphrase rewritten")
	}
	p, err := tree.Resolve(snap.Tree.Schema(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tree.Lookup(snap.Tree, p); ok {
		t.Fatal("stored passphrase published")
	}
	_, err = c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","passphrase":"own-key-6"}]}}]}}}`))
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "no passphrase of its own") {
		t.Fatal(err)
	}
	// Back to WPA Personal, the SSID takes its own passphrase again.
	if _, err := c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","security":"wpa-personal","passphrase":"own-key-6"}]}}]}}}`)); err != nil {
		t.Fatal(err)
	}
	if o := stored(); o.String("security") != "wpapsk" || o.String("x_passphrase") != "own-key-6" {
		t.Fatal("own passphrase not restored")
	}
}

func TestPrivateKeys(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	wire := func() string {
		rows, err := api.List(ctx, targettest.Site, unifiapi.WLANs)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range rows {
			if o.String("name") == "name-46" {
				return string(o["private_preshared_keys_enabled"]) + " " + string(o["private_preshared_keys"])
			}
		}
		t.Fatal("SSID missing")
		return ""
	}
	set := func(keys string) {
		t.Helper()
		_, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
			p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "ssids"}, {Name: "ssid", Keys: map[string]string{"name": "name-46"}}, {Name: "private-keys"}})
			if e != nil {
				return nil, e
			}
			if n, e = tree.Delete(n, p); e != nil {
				return nil, e
			}
			if keys == "" {
				return n, nil
			}
			if p, e = tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "ssids"}, {Name: "ssid", Keys: map[string]string{"name": "name-46"}}, {Name: "passphrase"}}); e != nil {
				return nil, e
			}
			if _, ok := tree.Lookup(n, p); ok {
				if n, e = tree.Delete(n, p); e != nil {
					return nil, e
				}
			}
			return targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","private-keys-enabled":true,"private-keys":{"network":[` + keys + `]}}]}}]}}}`)(n)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	set(`{"name":"name-39","passphrase":["sonos-key-3"]},{"name":"name-35","passphrase":["shared-key-1","fan-key-2"]}`)
	if got := wire(); got != `true [{"networkconf_id":"66f7e74c34646939166ca096","password":"sonos-key-3"},{"networkconf_id":"5fc17cf13464695abc6d554f","password":"shared-key-1"},{"networkconf_id":"5fc17cf13464695abc6d554f","password":"fan-key-2"}]` {
		t.Fatal(got)
	}
	// The SSID's own passphrase is the controller's placeholder now: it is not read, and wanting one is refused.
	snap, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) { return n, nil })
	if err != nil || bytes.Contains(tree.RootJSON(snap.Tree, false), []byte("placeholder-passphrase")) {
		t.Fatal(err, "placeholder published")
	}
	_, err = c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","passphrase":"own-key-6"}]}}]}}}`))
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "no passphrase of its own") {
		t.Fatal(err)
	}
	set(`{"name":"name-35","passphrase":["fan-key-2"]}`)
	if got := wire(); got != `true [{"networkconf_id":"5fc17cf13464695abc6d554f","password":"fan-key-2"}]` {
		t.Fatal(got)
	}
	set("")
	if got := wire(); got != `true []` {
		t.Fatal(got)
	}
	// Turning private keys off gives the SSID its own passphrase again.
	if _, err := c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","private-keys-enabled":false,"passphrase":"own-key-6"}]}}]}}}`)); err != nil {
		t.Fatal(err)
	}
	rows, err := api.List(ctx, targettest.Site, unifiapi.WLANs)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rows {
		if o.String("name") == "name-46" && o.String("x_passphrase") != "own-key-6" {
			t.Fatal("own passphrase not restored")
		}
	}
	if _, err := c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","private-keys-enabled":true}]}}]}}}`)); err == nil {
		t.Fatal("private keys enabled while the SSID keeps its passphrase")
	}
	// A controller that stores another key than it was sent fails the readback; the error names the path, never a key.
	if _, err := c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "ssids"}, {Name: "ssid", Keys: map[string]string{"name": "name-46"}}, {Name: "passphrase"}})
		if e != nil {
			return nil, e
		}
		if n, e = tree.Delete(n, p); e != nil {
			return nil, e
		}
		return targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","private-keys-enabled":true}]}}]}}}`)(n)
	}); err != nil {
		t.Fatal(err)
	}
	for _, o := range rows {
		if o.String("name") == "name-46" {
			f.RewriteAfterReply(unifiapi.WLANs, o.String("_id"), unifiapi.Object{"private_preshared_keys": []byte(`[{"networkconf_id":"5fc17cf13464695abc6d554f","password":"stored-key-5"}]`)})
		}
	}
	_, err = c.Change(ctx, targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","private-keys":{"network":[{"name":"name-35","passphrase":["sent-key-4"]}]}}]}}]}}}`))
	want := `controller readback differs from wanted configuration at /controller/sites/site[name=name-2]/ssids/ssid[name=name-46]/private-keys/network[name=name-35]/passphrase; rollback incomplete: wlanconf "name-46": rpc error: code = Aborted desc = wlanconf "name-46" changed meanwhile (fields private_preshared_keys)`
	if status.Code(err) != codes.Aborted || !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "-key-") {
		t.Fatal(err)
	}
}

// The controller fills in broadcasting_aps after an SSID write; a rollback is still possible.
func TestRollbackIgnoresMaintainedFields(t *testing.T) {
	f, api, c := targettest.Setup(t)
	ctx := t.Context()
	// Deleting a network that is not vlan-only fails after the SSID write.
	if _, err := api.Create(ctx, targettest.Site, unifiapi.Networks, unifiapi.Object{"name": []byte(`"draft"`)}); err != nil {
		t.Fatal(err)
	}
	rows, err := api.List(ctx, targettest.Site, unifiapi.WLANs)
	if err != nil {
		t.Fatal(err)
	}
	var ssid unifiapi.Object
	for _, o := range rows {
		if o.String("name") == "name-46" {
			ssid = o
		}
	}
	f.RewriteAfterReply(unifiapi.WLANs, ssid.String("_id"), unifiapi.Object{"broadcasting_aps": []byte(`["fake/ap"]`)})
	_, err = c.Change(ctx, func(n *tree.Node) (*tree.Node, error) {
		p, e := tree.Resolve(n.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": targettest.Site}}, {Name: "networks"}, {Name: "network", Keys: map[string]string{"name": "draft"}}})
		if e != nil {
			return nil, e
		}
		if n, e = tree.Delete(n, p); e != nil {
			return nil, e
		}
		return targettest.Update(`{"controller":{"sites":{"site":[{"name":"name-2","ssids":{"ssid":[{"name":"name-46","hidden":true}]}}]}}}`)(n)
	})
	if err == nil || !strings.HasSuffix(err.Error(), "rollback succeeded") {
		t.Fatal(err)
	}
	rows, err = api.List(ctx, targettest.Site, unifiapi.WLANs)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range rows {
		if o.String("_id") == ssid.String("_id") && (string(o["hide_ssid"]) != string(ssid["hide_ssid"]) || string(o["broadcasting_aps"]) != `["fake/ap"]`) {
			t.Fatalf("hide_ssid %s, broadcasting_aps %s", o["hide_ssid"], o["broadcasting_aps"])
		}
	}
}
