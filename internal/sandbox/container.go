package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Container uses analyzer processes in a separate container that has no
// network. The two containers share only a volume holding a Unix socket.
type Container struct {
	Socket string
}

func (Container) Name() string { return "container" }

func (c Container) Open(ctx context.Context) (Session, error) {
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, fmt.Errorf("connect to the analyzer container: %w", err)
	}
	return &pipeSession{rw: conn, stop: conn.Close}, nil
}

const maxSessions = 16

// ListenAndServe runs in the analyzer container. Each connection gets its own
// process, which is killed when the connection closes.
func ListenAndServe(ctx context.Context, socket string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o750); err != nil {
		return err
	}
	// A socket left by a previous container would block the new one.
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	stopListening := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopListening()
	slots := make(chan struct{}, maxSessions)
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		conn, err := listener.Accept()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			serveConnection(ctx, exe, conn)
		}()
	}
}

func serveConnection(ctx context.Context, exe string, conn net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	cmd := exec.CommandContext(ctx, exe, "analyze")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "REPOMIND_PYTHON=" + os.Getenv("REPOMIND_PYTHON"),
		"REPOMIND_ANALYZERS_DIR=" + os.Getenv("REPOMIND_ANALYZERS_DIR")}
	cmd.Dir = "/"
	cmd.Stdout = conn
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(stdin, conn)
		cancel() // The worker closed the session.
	}()
	_ = cmd.Wait()
}
