package manifest

import (
	"fmt"
	"strings"
	"testing"
)

func TestManifest(t *testing.T) {
	row := func(v, ch, name string) string {
		return fmt.Sprintf(`{"version":%q,"channel":%q,"sha256_checksum":%q,"_links":{"data":{"href":%q}}}`, v, ch, strings.Repeat("ab", 32), "https://example.org/"+name)
	}
	rows := []string{row("v10.0.2-500-1", "release", "z"), row("v8.9.9-400-1", "release", "old"), row("v9.0.0-10-1", "release", "first"), row("v11.1.1-100-1", "beta", "preview"), row("v10.0.2-500-1", "release", "a")}
	got, err := manifest(strings.NewReader(`{"_embedded":{"firmware":[` + strings.Join(rows, ",") + `]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != "9.0.0" || got[1].URL != "https://example.org/a" {
		t.Fatalf("manifest: %v", got)
	}
}
