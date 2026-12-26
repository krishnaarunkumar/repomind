// Package helper runs an analyzer that is written in another language. The
// program stays open between files, because starting it is slow. It reads one
// JSON request per line and answers each with one line.
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"repomind/internal/domain"
)

// maxAnswer matches the limit for one message out of the sandbox.
const maxAnswer = 64 << 20

type Process struct {
	command func() (*exec.Cmd, error)
	timeout time.Duration

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr *tail
}

// New describes a program without starting it.
func New(command func() (*exec.Cmd, error)) *Process {
	return &Process{command: command, timeout: 25 * time.Second}
}

// Dir is where the programs of the analyzers are installed.
func Dir() string {
	if dir := os.Getenv("REPOMIND_ANALYZERS_DIR"); dir != "" {
		return dir
	}
	return "/app/analyzers"
}

// Installed returns the path of a file below Dir, or an error that says what
// is missing.
func Installed(name ...string) (string, error) {
	file := filepath.Join(append([]string{Dir()}, name...)...)
	if _, err := os.Stat(file); err != nil {
		return "", fmt.Errorf("the analyzer for this language is not installed: %s is missing", file)
	}
	return file, nil
}

type answer struct {
	domain.ParseResult
	Error string `json:"error"`
}

// Parse sends one file. A program that dies or hangs is stopped, and the next
// file gets a new one.
func (p *Process) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	request, err := json.Marshal(struct {
		Path        string            `json:"path"`
		Content     string            `json:"content"`
		Language    string            `json:"language"`
		Headers     map[string]string `json:"headers,omitempty"`
		IncludeDirs []string          `json:"include_dirs,omitempty"`
	}{input.RelPath, string(input.Content), input.Language, input.Headers, input.IncludeDirs})
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil {
		if err := p.start(); err != nil {
			return nil, err
		}
	}
	stdin, stdout := p.stdin, p.stdout
	line := make(chan []byte, 1)
	failed := make(chan error, 1)
	go func() {
		if _, err := stdin.Write(append(request, '\n')); err != nil {
			failed <- err
			return
		}
		raw, err := readLine(stdout)
		if err != nil {
			failed <- err
			return
		}
		line <- raw
	}()
	timer := time.NewTimer(p.timeout)
	defer timer.Stop()
	select {
	case raw := <-line:
		var a answer
		if err := json.Unmarshal(raw, &a); err != nil {
			p.stop()
			return nil, fmt.Errorf("decode the analyzer's answer for %s: %w", input.RelPath, err)
		}
		if a.Error != "" {
			return nil, fmt.Errorf("parse %s: %s", input.RelPath, a.Error)
		}
		return &a.ParseResult, nil
	case err := <-failed:
		p.stop()
		return nil, fmt.Errorf("parse %s: the analyzer stopped: %w %s", input.RelPath, err, p.stderr)
	case <-timer.C:
		p.stop()
		return nil, fmt.Errorf("parse %s: no answer within %s", input.RelPath, p.timeout)
	case <-ctx.Done():
		p.stop()
		return nil, ctx.Err()
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		part, err := r.ReadSlice('\n')
		out = append(out, part...)
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
		if len(out) > maxAnswer {
			return nil, errors.New("the answer is too large")
		}
	}
}

func (p *Process) start() error {
	cmd, err := p.command()
	if err != nil {
		return err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	p.stderr = &tail{}
	cmd.Stderr = p.stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the analyzer: %w", err)
	}
	p.cmd, p.stdin, p.stdout = cmd, stdin, bufio.NewReaderSize(stdout, 64<<10)
	return nil
}

func (p *Process) stop() {
	cmd := p.cmd
	p.cmd = nil
	_ = cmd.Process.Kill()
	_ = p.stdin.Close()
	go func() { _ = cmd.Wait() }()
}

// tail keeps the start of the error output.
type tail struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := 500 - t.buf.Len(); room > 0 {
		t.buf.Write(b[:min(room, len(b))])
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.String()
}
