// Package unififake serves sanitized single-site Network captures over loopback TLS.
package unififake

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/uubk/unifi-gnmi/specs"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

type object = unifiapi.Object
type resource = unifiapi.Resource

const (
	sites           resource = "sites"
	sysinfo         resource = "sysinfo"
	fakeKey                  = "loopback-key"
	fakeUser                 = "loopback-user"
	fakePassword             = "loopback-password"
	fakePlaceholder          = "placeholder-passphrase"
)

type ref struct {
	resource resource
	id       string
}
type Controller struct {
	server       *httptest.Server
	mu           sync.Mutex
	rows         map[resource][]object
	site         string
	serial       int
	delay, now   time.Duration
	pending      map[string]time.Duration
	boot         map[string]string
	failures     map[ref]unifiapi.Error
	readFailures map[ref]unifiapi.Error
	lostReply    *ref
	rewrites     map[ref]object
	sessions     map[string]string
	rules        map[resource]fieldRules
}

func New(captureDir string, fields specs.Fields, delay time.Duration) (*Controller, error) {
	if delay <= 0 {
		return nil, fmt.Errorf("provisioning delay must be positive")
	}
	rules, err := compile(fields)
	if err != nil {
		return nil, err
	}
	c := &Controller{rows: map[resource][]object{}, pending: map[string]time.Duration{}, failures: map[ref]unifiapi.Error{}, rewrites: map[ref]object{}, readFailures: map[ref]unifiapi.Error{}, sessions: map[string]string{}, delay: delay, rules: rules}
	c.boot = map[string]string{}
	for _, r := range []resource{sites, sysinfo, unifiapi.Devices, unifiapi.DeviceBasic, unifiapi.Clients, unifiapi.Networks, unifiapi.PortProfiles, unifiapi.WLANs, unifiapi.Settings, unifiapi.APGroups, unifiapi.RadiusProfiles} {
		p := filepath.Join(captureDir, string(r)+".json")
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if r != unifiapi.APGroups {
			var env struct{ Data json.RawMessage }
			if err := json.Unmarshal(data, &env); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			data = env.Data
		}
		var rows []object
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		c.rows[r] = rows
	}
	if len(c.rows[sites]) != 1 {
		return nil, fmt.Errorf("expected single-site captures")
	}
	c.site = c.rows[sites][0].String("name")
	c.server = httptest.NewTLSServer(http.HandlerFunc(c.serve))
	return c, nil
}
func (c *Controller) Close() { c.server.Close() }
func (c *Controller) Config() unifiapi.Config {
	return unifiapi.Config{URL: c.server.URL, CertSHA256: fmt.Sprintf("%x", sha256.Sum256(c.server.Certificate().Raw)), APIKey: fakeKey}
}
func (c *Controller) SessionConfig() unifiapi.Config {
	cfg := c.Config()
	cfg.APIKey = ""
	cfg.Username = fakeUser
	cfg.Password = fakePassword
	return cfg
}
func (c *Controller) find(r resource, key, v string) (int, object) {
	for i, o := range c.rows[r] {
		if o.String(key) == v {
			return i, o
		}
	}
	return -1, nil
}
func (c *Controller) next() string { c.serial++; return fmt.Sprintf("fake/%d", c.serial) }
func raw(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

// Advance moves all pending devices on the same virtual clock. A later write
// supersedes the earlier acknowledgement for that device.
func (c *Controller) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d < 0 {
		panic("negative clock advance")
	}
	if d == 0 {
		return
	}
	previous := c.now
	c.now += d
	for id, start := range c.pending {
		_, o := c.find(unifiapi.Devices, "_id", id)
		if _, reboot := c.boot[id]; !reboot && start == previous {
			o["cfgversion"] = raw(c.next())
		}
		elapsed := c.now - start
		switch {
		case elapsed >= c.delay:
			if version, reboot := c.boot[id]; reboot {
				o["uptime"] = json.RawMessage(`0`)
				if version != "" {
					o["version"] = raw(version)
					delete(o, "upgrade_to_firmware")
				}
				delete(c.boot, id)
			}
			o["known_cfgversion"] = o["cfgversion"]
			o["state"] = json.RawMessage(`1`)
			delete(c.pending, id)
		case elapsed >= c.delay/10:
			o["state"] = json.RawMessage(`5`)
		}
	}
}

// FailNext consumes the failure on the next matching write; use id "" for POST.
func (c *Controller) FailNext(r resource, id string, status int, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures[ref{r, id}] = unifiapi.Error{Status: status, RC: msg}
}

// FailNextRead consumes a failure on the next matching device read.
func (c *Controller) FailNextRead(mac string, status int, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readFailures[ref{unifiapi.Devices, mac}] = unifiapi.Error{Status: status, RC: msg}
}
func (c *Controller) LoseReply(r resource, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lostReply = &ref{r, id}
}

// RewriteAfterReply changes the object after the next write to it has replied,
// as the controller does when it normalises a stored object.
func (c *Controller) RewriteAfterReply(r resource, id string, patch unifiapi.Object) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rewrites[ref{r, id}] = patch
}
func (c *Controller) Change(r resource, id string, patch unifiapi.Object) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, o := c.find(r, "_id", id)
	if o == nil {
		return fmt.Errorf("%s %q not found", r, id)
	}
	if r == unifiapi.Devices && patch["_id"] != nil && patch.String("_id") != id {
		// A new adoption has no pending work from the previous device object.
		delete(c.pending, id)
		delete(c.boot, id)
		o["_id"] = bytes.Clone(patch["_id"])
	}
	merge(o, patch)
	return nil
}
func merge(o, patch object) {
	for k, v := range patch {
		if k != "_id" {
			o[k] = bytes.Clone(v)
		}
	}
}
