package models_test

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/internal/yanggen"
	"github.com/uubk/unifi-gnmi/models"
)

var freeze = flag.Bool("freeze", false, "write the additive compatibility baseline")

func TestContract(t *testing.T) {
	lines := map[string]bool{}
	for _, m := range models.All() {
		var walk func(string, *schema.Node)
		walk = func(path string, n *schema.Node) {
			path += "/" + n.Name
			typ := n.Type
			typ.Enum = nil // Additions are compatible; each existing value is checked below.
			lines[fmt.Sprintf("%s kind=%d keys=%v type=%+v secret=%t", path, n.Kind, n.Keys, typ, n.Secret)] = true
			for _, e := range n.Type.Enum {
				lines[path+" enum "+e] = true
			}
			for _, c := range n.Children {
				walk(path, c)
			}
		}
		walk(m.Module, m.Root)
		out, err := yanggen.Render(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile("../yang/" + m.Module + ".yang")
		if err != nil || !bytes.Equal(got, out) {
			t.Errorf("%s: generated YANG differs; %v", m.Module, err)
		}
		t.Run(m.Module, func(t *testing.T) { yanggen.Validate(t, m) })
	}
	if *freeze {
		if err := os.WriteFile("testdata/contract", []byte(strings.Join(slices.Sorted(maps.Keys(lines)), "\n")+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	baseline, err := os.ReadFile("testdata/contract")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(baseline)) {
		if !lines[strings.TrimSuffix(line, "\n")] {
			t.Errorf("removed or retyped: %s", line)
		}
	}
}
