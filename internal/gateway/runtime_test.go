package gateway

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/gnxi-kit/v2/store"
	"github.com/uubk/gnxi-kit/v2/target"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/models"
)

type gatewayEdit struct {
	elems []tree.Elem
	value string
}

func applyGatewayEdits(t *testing.T, f *fleet, edits ...gatewayEdit) {
	t.Helper()
	snap, err := f.change(t.Context(), func(old *tree.Node) (*tree.Node, error) {
		var err error
		for _, edit := range edits {
			p, e := tree.Resolve(models.Gateway.Root, edit.elems)
			if e != nil {
				return nil, e
			}
			value, e := tree.ParseJSON(p, []byte(edit.value))
			if e != nil {
				return nil, e
			}
			old, err = tree.Update(old, p, value)
			if err != nil {
				return nil, err
			}
		}
		return old, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil {
		t.Fatal("Set returned no gateway configuration")
	}
}

func gatewayLeaf(elems ...tree.Elem) []tree.Elem {
	return append([]tree.Elem{{Name: "gateway"}}, elems...)
}

func startTestFleet(t *testing.T, controller *unififake.Controller) (*fleet, *target.Registry[services], string, string) {
	t.Helper()
	doc := testDocument()
	doc.Controller.URL = controller.Config().URL
	doc.Controller.CertSHA256 = controller.Config().CertSHA256
	raw, err := doc.fileJSON()
	if err != nil {
		t.Fatal(err)
	}
	settingsDir, secretsDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(settingsDir, GatewayFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretsDir, APIKeyKey), []byte(controller.Config().APIKey), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := store.Open(settingsDir, false)
	if err != nil {
		t.Fatal(err)
	}
	secrets, err := store.Open(secretsDir, true)
	if err != nil {
		t.Fatal(err)
	}
	registry := target.New[services](ControllerName, nil)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	f, err := newFleet(ctx, access.Places{Settings: settings, Secrets: secrets}, registry, new(metrics.Registry), log)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.close)
	return f, registry, settingsDir, secretsDir
}

func TestRuntimeChanges(t *testing.T) {
	first, err := unififake.New("../../captures/10.6.109", nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first.Close)
	second, err := unififake.New("../../captures/10.6.109", nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	f, registry, settingsDir, secretsDir := startTestFleet(t, first)
	life := func(name string) context.Context {
		t.Helper()
		_, life, err := registry.Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		return life
	}
	const sw, other = "02:00:00:00:00:06", "02:00:00:00:00:04"
	controllerLife, switchLife, otherLife := life(ControllerName), life(sw), life(other)
	applyGatewayEdits(t, f, gatewayEdit{gatewayLeaf(tree.Elem{Name: "discovery-poll"}), `"40ms"`})
	for name, old := range map[string]context.Context{ControllerName: controllerLife, sw: switchLife, other: otherLife} {
		if old.Err() != nil {
			t.Fatalf("discovery interval restarted %s", name)
		}
	}
	applyGatewayEdits(t, f, gatewayEdit{gatewayLeaf(tree.Elem{Name: "target", Keys: map[string]string{"name": sw}}, tree.Elem{Name: "provision-timeout"}), `"1s"`})
	if switchLife.Err() == nil {
		t.Fatal("changed device was not restarted")
	}
	if controllerLife.Err() != nil || otherLife.Err() != nil {
		t.Fatal("a per-device override restarted another target")
	}
	switchLife = life(sw)
	controllerLife, otherLife = life(ControllerName), life(other)
	applyGatewayEdits(t, f,
		gatewayEdit{gatewayLeaf(tree.Elem{Name: "controller"}, tree.Elem{Name: "url"}), strconv.Quote(second.Config().URL)},
		gatewayEdit{gatewayLeaf(tree.Elem{Name: "controller"}, tree.Elem{Name: "cert-sha256"}), strconv.Quote(second.Config().CertSHA256)},
		gatewayEdit{gatewayLeaf(tree.Elem{Name: "controller"}, tree.Elem{Name: "api-key"}), strconv.Quote(second.Config().APIKey)},
	)
	for name, old := range map[string]context.Context{ControllerName: controllerLife, sw: switchLife, other: otherLife} {
		if old.Err() == nil {
			t.Errorf("controller reconnect left %s running", name)
		}
	}
	first.Close()
	if err := f.runtime.ctrl.Refresh(t.Context()); err != nil {
		t.Fatalf("reconnected controller cannot be read: %v", err)
	}
	if got := f.runtime.ctrl.Version().Network; got != "10.6.109" {
		t.Fatalf("reconnected controller version %q", got)
	}
	stored, err := os.ReadFile(filepath.Join(settingsDir, GatewayFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{second.Config().APIKey, "api-key", "password"} {
		if strings.Contains(string(stored), unwanted) {
			t.Errorf("gateway.json holds %q: %s", unwanted, stored)
		}
	}
	for _, want := range []string{`"discovery-poll": "40ms"`, `"provision-timeout": "1s"`} {
		if !strings.Contains(string(stored), want) {
			t.Errorf("gateway.json lacks %s: %s", want, stored)
		}
	}
	secret, err := os.ReadFile(filepath.Join(secretsDir, APIKeyKey))
	if err != nil || string(secret) != second.Config().APIKey {
		t.Fatalf("stored API key %q, %v", secret, err)
	}
}
