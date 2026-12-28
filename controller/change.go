package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/mapping"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Lookup by name and by the original ID so a concurrent rename is visible.
func (c *Target) lookup(ctx context.Context, k key, expected object) (object, error) {
	rows, err := c.api.List(ctx, k.site, k.r)
	if err != nil {
		return nil, targetutil.Error(err)
	}
	var found object
	for _, o := range rows {
		if o.String(identityField(k.r)) == k.name || (expected != nil && o.String("_id") == expected.String("_id")) {
			if found != nil {
				return nil, status.Errorf(codes.Aborted, "%s %q became ambiguous", k.r, k.name)
			}
			found = o
		}
	}
	return found, nil
}
func (c *Target) check(ctx context.Context, k key, expected object) error {
	found, err := c.lookup(ctx, k, expected)
	if err != nil {
		return err
	}
	if (expected == nil) != (found == nil) {
		return status.Errorf(codes.Aborted, "%s %q changed meanwhile", k.r, k.name)
	}
	if changed := changedFields(k.r, expected, found); len(changed) > 0 {
		return status.Errorf(codes.Aborted, "%s %q changed meanwhile (fields %s)", k.r, k.name, strings.Join(changed, ", "))
	}
	return nil
}

// changedFields names the fields whose values differ, never the values, since some are secrets.
// Fields the controller maintains itself are no change.
func changedFields(r unifiapi.Resource, a, b object) []string {
	var out []string
	for k := range a {
		if _, ok := b[k]; (!ok || !targetutil.EqualJSON(a[k], b[k])) && !mapping.Maintained(r, k) {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok && !mapping.Maintained(r, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func sameObject(r unifiapi.Resource, a, b object) bool {
	return (a == nil) == (b == nil) && len(changedFields(r, a, b)) == 0
}

// pathString writes a path in gNMI form with its list keys, which never hold secrets.
func pathString(p tree.Path) string {
	var b strings.Builder
	for _, e := range p.Elems() {
		b.WriteString("/" + e.Name)
		for _, k := range slices.Sorted(maps.Keys(e.Keys)) {
			fmt.Fprintf(&b, "[%s=%s]", k, e.Keys[k])
		}
	}
	return b.String()
}
func (c *Target) write(ctx context.Context, k key, old, body object) (object, error) {
	var out object
	var err error
	switch {
	case body == nil:
		err = c.api.Delete(ctx, k.site, k.r, old.String("_id"))
	case old == nil:
		out, err = c.api.Create(ctx, k.site, k.r, body)
	default:
		patch := object{}
		for field, value := range body {
			if !targetutil.EqualJSON(old[field], value) && !mapping.Maintained(k.r, field) {
				patch[field] = value
			}
		}
		if k.r == unifiapi.Settings {
			out, err = c.api.UpdateSetting(ctx, k.site, k.name, old.String("_id"), patch)
		} else {
			out, err = c.api.Update(ctx, k.site, k.r, old.String("_id"), patch)
		}
	}
	return out, targetutil.Error(err)
}

type completed struct {
	operation
	result object
}

func (c *Target) rollback(ctx context.Context, m mapping.Mapper, done []completed) error {
	var failures []error
	for _, op := range slices.Backward(done) {
		err := func() error {
			if op.want != nil && op.result == nil {
				return fmt.Errorf("write returned no object; cannot identify its result")
			}
			if err := c.check(ctx, op.key, op.result); err != nil {
				return err
			}
			body, err := m.MergeBody(op.r, op.result, op.before)
			if err != nil {
				return err
			}
			restored, err := c.write(ctx, op.key, op.result, body)
			if err != nil {
				return err
			}
			if body != nil && !sameObject(op.r, restored, body) {
				return fmt.Errorf("restored object differs from original (including ID)")
			}
			return c.check(ctx, op.key, body)
		}()
		if err != nil {
			failures = append(failures, fmt.Errorf("%s %q: %w", op.r, op.name, err))
		}
	}
	return errors.Join(failures...)
}

func (c *Target) Change(ctx context.Context, edit func(*tree.Node) (*tree.Node, error)) (*tree.Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i, err := c.read(ctx)
	if err != nil {
		return nil, err
	}
	targetutil.Publish(&c.Published, i.root)
	want, err := edit(i.root)
	if err != nil {
		return nil, err
	}
	// Readers never see setting credentials. A replacement built from Get must
	// not remove one merely because the replacement does not contain it.
	if want != nil && want.Schema() == i.root.Schema() {
		_, deletes := tree.Leaves(i.root, want, tree.Top(want.Schema()))
		for _, p := range deletes {
			if !p.Schema().Secret {
				continue
			}
			elems := p.Elems()
			if mapping.SettingKey(elems[len(elems)-2].Name) == "" {
				continue
			}
			if elems[1].Name == "sites" {
				sitePath, e := tree.Resolve(want.Schema(), elems[:3])
				if e != nil {
					return nil, e
				}
				if _, exists := tree.Lookup(want, sitePath); !exists {
					continue
				}
			}
			want, err = tree.Copy(want, i.root, p)
			if err != nil {
				return nil, err
			}
		}
	}
	ops, err := i.plan(want)
	if err != nil {
		return nil, err
	}
	if err := c.checkPortReferences(ctx, ops); err != nil {
		return nil, err
	}
	var done []completed
	var uncertain error
	fail := func(err error) (*tree.Snapshot, error) {
		if len(done) == 0 && uncertain == nil {
			return nil, err
		}
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if e := errors.Join(uncertain, c.rollback(undo, i.m, done)); e != nil {
			return nil, status.Errorf(status.Code(err), "%v; rollback incomplete: %v", err, e)
		}
		return nil, status.Errorf(status.Code(err), "%v; rollback succeeded", err)
	}
	for _, op := range ops {
		s := i.sites[op.site]
		body, err := i.m.Body(s.index, op.r, op.before, op.want)
		if err != nil {
			return fail(status.Error(codes.InvalidArgument, err.Error()))
		}
		body, err = i.m.MergeBody(op.r, op.before, body)
		if err != nil {
			return fail(status.Error(codes.FailedPrecondition, err.Error()))
		}
		if err := c.check(ctx, op.key, op.before); err != nil {
			return fail(err)
		}
		result, err := c.write(ctx, op.key, op.before, body)
		if err != nil {
			switch status.Code(err) {
			case codes.Canceled, codes.DeadlineExceeded, codes.Unavailable, codes.Internal:
				probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
				found, e := c.lookup(probe, op.key, op.before)
				cancel()
				switch {
				case e != nil:
					uncertain = fmt.Errorf("checking %s %q: %w", op.r, op.name, e)
				case sameObject(op.r, found, op.before):
				case op.before != nil && sameObject(op.r, found, body):
					done = append(done, completed{op, found})
				default:
					uncertain = fmt.Errorf("cannot identify the result of writing %s %q", op.r, op.name)
				}
			}
			return fail(err)
		}
		done = append(done, completed{op, result})
		if op.before == nil {
			rows, err := c.api.List(ctx, op.site, op.r)
			if err != nil {
				return fail(targetutil.Error(err))
			}
			s.objects[op.r] = rows
			s.index, err = s.objects.index(op.site)
			if err != nil {
				return fail(status.Error(codes.Aborted, err.Error()))
			}
		}
	}
	after, err := c.read(ctx)
	if err != nil {
		return fail(err)
	}
	// A profile POST supplies these two modelled leaves if omitted. All requested values still have to match.
	for _, op := range ops {
		if op.r != unifiapi.PortProfiles || op.before != nil {
			continue
		}
		for _, leaf := range []string{"forward-mode", "native-network"} {
			p, e := tree.Resolve(want.Schema(), []tree.Elem{{Name: "controller"}, {Name: "sites"}, {Name: "site", Keys: map[string]string{"name": op.site}}, {Name: "port-profiles"}, {Name: "port-profile", Keys: map[string]string{"name": op.name}}, {Name: leaf}})
			if e != nil {
				return fail(e)
			}
			if _, ok := tree.Lookup(want, p); !ok {
				want, e = tree.Copy(want, after.root, p)
				if e != nil {
					return fail(e)
				}
			}
		}
	}
	updates, deletes := tree.Leaves(want, after.root, tree.Top(want.Schema()))
	var differ []string
	for _, u := range updates {
		if _, present := tree.Lookup(want, u.Path); present || len(u.Path.Schema().Defaults) == 0 || !slices.Equal(u.Node.Values(), u.Path.Schema().Defaults) {
			differ = append(differ, pathString(u.Path))
		}
	}
	for _, p := range deletes {
		differ = append(differ, pathString(p)+" (missing)")
	}
	if len(differ) > 0 {
		return fail(status.Errorf(codes.Aborted, "controller readback differs from wanted configuration at %s", strings.Join(differ, ", ")))
	}
	return targetutil.Publish(&c.Published, after.root), nil
}
