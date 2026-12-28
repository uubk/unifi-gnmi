package unififake

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/uubk/unifi-gnmi/unifiapi"
)

const invalid = "api.err.Invalid"

func reject(w http.ResponseWriter, status int, msg string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"meta": map[string]string{"rc": "error", "msg": msg}, "data": []object{}})
}
func reply(w http.ResponseWriter, v2 bool, rows []object, method string) {
	var body any = rows
	if !v2 {
		body = map[string]any{"meta": map[string]string{"rc": "ok"}, "data": rows}
	} else if method != http.MethodGet {
		if len(rows) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body = rows[0]
	}
	_ = json.NewEncoder(w).Encode(body)
}

func (c *Controller) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/api/auth/login" && r.Method == http.MethodPost {
		var cred struct{ Username, Password string }
		if json.NewDecoder(r.Body).Decode(&cred) != nil || cred.Username != fakeUser || cred.Password != fakePassword {
			reject(w, 401, "api.err.LoginRequired")
			return
		}
		session, csrf := c.next(), c.next()
		c.sessions[session] = csrf
		http.SetCookie(w, &http.Cookie{Name: "TOKEN", Value: session, Path: "/", Secure: true, HttpOnly: true})
		w.Header().Set("x-updated-csrf-token", csrf)
		reply(w, false, []object{}, r.Method)
		return
	}
	if r.Header.Get("X-API-KEY") != fakeKey {
		cookie, err := r.Cookie("TOKEN")
		if err != nil || c.sessions[cookie.Value] == "" {
			reject(w, 401, "api.err.LoginRequired")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-CSRF-Token") != c.sessions[cookie.Value] {
			reject(w, 403, "api.err.Csrf")
			return
		}
	}
	if r.URL.Path == "/proxy/network/api/self/sites" && r.Method == http.MethodGet {
		reply(w, false, c.rows[sites], r.Method)
		return
	}
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/proxy/network/")
	p := strings.Split(path, "/")
	for i := range p {
		p[i], _ = url.PathUnescape(p[i])
	}
	v2 := len(p) >= 5 && slices.Equal(p[:3], []string{"v2", "api", "site"}) && p[3] == c.site && p[4] == "apgroups"
	v1 := len(p) >= 5 && p[0] == "api" && p[1] == "s" && p[2] == c.site
	if !ok || (!v1 && !v2) {
		http.NotFound(w, r)
		return
	}
	res := resource(p[4])
	args := p[5:]
	if v1 && p[3] == "cmd" && p[4] == "devmgr" && len(args) == 0 && r.Method == http.MethodPost {
		c.command(w, r)
		return
	}
	if v1 && p[3] == "stat" && r.Method == http.MethodGet {
		switch {
		case len(args) == 0 && (res == sysinfo || res == unifiapi.Devices || res == unifiapi.DeviceBasic || res == unifiapi.Clients):
			rows := c.rows[res]
			if res == unifiapi.DeviceBasic {
				rows = c.basic()
			}
			reply(w, false, rows, r.Method)
			return
		case len(args) == 1 && res == unifiapi.Devices:
			key := ref{res, args[0]}
			if failure, ok := c.readFailures[key]; ok {
				delete(c.readFailures, key)
				reject(w, failure.Status, failure.RC)
				return
			}
			_, o := c.find(res, "mac", args[0])
			rows := []object{}
			if o != nil {
				rows = append(rows, o)
			}
			reply(w, false, rows, r.Method)
			return
		}
	}
	if !v2 && (p[3] != "rest" || !slices.Contains([]resource{unifiapi.Devices, unifiapi.Settings, unifiapi.Networks, unifiapi.PortProfiles, unifiapi.WLANs, unifiapi.RadiusProfiles}, res)) {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet && len(args) == 0 && res != unifiapi.Devices {
		reply(w, v2, c.rows[res], r.Method)
		return
	}
	c.write(w, r, res, args, v2)
}

func (c *Controller) basic() []object {
	rows := make([]object, 0, len(c.rows[unifiapi.DeviceBasic]))
	for _, base := range c.rows[unifiapi.DeviceBasic] {
		o := maps.Clone(base)
		_, d := c.find(unifiapi.Devices, "mac", base.String("mac"))
		for k := range o {
			if v, ok := d[k]; ok {
				o[k] = v
			}
		}
		rows = append(rows, o)
	}
	return rows
}

func (c *Controller) command(w http.ResponseWriter, r *http.Request) {
	var body struct{ Cmd, MAC string }
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		reject(w, 400, invalid)
		return
	}
	_, o := c.find(unifiapi.Devices, "mac", body.MAC)
	if o == nil {
		reject(w, 404, "api.err.NotFound")
		return
	}
	version := ""
	switch body.Cmd {
	case "restart":
	case "upgrade":
		version = o.String("upgrade_to_firmware")
		if version == "" {
			reject(w, 400, "api.err.NoFirmware")
			return
		}
	default:
		reject(w, 400, invalid)
		return
	}
	id := o.String("_id")
	c.pending[id] = c.now
	c.boot[id] = version
	o["state"] = json.RawMessage(`5`)
	reply(w, false, []object{}, r.Method)
}

func (c *Controller) write(w http.ResponseWriter, r *http.Request, res resource, args []string, v2 bool) {
	id := ""
	if len(args) > 0 {
		id = args[len(args)-1]
	}
	index, o := c.find(res, "_id", id)
	switch r.Method {
	case http.MethodPost:
		if len(args) != 0 || res == unifiapi.Devices || res == unifiapi.Settings {
			http.NotFound(w, r)
			return
		}
	case http.MethodPut, http.MethodDelete:
		if o == nil || res == unifiapi.Settings && (r.Method != http.MethodPut || len(args) != 2 || args[0] != o.String("key")) || res != unifiapi.Settings && len(args) != 1 || res == unifiapi.Devices && r.Method != http.MethodPut {
			http.NotFound(w, r)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	key := ref{res, id}
	if failure, ok := c.failures[key]; ok {
		delete(c.failures, key)
		reject(w, failure.Status, failure.RC)
		return
	}
	if r.Method == http.MethodDelete {
		c.rows[res] = slices.Delete(c.rows[res], index, index+1)
		reply(w, v2, []object{}, r.Method)
		return
	}
	var patch object
	if json.NewDecoder(r.Body).Decode(&patch) != nil || patch == nil || !c.valid(res, o.String("key"), patch) {
		reject(w, 400, unifiapi.InvalidPayload)
		return
	}
	if r.Method == http.MethodPost {
		o = object{"_id": raw(c.next())}
		if res == unifiapi.PortProfiles {
			o["forward"] = raw("all")
			o["native_networkconf_id"] = raw("")
			o["setting_preference"] = raw("auto")
		}
		c.rows[res] = append(c.rows[res], o)
	}
	merge(o, patch)
	if res == unifiapi.WLANs && string(o["private_preshared_keys_enabled"]) == "true" {
		// Network 11.1.65 keeps a placeholder as the passphrase of an SSID with private keys.
		o["x_passphrase"] = raw(fakePlaceholder)
	}
	if res == unifiapi.Devices {
		c.pending[id] = c.now
	}
	if c.lostReply != nil && *c.lostReply == key {
		c.lostReply = nil
		_, _ = w.Write([]byte(`{`))
		return
	}
	reply(w, v2, []object{o}, r.Method)
	if patch, ok := c.rewrites[key]; ok {
		delete(c.rewrites, key)
		merge(o, patch)
	}
}
