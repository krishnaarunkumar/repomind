// Package sandbox runs language analyzers in an isolated process.
//
// Source from a repository is untrusted, and a malicious file could exploit a
// bug in a parser. Analysis therefore happens in a child process that receives
// file contents over a pipe and has no network, no credentials and no access
// to the host's files. There is deliberately no option to run without one.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"repomind/internal/domain"
)

// ErrSession means the analyzer process died, hung or broke the protocol. The
// session is unusable afterwards; the file that caused it should be skipped.
var ErrSession = errors.New("analyzer process failed")

const fileTimeout = 30 * time.Second

type Sandbox interface {
	Name() string
	// Open starts an isolated analyzer process. A session handles one file at a
	// time and must not be shared between repositories.
	Open(ctx context.Context) (Session, error)
}

type Session interface {
	Analyze(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error)
	Close() error
}

// Verify starts a sandbox and checks from the inside that it isolates. Workers
// call it before accepting jobs and refuse to start if it fails.
func Verify(ctx context.Context, s Sandbox) error {
	session, err := s.Open(ctx)
	if err != nil {
		return fmt.Errorf("%s sandbox is unavailable: %w", s.Name(), err)
	}
	defer session.Close()
	p, ok := session.(*pipeSession)
	if !ok {
		return fmt.Errorf("%s sandbox cannot be verified", s.Name())
	}
	res, err := p.roundTrip(ctx, request{Probe: true})
	if err != nil {
		return fmt.Errorf("%s sandbox is unavailable: %w", s.Name(), err)
	}
	if res.Probe == nil {
		return fmt.Errorf("%s sandbox did not report its isolation", s.Name())
	}
	if err := res.Probe.violation(); err != nil {
		return fmt.Errorf("%s sandbox does not isolate: %w", s.Name(), err)
	}
	return nil
}

// pipeSession speaks the protocol over any byte stream. stop must end the
// remote process and unblock pending reads and writes.
type pipeSession struct {
	rw     io.ReadWriter
	stop   func() error
	broken bool
	sent   string // The key of the surrounding files that the process has.
}

func (p *pipeSession) Analyze(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	// Files of one package share their surroundings, which are sent once.
	short := input
	if input.HeadersKey != "" && input.HeadersKey == p.sent {
		short.Headers = nil
	}
	p.sent = input.HeadersKey
	res, err := p.roundTrip(ctx, request{File: &short})
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	if res.Result == nil {
		p.broken = true
		return nil, fmt.Errorf("%w: empty response", ErrSession)
	}
	if err := validate(res.Result, input); err != nil {
		p.broken = true
		return nil, fmt.Errorf("%w: %v", ErrSession, err)
	}
	return res.Result, nil
}

func (p *pipeSession) roundTrip(ctx context.Context, req request) (response, error) {
	if p.broken {
		return response{}, ErrSession
	}
	ctx, cancel := context.WithTimeout(ctx, fileTimeout)
	defer cancel()
	type outcome struct {
		res response
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		var o outcome
		if o.err = writeFrame(p.rw, req); o.err == nil {
			o.err = readFrame(p.rw, &o.res)
		}
		done <- o
	}()
	select {
	case o := <-done:
		if o.err != nil {
			p.broken = true
			return response{}, fmt.Errorf("%w: %v", ErrSession, o.err)
		}
		return o.res, nil
	case <-ctx.Done():
		p.broken = true
		_ = p.stop()
		<-done
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return response{}, fmt.Errorf("%w: no answer within %s", ErrSession, fileTimeout)
		}
		return response{}, ctx.Err()
	}
}

func (p *pipeSession) Close() error {
	p.broken = true
	return p.stop()
}
