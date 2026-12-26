package sandbox

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"

	"repomind/internal/domain"
)

const (
	maxFrame   = 64 << 20
	maxRecords = 500_000
)

type request struct {
	Probe bool              `json:"probe,omitempty"`
	File  *domain.FileInput `json:"file,omitempty"`
}

type response struct {
	Probe  *Probe              `json:"probe,omitempty"`
	Result *domain.ParseResult `json:"result,omitempty"`
	Error  string              `json:"error,omitempty"`
}

func writeFrame(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(body) > maxFrame {
		return fmt.Errorf("message of %d bytes is too large", len(body))
	}
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, len(body)+4), uint32(len(body)))
	_, err = w.Write(append(frame, body...))
	return err
}

func readFrame(r io.Reader, v any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size > maxFrame {
		return fmt.Errorf("message of %d bytes is too large", size)
	}
	// Read through a limit rather than trusting the announced size up front.
	body, err := io.ReadAll(io.LimitReader(r, int64(size)))
	if err != nil {
		return err
	}
	if len(body) != int(size) {
		return io.ErrUnexpectedEOF
	}
	return json.Unmarshal(body, v)
}

// validate rejects output that a correct analyzer cannot produce. The process
// that sent it may have been taken over by the file it was parsing.
func validate(res *domain.ParseResult, input domain.FileInput) error {
	if n := len(res.Symbols) + len(res.Imports) + len(res.Calls) + len(res.Exports) + len(res.Values); n > maxRecords {
		return fmt.Errorf("%d records from one file", n)
	}
	lines := 1
	for _, b := range input.Content {
		// Python also ends lines at a carriage return and a form feed.
		if b == '\n' || b == '\r' || b == '\f' {
			lines++
		}
	}
	valid := func(line int) bool { return line >= 0 && line <= lines }
	names := make(map[string]bool, len(res.Symbols))
	for _, s := range res.Symbols {
		if !s.Kind.Valid() || s.Name == "" || s.QualifiedName == "" || s.StartLine < 1 || s.EndLine < s.StartLine || !valid(s.EndLine) {
			return fmt.Errorf("invalid symbol %q", s.QualifiedName)
		}
		names[s.QualifiedName] = true
	}
	for _, i := range res.Imports {
		if !valid(i.Line) {
			return fmt.Errorf("invalid import %q", i.RawPath)
		}
	}
	for _, c := range res.Calls {
		if !valid(c.Line) || c.Col < 0 || c.Callee == "" || (c.EnclosingQN != "" && !names[c.EnclosingQN]) {
			return fmt.Errorf("invalid call %q", c.Callee)
		}
	}
	return nil
}
