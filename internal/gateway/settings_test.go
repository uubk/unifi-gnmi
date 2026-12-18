package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/store"
)

const testPin = "0000000000000000000000000000000000000000000000000000000000000000"

func testDocument() document {
	discovery := "25ms"
	reread := "1h"
	state := "20ms"
	return document{
		Controller:    &controllerDocument{URL: "https://192.0.2.1", CertSHA256: testPin},
		DiscoveryPoll: &discovery,
		Defaults:      &memberDocument{Reread: &reread, StatePoll: &state},
		Targets:       []targetDocument{{Name: "02:00:00:00:00:06", memberDocument: memberDocument{AllowUplink: boolPointer(true)}}},
	}
}

func boolPointer(v bool) *bool { return &v }

func TestParseGateway(t *testing.T) {
	valid, err := testDocument().fileJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, content, wantErr string
	}{
		{"valid", string(valid), ""},
		{"no gateway", `{}`, "invalid value"},
		{"legacy controller file", `{"controller":{"url":"https://192.0.2.1"}}`, "invalid value"},
		{"module prefix", `{"unifi-gnmi-gateway:gateway":{}}`, "module prefix"},
		{"nested module prefix", `{"gateway":{"unifi-gnmi-gateway:controller":{}}}`, "module prefix"},
		{"unknown member", `{"gateway":{"controller":{"pin":"00"}}}`, "has no member pin"},
		{"api key in file", `{"gateway":{"controller":{"api-key":"redacted"}}}`, "belong in -secrets"},
		{"password in file", `{"gateway":{"controller":{"password":"private"}}}`, "belong in -secrets"},
		{"no controller", `{"gateway":{}}`, ""},
		{"bad target MAC", `{"gateway":{"controller":{},"target":[{"name":"switch"}]}}`, "MAC address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseGateway([]byte(tc.content), true)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error %v; want one naming %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadSettings(t *testing.T) {
	for _, tc := range []struct {
		name, username, secretKey, secret, wantErr string
		mutate                                     func(*document)
	}{
		{name: "API key", secretKey: APIKeyKey, secret: "key"},
		{name: "session", username: "operator", secretKey: PasswordKey, secret: "password"},
		{name: "missing secret"},
		{name: "bad reread", secretKey: APIKeyKey, secret: "key", wantErr: "reread", mutate: func(d *document) { d.Defaults.Reread = stringPointer("0s") }},
		{name: "duplicate normalized target", secretKey: APIKeyKey, secret: "key", wantErr: "named twice", mutate: func(d *document) {
			d.Targets[0].Name = "02:00:00:00:00:aa"
			d.Targets = append(d.Targets, targetDocument{Name: "02:00:00:00:00:AA"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := testDocument()
			doc.Controller.Username = tc.username
			if tc.mutate != nil {
				tc.mutate(&doc)
			}
			raw, err := doc.fileJSON()
			if err != nil {
				t.Fatal(err)
			}
			settingsDir, secretsDir := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(settingsDir, GatewayFile), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.secretKey != "" {
				if err := os.WriteFile(filepath.Join(secretsDir, tc.secretKey), []byte(tc.secret+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			settings, err := store.Open(settingsDir, false)
			if err != nil {
				t.Fatal(err)
			}
			secrets, err := store.Open(secretsDir, true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := loadSettings(t.Context(), access.Places{Settings: settings, Secrets: secrets})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v; want one naming %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.resolved.DiscoveryPoll != 25*time.Millisecond || got.resolved.Defaults.Reread != time.Hour || !got.resolved.Defaults.AllowUplink && !got.resolved.Overrides["02:00:00:00:00:06"].AllowUplink {
				t.Fatalf("resolved %+v", got.resolved)
			}
			if tc.secretKey == "" {
				if got.resolved.Controller.URL != "" || got.doc.Controller == nil || got.doc.Controller.URL != doc.Controller.URL || got.doc.Controller.APIKey != nil {
					t.Fatalf("controller without a credential was not kept as inactive settings: %+v", got)
				}
				return
			}
			if tc.username == "" && (got.secrets.key != "key" || got.doc.Controller.APIKey == nil || *got.doc.Controller.APIKey != Redacted) {
				t.Fatalf("API key was not served redacted: %+v", got)
			}
			if tc.username != "" && (got.secrets.password != "password" || got.doc.Controller.Password == nil || *got.doc.Controller.Password != Redacted) {
				t.Fatalf("password was not served redacted: %+v", got)
			}
		})
	}
}

func stringPointer(v string) *string { return &v }

func TestRedactedCredentialRequiresSameEndpoint(t *testing.T) {
	for _, username := range []string{"", "operator"} {
		base := testDocument()
		base.Controller.Username = username
		secrets := controllerSecrets{key: "key"}
		if username != "" {
			secrets = controllerSecrets{password: "password"}
		}
		resolved, err := resolveGateway(base, secrets)
		if err != nil {
			t.Fatal(err)
		}
		was := gatewaySettings{doc: base.served(secrets), secrets: secrets, resolved: resolved}
		for _, tc := range []struct {
			name   string
			change func(*controllerDocument)
		}{
			{"url", func(c *controllerDocument) { c.URL = "https://192.0.2.2" }},
			{"cert-sha256", func(c *controllerDocument) { c.CertSHA256 = "1" + testPin[1:] }},
			{"ca", func(c *controllerDocument) { c.CA = "a different CA" }},
		} {
			t.Run(username+"/"+tc.name, func(t *testing.T) {
				wanted := base.served(secrets)
				tc.change(wanted.Controller)
				n, err := gatewayTree(wanted)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := mergeSettings(was, n); err == nil || !strings.Contains(err.Error(), "explicit credential") {
					t.Fatalf("changed %s with a redacted credential: %v", tc.name, err)
				}
			})
		}
	}
}

func TestMergeSettings(t *testing.T) {
	base := testDocument()
	resolved, err := resolveGateway(base, controllerSecrets{key: "old-key"})
	if err != nil {
		t.Fatal(err)
	}
	was := gatewaySettings{doc: base.served(controllerSecrets{key: "old-key"}), secrets: controllerSecrets{key: "old-key"}, resolved: resolved}
	for _, tc := range []struct {
		name, wantKey, wantPassword, wantErr string
		mutate                               func(*document)
	}{
		{name: "redacted keeps key", wantKey: "old-key"},
		{name: "new key", wantKey: "new-key", mutate: func(d *document) { d.Controller.APIKey = stringPointer("new-key") }},
		{name: "absent key refused", wantErr: "provide either", mutate: func(d *document) { d.Controller.APIKey = nil }},
		{name: "deleted key refused", wantErr: "provide either", mutate: func(d *document) {
			d.Controller.APIKey = stringPointer("")
		}},
		{name: "password without username", wantErr: "username", mutate: func(d *document) { d.Controller.Password = stringPointer("password") }},
		{name: "session password", wantPassword: "new-password", mutate: func(d *document) {
			d.Controller.Username = "operator"
			d.Controller.APIKey = nil
			d.Controller.Password = stringPointer("new-password")
		}},
		{name: "session redacted keeps password", wantPassword: "old-password", mutate: func(d *document) {
			was.secrets.password = "old-password"
			d.Controller.Username = "operator"
			d.Controller.APIKey = nil
			d.Controller.Password = stringPointer(Redacted)
		}},
		{name: "API key with username", wantErr: "alternatives", mutate: func(d *document) { d.Controller.Username = "operator" }},
		{name: "invalid provision timeout", wantErr: "provision-timeout", mutate: func(d *document) { d.Defaults.Provision = stringPointer("-1s") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := testDocument()
			doc.Controller.APIKey = stringPointer(Redacted)
			if tc.mutate != nil {
				tc.mutate(&doc)
			}
			n, err := gatewayTree(doc)
			if err != nil {
				t.Fatal(err)
			}
			got, err := mergeSettings(was, n)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v; want one naming %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.secrets.key != tc.wantKey || got.secrets.password != tc.wantPassword {
				t.Fatalf("secrets %+v; want key %q and password %q", got.secrets, tc.wantKey, tc.wantPassword)
			}
			raw, err := got.doc.fileJSON()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "api-key") || strings.Contains(string(raw), "password") || strings.Contains(string(raw), "old-key") {
				t.Fatalf("file holds a credential: %s", raw)
			}
		})
	}
}
