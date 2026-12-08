package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/uubk/unifi-gnmi/specs"
)

func keys[V any](a, b map[string]V) []string {
	s := slices.AppendSeq(slices.Collect(maps.Keys(a)), maps.Keys(b))
	slices.Sort(s)
	return slices.Compact(s)
}

func diff(w io.Writer, oldDir, newDir string) error {
	old, err := specs.LoadDir(oldDir)
	if err != nil {
		return err
	}
	next, err := specs.LoadDir(newDir)
	if err != nil {
		return err
	}
	for _, name := range keys(old, next) {
		a, err := leaves(old[name])
		if err != nil {
			return err
		}
		b, err := leaves(next[name])
		if err != nil {
			return err
		}
		var lines strings.Builder
		for _, path := range keys(a, b) {
			before, was := a[path]
			after, is := b[path]
			switch {
			case !was:
				fmt.Fprintf(&lines, "  + %s = %s\n", path, after)
			case !is:
				fmt.Fprintf(&lines, "  - %s\n", path)
			case before != after:
				fmt.Fprintf(&lines, "  ~ %s: %s => %s\n", path, before, after)
			}
		}
		if lines.Len() > 0 {
			if _, err := fmt.Fprintf(w, "%s\n%s", name, &lines); err != nil {
				return err
			}
		}
	}
	return nil
}

func leaves(fields map[string]json.RawMessage) (map[string]string, error) {
	out := map[string]string{}
	for field, raw := range fields {
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		if err := flatten(out, field, v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func flatten(out map[string]string, path string, v any) error {
	switch x := v.(type) {
	case map[string]any:
		if len(x) > 0 {
			for k, child := range x {
				if err := flatten(out, path+"."+k, child); err != nil {
					return err
				}
			}
			return nil
		}
	case []any:
		if len(x) == 1 {
			return flatten(out, path+"[]", x[0])
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	out[path] = string(b)
	return nil
}
