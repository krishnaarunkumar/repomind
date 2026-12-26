package indexer

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"repomind/internal/scanner"
)

const (
	maxHeaders     = 600     // For one file.
	maxHeaderBytes = 8 << 20 // For one file.
)

var (
	includeLine = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*([<"])([^>"\n]+)[>"]`)
	// cppLine matches what a C header cannot contain at the start of a line.
	cppLine = regexp.MustCompile(`(?m)^[ \t]*(class[ \t]+\w|namespace\b[ \t\w:]*[{\n]|template[ \t]*<|(public|private|protected)[ \t]*:|using[ \t]+\w)|\bstd::\w`)
	// These belong to the system even when a repository has a file of that name.
	systemHeader = regexp.MustCompile(`^(assert|complex|ctype|errno|fenv|float|inttypes|iso646|limits|locale|math|setjmp|signal|stdalign|stdarg|stdatomic|stdbool|stddef|stdint|stdio|stdlib|string|strings|threads|time|uchar|unistd|wchar|wctype|pthread|fcntl)\.h$|^[a-z_]+$`)
)

type include struct {
	name  string
	quote bool
}

// headerIndex knows which files of a repository each C or C++ file includes.
type headerIndex struct {
	files    map[string]*scanner.Candidate
	content  map[string]string
	includes map[string][]include
	byBase   map[string][]string
}

// readHeaders reads the C and C++ files, and corrects the language of headers
// that turn out to be C++, because .h is used for both.
func readHeaders(files []scanner.Candidate) *headerIndex {
	x := &headerIndex{files: make(map[string]*scanner.Candidate), content: make(map[string]string), includes: make(map[string][]include), byBase: make(map[string][]string)}
	for i := range files {
		c := &files[i]
		if c.Language != "c" && c.Language != "cpp" {
			continue
		}
		f, err := os.Open(c.AbsPath)
		if err != nil {
			continue // Reading it again for the analysis reports the reason.
		}
		raw, err := io.ReadAll(io.LimitReader(f, c.SizeBytes+1))
		_ = f.Close()
		if err != nil {
			continue
		}
		text := strings.ToValidUTF8(string(raw), "?")
		if strings.HasSuffix(strings.ToLower(c.RelPath), ".h") && cppLine.MatchString(text) {
			c.Language = "cpp"
		}
		x.files[c.RelPath] = c
		x.byBase[path.Base(c.RelPath)] = append(x.byBase[path.Base(c.RelPath)], c.RelPath)
		for _, m := range includeLine.FindAllStringSubmatch(text, -1) {
			x.includes[c.RelPath] = append(x.includes[c.RelPath], include{m[2], m[1] == `"`})
		}
		x.content[c.RelPath] = text
	}
	// Only what something includes has to stay in memory.
	wanted := make(map[string]bool)
	for from, list := range x.includes {
		for _, inc := range list {
			wanted[x.find(from, inc)] = true
		}
	}
	for name := range x.content {
		if !wanted[name] {
			delete(x.content, name)
		}
	}
	return x
}

// find returns the file that an include means, or nothing when it is not in
// the repository. The include path of the build is not known, so a file with a
// fitting path that is nearest to the including one is taken.
func (x *headerIndex) find(from string, inc include) string {
	if inc.quote {
		if near := path.Join(path.Dir(from), inc.name); x.files[near] != nil {
			return near
		}
	} else if systemHeader.MatchString(inc.name) {
		return ""
	}
	name := path.Clean(inc.name)
	for strings.HasPrefix(name, "../") {
		name = name[3:]
	}
	best, score := "", -1
	for _, candidate := range x.byBase[path.Base(name)] {
		if candidate != name && !strings.HasSuffix(candidate, "/"+name) {
			continue
		}
		n := 0
		for n < len(candidate) && n < len(from) && candidate[n] == from[n] {
			n++
		}
		if n > score || n == score && len(candidate) < len(best) {
			best, score = candidate, n
		}
	}
	return best
}

func (x *headerIndex) closure(file string) (headers, dirs []string) {
	seen := map[string]bool{file: true}
	size := int64(0)
	queue := []string{file}
	for len(queue) > 0 {
		from := queue[0]
		queue = queue[1:]
		for _, inc := range x.includes[from] {
			target := x.find(from, inc)
			if target == "" {
				continue
			}
			if dir, ok := strings.CutSuffix(target, path.Clean(inc.name)); ok {
				dir = strings.TrimSuffix(dir, "/")
				if !slices.Contains(dirs, dir) {
					dirs = append(dirs, dir)
				}
			}
			if seen[target] || len(headers) >= maxHeaders || size+x.files[target].SizeBytes > maxHeaderBytes {
				continue
			}
			seen[target] = true
			size += x.files[target].SizeBytes
			headers = append(headers, target)
			queue = append(queue, target)
		}
	}
	return headers, dirs
}

// collect returns the headers that a file needs, and where to look for them.
func (x *headerIndex) collect(file string) (map[string]string, []string) {
	headers, dirs := x.closure(file)
	if len(headers) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(headers))
	for _, h := range headers {
		out[h] = x.content[h]
	}
	return out, dirs
}

// key changes when any header that a file includes changes.
func (x *headerIndex) key(file string) string {
	headers, dirs := x.closure(file)
	if len(headers) == 0 {
		return ""
	}
	h := sha256.New()
	for _, name := range append(headers, dirs...) {
		_, _ = io.WriteString(h, name+"\x00")
		if c := x.files[name]; c != nil {
			_, _ = io.WriteString(h, c.Hash+"\x00")
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
