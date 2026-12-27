// Package controller serves the default configuration target.
package controller

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/mapping"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Version struct {
	Network, Mapping string
	Newer            bool
}
type Target struct {
	tree.Published
	api     *unifiapi.Client
	probe   string
	log     *slog.Logger
	mu      sync.Mutex
	infoMu  sync.RWMutex
	probeMu sync.Mutex
	info    Version
	warned  map[string]bool
}

func New(api *unifiapi.Client, probeSite string, log *slog.Logger) *Target {
	return &Target{api: api, probe: probeSite, log: log, warned: map[string]bool{}}
}
func (c *Target) Version() Version { c.infoMu.RLock(); defer c.infoMu.RUnlock(); return c.info }
func (c *Target) mapper(ctx context.Context) (mapping.Mapper, error) {
	c.probeMu.Lock()
	if c.probe == "" {
		sites, err := c.api.Sites(ctx)
		if err != nil {
			c.probeMu.Unlock()
			return mapping.Mapper{}, targetutil.Error(err)
		}
		for _, site := range sites {
			if c.probe = site.String("name"); c.probe != "" {
				break
			}
		}
		if c.probe == "" {
			c.probeMu.Unlock()
			return mapping.Mapper{}, status.Error(codes.FailedPrecondition, "controller has no accessible sites")
		}
	}
	probe := c.probe
	c.probeMu.Unlock()
	v, err := c.api.Version(ctx, probe)
	if err != nil {
		return mapping.Mapper{}, targetutil.Error(err)
	}
	m, err := mapping.Select(v)
	if err != nil {
		return m, status.Error(codes.FailedPrecondition, err.Error())
	}
	c.infoMu.Lock()
	defer c.infoMu.Unlock()
	c.info = Version{v, m.Version(), m.Newer}
	if m.Newer && !c.warned[v] {
		c.warned[v] = true
		c.log.WarnContext(ctx, "Network release newer than mapping", "network", v, "mapping", m.Version())
	}
	return m, nil
}

type resource = unifiapi.Resource
type object = unifiapi.Object

var resources = []resource{unifiapi.Networks, unifiapi.PortProfiles, unifiapi.APGroups, unifiapi.RadiusProfiles, unifiapi.WLANs}

type catalog map[resource][]object

func (cat catalog) index(name string) (*mapping.Site, error) {
	return mapping.NewSite(name, mapping.Inventory{Networks: cat[unifiapi.Networks], Groups: cat[unifiapi.APGroups], Profiles: cat[unifiapi.PortProfiles], SSIDs: cat[unifiapi.WLANs], RadiusProfiles: cat[unifiapi.RadiusProfiles], Settings: cat[unifiapi.Settings]})
}

type site struct {
	name    string
	objects catalog
	index   *mapping.Site
	issues  []string
}

func (c *Target) site(ctx context.Context, name string, m mapping.Mapper, includeSettings bool) (*site, error) {
	s := &site{name: name, objects: catalog{}}
	read := resources
	if includeSettings {
		read = slices.Concat(resources, []resource{unifiapi.Settings})
	}
	for _, r := range read {
		rows, err := c.api.List(ctx, name, r)
		if err != nil {
			return nil, targetutil.Error(err)
		}
		names, ids := map[string]int{}, map[string]int{}
		field := identityField(r)
		for _, o := range rows {
			names[o.String(field)]++
			ids[o.String("_id")]++
		}
		for _, o := range rows {
			n, id := o.String(field), o.String("_id")
			if n == "" || id == "" || names[n] != 1 || ids[id] != 1 {
				s.issues = append(s.issues, fmt.Sprintf("%s %q: missing or duplicate name/ID", r, n))
				continue
			}
			s.objects[r] = append(s.objects[r], o)
		}
	}
	idx, err := s.objects.index(name)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	if _, _, err = m.Controller(idx); err != nil {
		// References originate in profiles and SSIDs. Quarantine just the entries
		// that cannot be projected, leaving the site's other objects readable.
		base := maps.Clone(s.objects)
		delete(base, unifiapi.PortProfiles)
		delete(base, unifiapi.WLANs)
		delete(base, unifiapi.Settings)
		for _, r := range []resource{unifiapi.PortProfiles, unifiapi.WLANs, unifiapi.Settings} {
			var good []object
			for _, o := range s.objects[r] {
				base[r] = []object{o}
				one, e := base.index(name)
				if e == nil {
					_, _, e = m.Controller(one)
				}
				if e != nil {
					s.issues = append(s.issues, e.Error())
				} else {
					good = append(good, o)
				}
			}
			delete(base, r)
			s.objects[r] = good
		}
		idx, err = s.objects.index(name)
		if err != nil {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
	}
	s.index = idx
	slices.Sort(s.issues)
	s.issues = slices.Compact(s.issues)
	return s, nil
}
func (s *site) writable() error {
	if len(s.issues) > 0 {
		return status.Errorf(codes.FailedPrecondition, "site %q is read-only: %s", s.name, strings.Join(s.issues, "; "))
	}
	return nil
}

// References reads the current controller version and unambiguous site objects.
func (c *Target) References(ctx context.Context, name string, forWrite bool) (mapping.Mapper, *mapping.Site, error) {
	m, err := c.mapper(ctx)
	if err != nil {
		return m, nil, err
	}
	s, err := c.site(ctx, name, m, false)
	if err != nil {
		return m, nil, err
	}
	if forWrite {
		err = s.writable()
	}
	return m, s.index, err
}

type inventory struct {
	m          mapping.Mapper
	sites      map[string]*site
	root       *tree.Node
	globalSite string
}

func (c *Target) read(ctx context.Context) (*inventory, error) {
	m, err := c.mapper(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := c.api.Sites(ctx)
	if err != nil {
		return nil, targetutil.Error(err)
	}
	a := &inventory{m: m, sites: map[string]*site{}}
	var indexes []*mapping.Site
	slices.SortFunc(rows, func(a, b object) int { return strings.Compare(a.String("name"), b.String("name")) })
	for _, row := range rows {
		name := row.String("name")
		if a.globalSite == "" {
			a.globalSite = name
		}
		s, err := c.site(ctx, name, m, true)
		if err != nil {
			return nil, err
		}
		a.sites[name] = s
		indexes = append(indexes, s.index)
		if err := s.writable(); err != nil {
			c.log.WarnContext(ctx, "read-only site", "error", err)
		}
	}
	root, w, err := m.Controller(indexes...)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	for _, warning := range w {
		c.log.WarnContext(ctx, "configuration mapping", "warning", warning)
	}
	a.root = root
	return a, nil
}
func (c *Target) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.read(ctx)
	if err == nil {
		targetutil.Publish(&c.Published, a.root)
	}
	return err
}
func (c *Target) Run(ctx context.Context, interval time.Duration) {
	targetutil.Poll(ctx, interval, c.log, c.Refresh)
}
