package gateway

import (
	"context"
	"errors"
	"io"
	"strings"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	"github.com/uubk/gnxi-kit/v2/auth"
	"github.com/uubk/gnxi-kit/v2/gnmi"
	"github.com/uubk/gnxi-kit/v2/metrics"
	"github.com/uubk/gnxi-kit/v2/target"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/controller/targetutil"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/state"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ownConfig struct{ f *fleet }

func (c ownConfig) Current() (*tree.Snapshot, <-chan struct{}) { return c.f.config.Current() }
func (c ownConfig) Change(ctx context.Context, edit func(*tree.Node) (*tree.Node, error)) (*tree.Snapshot, error) {
	return c.f.change(ctx, edit)
}

// countedWriter counts the Set outcomes the controller and device mappings
// distinguish. A secret's replacement is a change although its readback is
// redacted again.
type countedWriter struct {
	gnmi.Writer
	name string
	sets *metrics.Targets
}

func (w countedWriter) Change(ctx context.Context, edit func(*tree.Node) (*tree.Node, error)) (*tree.Snapshot, error) {
	changed := false
	snap, err := w.Writer.Change(ctx, func(old *tree.Node) (*tree.Node, error) {
		next, err := edit(old)
		changed = !targetutil.Same(old, next)
		return next, err
	})
	w.sets.Set(w.name, setOutcome(err, changed))
	return snap, err
}

func setOutcome(err error, changed bool) string {
	if err == nil {
		if changed {
			return metrics.SetApplied
		}
		return metrics.SetUnchanged
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "rollback incomplete"):
		return metrics.SetFailed
	case strings.Contains(message, "rollback succeeded"):
		return metrics.SetRolledBack
	case strings.Contains(message, "not rolled back or confirmed provisioned"):
		return metrics.SetUnknown
	}
	switch status.Code(err) {
	case codes.Canceled, codes.DeadlineExceeded, codes.Unavailable, codes.Internal:
		return metrics.SetUnknown
	default:
		return metrics.SetRefused
	}
}

type deviceServer struct{ *gnmi.Server }

func (d deviceServer) Capabilities(ctx context.Context, req *pb.CapabilityRequest) (*pb.CapabilityResponse, error) {
	resp, err := d.Server.Capabilities(ctx, req)
	if err != nil {
		return nil, err
	}
	resp.SupportedEncodings = append(resp.SupportedEncodings, pb.Encoding_PROTO)
	return resp, nil
}

func (d deviceServer) Get(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
	if req.GetEncoding() == pb.Encoding_PROTO {
		return d.TelemetryGet(ctx, req)
	}
	return d.Server.Get(ctx, req)
}

func (d deviceServer) Subscribe(stream pb.GNMI_SubscribeServer) error {
	// The mux replays the validated list. Keep JSON on the ordinary path resolver.
	req, err := stream.Recv()
	if err != nil {
		return err
	}
	replay := &firstStream{GNMI_SubscribeServer: stream, first: req}
	if req.GetSubscribe().GetEncoding() == pb.Encoding_PROTO {
		return d.TelemetrySubscribe(replay, nil)
	}
	return d.Server.Subscribe(replay)
}

// gnmiService routes the gateway's own models beside the controller at the
// empty target. Named targets go to their device models alone.
type gnmiService struct {
	pb.UnimplementedGNMIServer
	devices *gnmi.Mux[pb.GNMIServer]
	targets *target.Registry[services]
	own     *gnmi.Server
	gate    *auth.Gate
}

func ownRoot(prefix *pb.Path, path *pb.Path) bool {
	if prefix.GetOrigin() == models.Gateway.Module || prefix.GetOrigin() == state.GatewayOper.Module ||
		path.GetOrigin() == models.Gateway.Module || path.GetOrigin() == state.GatewayOper.Module {
		return true
	}
	elems := append(append([]*pb.PathElem{}, prefix.GetElem()...), path.GetElem()...)
	if len(elems) == 0 {
		return false
	}
	name := elems[0].GetName()
	if _, local, ok := strings.Cut(name, ":"); ok {
		name = local
	}
	return name == models.Gateway.Root.Name || name == state.GatewayOper.Root.Name
}

