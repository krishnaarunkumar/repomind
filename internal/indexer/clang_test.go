package indexer_test

import (
	"context"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/store/postgres"
)

func TestClangCallResolution(t *testing.T) {
	runResolutionCases(t, []resolutionCase{
		{"C with headers", map[string]string{
			"include/util.h": "#ifndef UTIL_H\n#define UTIL_H\nint util(u32 x);\nint missing(void);\nstatic inline int fast(int a) { return a; }\n#define TWICE(x) (util(x) + util(x))\n#endif\n",
			"src/util.c":     "#include \"util.h\"\nstatic int helper(int a) { return a; }\nint util(u32 x) { return helper(x); }\nint other(void) { return 1; }\n",
			"src/main.c": `#include <stdio.h>
#include "util.h"
static int helper(int a) { return a + 1; }
int main(void) {
  helper(1);
  util(2);
  fast(3);
  TWICE(4);
  other();
  missing();
  printf("x");
  int (*fn)(int) = helper;
  fn(1);
  unknown_t *t = make_it();
  t->run(helper(2));
  return 0;
}
`}, map[string]string{
			"src/util.c:3 helper": "confirmed", "src/main.c:5 helper": "confirmed", "src/main.c:6 util": "confirmed", "src/main.c:7 fast": "confirmed",
			"src/main.c:8 util": "confirmed", "src/main.c:9 other": "probable", "src/main.c:15 helper": "confirmed",
		}},

		{"a function that is a macro on other systems", map[string]string{
			"m.h": "#ifdef HAVE_SIZE\n#define size_of(p) native_size(p)\n#else\nint size_of(void *p);\n#endif\n",
			"m.c": "#include \"m.h\"\nint size_of(void *p) { return 1; }\nint use(void *p) { return size_of(p); }\n",
		}, map[string]string{"m.c:3 size_of": "probable"}},

		{"two programs with one function name", map[string]string{
			"one/a.h": "int go(void);\n", "one/a.c": "#include \"a.h\"\nint go(void) { return 1; }\n",
			"two/a.h": "int go(void);\n", "two/a.c": "#include \"a.h\"\nint go(void) { return 2; }\n",
			"one/main.c": "#include \"a.h\"\nint main(void) { return go(); }\n",
		}, map[string]string{"one/main.c:2 go": "probable"}},

		{"classes, overloads and virtual methods", map[string]string{
			"shape.h": `#pragma once
#include <string>
namespace app {
class Shape {
 public:
  virtual ~Shape() {}
  virtual int area() const = 0;
  virtual void draw() {}
  void name() const;
  static Shape* make(int n);
};
class Box : public Shape {
 public:
  Box(int w);
  Box(const std::string& s);
  int area() const override;
  void draw() override {}
  void grow() {}
};
void put(int n);
void put(const std::string& s);
template <class T> T id(T v) { return v; }
}
`,
			"shape.cc": `#include "shape.h"
namespace app {
void Shape::name() const {}
Shape* Shape::make(int n) { return new Box(n); }
Box::Box(int w) { grow(); }
Box::Box(const std::string& s) {}
int Box::area() const { return 1; }
void put(int n) {}
void put(const std::string& s) {}
}
`,
			"use.cc": `#include <memory>
#include "shape.h"
#include "ext/lib.h"
using namespace app;
void use(Shape* s, Box b, std::unique_ptr<Box>& p, ext::Thing& t) {
  s->area();
  s->draw();
  s->name();
  b.area();
  b.draw();
  p->grow();
  Shape::make(1);
  put(2);
  put("x");
  id(3);
  Box c("y");
  t.go(id(4));
  [&] { put(5); }();
  s->Shape::draw();
}
`}, map[string]string{
			"shape.cc:4 app::Box": "confirmed", "shape.cc:4 app::Box::Box": "confirmed", "shape.cc:5 app::Box::grow": "confirmed",
			"use.cc:6 app::Shape::area": "confirmed", "use.cc:6 app::Box::area": "probable",
			"use.cc:7 app::Shape::draw": "probable", "use.cc:7 app::Box::draw": "probable", "use.cc:8 app::Shape::name": "confirmed",
			"use.cc:9 app::Box::area": "confirmed", "use.cc:10 app::Box::draw": "confirmed", "use.cc:11 app::Box::grow": "confirmed",
			"use.cc:12 app::Shape::make": "confirmed", "use.cc:13 app::put": "confirmed", "use.cc:14 app::put": "confirmed", "use.cc:15 app::id": "confirmed",
			"use.cc:16 app::Box": "confirmed", "use.cc:16 app::Box::Box": "confirmed", "use.cc:17 app::id": "confirmed", "use.cc:18 app::put": "confirmed",
			"use.cc:19 app::Shape::draw": "confirmed",
		}},

		{"an overload that cannot be understood", map[string]string{
			"a.cc": `#include <string>
template <class T, int N> int size(const T (&s)[N]) { return std::unknown_thing<T>(s[0]); }
template <class T> int size(std::basic_string_view<T> s) { return 1; }
int one(const char* s) { return std::unknown_thing(s); }
int use() { return size<char>("abc") + one("x"); }
`}, map[string]string{"a.cc:5 size": "probable", "a.cc:5 one": "confirmed"}},

		{"an overload chosen with an unknown type", map[string]string{
			"a.cc": "#include <ext.h>\nvoid f(const ext::A& a) {}\nvoid f(int n) {}\nvoid g(ext::B b) { f(b); f(1); }\n",
		}, map[string]string{"a.cc:4 f": "confirmed"}},
	})
}

func TestHeaders(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "a.h", "namespace n { class A { public: void f() {} }; }\n")
	writeFile(t, dir, "inc/b.h", "#include \"deep.h\"\nint plain(void);\n")
	writeFile(t, dir, "inc/deep.h", "typedef int num;\n")
	writeFile(t, dir, "c.c", "#include <b.h>\nint plain(void) { return 1; }\n")
	writeFile(t, dir, "alone.c", "int alone(void) { return 1; }\n")
	store, svc := newHarness(t)
	repo, err := store.CreateRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, dir, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	index(t, store, svc, &repo, domain.IndexIncremental)
	symbols, err := store.Symbols(ctx, repo.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range symbols {
		if want := map[string]string{"a.h": "cpp", "c.c": "c", "alone.c": "c"}[s.File]; s.Language != want {
			t.Errorf("%s is %s, want %s", s.File, s.Language, want)
		}
	}
	// A header changes what the files that include it mean, also indirectly.
	writeFile(t, dir, "inc/deep.h", "typedef long num;\n")
	if summary := index(t, store, svc, &repo, domain.IndexIncremental); summary.FilesChanged != 3 {
		t.Errorf("%d files were read again, want deep.h, b.h and c.c", summary.FilesChanged)
	}
}
