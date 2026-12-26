package indexer_test

import "testing"

func TestJavaCallResolution(t *testing.T) {
	runResolutionCases(t, []resolutionCase{
		{"types from imports, the package and wildcards", map[string]string{
			"src/c/Repo.java":  "package c;\npublic class Repo {\n  public Order find(int id) { return null; }\n  public static Repo open() { return new Repo(); }\n  public <T> T any() { return null; }\n  public java.util.Optional<Order> maybe() { return null; }\n}\n",
			"src/c/Order.java": "package c;\npublic class Order {\n  public Order(int a) {}\n  public void pay() {}\n  public Order next() { return this; }\n}\n",
			"src/w/Tool.java":  "package w;\npublic class Tool {\n  public static void help(Object o) {}\n  public static void only() {}\n}\n",
			"src/a/Near.java":  "package a;\nclass Near {\n  void hi() {}\n}\n",
			"src/a/App.java": `package a;
import c.Repo;
import c.*;
import java.util.List;
import org.ext.Client;
import static w.Tool.help;
import static w.Tool.*;
class App {
  private final Repo repo = Repo.open();
  void run(List<Order> all, Near near, Client client) {
    repo.find(1).pay();
    repo.find(1).next().pay();
    var o = new Order(1);
    o.pay();
    near.hi();
    help(o);
    only();
    client.send();
    all.get(0).pay();
    for (Order each : all) each.pay();
    repo.any().hi();
    var kept = repo.find(2);
    kept.pay();
    repo.maybe().orElseThrow().pay();
    repo.maybe().map(x -> x).get().pay();
    repo.maybe().isPresent();
  }
}
`}, map[string]string{
			"src/c/Repo.java:4 c.Repo": "confirmed", "src/a/App.java:9 c.Repo.open": "confirmed",
			"src/a/App.java:11 c.Repo.find": "confirmed", "src/a/App.java:11 c.Order.pay": "confirmed",
			"src/a/App.java:12 c.Repo.find": "confirmed", "src/a/App.java:12 c.Order.next": "confirmed", "src/a/App.java:12 c.Order.pay": "confirmed",
			"src/a/App.java:13 c.Order": "confirmed", "src/a/App.java:13 c.Order.Order": "confirmed", "src/a/App.java:14 c.Order.pay": "confirmed",
			"src/a/App.java:15 a.Near.hi": "confirmed", "src/a/App.java:16 w.Tool.help": "confirmed", "src/a/App.java:17 w.Tool.only": "confirmed",
			"src/a/App.java:19 c.Order.pay": "confirmed", "src/a/App.java:20 c.Order.pay": "confirmed",
			"src/a/App.java:21 c.Repo.any": "confirmed", "src/a/App.java:21 a.Near.hi": "probable",
			"src/a/App.java:22 c.Repo.find": "confirmed", "src/a/App.java:23 c.Order.pay": "confirmed",
			"src/a/App.java:24 c.Repo.maybe": "confirmed", "src/a/App.java:24 c.Order.pay": "confirmed",
			"src/a/App.java:25 c.Repo.maybe": "confirmed", "src/a/App.java:25 c.Order.pay": "probable", "src/a/App.java:26 c.Repo.maybe": "confirmed",
		}},

		{"inheritance and interfaces", map[string]string{
			"a/Api.java":  "package a;\ninterface Api {\n  void go();\n  default void twice() { go(); }\n}\n",
			"a/Base.java": "package a;\nabstract class Base {\n  Base(int n) {}\n  void step() {}\n  void once() {}\n  static void make() {}\n  class Part { void turn() {} }\n}\n",
			"a/Kid.java": `package a;
class Kid extends Base implements Api {
  Kid() { super(1); }
  void step() { super.step(); }
  public void go() { step(); once(); make(); new Part().turn(); }
  static void use(Base b, Kid k, Api api) {
    b.step();
    k.step();
    b.once();
    api.go();
    Kid.make();
    new Kid().step();
    b.toString();
  }
}
`}, map[string]string{
			"a/Api.java:4 a.Api.go": "confirmed", "a/Api.java:4 a.Kid.go": "probable",
			"a/Kid.java:3 a.Base.Base": "confirmed", "a/Kid.java:4 a.Base.step": "confirmed",
			"a/Kid.java:5 a.Kid.step": "confirmed", "a/Kid.java:5 a.Base.once": "confirmed", "a/Kid.java:5 a.Base.make": "confirmed",
			"a/Kid.java:5 a.Base.Part": "confirmed", "a/Kid.java:5 a.Base.Part.turn": "confirmed",
			"a/Kid.java:7 a.Base.step": "probable", "a/Kid.java:7 a.Kid.step": "probable", "a/Kid.java:8 a.Kid.step": "confirmed",
			"a/Kid.java:9 a.Base.once": "confirmed", "a/Kid.java:10 a.Api.go": "confirmed", "a/Kid.java:10 a.Kid.go": "probable",
			"a/Kid.java:11 a.Base.make": "confirmed", "a/Kid.java:12 a.Kid": "confirmed", "a/Kid.java:12 a.Kid.Kid": "confirmed", "a/Kid.java:12 a.Kid.step": "confirmed",
		}},

		{"a parent outside the repository", map[string]string{
			"a/V.java": `package a;
class V extends org.ext.Frame {
  void draw(Object o) {}
  void plain() {}
  void go(int n) { draw(n); plain(); repaint(); super.show(); }
  class In { void call() { plain(); repaint(); } }
}
`}, map[string]string{"a/V.java:5 a.V.draw": "probable", "a/V.java:5 a.V.plain": "confirmed", "a/V.java:6 a.V.plain": "confirmed"}},

		{"same class in two modules", map[string]string{
			"one/src/a/X.java": "package a;\npublic class X {\n  public static void f() {}\n}\n",
			"two/src/a/X.java": "package a;\npublic class X {\n  public static void f() {}\n}\n",
			"one/src/a/Y.java": "package a;\nclass Y {\n  void g() { X.f(); }\n}\n",
			"app/src/b/Z.java": "package b;\nclass Z {\n  void g() { a.X.f(); }\n}\n",
		}, map[string]string{"one/src/a/Y.java:3 a.X.f": "confirmed", "app/src/b/Z.java:3 a.X.f": "probable"}},

		{"enums, records and anonymous classes", map[string]string{
			"a/Kind.java": "package a;\nenum Kind {\n  ONE(1), TWO(2);\n  Kind(int n) {}\n  void act() {}\n}\n",
			"a/P.java":    "package a;\nrecord P(int x) {\n  P { check(x); }\n  static void check(int y) {}\n}\n",
			"a/App.java": `package a;
class App {
  void run() {
    Kind.ONE.act();
    new P(1);
    Runnable r = new Runnable() {
      public void run() { inner(); App.this.run(); }
      void inner() {}
    };
  }
}
`}, map[string]string{
			"a/Kind.java:3 a.Kind.Kind": "confirmed", "a/P.java:3 a.P.check": "confirmed", "a/App.java:4 a.Kind.act": "probable",
			"a/App.java:5 a.P": "confirmed", "a/App.java:5 a.P.P": "confirmed", "a/App.java:7 a.App.run.Runnable$1.inner": "confirmed", "a/App.java:7 a.App.run": "confirmed",
		}},
	})
}

