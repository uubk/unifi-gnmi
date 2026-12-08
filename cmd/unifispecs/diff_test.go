package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDiff(t *testing.T) {
	old, newDir := t.TempDir(), t.TempDir()
	for dir, doc := range map[string]string{old: `{"ports":[{"old":true,"speed":"10"}],"same":{"a":1,"b":2}}`, newDir: `{"same":{"b":2,"a":1},"ports":[{"speed":"100","extra":false}]}`} {
		if err := os.WriteFile(filepath.Join(dir, "Device.json"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := diff(&out, old, newDir); err != nil {
		t.Fatal(err)
	}
	want := "Device\n  + ports[].extra = false\n  - ports[].old\n  ~ ports[].speed: \"10\" => \"100\"\n"
	if out.String() != want {
		t.Fatalf("diff = %s; want %s", &out, want)
	}
}
