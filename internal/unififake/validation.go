package unififake

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dlclark/regexp2"
	"github.com/uubk/unifi-gnmi/specs"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type rule func(json.RawMessage) bool
type fieldRules map[string]rule

func compile(fields specs.Fields) (map[resource]fieldRules, error) {
	out := map[resource]fieldRules{}
	for r, name := range map[resource]string{unifiapi.Devices: "Device", unifiapi.PortProfiles: "PortConf", unifiapi.Networks: "NetworkConf", unifiapi.WLANs: "WlanConf", unifiapi.Settings: "Setting", unifiapi.RadiusProfiles: "RadiusProfile"} {
		rules, err := objectRules(fields[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[r] = rules
	}
	return out, nil
}

func objectRules(fields map[string]json.RawMessage) (fieldRules, error) {
	rules := fieldRules{}
	for k, def := range fields {
		test, err := pattern(def)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		rules[k] = test
	}
	return rules, nil
}
func (rules fieldRules) valid(o object) bool {
	for k, v := range o {
		if string(v) == "null" {
			return false
		}
		if test := rules[k]; test != nil && !test(v) {
			return false
		}
	}
	return true
}

func pattern(def json.RawMessage) (rule, error) {
	if !json.Valid(def) {
		return nil, fmt.Errorf("invalid field definition")
	}
	switch def[0] {
	case '{':
		var obj object
		if err := json.Unmarshal(def, &obj); err != nil {
			return nil, err
		}
		rules, err := objectRules(obj)
		if err != nil {
			return nil, err
		}
		return func(v json.RawMessage) bool {
			var o object
			return json.Unmarshal(v, &o) == nil && o != nil && rules.valid(o)
		}, nil
	case '[':
		var a []json.RawMessage
		if err := json.Unmarshal(def, &a); err != nil || len(a) != 1 {
			return nil, fmt.Errorf("expected one array element definition")
		}
		test, err := pattern(a[0])
		if err != nil {
			return nil, err
		}
		return func(v json.RawMessage) bool {
			var a []json.RawMessage
			if json.Unmarshal(v, &a) != nil || a == nil {
				return false
			}
			for _, e := range a {
				if !test(e) {
					return false
				}
			}
			return true
		}, nil
	case '"':
		var p string
		if err := json.Unmarshal(def, &p); err != nil {
			return nil, err
		}
		var re *regexp2.Regexp
		if p != "" {
			var err error
			re, err = regexp2.Compile(`\A(?:`+p+`)\z`, regexp2.None)
			if err != nil {
				return nil, err
			}
			re.MatchTimeout = time.Second
		}
		return func(v json.RawMessage) bool {
			s := string(v)
			switch v[0] {
			case '"':
				if json.Unmarshal(v, &s) != nil {
					return false
				}
			case '{', '[', 'n':
				return false
			}
			if re == nil {
				return true
			}
			ok, err := re.MatchString(s)
			return ok && err == nil
		}, nil
	default:
		return nil, fmt.Errorf("expected pattern string, array or object")
	}
}

func (c *Controller) valid(r resource, key string, patch object) bool {
	rules := c.rules[r]
	for k, v := range patch {
		if string(v) == "null" {
			return false
		}
		if rules[k] != nil || string(v) != `""` {
			continue
		}
		switch r {
		case unifiapi.PortProfiles:
			if k != "name" && k != "native_networkconf_id" && k != "voice_networkconf_id" {
				return false
			}
		case unifiapi.Networks:
			if k != "vlan" {
				return false
			}
		case unifiapi.WLANs:
			if k != "networkconf_id" {
				return false
			}
		case unifiapi.APGroups:
			return false
		}
	}
	if r == unifiapi.Settings {
		test := rules[key]
		if test == nil {
			return true
		}
		b, err := json.Marshal(patch)
		return err == nil && test(b)
	}
	return rules.valid(patch)
}
