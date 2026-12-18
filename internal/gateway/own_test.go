package gateway

import (
	"errors"
	"testing"

	"github.com/uubk/gnxi-kit/v2/metrics"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSetOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		err        error
		changed    bool
	}{
		{name: "applied", want: metrics.SetApplied, changed: true},
		{name: "unchanged", want: metrics.SetUnchanged},
		{name: "refused", want: metrics.SetRefused, err: status.Error(codes.InvalidArgument, "bad value"), changed: true},
		{name: "rolled back", want: metrics.SetRolledBack, err: errors.New("write failed; rollback succeeded"), changed: true},
		{name: "rollback incomplete", want: metrics.SetFailed, err: errors.New("write failed; rollback incomplete"), changed: true},
		{name: "accepted but unconfirmed", want: metrics.SetUnknown, err: errors.New("controller accepted the change; it was not rolled back or confirmed provisioned"), changed: true},
		{name: "transport unknown", want: metrics.SetUnknown, err: status.Error(codes.Unavailable, "reply lost"), changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := setOutcome(tc.err, tc.changed); got != tc.want {
				t.Fatalf("setOutcome = %s; want %s", got, tc.want)
			}
		})
	}
}
