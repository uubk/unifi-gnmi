package targetutil_test

import (
	"errors"
	"net/url"
	"testing"

	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestNetworkErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want codes.Code
	}{
		{&unifiapi.Error{Status: 200, RC: "api.err.Invalid"}, codes.InvalidArgument},
		{&unifiapi.Error{Status: 200, RC: "api.err.NoPermission"}, codes.PermissionDenied},
		{&unifiapi.Error{Status: 200, RC: "api.err.NotFound"}, codes.NotFound},
		{&unifiapi.Error{Status: 200}, codes.FailedPrecondition},
		{&unifiapi.Error{Status: 400}, codes.InvalidArgument}, {&unifiapi.Error{Status: 403}, codes.PermissionDenied},
		{&unifiapi.Error{Status: 404}, codes.NotFound}, {&unifiapi.Error{Status: 409}, codes.FailedPrecondition},
		{&unifiapi.Error{Status: 422}, codes.InvalidArgument}, {&unifiapi.Error{Status: 429}, codes.Unavailable},
		{&unifiapi.Error{Status: 503}, codes.Unavailable}, {&url.Error{Err: errors.New("no connection")}, codes.Unavailable},
		{errors.New("invalid response"), codes.Internal},
	} {
		if got := status.Code(targetutil.Error(tc.err)); got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.err, got, tc.want)
		}
	}
}
