package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"strings"
	"time"

	"github.com/uubk/gnxi-kit/v2/access"
	"github.com/uubk/gnxi-kit/v2/store"
	"github.com/uubk/gnxi-kit/v2/tree"
	"github.com/uubk/unifi-gnmi/models"
	"github.com/uubk/unifi-gnmi/unifiapi"
)

const (
	// GatewayFile is the gateway's configuration in the settings.
	GatewayFile = "gateway.json"
	// ControllerName is the target name of the one controller.
	ControllerName = "controller"
	// Redacted is the value a stored credential has in reads and Sets that keep it.
	Redacted = "redacted"
	// APIKeyKey and PasswordKey hold the controller's credentials in the secrets.
	APIKeyKey   = "api-key.controller"
	PasswordKey = "password.controller" //nolint:gosec // a key, no password
)

const (
	defaultReread        = time.Minute
	defaultStatePoll     = 30 * time.Second
	defaultDiscoveryPoll = 30 * time.Second
)

type controllerDocument struct {
	URL        string  `json:"url,omitempty"`
	Username   string  `json:"username,omitempty"`
	CertSHA256 string  `json:"cert-sha256,omitempty"`
	CA         string  `json:"ca,omitempty"`
	APIKey     *string `json:"api-key,omitempty"`
	Password   *string `json:"password,omitempty"`
}

type memberDocument struct {
	Reread      *string `json:"reread,omitempty"`
	StatePoll   *string `json:"state-poll,omitempty"`
	Provision   *string `json:"provision-timeout,omitempty"`
	AllowUplink *bool   `json:"allow-uplink-edits,omitempty"`
}

type targetDocument struct {
	Name string `json:"name"`
	memberDocument
}

type document struct {
	Controller    *controllerDocument `json:"controller,omitempty"`
	DiscoveryPoll *string             `json:"discovery-poll,omitempty"`
	Defaults      *memberDocument     `json:"defaults,omitempty"`
	Targets       []targetDocument    `json:"target,omitempty"`
}

type controllerSecrets struct{ key, password string }

type resolvedController struct {
	URL, Username, Secret, CertSHA256, CA string
}

func (c resolvedController) apiConfig() unifiapi.Config {
	cfg := unifiapi.Config{URL: c.URL, Username: c.Username, CertSHA256: c.CertSHA256, CA: []byte(c.CA)}
	if c.Username == "" {
		cfg.APIKey = c.Secret
	} else {
		cfg.Password = c.Secret
	}
	return cfg
}

type targetOptions struct {
	Reread, StatePoll, ProvisionTimeout time.Duration
	AllowUplink                         bool
}

type resolvedSettings struct {
	Controller    resolvedController
	DiscoveryPoll time.Duration
	Defaults      targetOptions
	Overrides     map[string]targetOptions
}

func (s resolvedSettings) target(name string) targetOptions {
	if own, ok := s.Overrides[name]; ok {
		return own
	}
	return s.Defaults
}

func (s resolvedSettings) equal(other resolvedSettings) bool {
	return s.Controller == other.Controller && s.DiscoveryPoll == other.DiscoveryPoll && s.Defaults == other.Defaults && maps.Equal(s.Overrides, other.Overrides)
}

type gatewaySettings struct {
	doc      document
	secrets  controllerSecrets
	resolved resolvedSettings
}

func settingsErr(err error) error {
	return fmt.Errorf("%s of -%s: %w", GatewayFile, access.FlagSettings, err)
}

