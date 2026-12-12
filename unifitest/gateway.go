// Package unifitest runs a loopback UniFi gateway against a synthetic controller.
package unifitest

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/access"
	"github.com/uubk/gnxi-kit/store"
	"github.com/uubk/gnxi-kit/testkit"
	"github.com/uubk/unifi-gnmi/internal/gateway"
	"github.com/uubk/unifi-gnmi/internal/unififake"
)

// Gateway holds read-only credentials scoped to one adopted switch.
type Gateway struct {
	Address, Target           string
	Token, Username, Password string
	CertPEM                   []byte // nil for plaintext
}

// Start serves until test cleanup. Set plaintext to disable gateway TLS.
func Start(t testing.TB, plaintext bool) Gateway {
	t.Helper()
	g := Gateway{Target: "02:00:00:00:00:08", Token: "read-token", Username: "observer", Password: "read-password"}
	write := func(dir, name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	switchRow := fmt.Sprintf(`{"_id":"switch","mac":%q,"type":"usw","model":"US68P","name":"edge","adopted":true,"state":1,"cfgversion":"a","known_cfgversion":"a",
		"uptime":86400,"sys_stats":{"mem_total":268435456,"mem_used":100663296},
		"system-stats":{"cpu":"4.9"},"has_temperature":true,"general_temperature":68,
		"total_max_power":120,"total_max_effective_power":95,"total_used_power":9.25,
		"lldp_table":[{"local_port_idx":8,"chassis_id":"core","port_id":"a"},{"local_port_idx":8,"chassis_id":"core","port_id":"b"}],
		"port_table":[{"port_idx":8,"name":"camera","enabled":true,"up":true,"speed":1000,"full_duplex":true,"poe_mode":"auto","poe_power":"9.25",
			"media":"2P5GE","link_down_count":8,"poe_class":"3",
			"stp_state":"forwarding","stp_role":"designated","stp_pathcost":8000,"stp_edge_port":false,
			"stp_state_change_count":[{"mst":0,"change_count":15},{"mst":3,"change_count":2}],
			"rx_bytes":21373264374,"tx_bytes":12345,"rx_packets":24000000,"tx_packets":100,"rx_broadcast":500,"tx_broadcast":3,
			"rx_multicast":300,"tx_multicast":7,"rx_errors":0,"tx_errors":0,"rx_dropped":1,"tx_dropped":0},
			{"port_idx":10,"media":"SFP+","stp_role":"root","stp_bridge_id":"02:00:00:00:00:04",
			"sfp_found":true,"sfp_temperature":"59.000","sfp_rxpower":"-3.19","sfp_txpower":"-2.44",
			"sfp_rxfault":false,"sfp_txfault":false}]}`, g.Target)
	write(dir, "sites.json", `{"data":[{"_id":"site","name":"default"}]}`)
	write(dir, "sysinfo.json", `{"data":[{"version":"10.6.109"}]}`)
	for _, name := range []string{"device", "device-basic"} {
		write(dir, name+".json", `{"data":[`+switchRow+`]}`)
	}
	for _, name := range []string{"sta", "networkconf", "portconf", "wlanconf", "setting"} {
		write(dir, name+".json", `{"data":[]}`)
	}
	write(dir, "apgroups.json", `[]`)
	f, err := unififake.New(dir, nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	c := f.Config()
	acc := access.Flags{Listen: "127.0.0.1:0", Insecure: plaintext, Secrets: t.TempDir(), Settings: t.TempDir()}
	if !plaintext {
		acc.TLS = t.TempDir()
	}
	write(acc.Secrets, gateway.APIKeyKey, c.APIKey)
	write(acc.Secrets, access.CredentialsKey, fmt.Sprintf("token reader read-only %s targets=%s\npassword %s read-only %s targets=%s\n", g.Token, g.Target, g.Username, g.Password, g.Target))
	write(acc.Settings, gateway.GatewayFile, fmt.Sprintf(`{"gateway":{"controller":{"url":%q,"cert-sha256":%q},"defaults":{"state-poll":"1s"}}}`, c.URL, c.CertSHA256))
	l, err := net.Listen("tcp", acc.Listen)
	if err != nil {
		t.Fatal(err)
	}
	g.Address = l.Addr().String()
	ready := make(chan struct{})
	listener := readyListener{l, sync.OnceFunc(func() { close(ready) })}
	var logs testkit.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- gateway.Serve(ctx, listener, acc, slog.New(slog.NewTextHandler(&logs, nil)))
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("gateway: %v", err)
		}
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("gateway startup: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("gateway startup timed out")
	}
	if !plaintext {
		g.CertPEM, err = os.ReadFile(filepath.Join(acc.TLS, store.TLSCertKey))
		if err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// The first Accept follows certificate generation and initial discovery.
type readyListener struct {
	net.Listener
	ready func()
}

func (l readyListener) Accept() (net.Conn, error) {
	l.ready()
	return l.Listener.Accept()
}
