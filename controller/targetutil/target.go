// Package targetutil shares polling, publication and Network errors between targets.
package targetutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"reflect"
	"time"

	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func Error(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	code := codes.Internal
	var api *unifiapi.Error
	var transport net.Error
	switch {
	case errors.As(err, &api):
		code = codes.FailedPrecondition
		switch api.Status {
		case 200:
			switch api.RC {
			case "api.err.Invalid", unifiapi.InvalidPayload:
				code = codes.InvalidArgument
			case "api.err.NoPermission", "api.err.Csrf", "api.err.LoginRequired":
				code = codes.PermissionDenied
			case "api.err.NotFound":
				code = codes.NotFound
			}
		case 400, 422:
			code = codes.InvalidArgument
		case 401, 403:
			code = codes.PermissionDenied
		case 404:
			code = codes.NotFound
		case 429:
			code = codes.Unavailable
		default:
			if api.Status >= 500 && api.Status < 600 {
				code = codes.Unavailable
			}
		}
	case errors.As(err, &transport), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		code = codes.Unavailable
	}
	return status.Error(code, err.Error())
}
func Same(a, b *tree.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Schema() != b.Schema() {
		return false
	}
	u, d := tree.Leaves(a, b, tree.Top(a.Schema()))
	return len(u)+len(d) == 0
}
func Publish(p *tree.Published, n *tree.Node) *tree.Snapshot {
	old, _ := p.Current()
	if old != nil && Same(old.Tree, n) {
		return old
	}
	s := &tree.Snapshot{Tree: n, Time: time.Now()}
	p.Publish(s)
	return s
}
func Poll(ctx context.Context, interval time.Duration, log *slog.Logger, read func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := read(ctx); err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "poll failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// EqualJSON compares object keys independent of order and preserves integer precision.
func EqualJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	decode := func(raw json.RawMessage) (any, error) {
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		err := d.Decode(&v)
		return v, err
	}
	x, e := decode(a)
	y, f := decode(b)
	return e == nil && f == nil && reflect.DeepEqual(x, y)
}
func EqualObject(a, b unifiapi.Object) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !EqualJSON(v, b[k]) {
			return false
		}
	}
	return true
}
