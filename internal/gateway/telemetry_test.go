package gateway

import (
	"context"
	"testing"
	"time"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	"github.com/uubk/gnxi-kit/v2/gnmitest"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func testTelemetry(ctx, admin context.Context, t *testing.T, client pb.GNMIClient, f *unififake.Controller, forbidden string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const mac = "02:00:00:00:00:08"
	const ports = "/switch-oper/port"
	get := func(ctx context.Context, target, path string) (*pb.GetResponse, error) {
		return client.Get(ctx, &pb.GetRequest{
			Prefix: &pb.Path{Target: target}, Path: []*pb.Path{gnmitest.Path(path)}, Encoding: pb.Encoding_PROTO,
		})
	}
	if _, err := get(ctx, forbidden, ports); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unauthorized PROTO Get: %v", err)
	}
	for _, path := range []string{"/controller-oper/network-version", "/gateway/discovery-poll"} {
		if _, err := get(admin, "", path); status.Code(err) != codes.Unimplemented {
			t.Fatalf("PROTO Get %s: %v", path, err)
		}
	}
	subscribe := func(mac string) pb.GNMI_SubscribeClient {
		stream, err := client.Subscribe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		list := &pb.SubscriptionList{
			Prefix: &pb.Path{Target: mac}, Encoding: pb.Encoding_PROTO, Mode: pb.SubscriptionList_STREAM,
			Subscription: []*pb.Subscription{{Path: gnmitest.Path(ports), Mode: pb.SubscriptionMode_ON_CHANGE, HeartbeatInterval: uint64(time.Second)}},
		}
		if err := stream.Send(&pb.SubscribeRequest{Request: &pb.SubscribeRequest_Subscribe{Subscribe: list}}); err != nil {
			t.Fatal(err)
		}
		return stream
	}
	if _, err := subscribe(forbidden).Recv(); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unauthorized subscription: %v", err)
	}
	checkPorts := func(n *pb.Notification) {
		t.Helper()
		if n.GetPrefix().GetTarget() != mac {
			t.Fatalf("port notification: %v", n)
		}
		values := map[string]*pb.TypedValue{}
		for _, u := range n.GetUpdate() {
			p := u.GetPath().GetElem()
			if len(p) == 3 && p[0].Name == "switch-oper" && p[1].Name == "port" && p[1].Key["index"] == "8" {
				values[p[2].Name] = u.Val
			}
		}
		if !values["link-up"].GetBoolVal() || values["poe-power-watts"].GetDoubleVal() != 9.25 || values["received-bytes"].GetUintVal() != 21373264374 {
			t.Fatalf("port 8: %v", values)
		}
	}
	resp, err := get(ctx, mac, ports)
	if err != nil || len(resp.GetNotification()) != 1 {
		t.Fatalf("PROTO Get ports: %v %v", resp, err)
	}
	checkPorts(resp.Notification[0])
	stream := subscribe(mac)
	recvPorts := func() {
		t.Helper()
		r, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		checkPorts(r.GetUpdate())
	}
	recvPorts()
	if sync, err := stream.Recv(); err != nil || !sync.GetSyncResponse() {
		t.Fatal(sync, err)
	}
	setState := func(state string) {
		if err := f.Change(unifiapi.Devices, "67051d59300b22442c6a130a", unifiapi.Object{"state": []byte(state)}); err != nil {
			t.Fatal(err)
		}
	}
	setState("0")
	r, err := stream.Recv()
	if err != nil || len(r.GetUpdate().GetDelete()) == 0 || len(r.GetUpdate().GetUpdate()) != 0 {
		t.Fatalf("offline: %d deletes, %d updates, %v", len(r.GetUpdate().GetDelete()), len(r.GetUpdate().GetUpdate()), err)
	}
	setState("1")
	recvPorts()
}