// noModulePrefixes restricts the file to the module's own RFC 7951 JSON.
func noModulePrefixes(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("text follows the JSON object")
	}
	var visit func(any) error
	visit = func(v any) error {
		switch v := v.(type) {
		case map[string]any:
			for name, child := range v {
				if strings.Contains(name, ":") {
					return fmt.Errorf("member %q has a module prefix", name)
				}
				if err := visit(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range v {
				if err := visit(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return visit(value)
}

func documentFromTree(n *tree.Node) (document, error) {
	var doc document
	if err := json.Unmarshal(tree.JSON(n, false), &doc); err != nil {
		return doc, fmt.Errorf("%s: %w", models.Gateway.Module, err)
	}
	return doc, nil
}

func parseGateway(raw []byte, file bool) (document, error) {
	if file {
		if err := noModulePrefixes(raw); err != nil {
			return document{}, err
		}
	}
	n, err := tree.Build(models.Gateway.Root, raw)
	if err != nil {
		return document{}, err
	}
	doc, err := documentFromTree(n)
	if err != nil {
		return document{}, err
	}
	if file && doc.Controller != nil && (doc.Controller.APIKey != nil || doc.Controller.Password != nil) {
		return document{}, errors.New("controller credentials belong in -secrets as api-key.controller or password.controller, not gateway.json")
	}
	return doc, nil
}

func gatewayTree(doc document) (*tree.Node, error) {
	raw, err := json.Marshal(map[string]any{"gateway": doc})
	if err != nil {
		return nil, err
	}
	return tree.Build(models.Gateway.Root, raw)
}

func redacted(text string) *string { return &text }

// served returns doc with only the active credential, redacted where held.
func (doc document) served(secrets controllerSecrets) document {
	if doc.Controller == nil {
		return doc
	}
	out := doc
	controller := *doc.Controller
	out.Controller = &controller
	controller.APIKey, controller.Password = nil, nil
	if controller.Username == "" && secrets.key != "" {
		controller.APIKey = redacted(Redacted)
	}
	if controller.Username != "" && secrets.password != "" {
		controller.Password = redacted(Redacted)
	}
	return out
}

func (doc document) fileJSON() ([]byte, error) {
	n, err := gatewayTree(doc.served(controllerSecrets{}))
	if err != nil {
		return nil, err
	}
	return tree.RootJSON(n, false), nil
}

func duration(name, text string, positive bool) (time.Duration, error) {
	d, err := time.ParseDuration(text)
	if err != nil || positive && d <= 0 || !positive && d < 0 {
		constraint := "nonnegative"
		if positive {
			constraint = "positive"
		}
		return 0, fmt.Errorf("%s takes a %s duration, not %q", name, constraint, text)
	}
	return d, nil
}

func applyMembers(opts *targetOptions, m *memberDocument) error {
	if m == nil {
		return nil
	}
	var err error
	if m.Reread != nil {
		if opts.Reread, err = duration("reread", *m.Reread, true); err != nil {
			return err
		}
	}
	if m.StatePoll != nil {
		if opts.StatePoll, err = duration("state-poll", *m.StatePoll, true); err != nil {
			return err
		}
	}
	if m.Provision != nil {
		if opts.ProvisionTimeout, err = duration("provision-timeout", *m.Provision, false); err != nil {
			return err
		}
	}
	if m.AllowUplink != nil {
		opts.AllowUplink = *m.AllowUplink
	}
	return nil
}

func resolveGateway(doc document, secrets controllerSecrets) (resolvedSettings, error) {
	out := resolvedSettings{
		DiscoveryPoll: defaultDiscoveryPoll,
		Defaults:      targetOptions{Reread: defaultReread, StatePoll: defaultStatePoll},
		Overrides:     map[string]targetOptions{},
	}
	if doc.DiscoveryPoll != nil {
		d, err := duration("discovery-poll", *doc.DiscoveryPoll, true)
		if err != nil {
			return out, err
		}
		out.DiscoveryPoll = d
	}
	if err := applyMembers(&out.Defaults, doc.Defaults); err != nil {
		return out, fmt.Errorf("defaults: %w", err)
	}
	for _, entry := range doc.Targets {
		mac, err := net.ParseMAC(entry.Name)
		if err != nil || len(mac) != 6 {
			return out, fmt.Errorf("target %q is not a six-byte MAC address", entry.Name)
		}
		name := mac.String()
		if _, duplicate := out.Overrides[name]; duplicate {
			return out, fmt.Errorf("target %q is named twice", name)
		}
		opts := out.Defaults
		if err := applyMembers(&opts, &entry.memberDocument); err != nil {
			return out, fmt.Errorf("target %s: %w", name, err)
		}
		out.Overrides[name] = opts
	}
	controller := doc.Controller
	if controller == nil || secrets == (controllerSecrets{}) {
		return out, nil
	}
	out.Controller = resolvedController{URL: controller.URL, Username: controller.Username, CertSHA256: controller.CertSHA256, CA: controller.CA}
	out.Controller.Secret = secrets.key
	if controller.Username != "" {
		out.Controller.Secret = secrets.password
	}
	api, err := unifiapi.New(out.Controller.apiConfig())
	if err != nil {
		return out, fmt.Errorf("controller: %w", err)
	}
	api.Close()
	return out, nil
}

func loadSettings(ctx context.Context, places access.Places) (gatewaySettings, error) {
	var out gatewaySettings
	var doc document
	raw, err := places.Settings.Load(ctx, GatewayFile)
	switch {
	case err == nil:
		doc, err = parseGateway(raw, true)
		if err != nil {
			return out, settingsErr(err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return out, settingsErr(err)
	}
	var secrets controllerSecrets
	if doc.Controller != nil {
		if doc.Controller.Username == "" {
			secrets.key, err = store.Secret(ctx, places.Secrets, APIKeyKey)
		} else {
			secrets.password, err = store.Secret(ctx, places.Secrets, PasswordKey)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return out, fmt.Errorf("-%s: %w", access.FlagSecrets, err)
		}
	}
	resolved, err := resolveGateway(doc, secrets)
	if err != nil {
		return out, settingsErr(err)
	}
	return gatewaySettings{doc: doc.served(secrets), secrets: secrets, resolved: resolved}, nil
}

func mergeSettings(was gatewaySettings, wanted *tree.Node) (gatewaySettings, error) {
	var out gatewaySettings
	doc, err := documentFromTree(wanted)
	if err != nil {
		return out, err
	}
	secrets := controllerSecrets{}
	if c := doc.Controller; c != nil {
		var value *string
		var previous string
		if c.Username == "" {
			if c.Password != nil {
				return out, errors.New("password needs controller username")
			}
			value, previous = c.APIKey, was.secrets.key
		} else {
			if c.APIKey != nil {
				return out, errors.New("api-key and controller username are alternatives")
			}
			value, previous = c.Password, was.secrets.password
		}
		if value == nil || *value == "" {
			return out, errors.New("provide either an API key or username and password")
		}
		credential := *value
		if credential == Redacted {
			old := was.resolved.Controller
			if previous == "" || old.URL != c.URL || old.CertSHA256 != c.CertSHA256 || old.CA != c.CA {
				return out, errors.New("provide an explicit credential for the controller URL and TLS trust settings")
			}
			credential = previous
		}
		if c.Username == "" {
			secrets.key = credential
		} else {
			secrets.password = credential
		}
	}
	resolved, err := resolveGateway(doc, secrets)
	if err != nil {
		return out, err
	}
	return gatewaySettings{doc: doc.served(secrets), secrets: secrets, resolved: resolved}, nil
}
