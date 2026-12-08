// Package unifiapi accesses the internal Network API on one UniFi OS controller.
package unifiapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

type Config struct {
	URL, APIKey, Username, Password string
	CertSHA256                      string
	CA                              []byte
}
type Client struct {
	cfg      Config
	http     *http.Client
	session  chan struct{}
	loggedIn bool
	csrf     string
}

func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("controller URL must be an HTTPS origin")
	}
	cfg.URL = "https://" + u.Host
	if cfg.APIKey != "" && (cfg.Username != "" || cfg.Password != "") || cfg.APIKey == "" && (cfg.Username == "" || cfg.Password == "") {
		return nil, errors.New("provide either an API key or username and password")
	}
	if (cfg.CertSHA256 == "") == (len(cfg.CA) == 0) {
		return nil, errors.New("provide either a certificate SHA-256 or a CA")
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CertSHA256 != "" {
		pin, err := hex.DecodeString(cfg.CertSHA256)
		if err != nil || len(pin) != sha256.Size {
			return nil, errors.New("expected hex SHA-256 of the DER leaf certificate")
		}
		tc.InsecureSkipVerify = true // The exact leaf pin replaces CA and hostname verification.
		tc.VerifyConnection = func(s tls.ConnectionState) error {
			sum := sha256.Sum256(s.PeerCertificates[0].Raw)
			if !bytes.Equal(sum[:], pin) {
				return errors.New("controller certificate SHA-256 mismatch")
			}
			return nil
		}
	} else {
		tc.RootCAs = x509.NewCertPool()
		if !tc.RootCAs.AppendCertsFromPEM(cfg.CA) {
			return nil, errors.New("no certificates in the CA")
		}
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	h := &http.Client{Transport: &http.Transport{TLSClientConfig: tc, Protocols: protocols}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cfg.APIKey == "" {
		h.Jar, _ = cookiejar.New(nil)
	}
	return &Client{cfg: cfg, http: h, session: make(chan struct{}, 1)}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

type Error struct {
	Status int
	RC     string
}

const InvalidPayload = "api.err.InvalidPayload"

func (e *Error) Error() string {
	if e.RC == "" {
		return fmt.Sprintf("Network API: HTTP %d", e.Status)
	}
	return fmt.Sprintf("Network API: HTTP %d, rc=%q", e.Status, e.RC)
}

type envelope struct {
	Meta struct{ RC, Msg string }
	Data json.RawMessage
}

func (e envelope) refusal(status int) error {
	// Some v1 envelopes carry the diagnostic code in msg with rc="error".
	for _, code := range []string{e.Meta.RC, e.Meta.Msg} {
		switch code {
		case InvalidPayload, "api.err.Invalid", "api.err.NotFound", "api.err.LoginRequired", "api.err.Csrf", "api.err.NoPermission", "api.err.NoFirmware":
			return &Error{status, code}
		}
	}
	return &Error{Status: status}
}

func (c *Client) send(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, method, c.cfg.URL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.cfg.APIKey != "" {
		r.Header.Set("X-API-KEY", c.cfg.APIKey)
	} else if c.csrf != "" {
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if c.cfg.APIKey == "" {
		for _, header := range []string{"x-updated-csrf-token", "x-csrf-token"} {
			if token := resp.Header.Get(header); token != "" {
				c.csrf = token
				break
			}
		}
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env envelope
		_ = json.Unmarshal(b, &env)
		return nil, env.refusal(resp.StatusCode)
	}
	b = bytes.TrimSpace(b)
	if len(b) != 0 && strings.HasPrefix(path, prefix+"/api/") {
		var env envelope
		if err := json.Unmarshal(b, &env); err != nil {
			return nil, err
		}
		if env.Meta.RC != "ok" {
			return nil, env.refusal(resp.StatusCode)
		}
		return env.Data, nil
	}
	return b, nil
}

func (c *Client) request(ctx context.Context, method, path string, obj Object) ([]byte, error) {
	var body []byte
	var err error
	if obj != nil {
		body, err = json.Marshal(obj)
		if err != nil {
			return nil, err
		}
	}
	if c.cfg.APIKey != "" {
		return c.send(ctx, method, path, body)
	}
	// A session's CSRF token can rotate on any response.
	select {
	case c.session <- struct{}{}:
		defer func() { <-c.session }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for attempt := 0; ; attempt++ {
		if !c.loggedIn {
			login, _ := json.Marshal(map[string]string{"username": c.cfg.Username, "password": c.cfg.Password})
			c.csrf = ""
			if _, err := c.send(ctx, http.MethodPost, "/api/auth/login", login); err != nil {
				return nil, fmt.Errorf("login: %w", err)
			}
			c.loggedIn = true
		}
		data, err := c.send(ctx, method, path, body)
		var e *Error
		if !errors.As(err, &e) || e.Status != 401 {
			return data, err
		}
		c.loggedIn = false
		if attempt == 1 {
			return nil, err
		}
	}
}
