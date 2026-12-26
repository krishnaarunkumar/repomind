package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"repomind/internal/analyzer/helper"
)

// Bubblewrap isolates each session with Linux namespaces. It suits running
// RepoMind directly on a Linux machine; containers usually forbid it.
type Bubblewrap struct {
	// Executable is the repomind binary to run inside. Empty means this one.
	Executable string
}

func (Bubblewrap) Name() string { return "bubblewrap" }

func (b Bubblewrap) Open(ctx context.Context) (Session, error) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, errors.New("bwrap is not installed")
	}
	exe := b.Executable
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	args := []string{
		"--unshare-all", "--die-with-parent", "--new-session", "--clearenv", "--cap-drop", "ALL",
		"--setenv", "PATH", "/usr/bin:/bin", "--setenv", "LANG", "C.UTF-8",
		"--ro-bind", "/usr", "/usr",
	}
	for _, dir := range []string{"/bin", "/sbin", "/lib", "/lib64"} {
		if target, err := os.Readlink(dir); err == nil {
			args = append(args, "--symlink", target, dir)
		} else if _, err := os.Stat(dir); err == nil {
			args = append(args, "--ro-bind", dir, dir)
		}
	}
	if python := os.Getenv("REPOMIND_PYTHON"); python != "" {
		args = append(args, "--setenv", "REPOMIND_PYTHON", python)
	}
	if dir, err := filepath.Abs(helper.Dir()); err == nil {
		if _, err := os.Stat(dir); err == nil {
			args = append(args, "--ro-bind", dir, "/app/analyzers")
		}
	}
	args = append(args,
		"--proc", "/proc", "--dev", "/dev", "--dir", "/tmp",
		"--ro-bind", exe, "/app/repomind", "--remount-ro", "/", "--chdir", "/",
		"/app/repomind", "analyze",
	)
	return startProcess(exec.Command(bwrap, args...))
}

// startProcess runs cmd as a session over its standard streams.
func startProcess(cmd *exec.Cmd) (Session, error) {
	cmd.Env = []string{}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &tail{}
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start analyzer: %w", err)
	}
	var once sync.Once
	stop := func() error {
		once.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return nil
	}
	return &pipeSession{rw: &processStream{stdout, stdin, stderr}, stop: stop}, nil
}

type processStream struct {
	io.Reader
	io.Writer
	stderr *tail
}

func (p *processStream) Read(b []byte) (int, error) {
	n, err := p.Reader.Read(b)
	if err != nil && n == 0 {
		if text := p.stderr.String(); text != "" {
			return n, fmt.Errorf("%w: %s", err, text)
		}
	}
	return n, err
}

// tail keeps the start of a process's error output for diagnostics.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := 500 - len(t.buf); room > 0 {
		t.buf = append(t.buf, b[:min(room, len(b))]...)
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
