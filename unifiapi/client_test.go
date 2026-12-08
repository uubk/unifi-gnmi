package unifiapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uubk/unifi-gnmi/unifiapi"
)

func TestSessionRetryAndError(t *testing.T) {
	logins, writes := 0, 0
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Proto != "HTTP/1.1" {
			t.Errorf("protocol %s", r.Proto)
		}
		if r.URL.Path == "/api/auth/login" {
			logins++
			http.SetCookie(w, &http.Cookie{Name: "session", Value: fmt.Sprint(logins), Path: "/"})
			w.Header().Set("x-updated-csrf-token", fmt.Sprint(logins))
			fmt.Fprint(w, `{}`)
			return
		}
		writes++
		if r.Method != "PUT" || r.URL.EscapedPath() != "/proxy/network/api/s/default/rest/device/opaque%2Fid" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.EscapedPath())
		}
		c, err := r.Cookie("session")
		if err != nil || c.Value != fmt.Sprint(logins) || r.Header.Get("x-csrf-token") != fmt.Sprint(logins) {
			t.Error("stale session")
		}
		if writes == 1 {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(400)
		fmt.Fprint(w, `{"meta":{"rc":"api.err.Invalid","msg":"rejected secret sentinel"}}`)
	}))
	defer s.Close()
	pin := sha256.Sum256(s.Certificate().Raw)
	cfg := unifiapi.Config{URL: s.URL, CertSHA256: hex.EncodeToString(pin[:]), Username: "tester", Password: "fixture"}
	c, err := unifiapi.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.Update(context.Background(), "default", unifiapi.Devices, "opaque/id", unifiapi.Object{})
	var e *unifiapi.Error
	if !errors.As(err, &e) || e.Status != 400 || e.RC != "api.err.Invalid" || strings.Contains(err.Error(), "sentinel") || logins != 2 || writes != 2 {
		t.Fatalf("error=%v logins=%d writes=%d", err, logins, writes)
	}
	cfg.CertSHA256 = strings.Repeat("00", 32)
	bad, err := unifiapi.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	if _, err := bad.Sites(context.Background()); err == nil || logins != 2 {
		t.Fatal("wrong pin reached login")
	}
}

func TestCATrustDoesNotDelegateCredentials(t *testing.T) {
	var received atomic.Bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Store(true) }))
	defer other.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "fixture" {
			t.Error("missing API key")
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer s.Close()
	c, err := unifiapi.New(unifiapi.Config{URL: s.URL, APIKey: "fixture", CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.Sites(t.Context())
	var e *unifiapi.Error
	if !errors.As(err, &e) || e.Status != http.StatusTemporaryRedirect || received.Load() {
		t.Fatalf("redirect: %v, followed=%v", err, received.Load())
	}
}
