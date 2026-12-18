package yanggen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/uubk/gnxi-kit/v2/schema"
)

// Validate checks the generated module with yanglint when it is installed.
func Validate(t testing.TB, s *schema.Schema) {
	t.Helper()
	yanglint, err := exec.LookPath("yanglint")
	if err != nil {
		t.Skip("yanglint is not installed")
	}
	raw, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), s.Module+".yang")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(yanglint, file).CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("yanglint: %v\n%s", err, out)
	}
}
