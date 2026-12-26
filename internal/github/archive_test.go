package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type entry struct {
	kind       byte
	name, body string
}

func pack(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	w := tar.NewWriter(zip)
	for _, e := range entries {
		h := &tar.Header{Typeflag: e.kind, Name: e.name, Mode: 0o777}
		if e.kind == tar.TypeReg {
			h.Size = int64(len(e.body))
		} else {
			h.Linkname = e.body
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.kind == tar.TypeReg {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.Close()
	zip.Close()
	return out.Bytes()
}

var roomy = Limits{Archive: 1 << 20, Unpacked: 1 << 20, Entries: 100, File: 10}

func everything(string) bool { return true }

func TestUnpackStaysInside(t *testing.T) {
	parent := t.TempDir()
	dir, outside := filepath.Join(parent, "in"), filepath.Join(parent, "out")
	for _, d := range []string{dir, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	archive := pack(t,
		entry{tar.TypeReg, "top/a/ok.go", "package a"},
		entry{tar.TypeReg, "top/big.go", strings.Repeat("x", 50)},
		entry{tar.TypeReg, "top/../../out/up.go", "x"},
		entry{tar.TypeReg, "/top/../out/absolute.go", "x"},
		entry{tar.TypeReg, "top//etc/absolute.go", "x"},
		entry{tar.TypeSymlink, "top/link", outside},
		entry{tar.TypeReg, "top/link/through.go", "x"},
		entry{tar.TypeLink, "top/hard.go", "/etc/passwd"},
		entry{tar.TypeFifo, "top/pipe.go", ""},
		entry{tar.TypeReg, "top/skip.txt", "x"},
	)
	keep := func(name string) bool { return strings.HasSuffix(name, ".go") }
	if err := unpack(context.Background(), bytes.NewReader(archive), dir, keep, roomy); err != nil {
		t.Fatal(err)
	}
	var got []string
	_ = filepath.WalkDir(parent, func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(parent, p)
			info, _ := d.Info()
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %v", rel, info.Mode())
			}
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	// The link was never created, so the last file is an ordinary one.
	if want := []string{"in/a/ok.go", "in/big.go", "in/link/through.go"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if info, _ := os.Stat(filepath.Join(dir, "big.go")); info.Size() != roomy.File+1 {
		t.Errorf("a large file was written with %d bytes", info.Size())
	}
}

func TestUnpackLimits(t *testing.T) {
	bomb := pack(t, entry{tar.TypeReg, "top/a.go", strings.Repeat("\x00", 2<<20)})
	many := pack(t, slices.Repeat([]entry{{tar.TypeReg, "top/a.go", ""}}, 101)...)
	small := roomy
	small.Archive = 100
	for name, c := range map[string]struct {
		archive []byte
		limits  Limits
	}{"unpacked size": {bomb, roomy}, "entries": {many, roomy}, "archive size": {bomb, small}} {
		if err := unpack(context.Background(), bytes.NewReader(c.archive), t.TempDir(), everything, c.limits); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	whole := pack(t, entry{tar.TypeReg, "top/a.go", "package a"})
	if err := unpack(context.Background(), bytes.NewReader(whole[:len(whole)/2]), t.TempDir(), everything, roomy); err == nil || errors.Is(err, ErrTooLarge) {
		t.Errorf("a cut-off archive: %v", err)
	}
}

func TestValidSignature(t *testing.T) {
	// The example from GitHub's documentation.
	const good = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	body := []byte("Hello, World!")
	if !ValidSignature("It's a Secret to Everybody", body, good) {
		t.Error("the documented example was refused")
	}
	if ValidSignature("It's a Secret to Everybody", []byte("Hello, World?"), good) || ValidSignature("other", body, good) ||
		ValidSignature("", body, good) || ValidSignature("x", body, "") {
		t.Error("a wrong signature was accepted")
	}
}
