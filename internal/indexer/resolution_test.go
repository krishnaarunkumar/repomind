package indexer_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"repomind/internal/domain"
)

// callEdges renders call edges as "file:line target confidence", which lets a
// fixture state exactly what may be claimed about each line.
func callEdges(edges []domain.Edge) map[string]string {
	out := map[string]string{}
	for _, e := range edges {
		if e.Kind != domain.RelationCalls {
			continue
		}
		out[fmt.Sprintf("%s:%d %s", e.SrcFile, e.Line, e.DstQN)] = string(e.Confidence)
	}
	return out
}

type resolutionCase struct {
	name  string
	files map[string]string
	// want lists every call edge that must exist, with its confidence. Any
	// other confirmed edge fails the test.
	want map[string]string
}

func runResolutionCases(t *testing.T, cases []resolutionCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, edges := indexFiles(t, tt.files)
			got := callEdges(edges)
			for key, confidence := range tt.want {
				if got[key] != confidence {
					t.Errorf("%s: got %q, want %q", key, got[key], confidence)
				}
			}
			for key, confidence := range got {
				if _, expected := tt.want[key]; !expected && confidence == "confirmed" {
					t.Errorf("false confirmed edge: %s", key)
				}
			}
			if t.Failed() {
				var all []string
				for key, confidence := range got {
					all = append(all, key+" "+confidence)
				}
				sort.Strings(all)
				t.Logf("all edges:\n%s", strings.Join(all, "\n"))
			}
		})
	}
}

func TestPythonCallResolution(t *testing.T) {
	runResolutionCases(t, []resolutionCase{
		{"attribute of self is not self", map[string]string{"app.py": `class Service:
    def __init__(self, cache): self.cache = cache
    def save(self): pass
    def run(self):
        self.cache.save()
        self.save()
`}, map[string]string{"app.py:6 app.Service.save": "confirmed"}},

		{"parameter and unknown local receivers", map[string]string{"app.py": `class Server:
    def close(self): pass
    def stop(self, transport):
        transport.close()
        sock = make()
        sock.close()
class Other:
    def close(self): pass
`}, map[string]string{}},

		{"local instance has a known class", map[string]string{"app.py": `class Database:
    def save(self): pass
class Service:
    def save(self): pass
    def run(self):
        other = Database()
        other.save()
        Database().save()
`}, map[string]string{
			"app.py:6 app.Database":      "confirmed",
			"app.py:7 app.Database.save": "confirmed",
			"app.py:8 app.Database":      "confirmed",
			"app.py:8 app.Database.save": "confirmed",
		}},

		{"reassigned local has no known class", map[string]string{"app.py": `class A:
    def go(self): pass
class B:
    def go(self): pass
def run(flag):
    x = A()
    if flag:
        x = B()
    x.go()
`}, map[string]string{"app.py:6 app.A": "confirmed", "app.py:8 app.B": "confirmed"}},

		{"super and inherited methods", map[string]string{"app.py": `class Base:
    def save(self): pass
    def load(self): pass
class Child(Base):
    def save(self):
        super().save()
        self.load()
`}, map[string]string{"app.py:6 app.Base.save": "confirmed", "app.py:7 app.Base.load": "confirmed"}},

		{"super under multiple inheritance depends on the runtime class", map[string]string{"app.py": `class Base:
    def save(self): pass
class Left(Base):
    def save(self):
        super().save()
class Right(Base):
    def save(self): pass
class Both(Left, Right): pass
`}, map[string]string{"app.py:5 app.Base.save": "probable"}},

		{"overridden method is dynamic dispatch", map[string]string{"app.py": `class Base:
    def run(self):
        self.step()
    def step(self): pass
class Child(Base):
    def step(self): pass
`}, map[string]string{"app.py:3 app.Base.step": "probable", "app.py:3 app.Child.step": "probable"}},

		{"instance attribute replaces a method", map[string]string{"app.py": `class A:
    def __init__(self, fn): self.step = fn
    def step(self): pass
    def run(self): self.step()
`}, map[string]string{"app.py:4 app.A.step": "probable"}},

		{"rebound self", map[string]string{"app.py": `class A:
    def step(self): pass
    def run(self, other):
        self = other
        self.step()
    @staticmethod
    def make(thing): thing.step()
`}, map[string]string{}},

		{"self captured by a nested function", map[string]string{"app.py": `class A:
    def step(self): pass
    def run(self):
        def inner(): self.step()
        inner()
`}, map[string]string{"app.py:4 app.A.step": "confirmed", "app.py:5 app.A.run.inner": "confirmed"}},

		{"names shadowed by parameters and locals", map[string]string{"app.py": `def helper(): pass
def by_param(helper): helper()
def by_local():
    helper = pick()
    helper()
def by_lambda(): return lambda helper: helper()
def by_comprehension(items): return [helper() for helper in items]
def real(): helper()
`}, map[string]string{"app.py:8 app.helper": "confirmed"}},

		{"conditionally defined function is ambiguous", map[string]string{"app.py": `import sys
if sys.platform == "win32":
    def f(): pass
else:
    def f(): pass
def g(): f()
`}, map[string]string{}},

		{"imports", map[string]string{
			"pkg/__init__.py": "",
			"pkg/util.py":     "def norm(): pass\nclass Tool:\n    def use(self): pass\n",
			"pkg/app.py":      "from .util import norm, Tool as T\nfrom . import util\nimport pkg.util\ndef a():\n    norm()\n    util.norm()\n    pkg.util.norm()\n    T().use()\n",
			"pkg/clash.py":    "def norm(): pass\nfrom .util import norm\ndef b(): norm()\n",
		}, map[string]string{
			"pkg/app.py:5 pkg.util.norm":     "confirmed",
			"pkg/app.py:6 pkg.util.norm":     "confirmed",
			"pkg/app.py:7 pkg.util.norm":     "confirmed",
			"pkg/app.py:8 pkg.util.Tool":     "confirmed",
			"pkg/app.py:8 pkg.util.Tool.use": "confirmed",
		}},

		{"standard library is not a same-named local module", map[string]string{
			"pkg/__init__.py": "",
			"pkg/logging.py":  "def info(): pass\n",
			"pkg/app.py":      "import logging\nfrom logging import info\ndef a():\n    logging.info()\n    info()\n",
		}, map[string]string{}},

		{"module in an unrelated directory is only a guess", map[string]string{
			"tools/deep/utils.py": "def go(): pass\n",
			"app/main.py":         "from utils import go\ndef a(): go()\n",
		}, map[string]string{"app/main.py:2 tools.deep.utils.go": "probable"}},

		{"replaced class is not a known constructor or base", map[string]string{
			"fut.py": "class Future:\n    def __init__(self): pass\n    def cancel(self): pass\ntry:\n    import _fast\nexcept ImportError:\n    pass\nelse:\n    Future = _fast.Future\n",
			"app.py": "import fut\ndef make(): return fut.Future()\nclass Mine(fut.Future):\n    def cancel(self): return super().cancel()\n    def stop(self): Mine().__init__()\n",
		}, map[string]string{
			"app.py:2 fut.Future":          "probable",
			"app.py:2 fut.Future.__init__": "probable",
			"app.py:4 fut.Future.cancel":   "probable",
			"app.py:5 app.Mine":            "confirmed",
			"app.py:5 fut.Future.__init__": "probable",
		}},

		{"module level and decorator calls", map[string]string{"app.py": `def deco(name):
    return lambda fn: fn
@deco("x")
def main(): pass
main()
`}, map[string]string{"app.py:3 app.deco": "confirmed", "app.py:5 app.main": "confirmed"}},
	})
}

