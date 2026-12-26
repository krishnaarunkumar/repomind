package indexer_test

import (
	"fmt"
	"strings"
	"testing"

	"repomind/internal/domain"
)

func testsOf(report domain.ImpactReport) string {
	var out []string
	for _, r := range report.RelatedTests {
		name := "file"
		if r.Symbol != nil {
			name = r.Symbol.Name
		}
		out = append(out, fmt.Sprintf("%s:%d %s %s %d", r.File, r.Line, name, r.Confidence, r.Distance))
	}
	return strings.Join(out, "; ")
}

func TestRelatedTests(t *testing.T) {
	for _, tt := range []struct {
		name, target, want string
		files              map[string]string
	}{
		{"go, through another function and an interface", "ex.com/t.Disk.Put", "a_test.go:5 TestDirect confirmed 1; a_test.go:3 TestSave probable 2", map[string]string{
			"go.mod":    "module ex.com/t\n\ngo 1.22\n",
			"a.go":      "package t\n\ntype Store interface{ Put() }\n\ntype Disk struct{}\n\nfunc (Disk) Put() {}\n\nfunc Save(s Store) { s.Put() }\n",
			"a_test.go": "package t\n\nfunc TestSave() { Save(Disk{}) }\n\nfunc TestDirect() { helper() ; Disk{}.Put() }\n\nfunc helper() {}\n\nfunc Testing() {}\n",
		}},
		{"python", "app.total", "tests/test_app.py:4 test_total confirmed 1", map[string]string{
			"app.py":            "def total(): pass\ndef main(): total()\n",
			"tests/test_app.py": "from app import total\nimport app\n\ndef test_total(): total()\ndef helper(): pass\n",
		}},
		{"javascript without a function name", "src/app.total", "src/app.test.js:2 file confirmed 1", map[string]string{
			"src/app.js":      "export function total() { return 1 }\n",
			"src/app.test.js": "import { total } from './app';\nit('adds', () => { total(); total(); });\n",
		}},
		{"java", "shop.Cart.total", "src/test/java/shop/CartTest.java:2 adds confirmed 1", map[string]string{
			"src/main/java/shop/Cart.java":     "package shop;\nclass Cart { int total() { return 1; } }\n",
			"src/test/java/shop/CartTest.java": "package shop;\nclass CartTest { void adds() { new Cart().total(); } }\n",
		}},
		{"rust", "crate::total", "src/lib.rs:3 adds confirmed 1", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\n",
			"src/lib.rs": "pub fn total() {}\npub fn main() { total() }\n#[cfg(test)] mod tests { #[test] fn adds() { super::total(); } }\n",
		}},
		{"c", "total", "tests/test_cart.c:2 test_total confirmed 1", map[string]string{
			"cart.h": "int total(void);\n", "cart.c": "#include \"cart.h\"\nint total(void) { return 1; }\n",
			"tests/test_cart.c": "#include \"../cart.h\"\nvoid test_total(void) { total(); }\n",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := impactOf(t, tt.files, tt.target, "downstream")
			if got := testsOf(report); got != tt.want || report.RelatedTestsTotal != len(report.RelatedTests) {
				t.Fatalf("got  %s\nwant %s\n%+v", got, tt.want, report.Direct)
			}
			if up := impactOf(t, tt.files, tt.target, "upstream"); len(up.RelatedTests) != 0 {
				t.Fatalf("upstream lists tests: %s", testsOf(up))
			}
		})
	}
	// Without a test the report says so instead of staying silent.
	report := impactOf(t, map[string]string{"app.py": "def total(): pass\ndef main(): total()\n"}, "app.total", "downstream")
	if len(report.RelatedTests) != 0 || !strings.Contains(strings.Join(report.Limitations, " "), "No test was found") {
		t.Fatalf("limitations: %v", report.Limitations)
	}
}

func TestImpactFollowsBaseTypes(t *testing.T) {
	report := impactOf(t, map[string]string{
		"app.py": "class Base: pass\nclass Child(Base): pass\ndef make(): return Child()\n",
	}, "app.Base", "downstream")
	if len(report.Direct) != 1 || report.Direct[0].Symbol.Name != "Child" || report.Direct[0].Reason != "declared_base" ||
		len(report.Transitive) != 1 || report.Transitive[0].Symbol.Name != "make" {
		t.Fatalf("direct=%+v transitive=%+v", report.Direct, report.Transitive)
	}
}
