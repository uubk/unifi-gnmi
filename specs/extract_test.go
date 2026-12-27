package specs_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
	"github.com/uubk/unifi-gnmi/specs"
)

var documents = map[string]string{
	"Device":        `{"port_overrides":[{"forward":"nested","op_mode":"x"}]}`,
	"PortConf":      `{"op_mode":"test","forward":"braces } and {"}`,
	"WlanConf":      `{"hide_ssid":"fixture","x_passphrase":"fixture"}`,
	"NetworkConf":   `{"purpose":"test","vlan":"test"}`,
	"Setting":       `{"mgmt":{},"country":{}}`,
	"RadiusProfile": `{"auth_servers":[{"ip":"fixture"}],"acct_servers":[]}`,
}

func deb(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	var compressed bytes.Buffer
	x, err := xz.NewWriter(&compressed)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(x)
	for name, b := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(b)), Mode: 0644}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	for _, entry := range []struct {
		name string
		data []byte
	}{{"control.tar.gz", []byte{0}}, {"data.tar.xz", compressed.Bytes()}} {
		fmt.Fprintf(&ar, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", entry.name, 0, 0, 0, "100644", len(entry.data))
		ar.Write(entry.data)
		if len(entry.data)%2 != 0 {
			ar.WriteByte('\n')
		}
	}
	p := filepath.Join(t.TempDir(), "fixture.deb")
	if err := os.WriteFile(p, ar.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtract(t *testing.T) {
	var native, jar bytes.Buffer
	zw := zip.NewWriter(&jar)
	for name, doc := range documents {
		native.WriteString("\x00\xff!" + doc)
		w, err := zw.Create("api/fields/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(w, doc)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	const binary, depsJar = "./usr/lib/unifi/lib/unifi", "./usr/lib/unifi/lib/internal/internal-dependencies.jar"
	for _, tc := range []struct {
		name    string
		entries map[string][]byte
		wantErr string
	}{
		{"native", map[string][]byte{binary: native.Bytes()}, ""},
		{"JVM", map[string][]byte{"./usr/lib/unifi/lib/internal/core.jar": jar.Bytes()}, ""},
		{"native and JVM alike", map[string][]byte{binary: native.Bytes(), depsJar: jar.Bytes()}, ""},
		{"native and JVM differ", map[string][]byte{binary: bytes.Replace(native.Bytes(), []byte(`"vlan":"test"`), []byte(`"vlan":"other"`), 1), depsJar: jar.Bytes()}, "NetworkConf"},
		{"ambiguous", map[string][]byte{binary: append(bytes.Clone(native.Bytes()), `{"port_overrides":[]}`...)}, "Device"},
		{"absent", map[string][]byte{binary: bytes.Replace(native.Bytes(), []byte(documents["PortConf"]), nil, 1)}, "PortConf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			err := specs.Extract(deb(t, tc.entries), dir)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %s error, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := specs.LoadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range documents {
				b, err := os.ReadFile(filepath.Join(dir, name+".json"))
				if err != nil || strings.TrimSpace(string(b)) != want || got[name] == nil {
					t.Errorf("%s = %s (%v)", name, b, err)
				}
			}
		})
	}
}
