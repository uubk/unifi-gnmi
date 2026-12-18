package gateway

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/state"
)

func TestConfiguredGatewayWithoutLoadedTargetsIsNotReady(t *testing.T) {
	f := &fleet{statuses: newStatusSet(slog.New(slog.NewTextHandler(io.Discard, nil)))}
	if err := f.publish(gatewaySettings{doc: testDocument()}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRecorder()
	f.metricsHandler(new(metrics.Registry)).ServeHTTP(r, httptest.NewRequest(http.MethodGet, metrics.PathReady, nil))
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("configured gateway without loaded targets: %d %q", r.Code, r.Body.String())
	}
}

func TestUnreadTargetStatus(t *testing.T) {
	const sw = "02:00:00:00:00:06"
	controller, err := unififake.New("../../captures/10.6.109", nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(controller.Close)
	controller.FailNextRead(sw, 503, "offline")
	f, registry, _, _ := startTestFleet(t, controller)
	if _, _, err := registry.Lookup(sw); err != nil {
		t.Fatalf("failed discovery is not a known target: %v", err)
	}
	var found bool
	for _, status := range f.statuses.metrics() {
		if status.Name == sw {
			found = true
			if status.Ready || status.ReadFailures != 1 || !status.LastRead.IsZero() {
				t.Fatalf("failed target metrics %+v", status)
			}
		}
	}
	if !found {
		t.Fatal("failed target is absent from metrics")
	}
	snap, _ := f.statuses.Current()
	for _, leaf := range []string{"reachable", "error", "read-failures"} {
		p, err := tree.Resolve(state.GatewayOper.Root, []tree.Elem{{Name: "gateway-oper"}, {Name: "target", Keys: map[string]string{"name": sw}}, {Name: leaf}})
		if err != nil {
			t.Fatal(err)
		}
		n, ok := tree.Lookup(snap.Tree, p)
		if !ok {
			t.Fatalf("failed target has no %s", leaf)
		}
		value := n.Values()[0]
		switch leaf {
		case "reachable":
			if value != "false" {
				t.Fatalf("reachable = %s", value)
			}
		case "error":
			if !strings.Contains(value, "503") {
				t.Fatalf("error = %q", value)
			}
		case "read-failures":
			if value != "1" {
				t.Fatalf("read-failures = %s", value)
			}
		}
	}
}