// Overloads share a qualified name, so this test looks at their lines.
func TestJavaOverloads(t *testing.T) {
	_, _, symbols, edges := indexFiles(t, map[string]string{
		"a/T.java": `package a;
public class T {
  void f(int n) {}
  void f(String s) {}
  void f(Q q) {}
  void f(int n, Object... rest) {}
  void g(long n) {}
  void g(Object o, Object p) {}
}
`,
		"a/Q.java": "package a;\nclass Q {}\n",
		"b/U.java": `package a;
class U {
  void run(T t, Unknown u, Q q) {
    t.f(1);
    t.f("x");
    t.f(q);
    t.f(1, 2, 3);
    t.f(u);
    t.g(1);
    t.g(u, u);
    t.f(null);
  }
}
`})
	lines := map[int64]int{}
	for _, s := range symbols {
		lines[s.ID] = s.StartLine
	}
	got := map[int][]int{}
	confirmed := map[int]bool{}
	for _, e := range edges {
		if e.Kind == "calls" && e.DstSymbolID != nil {
			got[e.Line] = append(got[e.Line], lines[*e.DstSymbolID])
			confirmed[e.Line] = e.Confidence == "confirmed"
		}
	}
	for line, want := range map[int]int{4: 3, 5: 4, 6: 5, 7: 6, 9: 7, 10: 8} {
		if len(got[line]) != 1 || got[line][0] != want || !confirmed[line] {
			t.Errorf("line %d: got %v confirmed %v, want line %d", line, got[line], confirmed[line], want)
		}
	}
	for _, line := range []int{8, 11} {
		if len(got[line]) < 2 || confirmed[line] {
			t.Errorf("line %d has several possible overloads: got %v confirmed %v", line, got[line], confirmed[line])
		}
	}
}
