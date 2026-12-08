// Package manifest refreshes the pinned Network release manifest.
package manifest

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const endpoint = "https://fw-update.ubnt.com/api/firmware?filter=eq~~product~~unifi-native&limit=500"

type release struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

var packageVersion = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)(?:-[0-9-]+)?$`)

func manifest(r io.Reader) ([]release, error) {
	var page struct {
		Links    struct{ Next json.RawMessage } `json:"_links"`
		Embedded struct {
			Firmware []struct {
				Version, Channel string
				Hash             string                               `json:"sha256_checksum"`
				Links            struct{ Data struct{ Href string } } `json:"_links"`
			}
		} `json:"_embedded"`
	}
	if err := json.NewDecoder(r).Decode(&page); err != nil {
		return nil, err
	}
	if len(page.Links.Next) > 0 {
		return nil, fmt.Errorf("firmware page incomplete: next page advertised")
	}
	versions := map[string]release{}
	for _, p := range page.Embedded.Firmware {
		if p.Channel != "release" {
			continue
		}
		m := packageVersion.FindStringSubmatch(p.Version)
		if m == nil {
			return nil, fmt.Errorf("invalid package version %q", p.Version)
		}
		v := m[1]
		major, _, _ := strings.Cut(v, ".")
		n, err := strconv.Atoi(major)
		if err != nil {
			return nil, err
		}
		if n < 9 {
			continue
		}
		u := p.Links.Data.Href
		hash, err := hex.DecodeString(p.Hash)
		if err != nil || len(hash) != 32 || !strings.HasPrefix(u, "https://") {
			return nil, fmt.Errorf("invalid URL or checksum for %s", v)
		}
		if old, ok := versions[v]; !ok || u < old.URL {
			versions[v] = release{v, u, p.Hash}
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("no supported releases")
	}
	return slices.SortedFunc(maps.Values(versions), func(a, b release) int {
		av, bv := strings.Split(a.Version, "."), strings.Split(b.Version, ".")
		for i := range av {
			if d := cmp.Compare(len(av[i]), len(bv[i])); d != 0 {
				return d
			}
			if d := strings.Compare(av[i], bv[i]); d != 0 {
				return d
			}
		}
		return 0
	}), nil
}

func Update(ctx context.Context, path string) error {
	client := http.Client{Timeout: time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch firmware: %s", resp.Status)
	}
	v, err := manifest(resp.Body)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0644)
}
