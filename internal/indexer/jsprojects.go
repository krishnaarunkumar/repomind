package indexer

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"repomind/internal/domain"
)

func isJSConfig(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	return base == "package.json" || base == "jsconfig.json" || strings.HasPrefix(base, "tsconfig") && strings.HasSuffix(base, ".json")
}

type tsConfig struct {
	Extends         any `json:"extends"`
	CompilerOptions struct {
		BaseURL *string             `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

// readJSProjects reads the configuration files that say where imports lead. A
// file that cannot be read is left out, and its aliases stay unresolved.
func readJSProjects(root string, files []string) []domain.JSProject {
	read := func(name string, out any) bool {
		f, err := os.OpenInRoot(root, filepath.FromSlash(name))
		if err != nil {
			return false
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
		return err == nil && json.Unmarshal(withoutComments(raw), out) == nil
	}
	projects := make(map[string]*domain.JSProject)
	slices.Sort(files)
	for _, name := range files {
		if !isJSConfig(name) {
			continue
		}
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		p := projects[dir]
		if p == nil {
			p = &domain.JSProject{Dir: dir, Paths: map[string][]string{}}
			projects[dir] = p
		}
		if path.Base(name) == "package.json" {
			var pkg struct {
				Name string `json:"name"`
			}
			if read(name, &pkg) {
				p.Package = pkg.Name
			}
			continue
		}
		// Settings can be inherited. The nearest file wins.
		for at, depth := name, 0; depth < 8; depth++ {
			var cfg tsConfig
			if !read(at, &cfg) {
				break
			}
			base := path.Dir(at)
			if cfg.CompilerOptions.BaseURL != nil {
				base = path.Join(base, *cfg.CompilerOptions.BaseURL)
				if !p.HasBase {
					p.HasBase, p.BaseURL = true, base
				}
			}
			for pattern, targets := range cfg.CompilerOptions.Paths {
				if _, known := p.Paths[pattern]; known {
					continue
				}
				for _, target := range targets {
					p.Paths[pattern] = append(p.Paths[pattern], path.Join(base, target))
				}
			}
			next, _ := cfg.Extends.(string)
			if !strings.HasPrefix(next, ".") {
				break
			}
			at = path.Join(path.Dir(at), next)
			if path.Ext(at) != ".json" {
				at += ".json"
			}
		}
	}
	out := make([]domain.JSProject, 0, len(projects))
	for _, p := range projects {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b domain.JSProject) int { return strings.Compare(a.Dir, b.Dir) })
	return out
}

// withoutComments turns the JSON that TypeScript accepts, with comments and
// commas at the end of a list, into plain JSON.
func withoutComments(in []byte) []byte {
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		switch {
		case in[i] == '"':
			start := i
			for i++; i < len(in) && in[i] != '"'; i++ {
				if in[i] == '\\' {
					i++
				}
			}
			out = append(out, in[start:min(i+1, len(in))]...)
		case in[i] == '/' && i+1 < len(in) && in[i+1] == '/':
			for i < len(in) && in[i] != '\n' {
				i++
			}
		case in[i] == '/' && i+1 < len(in) && in[i+1] == '*':
			for i += 2; i+1 < len(in) && (in[i] != '*' || in[i+1] != '/'); i++ {
			}
			i++
		case in[i] == '}' || in[i] == ']':
			for len(out) > 0 && strings.IndexByte(" \t\r\n", out[len(out)-1]) >= 0 {
				out = out[:len(out)-1]
			}
			if len(out) > 0 && out[len(out)-1] == ',' {
				out = out[:len(out)-1]
			}
			out = append(out, in[i])
		default:
			out = append(out, in[i])
		}
	}
	return out
}
