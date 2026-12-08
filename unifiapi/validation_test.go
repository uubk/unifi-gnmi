package unifiapi_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/uubk/unifi-gnmi/internal/runfiles"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/specs"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

func TestWriteValidation(t *testing.T) {
	fields := specs.Fields{"Device": {"port_overrides": json.RawMessage(`[{"port_idx":"[1-9]"}]`)}, "NetworkConf": {"domain_name": json.RawMessage(`"(?=.{1,64}$)(?!-)[a-z.-]+(?<!-)"`)}, "Setting": {"mgmt": json.RawMessage(`{"auto_upgrade":"true|false"}`)}}
	fields["PortConf"] = map[string]json.RawMessage{"poe_mode": json.RawMessage(`"auto|off"`), "voice_networkconf_id": json.RawMessage(`""`)}
	checkValidation(t, fields)
}
func TestNetwork106109Writes(t *testing.T) {
	rel := os.Getenv("FIELDS")
	if rel == "" {
		if os.Getenv("TEST_SRCDIR") != "" {
			t.Fatal("Bazel target missing FIELDS")
		}
		t.Skip("release fields are a Bazel data dependency")
	}
	dir, err := runfiles.Path(rel)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := specs.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkValidation(t, fields)
}
func checkValidation(t *testing.T, fields specs.Fields) {
	t.Helper()
	f, err := unififake.New(captureDir, fields, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := unifiapi.New(f.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := t.Context()
	sites, err := c.Sites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site := field(t, sites[0], "name")
	ds, err := c.List(ctx, site, unifiapi.Devices)
	if err != nil {
		t.Fatal(err)
	}
	id := field(t, ds[0], "_id")
	bad := func(err error) {
		t.Helper()
		var e *unifiapi.Error
		if !errors.As(err, &e) || e.Status != 400 || e.RC != unifiapi.InvalidPayload {
			t.Fatalf("want invalid field error; got %v", err)
		}
	}
	patch := func(s string) unifiapi.Object { return unifiapi.Object{"port_overrides": json.RawMessage(s)} }
	profile, err := c.Create(ctx, site, unifiapi.PortProfiles, unifiapi.Object{"name": []byte(`"fixture"`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"forward", "native_networkconf_id", "setting_preference"} {
		if profile[key] == nil {
			t.Fatal("missing create default", key)
		}
	}
	profileID := field(t, profile, "_id")
	for _, invalid := range []string{`null`, `""`} {
		_, err := c.Update(ctx, site, unifiapi.PortProfiles, profileID, unifiapi.Object{"poe_mode": []byte(invalid), "name": []byte(`"partial"`)})
		bad(err)
	}
	profile, err = c.Update(ctx, site, unifiapi.PortProfiles, profileID, unifiapi.Object{"voice_networkconf_id": []byte(`""`)})
	if err != nil || field(t, profile, "name") != "fixture" || string(profile["voice_networkconf_id"]) != `""` {
		t.Fatal("empty reference reset or atomic rejection failed", err)
	}
	good, err := c.Update(ctx, site, unifiapi.Devices, id, patch(`[{"port_idx":3,"lag_idx":123,"setting_preference":"manual"}]`))
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{`[{"port_idx":3},{"port_idx":1234}]`, `{"port_idx":3}`, `null`} {
		_, err = c.Update(ctx, site, unifiapi.Devices, id, patch(invalid))
		bad(err)
	}
	read, err := c.Device(ctx, site, field(t, good, "mac"))
	if err != nil || string(read["port_overrides"]) != string(good["port_overrides"]) || field(t, read, "cfgversion") != field(t, good, "cfgversion") {
		t.Fatal("rejected device write modified state")
	}
	networks := func(domain string) error {
		_, err := c.Create(ctx, site, unifiapi.Networks, unifiapi.Object{"domain_name": json.RawMessage(domain)})
		return err
	}
	if err := networks(`"ok.example"`); err != nil {
		t.Fatal(err)
	}
	bad(networks(`"-bad.example"`))
	settings, err := c.List(ctx, site, unifiapi.Settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range settings {
		if field(t, setting, "key") == "mgmt" {
			_, err = c.UpdateSetting(ctx, site, "mgmt", field(t, setting, "_id"), unifiapi.Object{"auto_upgrade": json.RawMessage(`"no"`)})
			bad(err)
			return
		}
	}
	t.Fatal("missing mgmt setting")
}
