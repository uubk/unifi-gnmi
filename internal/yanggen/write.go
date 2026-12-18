// Package yanggen writes YANG modules from gateway schemas.
package yanggen

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/uubk/gnxi-kit/v2/schema"
)

// Render writes one module.
func Render(m *schema.Schema) ([]byte, error) {
	var b bytes.Buffer
	if err := m.YANG(&b); err != nil {
		return nil, fmt.Errorf("generate %s: %w", m.Module, err)
	}
	return b.Bytes(), nil
}

func Write(dir string, modules ...*schema.Schema) error {
	for _, m := range modules {
		b, err := Render(m)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, m.Module+".yang"), b, 0644); err != nil {
			return err
		}
	}
	return nil
}
