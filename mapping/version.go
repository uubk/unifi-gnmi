// Package mapping translates stable configuration trees to and from UniFi objects.
package mapping

import (
	"fmt"
	"strconv"
	"strings"
)

type version struct{ major, minor, patch int }

func (v version) less(w version) bool {
	if v.major != w.major {
		return v.major < w.major
	}
	if v.minor != w.minor {
		return v.minor < w.minor
	}
	return v.patch < w.patch
}
func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

// Mapper is immutable and reusable across targets on the same controller.
type Mapper struct {
	selected       version
	Newer          bool
	inheritsSwitch bool
}

func (m Mapper) Version() string { return m.selected.String() }
func Select(s string) (Mapper, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Mapper{}, fmt.Errorf("invalid Network version %q", s)
	}
	var v version
	for i, p := range []*int{&v.major, &v.minor, &v.patch} {
		n, err := strconv.ParseUint(parts[i], 10, 31)
		if err != nil {
			return Mapper{}, fmt.Errorf("invalid Network version %q: %w", s, err)
		}
		*p = int(n)
	}
	if v.major < 9 {
		return Mapper{}, fmt.Errorf("unsupported Network version %s: minimum is 9.0", v)
	}
	m := Mapper{selected: version{9, 0, 0}}
	for _, release := range releases {
		if v.less(release) {
			break
		}
		m.selected = release
	}
	m.Newer = releases[len(releases)-1].less(v)
	return m, nil
}

var releases = []version{{9, 0, 108}, {9, 0, 114}, {9, 0, 118}, {9, 0, 120}, {9, 0, 122}, {9, 1, 120}, {9, 2, 87}, {9, 3, 43}, {9, 3, 45}, {9, 4, 19}, {9, 5, 21}, {10, 0, 160}, {10, 0, 162}, {10, 1, 84}, {10, 1, 85}, {10, 1, 89}, {10, 2, 105}, {10, 3, 55}, {10, 3, 58}, {10, 4, 57}, {10, 5, 67}, {10, 6, 101}, {10, 6, 106}, {10, 6, 109}, {11, 0, 97}, {11, 0, 99}, {11, 0, 103}, {11, 0, 104}, {11, 1, 61}, {11, 1, 65}}
