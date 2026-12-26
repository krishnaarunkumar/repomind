package indexer

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"repomind/internal/domain"
)

func isConfig(name string) bool {
	return isJSConfig(name) || path.Base(filepath.ToSlash(name)) == "Cargo.toml"
}

var (
	tomlPair    = regexp.MustCompile(`^\s*"?([\w.-]+)"?\s*=\s*(.*)$`)
	tomlString  = regexp.MustCompile(`^["']([^"']*)["']`)
	tomlPackage = regexp.MustCompile(`\bpackage\s*=\s*["']([^"']+)["']`)
)

// readRustPackages reads the few settings of Cargo.toml that say how code is
// named. It understands the usual layout of the file, not all of TOML; what it
// misses leads to unresolved calls.
func readRustPackages(root string, files []string) []domain.RustPackage {
	var out []domain.RustPackage
	slices.Sort(files)
	for _, name := range files {
		if path.Base(name) != "Cargo.toml" {
			continue
		}
		f, err := os.OpenInRoot(root, filepath.FromSlash(name))
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
		_ = f.Close()
		if err != nil {
			continue
		}
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		p := domain.RustPackage{Dir: dir, LibPath: path.Join(dir, "src/lib.rs"), Deps: make(map[string]string)}
		section := ""
		for _, line := range strings.Split(string(raw), "\n") {
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "[") {
				section = strings.Trim(strings.SplitN(trimmed, "#", 2)[0], "[] ")
				if _, dep, ok := strings.Cut(section, "dependencies."); ok {
					p.Deps[strings.ReplaceAll(dep, "-", "_")] = dep
				}
				continue
			}
			m := tomlPair.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			key, value := m[1], ""
			if s := tomlString.FindStringSubmatch(m[2]); s != nil {
				value = s[1]
			}
			switch {
			case section == "package" && key == "name":
				p.Name = value
			case section == "lib" && key == "name":
				p.Lib = value
			case section == "lib" && key == "path":
				p.LibPath = path.Join(dir, value)
			case (section == "bin" || section == "test" || section == "example" || section == "bench") && key == "path":
				p.Roots = append(p.Roots, path.Join(dir, value))
			case strings.HasSuffix(section, "dependencies"):
				key, _, _ = strings.Cut(key, ".") // As in serde.workspace = true.
				target := key
				if m := tomlPackage.FindStringSubmatch(m[2]); m != nil {
					target = m[1]
				}
				p.Deps[strings.ReplaceAll(key, "-", "_")] = target
			case strings.Contains(section, "dependencies.") && key == "package":
				_, dep, _ := strings.Cut(section, "dependencies.")
				p.Deps[strings.ReplaceAll(dep, "-", "_")] = value
			}
		}
		if p.Name == "" {
			continue
		}
		if p.Lib == "" {
			p.Lib = strings.ReplaceAll(p.Name, "-", "_")
		}
		out = append(out, p)
	}
	return out
}
