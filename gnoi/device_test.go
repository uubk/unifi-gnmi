package gnoi_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	h "github.com/openconfig/gnoi/healthz"
	o "github.com/openconfig/gnoi/os"
	s "github.com/openconfig/gnoi/system"
	"github.com/uubk/unifi-gnmi/controller/targettest"
	"github.com/uubk/unifi-gnmi/gnoi"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestChangedUpgradeOffer(t *testing.T) {
	var offered, commanded atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			version := "requested"
			if offered.Swap(true) {
				version = "replacement"
			}
			fmt.Fprintf(w, `{"meta":{"rc":"ok"},"data":[{"_id":"id","adopted":true,"upgrade_to_firmware":%q}]}`, version)
			return
		}
		commanded.Store(true)
		fmt.Fprint(w, `{"meta":{"rc":"ok"},"data":[]}`)
	}))
	defer srv.Close()
	c, err := unifiapi.New(unifiapi.Config{URL: srv.URL, CertSHA256: fmt.Sprintf("%x", sha256.Sum256(srv.Certificate().Raw)), APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := gnoi.New(c, "site", "02:00:00:00:00:01", "id")
	_, err = b.OS.Activate(t.Context(), &o.ActivateRequest{Version: "requested"})
	if status.Code(err) != codes.FailedPrecondition || commanded.Load() {
		t.Fatalf("offer replaced: err=%v, sent upgrade=%t", err, commanded.Load())
	}
}

func TestDeviceOperations(t *testing.T) {
	f, c, _ := targettest.Setup(t)
	ctx := t.Context()
	const site = targettest.Site
	const mac = "02:00:00:00:00:06"
	b := gnoi.New(c, site, mac, "66f6f7d23464692263ae1388")
	v, err := b.OS.Verify(ctx, &o.VerifyRequest{})
	if err != nil || v.Version != "7.6.11.17272" {
		t.Fatal(v, err)
	}
	if _, err = b.OS.Activate(ctx, &o.ActivateRequest{Version: "other"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("unoffered: %v", err)
	}
	if _, err = b.System.Reboot(ctx, &s.RebootRequest{Method: s.RebootMethod_POWERDOWN}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("powerdown: %v", err)
	}
	if _, err = b.System.Reboot(ctx, &s.RebootRequest{Method: s.RebootMethod_COLD}); err != nil {
		t.Fatal(err)
	}
	r, err := b.System.RebootStatus(ctx, &s.RebootStatusRequest{})
	if err != nil || !r.Active {
		t.Fatal(r, err)
	}
	health, err := b.Healthz.Get(ctx, &h.GetRequest{})
	if err != nil || health.GetComponent().GetStatus() != h.Status_STATUS_UNHEALTHY {
		t.Fatal(health, err)
	}
	f.Advance(time.Second)
	r, err = b.System.RebootStatus(ctx, &s.RebootStatusRequest{})
	if err != nil || r.Active || r.GetStatus().GetStatus() != s.RebootStatus_STATUS_SUCCESS {
		t.Fatal(r, err)
	}
	health, err = b.Healthz.Get(ctx, &h.GetRequest{})
	if err != nil || health.GetComponent().GetStatus() != h.Status_STATUS_HEALTHY {
		t.Fatal(health, err)
	}
	d, err := c.Device(ctx, site, mac)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Change(unifiapi.Devices, d.String("_id"), unifiapi.Object{"upgrade_to_firmware": []byte(`"next"`)}); err != nil {
		t.Fatal(err)
	}
	a, err := b.OS.Activate(ctx, &o.ActivateRequest{Version: "next"})
	if err != nil || a.GetActivateOk() == nil {
		t.Fatal(a, err)
	}
	f.Advance(time.Second)
	v, err = b.OS.Verify(ctx, &o.VerifyRequest{})
	if err != nil || v.Version != "next" {
		t.Fatal(v, err)
	}
	for _, patch := range []unifiapi.Object{
		{"adopted": []byte(`false`)},
		{"adopted": []byte(`true`), "_id": []byte(`"replacement"`)},
	} {
		patch["upgrade_to_firmware"] = []byte(`"later"`)
		if err := f.Change(unifiapi.Devices, d.String("_id"), patch); err != nil {
			t.Fatal(err)
		}
		if _, err := b.System.Reboot(ctx, &s.RebootRequest{Method: s.RebootMethod_COLD}); status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("stale restart: %v", err)
		}
		if _, err := b.OS.Activate(ctx, &o.ActivateRequest{Version: "later"}); status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("stale upgrade: %v", err)
		}
	}
}
