package specs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Fields maps object names to their field definitions. A definition may itself
// be an object or an array, not just a pattern string.
type Fields map[string]map[string]json.RawMessage

func LoadDir(dir string) (Fields, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := Fields{}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() {
			continue
		}
		p := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if fields == nil {
			return nil, fmt.Errorf("%s: expected an object", p)
		}
		out[name] = fields
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no JSON field definitions", dir)
	}
	return out, nil
}
