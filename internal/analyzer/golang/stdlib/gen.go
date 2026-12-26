//go:build ignore

// Command gen writes std.zip: the standard library's declarations with
// function bodies and comments removed. Run it with `go generate` after
// changing the Go version. std.zip is covered by the Go licence in LICENSE.
package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"go/ast"
	"go/build"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
)

func main() {
	ctx := build.Default
	// A fixed platform keeps the output the same wherever it is generated.
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "linux", "amd64", false
	src := filepath.Join(ctx.GOROOT, "src")
	out, err := os.Create("std.zip")
	check(err)
	zw := zip.NewWriter(out)
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})
	check(filepath.WalkDir(src, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, dir)
		check(err)
		pkg := filepath.ToSlash(rel)
		if name := d.Name(); name == "testdata" || name == "cmd" || name == "vendor" {
			return filepath.SkipDir
		}
		info, err := ctx.ImportDir(dir, 0)
		if err != nil || info.Name == "main" {
			return nil
		}
		for _, name := range info.GoFiles {
			w, err := zw.Create(path.Join(pkg, name))
			check(err)
			_, err = w.Write(declarations(filepath.Join(dir, name)))
			check(err)
		}
		return nil
	}))
	check(zw.Close())
	check(out.Close())
}

func declarations(file string) []byte {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
	check(err)
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			fn.Body = nil
		}
	}
	var buf bytes.Buffer
	check(printer.Fprint(&buf, token.NewFileSet(), f))
	return buf.Bytes()
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
