// Package specs reads Network field definitions without running the application.
package specs

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ulikunitz/xz"
)

var anchors = map[string][]string{"Device": {"port_overrides"}, "PortConf": {"op_mode", "forward"}, "WlanConf": {"x_passphrase", "hide_ssid"}, "NetworkConf": {"purpose", "vlan"}, "Setting": {"mgmt", "country"}, "RadiusProfile": {"auth_servers", "acct_servers"}}

type documents map[string]json.RawMessage

// Extract writes one JSON file per object to dir after identifying all objects.
func Extract(pkg, dir string) error {
	f, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	docs := documents{}
	if err := docs.deb(f); err != nil {
		return fmt.Errorf("extract %s: %w", pkg, err)
	}
	for _, name := range slices.Sorted(maps.Keys(anchors)) {
		if docs[name] == nil {
			return fmt.Errorf("%s: no matching document", name)
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for name, b := range docs {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0644); err != nil {
			return err
		}
	}
	return nil
}

func (d documents) deb(r io.Reader) error {
	var h [60]byte
	if _, err := io.ReadFull(r, h[:8]); err != nil {
		return err
	}
	if string(h[:8]) != "!<arch>\n" {
		return errors.New("not an ar archive")
	}
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return fmt.Errorf("reading ar header: %w", err)
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(h[48:58])), 10, 64)
		if err != nil || n < 0 || string(h[58:]) != "`\n" {
			return errors.New("invalid ar header")
		}
		if strings.TrimSuffix(strings.TrimSpace(string(h[:16])), "/") == "data.tar.xz" {
			x, err := xz.NewReader(bufio.NewReader(io.LimitReader(r, n)))
			if err != nil {
				return err
			}
			if err := d.tar(tar.NewReader(x)); err != nil {
				return err
			}
			_, err = io.Copy(io.Discard, x)
			return err
		}
		if _, err := io.CopyN(io.Discard, r, n+n%2); err != nil {
			return err
		}
	}
}

func (d documents) tar(tr *tar.Reader) error {
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(h.Name)
		switch {
		case name == "usr/lib/unifi/lib/unifi":
			err = d.native(tr)
		case strings.HasSuffix(name, ".jar"):
			var b []byte
			b, err = io.ReadAll(tr)
			if err == nil {
				err = d.jar(b)
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
}

func (d documents) jar(b []byte) error {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		name := strings.TrimSuffix(path.Base(f.Name), ".json")
		if f.Name != "api/fields/"+name+".json" || anchors[name] == nil {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		if !matches(fields, anchors[name]) {
			return fmt.Errorf("%s: missing anchor keys", f.Name)
		}
		if err := d.put(name, raw); err != nil {
			return err
		}
	}
	return nil
}

func matches(fields map[string]json.RawMessage, keys []string) bool {
	for _, k := range keys {
		if _, ok := fields[k]; !ok {
			return false
		}
	}
	return true
}
func (d documents) put(name string, raw []byte) error {
	// Network 10.1 and 10.2 packages ship the native binary and a jar
	// holding the same documents, the jar's with a trailing newline; only
	// copies that differ beyond whitespace are ambiguous.
	if d[name] != nil && !sameJSON(d[name], raw) {
		return fmt.Errorf("%s: multiple matching documents", name)
	}
	d[name] = bytes.Clone(raw)
	return nil
}

func sameJSON(a, b []byte) bool {
	var ca, cb bytes.Buffer
	return json.Compact(&ca, a) == nil && json.Compact(&cb, b) == nil && bytes.Equal(ca.Bytes(), cb.Bytes())
}

// NUL cannot occur in a JSON text. Scan one run at a time, not the entire image.
func (d documents) native(r io.Reader) error {
	br := bufio.NewReaderSize(r, 256<<10)
	for {
		span, err := br.ReadSlice(0)
		if err == bufio.ErrBufferFull {
			head := bytes.Clone(span)
			var tail []byte
			tail, err = br.ReadBytes(0)
			span = append(head, tail...)
		}
		if len(span) > 2 {
			if e := d.scan(span); e != nil {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (d documents) scan(span []byte) error {
	for {
		start := bytes.IndexByte(span, '{')
		if start < 0 {
			return nil
		}
		span = span[start:]
		raw := span
		span = span[1:]
		rest := bytes.TrimLeft(span, " \r\n\t")
		if len(rest) == 0 || rest[0] != '"' {
			continue
		}
		var fields map[string]json.RawMessage
		dec := json.NewDecoder(bytes.NewReader(raw))
		if err := dec.Decode(&fields); err != nil {
			continue
		}
		end := dec.InputOffset()
		for name, keys := range anchors {
			if matches(fields, keys) {
				if err := d.put(name, raw[:end]); err != nil {
					return err
				}
			}
		}
		span = raw[end:]
	}
}
