package unifiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

type Object map[string]json.RawMessage
type Resource string

const (
	Devices        Resource = "device"
	DeviceBasic    Resource = "device-basic"
	Clients        Resource = "sta"
	Networks       Resource = "networkconf"
	PortProfiles   Resource = "portconf"
	WLANs          Resource = "wlanconf"
	Settings       Resource = "setting"
	APGroups       Resource = "apgroups"
	RadiusProfiles Resource = "radiusprofile"
)
const prefix = "/proxy/network"

func segment(s string) string {
	if s == "." {
		return "%2E"
	}
	if s == ".." {
		return "%2E%2E"
	}
	return url.PathEscape(s)
}
func sitePath(site string) string { return prefix + "/api/s/" + segment(site) }

// Command sends one site-scoped Network manager command.
func (c *Client) Command(ctx context.Context, site, manager string, body Object) error {
	_, err := c.request(ctx, http.MethodPost, sitePath(site)+"/cmd/"+segment(manager), body)
	if err != nil {
		return fmt.Errorf("command %s: %w", manager, err)
	}
	return nil
}

func endpoint(site string, r Resource, method string) (string, error) {
	base := sitePath(site)
	switch r {
	case Devices, DeviceBasic, Clients:
		if method == http.MethodGet {
			return base + "/stat/" + string(r), nil
		}
		if r == Devices && method == http.MethodPut {
			return base + "/rest/device", nil
		}
	case Networks, PortProfiles, WLANs, RadiusProfiles:
		return base + "/rest/" + string(r), nil
	case Settings:
		if method == http.MethodGet {
			return base + "/rest/setting", nil
		}
	case APGroups:
		return prefix + "/v2/api/site/" + segment(site) + "/apgroups", nil
	}
	return "", fmt.Errorf("unsupported %s on %q", method, r)
}

func (c *Client) objects(ctx context.Context, method, path string, obj Object, v2 bool) ([]Object, error) {
	b, err := c.request(ctx, method, path, obj)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 && method != http.MethodGet {
		return nil, nil
	}
	if v2 && method != http.MethodGet && len(b) > 0 && b[0] == '{' {
		var o Object
		if err := json.Unmarshal(b, &o); err != nil {
			return nil, err
		}
		return []Object{o}, nil
	}
	var rows []Object
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
func one(rows []Object, err error) (Object, error) {
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fmt.Errorf("expected one object, got %d", len(rows))
	}
	return rows[0], nil
}
func (c *Client) Sites(ctx context.Context) ([]Object, error) {
	return c.objects(ctx, http.MethodGet, prefix+"/api/self/sites", nil, false)
}
func (c *Client) Version(ctx context.Context, site string) (string, error) {
	o, err := one(c.objects(ctx, http.MethodGet, sitePath(site)+"/stat/sysinfo", nil, false))
	if err != nil {
		return "", err
	}
	v := o.String("version")
	if v == "" {
		return "", errors.New("sysinfo has no version")
	}
	return v, nil
}
func (c *Client) List(ctx context.Context, site string, r Resource) ([]Object, error) {
	p, err := endpoint(site, r, http.MethodGet)
	if err != nil {
		return nil, err
	}
	return c.objects(ctx, http.MethodGet, p, nil, r == APGroups)
}
func (c *Client) Device(ctx context.Context, site, mac string) (Object, error) {
	return one(c.objects(ctx, http.MethodGet, sitePath(site)+"/stat/device/"+segment(mac), nil, false))
}
func (c *Client) write(ctx context.Context, method, path string, body Object, v2 bool) (Object, error) {
	rows, err := c.objects(ctx, method, path, body, v2)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return one(rows, nil)
}
func (c *Client) Create(ctx context.Context, site string, r Resource, obj Object) (Object, error) {
	p, err := endpoint(site, r, http.MethodPost)
	if err != nil {
		return nil, err
	}
	return c.write(ctx, http.MethodPost, p, obj, r == APGroups)
}
func (c *Client) Update(ctx context.Context, site string, r Resource, id string, obj Object) (Object, error) {
	p, err := endpoint(site, r, http.MethodPut)
	if err != nil {
		return nil, err
	}
	return c.write(ctx, http.MethodPut, p+"/"+segment(id), obj, r == APGroups)
}
func (c *Client) Delete(ctx context.Context, site string, r Resource, id string) error {
	p, err := endpoint(site, r, http.MethodDelete)
	if err != nil {
		return err
	}
	_, err = c.objects(ctx, http.MethodDelete, p+"/"+segment(id), nil, r == APGroups)
	return err
}
func (c *Client) UpdateSetting(ctx context.Context, site, key, id string, obj Object) (Object, error) {
	return c.write(ctx, http.MethodPut, sitePath(site)+"/rest/setting/"+segment(key)+"/"+segment(id), obj, false)
}

// String returns the field's string value, or "" if absent, null or not a string.
func (o Object) String(key string) string {
	var s string
	_ = json.Unmarshal(o[key], &s)
	return s
}

func Connected(device Object) bool {
	var state int
	return json.Unmarshal(device["state"], &state) == nil && state == 1
}

func Applied(device Object) bool {
	v := device.String("cfgversion")
	return v != "" && device.String("known_cfgversion") == v && Connected(device)
}
