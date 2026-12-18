// Package gateway serves a controller and its adopted devices on a gRPC listener.
package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"sync"
	"time"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	"github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/auth"
	"github.com/uubk/gnxi-kit/gnmi"
	kitgnoi "github.com/uubk/gnxi-kit/gnoi"
	"github.com/uubk/gnxi-kit/gnsi"
	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/gnxi-kit/target"
	"github.com/uubk/unifi-gnmi/models"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

type Config struct {
	Access        access.Flags
	MetricsListen string
}

// listeners are where the gateway serves: gRPC, and where metrics is not
// nil, its metrics and readiness over HTTP.
type listeners struct {
	gnmi    net.Listener
	metrics net.Listener
}

func (l listeners) close() {
	l.gnmi.Close()
	if l.metrics != nil {
		l.metrics.Close()
	}
}

func Run(ctx context.Context, c Config, log *slog.Logger) error {
	l := listeners{}
	var err error
	if l.gnmi, err = net.Listen("tcp", c.Access.Listen); err != nil {
		return fmt.Errorf("-%s: %w", access.FlagListen, err)
	}
	if c.MetricsListen != "" {
		if l.metrics, err = net.Listen("tcp", c.MetricsListen); err != nil {
			l.close()
			return fmt.Errorf("-%s: %w", metrics.FlagListen, err)
		}
	}
	return serve(ctx, l, c, log)
}

// Serve runs the gateway on a caller-bound gRPC listener without metrics.
func Serve(ctx context.Context, l net.Listener, acc access.Flags, log *slog.Logger) error {
	return serve(ctx, listeners{gnmi: l}, Config{Access: acc}, log)
}

func serve(parent context.Context, l listeners, c Config, log *slog.Logger) error {
	defer l.close()
	places, err := c.Access.Open()
	if err != nil {
		return err
	}
	if places.Secrets == nil || places.Settings == nil {
		return fmt.Errorf("the gateway reads %s of -%s and its credentials from -%s: give both", GatewayFile, access.FlagSettings, access.FlagSecrets)
	}
	acc, err := c.Access.Load(parent, places, log, time.Now)
	if err != nil {
		return err
	}
	// -insecure serves without TLS, so without a server certificate for
	// gNSI Certz to rotate.
	gnsiOpts := gnsi.Options{Settings: places.Settings, Secrets: places.Secrets, Log: log}
	if !c.Access.Insecure {
		gnsiOpts.TLS = &acc.TLS
	}
	gs, err := gnsi.New(parent, gnsiOpts)
	if err != nil {
		return err
	}
	roles := gnmi.Roles()
	maps.Copy(roles, kitgnoi.Roles())
	maps.Copy(roles, gnsi.Roles())
	targeted := map[string]bool{}
	for _, m := range append(gnmi.Targeted(), kitgnoi.Targeted()...) {
		targeted[m] = true
	}
	// The registry authorizes through the gate, whose accounting counts
	// the calls of the registry's targets; both are bound here, before a
	// call can arrive.
	var gate *auth.Gate
	registry := target.New[services](ControllerName, func(ctx context.Context, name string) error { return gate.Target(ctx, name) })
	reg := new(metrics.Registry)
	calls := metrics.NewCalls(reg, "unifi_gnmi", metrics.Build{}, func(name string) string {
		if name != metrics.GatewayLabel {
			if _, _, err := registry.Lookup(name); err == nil {
				return name
			}
		}
		return metrics.GatewayLabel
	})
	gate = auth.New(auth.Options{
		Credentials: acc.Credentials, Certificates: acc.Certificates(), CertificateRole: c.Access.CertRole,
		Roles: roles, Targeted: targeted, Log: log,
		// Gateway configuration can change where every credential goes.
		GatewayTarget: true,
		DefaultRoles:  map[string]auth.Role{pb.GNMI_Set_FullMethodName: auth.Admin},
		Account: func(ctx context.Context, call auth.Call) {
			gs.Account(ctx, call)
			if call.Err == nil {
				return
			}
			reason := "permission_denied"
			if status.Code(call.Err) == codes.Unauthenticated {
				reason = "unauthenticated"
			}
			calls.AuthFailures.Inc(calls.Served(call.Target), call.Identity.Method, reason)
		},
	})
	gs.Bind(gate)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	f, err := newFleet(ctx, places, registry, reg, log)
	if err != nil {
		return err
	}
	if err := f.start(ctx); err != nil {
		return err
	}
	var workers sync.WaitGroup
	defer func() {
		cancel()
		f.close()
		workers.Wait()
	}()
	if acc.Credentials != nil {
		workers.Go(func() { acc.Credentials.Watch(ctx, time.Second) })
	}
	if l.metrics != nil {
		workers.Go(func() { _ = metrics.Serve(ctx, l.metrics, f.metricsHandler(reg), log) })
	}
	opts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(calls.Unary, gate.Unary()),
		grpc.ChainStreamInterceptor(calls.Stream, gate.Stream()),
		grpc.WaitForHandlers(true),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 30 * time.Second}),
	}
	if serverTLS := gs.ServerTLS(); serverTLS != nil {
		opts = append(opts, grpc.Creds(credentials.NewTLS(serverTLS)))
	}
	srv := grpc.NewServer(opts...)
	gs.Register(srv)
	mux := gnmi.NewMux(func(ctx context.Context, name string) (pb.GNMIServer, context.Context, error) {
		v, life, err := registry.Resolve(ctx, name)
		return v.gnmi, life, err
	})
	pb.RegisterGNMIServer(srv, &gnmiService{devices: mux, targets: registry, own: f.own, gate: gate})
	kitgnoi.New(func(ctx context.Context, name string) (kitgnoi.Backend, context.Context, error) {
		v, life, err := registry.Resolve(ctx, name)
		return v.gnoi, life, err
	}).Register(srv)
	workers.Go(func() { <-ctx.Done(); srv.Stop() })
	said := []any{"address", l.gnmi.Addr().String()}
	if l.metrics != nil {
		said = append(said, "metrics", l.metrics.Addr().String())
	}
	log.InfoContext(ctx, "serving UniFi gateway", said...)
	err = srv.Serve(l.gnmi)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (f *fleet) metricsHandler(reg *metrics.Registry) http.Handler {
	base := metrics.Handler(reg, f.statuses.metrics)
	controller := models.Gateway.Root.Child("controller")
	mux := http.NewServeMux()
	mux.Handle("/", base)
	mux.HandleFunc("GET "+metrics.PathReady, func(w http.ResponseWriter, req *http.Request) {
		// The gateway must be reachable to configure its first controller.
		snap, _ := f.config.Current()
		if !req.URL.Query().Has(metrics.QueryTarget) && snap.Tree.Child(controller) == nil {
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		base.ServeHTTP(w, req)
	})
	return mux
}
