package graph

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"repomind/internal/domain"
)

const maxRelatedTests = 200

var (
	testDirs = regexp.MustCompile(`(^|/)(tests?|__tests__|unittests?|gtests?|e2e|spec)/`)
	// By the conventions of the usual test runners.
	testNames = map[string]*regexp.Regexp{
		"go":         regexp.MustCompile(`_test\.go$`),
		"python":     regexp.MustCompile(`^(test_.*|.*_test|conftest)\.py$`),
		"javascript": regexp.MustCompile(`\.(test|spec|cy)\.[cm]?jsx?$`),
		"typescript": regexp.MustCompile(`\.(test|spec|cy)\.[cm]?tsx?$`),
		"java":       regexp.MustCompile(`^(Test.*|.*(Test|Tests|TestCase|IT))\.java$`),
		"c":          regexp.MustCompile(`(?i)^(test_?.*|.*_(unit)?tests?)\.[ch]$`),
		"cpp":        regexp.MustCompile(`(?i)^(test_?.*|.*_?(unit)?tests?)\.(cc|cpp|cxx|h|hpp|hh)$`),
	}
	goTest     = regexp.MustCompile(`^(Test|Benchmark|Fuzz|Example)([^a-z].*)?$`)
	pythonTest = regexp.MustCompile(`^test`)
)

// IsTestFile reports whether a file holds tests, by its name and place.
func IsTestFile(file, language string) bool {
	if pattern := testNames[language]; pattern != nil && pattern.MatchString(path.Base(file)) {
		return true
	}
	return language != "go" && testDirs.MatchString(file)
}

func (g *Graph) inTest(s domain.Symbol) bool {
	return IsTestFile(s.File, s.Language) || s.Language == "rust" && strings.Contains("::"+s.QualifiedName+"::", "::tests::")
}

// isTest reports whether a test runner starts this function. Where the name
// does not tell, it is a function in test code that nothing else calls.
func (g *Graph) isTest(s domain.Symbol) bool {
	if s.Kind != domain.KindFunction && s.Kind != domain.KindMethod || !g.inTest(s) {
		return false
	}
	switch s.Language {
	case "go":
		return goTest.MatchString(s.Name) // Methods are run by test suites.
	case "python":
		return pythonTest.MatchString(s.Name)
	}
	return len(g.in[s.ID]) == 0 && len(g.fileScope[s.ID]) == 0
}

// relatedTests lists the tests from which calls lead to a target, with the
// path as evidence. It says nothing about what a test checks.
func (g *Graph) relatedTests(targets []int64, confirmed, all bfsResult) []domain.RelatedTest {
	out := make([]domain.RelatedTest, 0)
	files := make(map[string]bool) // Files whose code at file scope was listed.
	add := func(res bfsResult, id int64, confidence domain.Confidence) {
		s := g.symbols[id]
		if g.isTest(s) {
			symbol := s
			out = append(out, domain.RelatedTest{
				Symbol: &symbol, File: s.File, Line: s.StartLine, Distance: res.distance[id], Confidence: confidence, Path: g.buildPath(id, res.parent),
			})
		}
		// Test functions without a name of their own, as in it("...", () => …).
		for _, e := range g.fileScope[id] {
			if key := string(confidence) + "\x00" + e.SrcFile; IsTestFile(e.SrcFile, s.Language) && !files[key] {
				if e.Confidence != domain.ConfidenceConfirmed && confidence == domain.ConfidenceConfirmed {
					continue // Listed with the probable ones.
				}
				files[key] = true
				out = append(out, domain.RelatedTest{
					File: e.SrcFile, Line: e.Line, Distance: res.distance[id] + 1, Confidence: confidence, Path: g.buildPath(id, res.parent),
				})
			}
		}
	}
	for _, id := range append(append([]int64{}, targets...), confirmed.order...) {
		add(confirmed, id, domain.ConfidenceConfirmed)
	}
	for _, id := range append(append([]int64{}, targets...), all.order...) {
		if _, known := confirmed.distance[id]; known && g.isTest(g.symbols[id]) {
			continue
		}
		add(all, id, domain.ConfidenceProbable)
	}
	kept := out[:0]
	for _, t := range out {
		if t.Symbol != nil || t.Confidence == domain.ConfidenceConfirmed || !files[string(domain.ConfidenceConfirmed)+"\x00"+t.File] {
			kept = append(kept, t)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if a.Confidence != b.Confidence {
			return a.Confidence == domain.ConfidenceConfirmed
		}
		if a.Distance != b.Distance {
			return a.Distance < b.Distance
		}
		return a.File < b.File || a.File == b.File && a.Line < b.Line
	})
	return kept
}
