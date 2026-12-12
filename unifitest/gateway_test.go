package unifitest_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"testing"
	"time"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	"github.com/uubk/gnxi-kit/gnmitest"
	"github.com/uubk/gnxi-kit/testkit"
	"github.com/uubk/unifi-gnmi/unifitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func TestSwitchStream(t *testing.T) {
	for _, tc := range []struct {
		name      string
		plaintext bool
	}{{"TLS and bearer", false}, {"plaintext and password", true}} {
		t.Run(tc.name, func(t *testing.T) {
			g := unifitest.Start(t, tc.plaintext)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			transport := insecure.NewCredentials()
			if tc.plaintext {
				ctx = metadata.AppendToOutgoingContext(ctx, "username", g.Username, "password", g.Password)
			} else {
				roots := x509.NewCertPool()
				if !roots.AppendCertsFromPEM(g.CertPEM) {
					t.Fatal("invalid gateway certificate")
				}
				transport = credentials.NewTLS(&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})
				ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+g.Token)
			}
			conn, err := grpc.NewClient(g.Address, grpc.WithTransportCredentials(transport))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			client := pb.NewGNMIClient(conn)
			prefix := &pb.Path{Target: g.Target}
			path := gnmitest.Path("/switch-oper/port[index=8]/received-bytes")
			// The listener accepts connections before the first state poll completes.
			testkit.Eventually(t, "first port reading", func() bool {
				_, err := client.Get(ctx, &pb.GetRequest{Prefix: prefix, Path: []*pb.Path{path}, Encoding: pb.Encoding_PROTO})
				return err == nil
			})
			stream, err := client.Subscribe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			list := &pb.SubscriptionList{
				Prefix: prefix, Encoding: pb.Encoding_PROTO,
				Subscription: []*pb.Subscription{{Path: path, Mode: pb.SubscriptionMode_ON_CHANGE}},
			}
			if err := stream.Send(&pb.SubscribeRequest{Request: &pb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
				t.Fatal(err)
			}
			r, err := stream.Recv()
			updates := r.GetUpdate().GetUpdate()
			if err != nil || r.GetUpdate().GetPrefix().GetTarget() != g.Target || len(updates) != 1 || updates[0].Val.GetUintVal() != 21373264374 {
				t.Fatalf("port counter: %v, %v", r, err)
			}
			if r, err := stream.Recv(); err != nil || !r.GetSyncResponse() {
				t.Fatalf("initial sync: %v, %v", r, err)
			}
		})
	}
}
