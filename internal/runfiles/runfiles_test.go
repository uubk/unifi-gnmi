package runfiles

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RUNFILES_DIR", dir)
	want := filepath.Join(dir, "input")
	if err := os.WriteFile(want, nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Path("input")
	if err != nil || got != want {
		t.Fatalf("Path = %q, %v; want %q", got, err, want)
	}
	if _, err := Path("absent"); err == nil {
		t.Fatal("missing runfile accepted")
	}
}
