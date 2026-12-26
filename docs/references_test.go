// Package docs checks that the documentation points at code that exists.
package docs

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var link = regexp.MustCompile("\\[(`?)([^\\]`]+)`?\\]\\(([^)\\s]+)\\)")

func TestLinksPointAtExistingCode(t *testing.T) {
	pages := []string{filepath.Join("..", "README.md")}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && filepath.Ext(path) == ".md" {
			pages = append(pages, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	names := 0
	for _, page := range pages {
		text, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllStringSubmatch(string(text), -1) {
			quoted, label, target := m[1] != "", m[2], strings.SplitN(m[3], "#", 2)[0]
			if target == "" || strings.Contains(target, "://") {
				continue
			}
			file := filepath.Join(filepath.Dir(page), filepath.FromSlash(target))
			info, err := os.Stat(file)
			if err != nil {
				t.Errorf("%s: %s does not exist", page, target)
				continue
			}
			// A quoted label on a source file names something declared there.
			if !quoted || info.IsDir() || filepath.Ext(file) == ".md" || label == filepath.Base(file) {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			names++
			if !declares(string(source), label) {
				t.Errorf("%s: %s does not declare %s", page, target, label)
			}
		}
	}
	if names == 0 {
		t.Error("no code references were found, so nothing was checked")
	}
}

func declares(source, name string) bool {
	name = regexp.QuoteMeta(name)
	return regexp.MustCompile(`(?m)^\s*(export )?((func|type|def|class|const|var|function|CREATE FUNCTION|CREATE TABLE)( \([^)]*\))? ` + name +
		`\b|` + name + `\s+=|` + name + `\s+[\w.\[\]*]+\s+=)`).MatchString(source)
}
