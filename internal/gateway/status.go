package gateway

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/gnxi-kit/tree"
	"github.com/uubk/unifi-gnmi/state"
	"google.golang.org/grpc/status"
)

type targetStatus struct {
	Name            string
	Ready           bool
	Reachable       bool
	Since           time.Time
	Error           string
	SoftwareVersion string
	ConfigTime      time.Time
	ReadFailures    uint64
}

// statusSet is the one in-memory status of every known target. Metrics and
// the gateway's operational model read it; neither asks a device anything.
type statusSet struct {
	mu        sync.Mutex
	targets   map[string]targetStatus
	order     []string
	published tree.Published
	log       *slog.Logger
}

func newStatusSet(log *slog.Logger) *statusSet {
	s := &statusSet{targets: map[string]targetStatus{}, log: log}
	s.change(ControllerName, "", func(*targetStatus) {})
	return s
}

func (s *statusSet) Current() (*tree.Snapshot, <-chan struct{}) { return s.published.Current() }

// change updates name and publishes the operational model when it changed.
func (s *statusSet) change(name, version string, update func(*targetStatus)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.targets[name]
	next := old
	next.Name = name
	if version != "" {
		next.SoftwareVersion = version
	}
	update(&next)
	if exists && old == next {
		return
	}
	if !exists {
		s.order = append(s.order, name)
	}
	s.targets[name] = next
	s.publishLocked()
}

func (s *statusSet) ensure(name, version string) {
	s.change(name, version, func(*targetStatus) {})
}

// read records a configuration read and the configuration it leaves served.
func (s *statusSet) read(name, version string, err error, snap *tree.Snapshot) {
	now := time.Now()
	s.change(name, version, func(st *targetStatus) {
		reachable := err == nil
		if st.Since.IsZero() || st.Reachable != reachable {
			st.Since = now
		}
		st.Reachable = reachable
		st.Error = ""
		if err != nil {
			st.ReadFailures++
			st.Error = status.Convert(err).Message()
		}
		st.Ready = snap != nil
		if snap != nil {
			st.ConfigTime = snap.Time
		}
	})
}

// reset starts a replaced target without a configuration, keeping its
// process-lifetime failure counter monotonic.
func (s *statusSet) reset(name string) {
	s.change(name, "", func(st *targetStatus) {
		st.Ready, st.Reachable = false, false
		st.Since, st.ConfigTime = time.Time{}, time.Time{}
		st.Error, st.SoftwareVersion = "", ""
	})
}

func (s *statusSet) retain(names []string) {
	keep := map[string]bool{}
	for _, name := range names {
		keep[name] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for name := range s.targets {
		if !keep[name] {
			delete(s.targets, name)
			changed = true
		}
	}
	if !changed {
		return
	}
	out := s.order[:0]
	for _, name := range s.order {
		if keep[name] {
			out = append(out, name)
		}
	}
	s.order = out
	s.publishLocked()
}

func (s *statusSet) metrics() []metrics.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]metrics.Status, 0, len(s.order))
	for _, name := range s.order {
		st := s.targets[name]
		out = append(out, metrics.Status{Name: name, Ready: st.Ready, LastRead: st.ConfigTime, ReadFailures: st.ReadFailures})
	}
	return out
}

func (s *statusSet) publishLocked() {
	entries := make([]map[string]any, 0, len(s.order))
	for _, name := range s.order {
		st := s.targets[name]
		entry := map[string]any{
			"name":          st.Name,
			"reachable":     st.Reachable,
			"read-failures": strconv.FormatUint(st.ReadFailures, 10),
		}
		if !st.Since.IsZero() {
			entry["since"] = st.Since.UTC().Format(time.RFC3339Nano)
		}
		if !st.Reachable && st.Error != "" {
			entry["error"] = st.Error
		}
		if st.SoftwareVersion != "" {
			entry["software-version"] = st.SoftwareVersion
		}
		if !st.ConfigTime.IsZero() {
			entry["config-time"] = st.ConfigTime.UTC().Format(time.RFC3339Nano)
		}
		entries = append(entries, entry)
	}
	raw, err := json.Marshal(map[string]any{state.GatewayOper.Root.Name: map[string]any{"target": entries}})
	if err == nil {
		var n *tree.Node
		n, err = tree.Build(state.GatewayOper.Root, raw)
		if err == nil {
			s.published.Publish(&tree.Snapshot{Tree: n, Time: time.Now()})
			return
		}
	}
	s.log.Error("the gateway status cannot be served", "error", err)
}
