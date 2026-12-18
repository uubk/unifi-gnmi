package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/openconfig/gnmi/proto/gnmi"
	sp "github.com/openconfig/gnoi/system"
	ac "github.com/openconfig/gnsi/acctz"
	"github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/gnmitest"
	"github.com/uubk/gnxi-kit/metrics"
	"github.com/uubk/gnxi-kit/store"
	"github.com/uubk/gnxi-kit/testkit"
	"github.com/uubk/unifi-gnmi/internal/runfiles"
	"github.com/uubk/unifi-gnmi/internal/unififake"
	"github.com/uubk/unifi-gnmi/specs"
	"github.com/uubk/unifi-gnmi/unifiapi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	grpcinsecure "google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestGateway(t *testing.T) {
	for _, mode := range []struct {
		name     string
		insecure bool
	}{{"with TLS", false}, {"without TLS", true}} {
		t.Run(mode.name, func(t *testing.T) { testGateway(t, mode.insecure) })
	}
}

func testGateway(t *testing.T, insecure bool) {
	const sw, ap = "02:00:00:00:00:06", "02:00:00:00:00:0e"
	fields := specs.Fields{"NetworkConf": {"vlan": json.RawMessage(`"[0-9]{1,4}"`)}, "Device": {"name": json.RawMessage(`".{1,128}"`)}}
	if os.Getenv("TEST_SRCDIR") != "" {
		rel := os.Getenv("FIELDS")
		if rel == "" {
			t.Fatal("missing pinned Network fields")
		}
		dir, err := runfiles.Path(rel)
		if err != nil {
			t.Fatal(err)
		}
		fields, err = specs.LoadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
	}
	f, err := unififake.New("../../captures/10.6.109", fields, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tlsDir, secrets, settings := t.TempDir(), t.TempDir(), t.TempDir()
	tokens := "token operator admin admin-token\ntoken writer read-write write-token\ntoken observer read-only read-token targets=" + sw + "\ntoken telemetry read-only stream-token targets=02:00:00:00:00:08\n"
	if err := os.WriteFile(filepath.Join(secrets, access.CredentialsKey), []byte(tokens), 0o600); err != nil {
		t.Fatal(err)
	}
	acc := access.Flags{Listen: "127.0.0.1:0", Secrets: secrets, Settings: settings}
	if insecure {
		acc.Insecure = true
	} else {
		acc.TLS = tlsDir
	}
	cfg := Config{Access: acc}
	var l listeners
	if l.gnmi, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if l.metrics, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	const marker = "private-setting-fixture"
	var logs bytes.Buffer
	t.Cleanup(func() {
		if strings.Contains(logs.String(), marker) {
			t.Error("setting credential in logs")
		}
	})
	go func() { done <- serve(ctx, l, cfg, slog.New(slog.NewTextHandler(&logs, nil))) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var cc *grpc.ClientConn
	if insecure {
		cc, err = grpc.NewClient(l.gnmi.Addr().String(), grpc.WithTransportCredentials(grpcinsecure.NewCredentials()))
	} else {
		// The gateway generates its certificate, which the client
		// trusts as it is kept.
		var certPEM []byte
		testkit.Eventually(t, "the certificate generated", func() bool {
			certPEM, err = os.ReadFile(filepath.Join(tlsDir, store.TLSCertKey))
			return err == nil
		})
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(certPEM) {
			t.Fatalf("%s holds %q", store.TLSCertKey, certPEM)
		}
		cc, err = grpc.NewClient(l.gnmi.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	client := pb.NewGNMIClient(cc)
	admin := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer admin-token")
	writer := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer write-token")
	reader := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer read-token")
	header := func(ctx context.Context, id string) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "x-gnoi-target", id)
	}
	caps := func(ctx context.Context) (*pb.CapabilityResponse, error) {
		return client.Capabilities(ctx, &pb.CapabilityRequest{}, grpc.WaitForReady(true))
	}
	scrape := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get("http://" + l.metrics.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	assertNoController := func() {
		t.Helper()
		r, err := caps(admin)
		if err != nil {
			t.Fatal(err)
		}
		m := r.GetSupportedModels()
		if len(m) != 2 || m[0].Name != "unifi-gnmi-gateway" || m[1].Name != "unifi-gnmi-gateway-oper" {
			t.Fatal(m)
		}
		for _, id := range []string{ControllerName, sw, ap} {
			if _, err := caps(header(admin, id)); status.Code(err) != codes.NotFound {
				t.Fatalf("target %q without controller: %v", id, err)
			}
		}
		for _, path := range []string{"/gateway", "/gateway-oper"} {
			if r, err := client.Get(admin, &pb.GetRequest{Path: []*pb.Path{gnmitest.Path(path)}}); err != nil || len(r.GetNotification()) == 0 {
				t.Fatalf("Get %s without controller: %v, %v", path, r, err)
			}
		}
		if code, body := scrape(metrics.PathReady); code != http.StatusOK || body != "ok\n" {
			t.Errorf("gateway readiness without controller: %d %q", code, body)
		}
		if code, body := scrape(metrics.PathReady + "?" + metrics.QueryTarget + "=" + ControllerName); code != http.StatusNotFound {
			t.Errorf("controller readiness without controller: %d %q", code, body)
		}
	}
	assertNoController()
	controller := fmt.Sprintf(`{"controller":{"url":%q,"cert-sha256":%q,"api-key":%q},"discovery-poll":"25ms","defaults":{"reread":"1h","state-poll":"20ms"}}`, f.Config().URL, f.Config().CertSHA256, f.Config().APIKey)
	if _, err := client.Set(admin, &pb.SetRequest{Update: []*pb.Update{{Path: gnmitest.Path("/gateway"), Val: &pb.TypedValue{Value: &pb.TypedValue_JsonVal{JsonVal: []byte(controller)}}}}}); err != nil {
		t.Fatal(err)
	}
	for id, kind := range map[string]string{"": "controller", sw: "switch", ap: "ap"} {
		c := admin
		if id != "" {
			c = header(c, id)
		}
		r, e := caps(c)
		if e != nil {
			t.Fatal(e)
		}
		enc := []pb.Encoding{pb.Encoding_JSON, pb.Encoding_JSON_IETF}
		if id != "" {
			enc = append(enc, pb.Encoding_PROTO)
		}
		if !slices.Equal(r.SupportedEncodings, enc) {
			t.Errorf("%s encodings: %v, want %v", kind, r.SupportedEncodings, enc)
		}
		m := r.GetSupportedModels()
		if len(m) < 2 || m[0].Name != "unifi-"+kind || m[1].Name != m[0].Name+"-oper" {
			t.Fatal(m)
		}
		if id == "" && (len(m) != 4 || m[2].Name != "unifi-gnmi-gateway" || m[3].Name != "unifi-gnmi-gateway-oper") {
			t.Fatal(m)
		}
		if id != "" && len(m) != 2 {
			t.Fatal(m)
		}
		for _, model := range m {
			if model.Organization != "unifi-gnmi" || model.Version == "" {
				t.Fatal(model)
			}
		}
	}
	if _, err = caps(ctx); status.Code(err) != codes.Unauthenticated {
		t.Fatal(err)
	}
	if _, err = caps(header(reader, ap)); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		path string
		code int
		body string
	}{
		{"liveness", metrics.PathHealthy, http.StatusOK, "ok\n"},
		{"the readiness of every target", metrics.PathReady, http.StatusOK,
			"controller: ok\n02:00:00:00:00:04: ok\n" + sw + ": ok\n02:00:00:00:00:08: ok\n" + ap + ": ok\n"},
		{"the readiness of one target", metrics.PathReady + "?" + metrics.QueryTarget + "=" + sw, http.StatusOK, sw + ": ok\n"},
		{"the readiness of a target the gateway serves not", metrics.PathReady + "?" + metrics.QueryTarget + "=none", http.StatusNotFound, "no target none\n"},
	} {
		if code, body := scrape(c.path); code != c.code || body != c.body {
			t.Errorf("%s: %d %q; want %d %q", c.name, code, body, c.code, c.body)
		}
	}
	_, body := scrape(metrics.PathMetrics)
	for _, want := range []string{
		`unifi_gnmi_rpcs_total{target="controller",service="gnmi.gNMI",method="Capabilities",code="OK"} 1`,
		`unifi_gnmi_rpcs_total{target="` + sw + `",service="gnmi.gNMI",method="Capabilities",code="OK"} 1`,
		`unifi_gnmi_rpcs_total{target="` + ap + `",service="gnmi.gNMI",method="Capabilities",code="OK"} 1`,
		`unifi_gnmi_rpcs_total{target="",service="gnmi.gNMI",method="Capabilities",code="Unauthenticated"} 1`,
		`unifi_gnmi_rpcs_total{target="` + ap + `",service="gnmi.gNMI",method="Capabilities",code="PermissionDenied"} 1`,
		`unifi_gnmi_auth_failures_total{target="",method="none",reason="unauthenticated"} 1`,
		`unifi_gnmi_auth_failures_total{target="` + ap + `",method="token",reason="permission_denied"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the metrics lack %s:\n%s", want, body)
		}
	}
	get := func(id, path string, typ pb.GetRequest_DataType) string {
		t.Helper()
		for {
			r, e := client.Get(admin, &pb.GetRequest{Prefix: &pb.Path{Target: id}, Path: []*pb.Path{gnmitest.Path(path)}, Type: typ})
			if status.Code(e) == codes.Unavailable && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
				continue
			}
			if e != nil {
				t.Fatal(e)
			}
			return gnmitest.Value(r.Notification[0].Update[0].Val)
		}
	}
	if got := get("", "/controller-oper/network-version", pb.GetRequest_STATE); got != `"10.6.109"` {
		t.Fatal(got)
	}
	if got := get(ap, "/ap/name", pb.GetRequest_CONFIG); got != `"name-18"` {
		t.Fatal(got)
	}
	set := func(c context.Context, id, path, value string) error {
		_, e := client.Set(c, &pb.SetRequest{Prefix: &pb.Path{Target: id}, Update: []*pb.Update{{Path: gnmitest.Path(path), Val: &pb.TypedValue{Value: &pb.TypedValue_JsonVal{JsonVal: []byte(value)}}}}})
		return e
	}
	if got := get("", "/gateway/controller/api-key", pb.GetRequest_CONFIG); got != `"redacted"` {
		t.Fatalf("controller API key reads as %s", got)
	}
	for _, check := range []struct{ path, want string }{
		{"/gateway-oper/target[name=controller]/reachable", "true"},
		{"/gateway-oper/target[name=controller]/software-version", `"10.6.109"`},
		{"/gateway-oper/target[name=controller]/read-failures", "0"},
		{"/gateway-oper/target[name=" + sw + "]/reachable", "true"},
		{"/gateway-oper/target[name=" + sw + "]/software-version", `"7.6.11.17272"`},
		{"/gateway-oper/target[name=" + ap + "]/software-version", `"8.8.14.20179"`},
	} {
		if got := get("", check.path, pb.GetRequest_STATE); got != check.want {
			t.Errorf("%s = %s; want %s", check.path, got, check.want)
		}
	}
	for _, leaf := range []string{"since", "config-time"} {
		raw := get("", "/gateway-oper/target[name=controller]/"+leaf, pb.GetRequest_STATE)
		text, err := strconv.Unquote(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339Nano, text); err != nil {
			t.Errorf("%s is %q: %v", leaf, text, err)
		}
	}
	if _, err := client.Get(admin, &pb.GetRequest{Path: []*pb.Path{gnmitest.Path("/gateway-oper/target[name=controller]/error")}, Type: pb.GetRequest_STATE}); status.Code(err) != codes.NotFound {
		t.Fatalf("reachable controller has an error: %v", err)
	}
	if err := set(writer, sw, "/switch/name", `"writer"`); err != nil {
		t.Fatalf("read-write cannot Set a device: %v", err)
	}
	if err := set(writer, "", "/gateway/discovery-poll", `"40ms"`); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("read-write can Set the gateway: %v", err)
	}
	if err := set(admin, "", "/gateway/discovery-poll", `"40ms"`); err != nil {
		t.Fatal(err)
	}
	if got := get("", "/gateway/discovery-poll", pb.GetRequest_CONFIG); got != `"40ms"` {
		t.Fatal(got)
	}
	if err := set(admin, "", "/gateway/discovery-poll", `"40ms"`); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(filepath.Join(settings, GatewayFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stored), `"discovery-poll": "40ms"`) || strings.Contains(string(stored), f.Config().APIKey) || strings.Contains(string(stored), "api-key") {
		t.Fatalf("gateway.json after Set: %s", stored)
	}
	if err := set(reader, sw, "/switch/name", `"denied"`); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	const password = "/controller/mail/password"
	if err := set(admin, "", password, `"`+marker+`"`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get("", "/controller/mail", pb.GetRequest_CONFIG), marker) {
		t.Fatal("mail Get disclosed credential")
	}
	if _, err := client.Get(admin, &pb.GetRequest{Path: []*pb.Path{gnmitest.Path(password)}}); status.Code(err) != codes.NotFound {
		t.Fatal("secret Get must be NotFound", err)
	}
	if err := set(admin, "", "/controller/sites/site[name=name-2]/settings/management/ssh-username", `"`+marker+`!"`); status.Code(err) != codes.InvalidArgument || strings.Contains(err.Error(), marker) {
		t.Fatal("invalid secret diagnostic not redacted")
	}
	records, err := ac.NewAcctzStreamClient(cc).RecordSubscribe(admin, &ac.RecordRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for {
		r, err := records.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if r.GetGrpcService().GetRpcName() != pb.GNMI_Set_FullMethodName {
			continue
		}
		var req pb.SetRequest
		if err := r.GetGrpcService().GetProtoVal().UnmarshalTo(&req); err != nil {
			t.Fatal(err)
		}
		if len(req.Update) == 1 && len(req.Update[0].Path.Elem) > 0 && req.Update[0].Path.Elem[0].Name == "controller" {
			if req.Update[0].Val != nil {
				t.Fatal("Acctz retained a settings payload")
			}
			break
		}
	}
	const vlanPath = "/controller/sites/site[name=name-2]/networks/network[name=name-34]/vlan"
	if err := set(admin, "", vlanPath, "50000"); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("Network must refuse an out-of-range VLAN: %v", err)
	}
	for _, s := range []struct{ id, path, value string }{{"", vlanPath, "505"}, {sw, "/switch/name", `"lab-switch"`}} {
		if e := set(admin, s.id, s.path, s.value); e != nil {
			t.Fatal(e)
		}
		if got := get(s.id, s.path, pb.GetRequest_CONFIG); got != s.value {
			t.Fatal(got)
		}
	}
	_, body = scrape(metrics.PathMetrics)
	for _, want := range []string{
		`unifi_gnmi_config_loaded{target="controller"} 1`,
		`unifi_gnmi_config_loaded{target="` + sw + `"} 1`,
		`unifi_gnmi_config_last_read_timestamp_seconds{target="controller"} `,
		`unifi_gnmi_config_read_failures_total{target="controller"} 0`,
		`unifi_gnmi_sets_total{target="",outcome="applied"} 2`,
		`unifi_gnmi_sets_total{target="",outcome="unchanged"} 1`,
		`unifi_gnmi_sets_total{target="` + sw + `",outcome="applied"} 2`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the target metrics lack %s:\n%s", want, body)
		}
	}
	ownStream, e := client.Subscribe(admin)
	if e != nil {
		t.Fatal(e)
	}
	if e = ownStream.Send(&pb.SubscribeRequest{Request: &pb.SubscribeRequest_Subscribe{Subscribe: &pb.SubscriptionList{Subscription: []*pb.Subscription{{Path: gnmitest.Path("/gateway-oper/target[name=controller]/reachable")}}}}}); e != nil {
		t.Fatal(e)
	}
	if first, e := ownStream.Recv(); e != nil || len(first.GetUpdate().GetUpdate()) != 1 || gnmitest.Value(first.GetUpdate().GetUpdate()[0].Val) != "true" {
		t.Fatalf("gateway subscription: %v %v", first, e)
	}
	if sync, e := ownStream.Recv(); e != nil || !sync.GetSyncResponse() {
		t.Fatal(sync, e)
	}
	stream, e := client.Subscribe(header(admin, sw))
	if e != nil {
		t.Fatal(e)
	}
	if e = stream.Send(&pb.SubscribeRequest{Request: &pb.SubscribeRequest_Subscribe{Subscribe: &pb.SubscriptionList{Subscription: []*pb.Subscription{{Path: gnmitest.Path("/switch/name")}, {Path: gnmitest.Path("/switch-oper")}}}}}); e != nil {
		t.Fatal(e)
	}
	first, e := stream.Recv()
	if e != nil || len(first.GetUpdate().GetUpdate()) != 2 {
		t.Fatalf("initial subscription: %v %v", first, e)
	}
	if sync, e := stream.Recv(); e != nil || !sync.GetSyncResponse() {
		t.Fatal(sync, e)
	}
	testTelemetry(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer stream-token"), admin, t, client, f, sw)
	system := sp.NewSystemClient(cc)
	if _, e = system.Reboot(admin, &sp.RebootRequest{Method: sp.RebootMethod_COLD}); status.Code(e) != codes.Unimplemented {
		t.Fatal(e)
	}
	if _, e = system.Reboot(header(admin, sw), &sp.RebootRequest{Method: sp.RebootMethod_COLD}); e != nil {
		t.Fatal(e)
	}
	if r, e := system.RebootStatus(header(admin, sw), &sp.RebootStatusRequest{}); e != nil || !r.GetActive() {
		t.Fatal(r, e)
	}
	change := func(v string) {
		if e := f.Change(unifiapi.Devices, "66f6f7d23464692263ae1388", unifiapi.Object{"adopted": []byte(v)}); e != nil {
			t.Fatal(e)
		}
	}
	change("false")
	for e == nil {
		_, e = stream.Recv()
	}
	if status.Code(e) != codes.Unavailable {
		t.Fatal(e)
	}
	if _, e = caps(header(admin, sw)); status.Code(e) != codes.NotFound {
		t.Fatal(e)
	}
	change("true")
	for {
		_, e = caps(header(admin, sw))
		if e == nil {
			break
		}
		if status.Code(e) != codes.NotFound {
			t.Fatal(e)
		}
		time.Sleep(time.Millisecond)
	}
	if _, e := client.Set(admin, &pb.SetRequest{Delete: []*pb.Path{gnmitest.Path("/gateway/controller")}}); e != nil {
		t.Fatal(e)
	}
	assertNoController()
	if _, e := client.Get(admin, &pb.GetRequest{Path: []*pb.Path{gnmitest.Path("/gateway-oper/target[name=" + sw + "]")}}); status.Code(e) != codes.NotFound {
		t.Fatalf("adopted switch still has status: %v", e)
	}
	if _, e := os.Stat(filepath.Join(secrets, APIKeyKey)); !os.IsNotExist(e) {
		t.Fatalf("removed controller still has a stored key: %v", e)
	}
	if err := set(admin, "", "/gateway/discovery-poll", `"30s"`); err != nil {
		t.Fatalf("Set gateway settings without a controller: %v", err)
	}
	if got := get("", "/gateway/discovery-poll", pb.GetRequest_CONFIG); got != `"30s"` {
		t.Fatal(got)
	}
}
