package mapping

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/uubk/gnxi-kit/v2/schema"
	"github.com/uubk/unifi-gnmi/internal/runfiles"
	"github.com/uubk/unifi-gnmi/specs"
)

func TestFieldSpecifications(t *testing.T) {
	paths := strings.Fields(os.Getenv("UNIFI_SPEC_DIRS"))
	if len(paths) == 0 {
		t.Skip("opt in with bazel test //mapping:specs_test")
	}
	minors := map[int]string{}
	for _, v := range releases {
		minors[v.major*100+v.minor] = v.String()
	}
	for _, p := range paths {
		v := strings.ReplaceAll(strings.TrimPrefix(filepath.Base(filepath.Dir(filepath.Dir(p))), "v"), "_", ".")
		m, err := Select(v)
		if err != nil || minors[m.minor()] != v {
			t.Fatalf("unexpected spec release %s", v)
		}
		delete(minors, m.minor())
		t.Run(v, func(t *testing.T) {
			if !filepath.IsAbs(p) {
				p, err = runfiles.Path(p)
				if err != nil {
					t.Fatal(err)
				}
			}
			defs, err := specs.LoadDir(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range append([]kind{network, profile, ssid, radius, sw, ap, port, radio}, slices.Sorted(maps.Keys(settings))...) {
				obj := defs[string(k)]
				_, isSetting := settings[k]
				if isSetting {
					if err := json.Unmarshal(defs["Setting"][string(k)], &obj); err != nil {
						t.Fatalf("Setting.%s: %v", k, err)
					}
				}
				switch k {
				case sw, ap:
					obj = defs["Device"]
				case port, radio:
					var children []map[string]json.RawMessage
					if err := json.Unmarshal(defs["Device"][string(k)], &children); err != nil || len(children) != 1 {
						t.Fatalf("Device.%s: invalid field definitions", k)
					}
					obj = children[0]
				}
				unmapped := maps.Clone(obj)
				for _, x := range fields(k) {
					def, exists := obj[x.key]
					if m.active(x) != exists {
						t.Errorf("%s.%s exists=%t, active=%t", k, x.key, exists, m.active(x))
					}
					if !exists {
						continue
					}
					delete(unmapped, x.key)
					n := k.model().Child(x.leaf)
					if n == nil {
						t.Fatalf("%s: missing model leaf %s", k, x.leaf)
					}
					if n.Kind == schema.Container {
						entry := []string{"ip", "port", "x_secret"}
						if x.key == "private_preshared_keys" {
							entry = []string{"networkconf_id", "password"}
						}
						var a []map[string]json.RawMessage
						if err := json.Unmarshal(def, &a); err != nil || len(a) != 1 || !slices.Equal(slices.Sorted(maps.Keys(a[0])), entry) {
							t.Errorf("%s.%s: expected entries with %v", k, x.key, entry)
						}
						continue
					}
					if n.Kind == schema.LeafList && x.key != "aggregate_num_ports" {
						var a []json.RawMessage
						if err := json.Unmarshal(def, &a); err != nil || len(a) != 1 {
							t.Errorf("%s.%s: not a scalar array", k, x.key)
							continue
						}
						def = a[0]
					}
					var pattern string
					if err := json.Unmarshal(def, &pattern); err != nil {
						t.Errorf("%s.%s: not a scalar", k, x.key)
						continue
					}
					if x.leaf == "width-mhz" || x.leaf == "speed-mbps" || x.leaf == "channel" || x.leaf == "backup-channel" || x.leaf == "stp-priority" {
						checkNumericChoices(t, m, k, x, n, pattern)
					}
					if k == radio && len(n.Type.Ranges) != 0 {
						re := regexp.MustCompile("^(?:" + pattern + ")$")
						ranges := n.Type.Ranges
						for i := ranges[0].Min - 1; i <= ranges[len(ranges)-1].Max+1; i++ {
							s := strconv.FormatInt(i, 10)
							_, err := n.Type.Canonical(s)
							if (err == nil) != re.MatchString(s) {
								t.Errorf("radio.%s: range differs at %s", x.key, s)
								break
							}
						}
					}
					if n.Kind == schema.Leaf {
						if isSetting {
							reset, _ := m.merge(k, object{x.key: nil}, object{})
							allow := regexp.MustCompile("^(?:" + pattern + ")$").MatchString("")
							if allow != (string(reset[x.key]) == `""`) {
								t.Errorf("Setting.%s.%s empty reset permitted=%t", k, x.key, allow)
							}
						}
						for r, kind := range kinds {
							if kind == k {
								reset, _ := m.MergeBody(r, object{x.key: nil}, object{})
								allowed := pattern == "" || regexp.MustCompile("^(?:"+pattern+")$").MatchString("")
								if allowed != (string(reset[x.key]) == `""`) {
									t.Errorf("%s.%s: empty reset permitted=%t", k, x.key, allowed)
								}
								break
							}
						}
					}
					if lo, hi := x.bounds(); hi != 0 && x.key != "aggregate_num_ports" {
						re := regexp.MustCompile("^(?:" + pattern + ")$")
						for _, v := range []int{lo - 1, lo, hi, hi + 1} {
							if re.MatchString(strconv.Itoa(v)) != (v >= lo && v <= hi) {
								t.Errorf("%s.%s: numeric boundary differs at %d", k, x.key, v)
							}
						}
					}
					if n.Type.Base == schema.Enum || n.Type.Base == schema.Boolean {
						allowed := strings.Split(pattern, "|")
						if x.leaf == "authentication" {
							allowed = slices.DeleteFunc(allowed, func(v string) bool { return v == "identity" })
						}
						var mapped []string
						if n.Type.Base == schema.Boolean {
							mapped = []string{"true", "false"}
						} else {
							for _, val := range n.Type.Enum {
								wire, ok := m.enumWire(k, x.leaf, val)
								if !ok {
									continue
								}
								mapped = append(mapped, wire)
								back, err := m.scalar(nil, k, x, n, wire, false)
								if err != nil || back != val {
									t.Errorf("%s.%s: %q does not round trip", k, x.key, val)
								}
							}
						}
						slices.Sort(mapped)
						slices.Sort(allowed)
						if !slices.Equal(mapped, allowed) {
							t.Errorf("%s.%s: mapped %v, allowed %v", k, x.key, mapped, allowed)
						}
					}
				}
				t.Logf("%s unmapped: %s", k, strings.Join(slices.Sorted(maps.Keys(unmapped)), ", "))
			}
		})
	}
	if len(minors) != 0 {
		t.Errorf("missing field specifications for %v", minors)
	}
}

func checkNumericChoices(t *testing.T, m Mapper, k kind, x field, n *schema.Node, pattern string) {
	t.Helper()
	choices := map[string]bool{}
	for _, part := range strings.Split(pattern, "|") {
		switch part {
		case "[0-9]":
			for i := 0; i <= 9; i++ {
				choices[strconv.Itoa(i)] = true
			}
		case "[1][0-4]":
			for i := 10; i <= 14; i++ {
				choices[strconv.Itoa(i)] = true
			}
		default:
			choices[part] = true
		}
	}
	for v := range choices {
		model, err := m.scalar(nil, k, x, n, v, false)
		if err != nil {
			t.Errorf("%s.%s has no mapping for %s", k, x.key, v)
			continue
		}
		wire, err := m.scalar(nil, k, x, n, model, true)
		if err != nil || fmt.Sprint(wire) != v {
			t.Errorf("%s.%s cannot write %s", k, x.key, v)
		}
	}
	if x.leaf == "channel" || x.leaf == "backup-channel" {
		for i := 0; i <= 255; i++ {
			for _, s := range []string{strconv.Itoa(i), strconv.Itoa(i) + ".5"} {
				if m.channel(x.leaf, s) != choices[s] {
					t.Errorf("channel %s: spec accepts=%v", s, choices[s])
				}
			}
		}
	}
}
