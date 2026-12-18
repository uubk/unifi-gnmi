package gateway

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
)

func statusJSON(s *statusSet) string {
	snap, _ := s.Current()
	if snap == nil {
		return ""
	}
	return string(tree.RootJSON(snap.Tree, false))
}

func TestTargetStatus(t *testing.T) {
	readTime := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	config := &tree.Snapshot{Tree: tree.Empty(models.Controller.Root), Time: readTime}
	for _, tc := range []struct {
		name, version string
		err           error
		snap          *tree.Snapshot
		contains      []string
		absent        []string
		ready         bool
		failures      uint64
	}{
		{name: "success", version: "10.6.109", snap: config, ready: true,
			contains: []string{`"reachable":true`, `"software-version":"10.6.109"`, `"config-time":"2026-12-07T12:00:00Z"`, `"read-failures":0`},
			absent:   []string{`"error"`}},
		{name: "initial failure", version: "10.6.109", err: errors.New("offline"), failures: 1,
			contains: []string{`"reachable":false`, `"error":"offline"`, `"software-version":"10.6.109"`, `"read-failures":1`},
			absent:   []string{`"config-time"`}},
		{name: "failed refresh keeps served configuration", err: errors.New("offline"), snap: config, ready: true, failures: 1,
			contains: []string{`"reachable":false`, `"config-time":"2026-12-07T12:00:00Z"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStatusSet(slog.New(slog.NewTextHandler(io.Discard, nil)))
			s.read(ControllerName, tc.version, tc.err, tc.snap)
			got := statusJSON(s)
			for _, want := range tc.contains {
				if !strings.Contains(got, want) {
					t.Errorf("%s lacks %s", got, want)
				}
			}
			for _, unwanted := range tc.absent {
				if strings.Contains(got, unwanted) {
					t.Errorf("%s holds %s", got, unwanted)
				}
			}
			if tc.err == nil && !strings.Contains(got, `"since"`) {
				t.Errorf("successful first read has no since: %s", got)
			}
			m := s.metrics()
			if len(m) != 1 || m[0].Ready != tc.ready || m[0].ReadFailures != tc.failures {
				t.Fatalf("metrics %+v", m)
			}
		})
	}
}

func TestStatusTargets(t *testing.T) {
	s := newStatusSet(slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.ensure(ControllerName, "")
	s.ensure("02:00:00:00:00:06", "1.2.3")
	if got := s.metrics(); len(got) != 2 || got[1].Ready || got[1].Name != "02:00:00:00:00:06" {
		t.Fatalf("undiscovered target status %+v", got)
	}
	if got := statusJSON(s); !strings.Contains(got, `"software-version":"1.2.3"`) {
		t.Fatal(got)
	}
	s.read("02:00:00:00:00:06", "", errors.New("cannot open"), nil)
	s.reset("02:00:00:00:00:06")
	m := s.metrics()
	if m[1].ReadFailures != 1 || m[1].Ready || !m[1].LastRead.IsZero() {
		t.Fatalf("reset %+v", m[1])
	}
	s.retain([]string{ControllerName})
	if got := s.metrics(); len(got) != 1 {
		t.Fatalf("retained %+v", got)
	}
}