// selectsOwn tells whether every path is for the gateway's own models. A
// batch cannot mix them with device models, which have separate writers.
func (s *gnmiService) selectsOwn(ctx context.Context, prefix *pb.Path, paths ...*pb.Path) (bool, error) {
	header, err := auth.MetadataTarget(ctx)
	if err != nil || header != "" || prefix.GetTarget() != "" {
		return false, err
	}
	own, decided := false, false
	for _, path := range paths {
		here := ownRoot(prefix, path)
		if decided && own != here {
			return false, status.Error(codes.InvalidArgument, "a call cannot mix gateway and device models")
		}
		own, decided = here, true
	}
	return decided && own, nil
}

func (s *gnmiService) Capabilities(ctx context.Context, req *pb.CapabilityRequest) (*pb.CapabilityResponse, error) {
	header, err := auth.MetadataTarget(ctx)
	if err != nil {
		return nil, err
	}
	if header != "" {
		return s.devices.Capabilities(ctx, req)
	}
	controller, _, err := s.targets.Lookup(ControllerName)
	if status.Code(err) == codes.NotFound {
		if err := s.gate.Target(ctx, ""); err != nil {
			return nil, err
		}
		return s.own.Capabilities(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	if err := s.gate.Target(ctx, ControllerName); err != nil {
		return nil, err
	}
	resp, err := controller.gnmi.Capabilities(ctx, req)
	if err != nil {
		return nil, err
	}
	own, err := s.own.Capabilities(ctx, req)
	if err != nil {
		return nil, err
	}
	resp.SupportedModels = append(resp.SupportedModels, own.SupportedModels...)
	return resp, nil
}

func (s *gnmiService) Get(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
	own, err := s.selectsOwn(ctx, req.GetPrefix(), req.GetPath()...)
	if err != nil {
		return nil, err
	}
	if own {
		if err := s.gate.Target(ctx, ""); err != nil {
			return nil, err
		}
		return s.own.Get(ctx, req)
	}
	return s.devices.Get(ctx, req)
}

func setPaths(req *pb.SetRequest) []*pb.Path {
	paths := append([]*pb.Path{}, req.GetDelete()...)
	for _, group := range [][]*pb.Update{req.GetReplace(), req.GetUpdate(), req.GetUnionReplace()} {
		for _, update := range group {
			paths = append(paths, update.GetPath())
		}
	}
	return paths
}

func (s *gnmiService) Set(ctx context.Context, req *pb.SetRequest) (*pb.SetResponse, error) {
	own, err := s.selectsOwn(ctx, req.GetPrefix(), setPaths(req)...)
	if err != nil {
		return nil, err
	}
	if own {
		// The gate's default-role rule makes this target admin-only.
		if err := s.gate.Target(ctx, ""); err != nil {
			return nil, err
		}
		return s.own.Set(ctx, req)
	}
	return s.devices.Set(ctx, req)
}

type firstStream struct {
	pb.GNMI_SubscribeServer
	first *pb.SubscribeRequest
}

func (s *firstStream) Recv() (*pb.SubscribeRequest, error) {
	if s.first != nil {
		req := s.first
		s.first = nil
		return req, nil
	}
	return s.GNMI_SubscribeServer.Recv()
}

func (s *gnmiService) Subscribe(stream pb.GNMI_SubscribeServer) error {
	req, err := stream.Recv()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	list := req.GetSubscribe()
	if list == nil {
		return s.devices.Subscribe(&firstStream{GNMI_SubscribeServer: stream, first: req})
	}
	paths := []*pb.Path{}
	for _, subscription := range list.GetSubscription() {
		paths = append(paths, subscription.GetPath())
	}
	own, err := s.selectsOwn(stream.Context(), list.GetPrefix(), paths...)
	if err != nil {
		return err
	}
	replay := &firstStream{GNMI_SubscribeServer: stream, first: req}
	if own {
		if err := s.gate.Target(stream.Context(), ""); err != nil {
			return err
		}
		return s.own.Subscribe(replay)
	}
	return s.devices.Subscribe(replay)
}
