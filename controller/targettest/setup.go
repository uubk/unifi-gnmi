// Package targettest serves the sanitized Network capture to target tests.
package targettest

import (
	"log/slog"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

const Site = "name-2"

func Setup(t *testing.T) (*unififake.Controller, *unifiapi.Client, *controller.Target) {
	t.Helper()
	f, err := unififake.New("../captures/10.6.109", nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	api, err := unifiapi.New(f.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	return f, api, controller.New(api, Site, slog.Default())
}
func Update(raw string) func(*tree.Node) (*tree.Node, error) {
	return func(n *tree.Node) (*tree.Node, error) {
		v, err := tree.ParseRoot(n.Schema(), []byte(raw))
		if err != nil {
			return nil, err
		}
		return tree.Update(n, tree.Top(n.Schema()), v)
	}
}
