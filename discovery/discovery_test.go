package discovery_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/uubk/gnxi-kit/v2/target"
	"github.com/uubk/unifi-gnmi/controller/targettest"
	"github.com/uubk/unifi-gnmi/discovery"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestChurn(t *testing.T) {
	f, api, _ := targettest.Setup(t)
	r := target.New[string]("controller", nil)
	r.Put("controller", "controller")
	opened, closed := 0, 0
	d := discovery.New(api, r, func(_ context.Context, id discovery.Device) (string, func(), error) {
		opened++
		return id.Model, func() { closed++ }, nil
	}, slog.Default())
	ctx := t.Context()
	poll := func() {
		t.Helper()
		if err := d.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	poll()
	rows, err := api.List(ctx, targettest.Site, unifiapi.Devices)
	if err != nil {
		t.Fatal(err)
	}
	mac, id := rows[0].String("mac"), rows[0].String("_id")
	_, life, err := r.Resolve(ctx, mac)
	if err != nil {
		t.Fatal(err)
	}
	change := func(k, v string) {
		t.Helper()
		if err := f.Change(unifiapi.Devices, id, unifiapi.Object{k: []byte(v)}); err != nil {
			t.Fatal(err)
		}
		poll()
	}
	change("name", `"rename"`)
	if opened != 4 || closed != 0 || life.Err() != nil {
		t.Fatal("replaced stable generation")
	}
	change("_id", `"new adoption/opaque"`)
	if opened != 5 || closed != 1 || status.Code(context.Cause(life)) != codes.Unavailable {
		t.Fatal("retained the previous adoption under the same MAC")
	}
	id = "new adoption/opaque"
	_, life, err = r.Resolve(ctx, mac)
	if err != nil {
		t.Fatal(err)
	}
	change("model", `"new-model"`)
	value, next, err := r.Resolve(ctx, mac)
	if err != nil || value != "new-model" || status.Code(context.Cause(life)) != codes.Unavailable || next.Err() != nil {
		t.Fatal("replacement")
	}
	change("adopted", `false`)
	if status.Code(context.Cause(next)) != codes.Unavailable {
		t.Fatal("removal")
	}
	change("type", `"ugw"`)
	change("adopted", `true`)
	if _, _, err := r.Resolve(ctx, mac); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	d.Close()
	if closed != opened {
		t.Fatal("leaked targets")
	}
	if _, _, err := r.Resolve(ctx, ""); err != nil {
		t.Fatal(err)
	}
}
