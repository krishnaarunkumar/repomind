package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"repomind/internal/analyzer"
)

// Serve is the analyzer process. It answers requests until the stream ends.
func Serve(ctx context.Context, registry *analyzer.Registry, r io.Reader, w io.Writer) error {
	if err := limitSelf(); err != nil {
		return fmt.Errorf("apply resource limits: %w", err)
	}
	var headers map[string]string
	key := ""
	for {
		var req request
		if err := readFrame(r, &req); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		var res response
		switch {
		case req.Probe:
			res.Probe = probe()
		case req.File != nil && req.File.HeadersKey != "" && req.File.Headers == nil && req.File.HeadersKey != key:
			res.Error = "the surrounding files were not sent"
		case req.File != nil:
			if req.File.Headers == nil && req.File.HeadersKey != "" {
				req.File.Headers = headers
			}
			headers, key = req.File.Headers, req.File.HeadersKey
			result, err := registry.Analyze(ctx, *req.File)
			if err != nil {
				res.Error = err.Error()
			} else {
				res.Result = result
			}
		default:
			res.Error = "empty request"
		}
		if err := writeFrame(w, res); err != nil {
			return err
		}
	}
}

// Probe is what an analyzer process can reach, as seen from inside.
type Probe struct {
	Interfaces  []string `json:"interfaces"`   // Network interfaces other than loopback.
	NetworkOpen bool     `json:"network_open"` // A route to other hosts exists.
	Writable    []string `json:"writable"`     // System directories that accept writes.
	Secrets     []string `json:"secrets"`      // Environment variables that look like configuration.
	HomeFiles   int      `json:"home_files"`   // Entries visible under /home and /root.
}

func (p Probe) violation() error {
	switch {
	case p.NetworkOpen || len(p.Interfaces) > 0:
		return fmt.Errorf("network is reachable (interfaces: %s)", strings.Join(p.Interfaces, ", "))
	case len(p.Writable) > 0:
		return fmt.Errorf("file system is writable at %s", strings.Join(p.Writable, ", "))
	case len(p.Secrets) > 0:
		return fmt.Errorf("environment exposes %s", strings.Join(p.Secrets, ", "))
	case p.HomeFiles > 0:
		return errors.New("home directories are visible")
	}
	return nil
}

func probe() *Probe {
	p := &Probe{Interfaces: []string{}, Writable: []string{}, Secrets: []string{}}
	interfaces, err := net.Interfaces()
	if err != nil {
		p.Interfaces = append(p.Interfaces, "unknown: "+err.Error())
	}
	for _, i := range interfaces {
		// Kernels create inactive tunnel devices in every namespace.
		if i.Flags&net.FlagLoopback == 0 && i.Flags&net.FlagUp != 0 {
			p.Interfaces = append(p.Interfaces, i.Name)
		}
	}
	// A documentation address that is never routed. Isolation makes this fail
	// at once; a timeout means the packet left.
	conn, err := net.DialTimeout("tcp", "192.0.2.1:9", 300*time.Millisecond)
	if err == nil {
		_ = conn.Close()
	}
	var netErr net.Error
	p.NetworkOpen = err == nil || (errors.As(err, &netErr) && netErr.Timeout())
	for _, dir := range []string{"/", "/etc", "/usr", "/usr/bin", "/app"} {
		name := filepath.Join(dir, ".repomind-probe")
		if f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			_ = f.Close()
			_ = os.Remove(name)
			p.Writable = append(p.Writable, dir)
		}
	}
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		for _, hint := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "DATABASE"} {
			if strings.Contains(upper, hint) {
				p.Secrets = append(p.Secrets, key)
				break
			}
		}
	}
	for _, dir := range []string{"/home", "/root"} {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if dir == "/home" || !strings.HasPrefix(e.Name(), ".") {
					p.HomeFiles++
				}
			}
		}
	}
	return p
}