func TestGoCallResolution(t *testing.T) {
	const gomod = "module ex.com/c\n\ngo 1.22\n"
	runResolutionCases(t, []resolutionCase{
		{"field and interface receivers", map[string]string{
			"go.mod":         gomod,
			"store/store.go": "package store\n\ntype Store struct{}\n\nfunc (s *Store) Save() {}\n",
			"main.go": `package main

import "ex.com/c/store"

type Saver interface{ Save() }

type App struct{ st *store.Store }

func (a *App) Save() {}

func (a *App) Run(x Saver) {
	a.st.Save()
	x.Save()
	a.Save()
}
`}, map[string]string{
			"main.go:12 ex.com/c/store.Store.Save": "confirmed", "main.go:13 ex.com/c.Saver.Save": "confirmed",
			"main.go:13 ex.com/c/store.Store.Save": "probable", "main.go:13 ex.com/c.App.Save": "probable", "main.go:14 ex.com/c.App.Save": "confirmed",
		}},

		{"external type sharing a method name", map[string]string{
			"go.mod": gomod,
			"a.go": `package c

import "net/http"

type Context struct{ Request *http.Request }

func (c *Context) FormFile() {}

func (c *Context) Do() { c.Request.FormFile("x") }
`}, map[string]string{}},

		{"shadowed function names", map[string]string{
			"go.mod": gomod,
			"a.go": `package c

func helper() {}

func param(helper func()) { helper() }

func local() {
	helper := func() {}
	helper()
}

func real() { helper() }
`}, map[string]string{"a.go:12 ex.com/c.helper": "confirmed"}},

		{"receiver shadowed inside the method", map[string]string{
			"go.mod": gomod,
			"a.go": `package c

type A struct{}

func (a *A) Go() {}

func (a *A) Run(items []interface{ Go() }) {
	for _, a := range items {
		a.Go()
	}
}
`}, map[string]string{}},

		{"import alias shadowed by a variable", map[string]string{
			"go.mod":     gomod,
			"lib/lib.go": "package lib\n\nfunc Do() {}\n",
			"a.go": `package c

import "ex.com/c/lib"

type T struct{ Do func() }

func use(lib T) { lib.Do() }

func real() { lib.Do() }
`}, map[string]string{"a.go:9 ex.com/c/lib.Do": "confirmed"}},

		{"embedded method belongs to the embedded type", map[string]string{
			"go.mod": gomod,
			"a.go": `package c

type Base struct{}

func (Base) Ping() {}

type Outer struct{ Base }

func (o Outer) Run() { o.Ping() }

func use() { (&Outer{}).Run() }
`}, map[string]string{"a.go:9 ex.com/c.Base.Ping": "confirmed", "a.go:11 ex.com/c.Outer.Run": "confirmed"}},

		{"shadowed builtin and package level initialiser", map[string]string{
			"go.mod": gomod,
			"a.go":   "package c\n\nvar boot = start()\n\nfunc start() int { return min(1, 2) }\n",
			"b.go":   "package c\n\nfunc min(a, b int) int { return a }\n",
		}, map[string]string{"a.go:3 ex.com/c.start": "confirmed", "a.go:5 ex.com/c.min": "confirmed"}},
	})
}
