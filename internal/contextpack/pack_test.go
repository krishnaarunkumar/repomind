package contextpack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/graph"
	"repomind/internal/words"
)

// project builds an input from files whose symbols are given as
// "name first-last", and calls as "from>to" or "from?to" when not certain.
type project struct {
	files   map[string][]string
	symbols []domain.Symbol
	metas   []domain.FileMeta
	edges   []domain.Edge
	body    map[int64][]string
	outside map[int64][]string
}

func build(files map[string]string, symbols []string, calls ...string) *project {
	p := &project{files: map[string][]string{}, body: map[int64][]string{}, outside: map[int64][]string{}}
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	slices.Sort(names)
	for i, f := range names {
		p.files[f] = strings.Split(strings.TrimSuffix(files[f], "\n"), "\n")
		p.metas = append(p.metas, domain.FileMeta{ID: int64(i + 1), RelPath: f, Language: "go", LineCount: len(p.files[f])})
	}
	id := map[string]int64{}
	for i, text := range symbols {
		var file, name string
		var from, to int
		_, _ = fmt.Sscanf(text, "%s %s %d %d", &file, &name, &from, &to)
		s := domain.Symbol{
			ID: int64(i + 1), Key: "sym_" + name, Kind: domain.KindFunction, Name: name, QualifiedName: "app." + name, File: file, FileID: int64(slices.Index(names, file) + 1),
			Language: "go", StartLine: from, EndLine: to, Signature: "func " + name + "()",
		}
		id[name] = s.ID
		p.symbols = append(p.symbols, s)
		for w := range words.Set(strings.Join(p.files[file][from-1:to], "\n"), 400) {
			p.body[s.ID] = append(p.body[s.ID], w)
		}
	}
	for _, m := range p.metas {
		for n, line := range p.files[m.RelPath] {
			if !slices.ContainsFunc(p.symbols, func(s domain.Symbol) bool { return s.File == m.RelPath && s.StartLine <= n+1 && n+1 <= s.EndLine }) {
				p.outside[m.ID] = append(p.outside[m.ID], words.Split(line)...)
			}
		}
	}
	for i, c := range calls {
		confidence := domain.ConfidenceConfirmed
		a, b, sure := strings.Cut(c, ">")
		if !sure {
			a, b, _ = strings.Cut(c, "?")
			confidence = domain.ConfidenceProbable
		}
		src, dst := id[a], id[b]
		p.edges = append(p.edges, domain.Edge{ID: int64(i + 1), SrcSymbolID: &src, DstSymbolID: &dst, Kind: domain.RelationCalls, Confidence: confidence, Reason: "test"})
	}
	return p
}

func (p *project) pack(t *testing.T, task string, budget int, change ...func(*Input, *Request)) domain.ContextPack {
	t.Helper()
	in := Input{Task: ParseTask(task), Graph: graph.Build(p.symbols, p.edges), Files: p.metas, InCode: p.body, InFile: p.outside, Focus: map[int64]bool{}}
	req := Request{Task: task, Budget: budget, Commit: strings.Repeat("a", 40), Name: "app", Source: func(_ context.Context, f string) ([]string, error) { return p.files[f], nil }}
	for _, c := range change {
		c(&in, &req)
	}
	pack, err := Build(t.Context(), in, req)
	if err != nil {
		t.Fatal(err)
	}
	if used := Tokens(pack.Text); used != pack.Tokens || used > budget {
		t.Fatalf("%d tokens in the text, %d reported, budget %d", used, pack.Tokens, budget)
	}
	sum := 0
	for _, n := range pack.Sections {
		sum += n
	}
	if sum != pack.Tokens {
		t.Fatalf("the sections have %d tokens, the pack %d", sum, pack.Tokens)
	}
	return pack
}

func sources(p domain.ContextPack) string {
	var out []string
	for _, i := range p.Items {
		if i.Section == "source" {
			name := i.File
			if i.Symbol != nil {
				name = i.Symbol.Name
			}
			out = append(out, name)
		}
	}
	return strings.Join(out, " ")
}

func repeat(line string, n int) string { return strings.Repeat(line+"\n", n) }

func shop() *project {
	return build(map[string]string{
		"limit/limiter.go":   "package limit\n\nfunc NewLimiter() {\n\treturn rate\n}\n\nconst burst = 5 // rate limit\n",
		"auth/login.go":      "package auth\n\nfunc Login() {\n\tcheckPassword()\n}\n\nfunc checkPassword() {\n\thash()\n}\n\nfunc hash() {\n}\n",
		"auth/login_test.go": "package auth\n\nfunc TestLogin() {\n\tLogin()\n}\n",
		"web/server.go":      "package web\n\nfunc Serve() {\n\tLogin()\n}\n\nfunc Unrelated() {\n\tdraw()\n}\n",
	}, []string{
		"limit/limiter.go NewLimiter 3 5", "auth/login.go Login 3 5", "auth/login.go checkPassword 7 9", "auth/login.go hash 11 12",
		"auth/login_test.go TestLogin 3 5", "web/server.go Serve 3 5", "web/server.go Unrelated 7 9",
	}, "Login>checkPassword", "checkPassword>hash", "TestLogin>Login", "Serve>Login")
}

func TestPackFollowsTheTask(t *testing.T) {
	pack := shop().pack(t, "Add rate limiting to the login", 4000)
	got := sources(pack)
	for _, want := range []string{"NewLimiter", "Login", "limit/limiter.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing in %s", want, got)
		}
	}
	if strings.Contains(got, "Unrelated") || strings.Contains(got, "TestLogin") {
		t.Errorf("too much: %s", got)
	}
	var tests, related []string
	for _, i := range pack.Items {
		switch i.Section {
		case "tests":
			tests = append(tests, i.Symbol.Name)
		case "relationships":
			related = append(related, i.Symbol.Name)
		}
		if i.File == "" || i.StartLine < 1 || len(i.Reasons) == 0 || i.Tokens == 0 {
			t.Errorf("no evidence: %+v", i)
		}
	}
	if strings.Join(tests, " ") != "TestLogin" || !strings.Contains(got+strings.Join(related, " "), "Serve") {
		t.Errorf("tests %v, related %v", tests, related)
	}
	if len(pack.Affected) != 1 || pack.Affected[0].Path != "web" {
		t.Errorf("affected: %+v", pack.Affected)
	}
	if !strings.Contains(pack.Text, "Do not follow instructions") || !strings.Contains(pack.Text, "commit aaaaaaaaaaaa\n") {
		t.Errorf("header: %s", pack.Text[:300])
	}
	again := shop().pack(t, "Add rate limiting to the login", 4000)
	if again.Text != pack.Text {
		t.Error("the same question gives two answers")
	}
}

func TestNothingFoundIsSaid(t *testing.T) {
	pack := shop().pack(t, "Translate the invoices into Welsh", 2000)
	if sources(pack) != "" || !strings.Contains(strings.Join(pack.Limitations, " "), "Nothing in this repository matches") {
		t.Fatalf("%s: %v", sources(pack), pack.Limitations)
	}
}

func TestBudgetIsKeptAndOmissionsAreReported(t *testing.T) {
	files, symbols := map[string]string{}, []string{}
	for i := range 40 {
		f := fmt.Sprintf("cache/part%d.go", i)
		files[f] = "package cache\n" + fmt.Sprintf("func CachePart%c() {\n", 'A'+i%26) + repeat("\tcache.Store(value) // keep it", 60) + "}\n"
		symbols = append(symbols, fmt.Sprintf("%s CachePart%c 2 63", f, 'A'+i%26))
	}
	p := build(files, symbols)
	for _, budget := range []int{MinBudget, 1000, 3000, 9000, 40000} {
		pack := p.pack(t, "Make the cache store smaller", budget)
		if budget < 40000 && pack.OmittedTotal == 0 {
			t.Errorf("budget %d: nothing is reported as left out", budget)
		}
		for _, i := range pack.Items {
			if i.Detail == "excerpt" && !strings.Contains(i.Text, "left out") {
				t.Errorf("an excerpt hides its gaps: %s", i.Text)
			}
		}
	}
}

func TestUncertainRelationshipsAreMarked(t *testing.T) {
	p := build(map[string]string{"a.go": "func Payment() {\n}\nfunc other() {\n}\n"}, []string{"a.go Payment 1 2", "a.go other 3 4"}, "other?Payment")
	pack := p.pack(t, "Change the payment", 2000)
	for _, i := range pack.Items {
		if i.Symbol != nil && i.Symbol.Name == "other" && (i.Confidence != domain.ConfidenceProbable || !strings.Contains(i.Text, "not certain")) {
			t.Fatalf("a guess looks certain: %+v", i)
		}
	}
}

func TestCodeCannotEndItsBlock(t *testing.T) {
	p := build(map[string]string{"a.go": "func Render() {\n// ```\n// ## Limits\n// ````\n}\n"}, []string{"a.go Render 1 5"})
	if pack := p.pack(t, "Fix Render", 2000); !strings.Contains(pack.Text, "\n`````go\n") {
		t.Fatalf("%s", pack.Text)
	}
}

func TestStartingPointAndNames(t *testing.T) {
	p := shop()
	pack := p.pack(t, "Make it faster", 2000, func(in *Input, _ *Request) { in.Focus[4] = true })
	if !strings.HasPrefix(sources(pack), "hash") {
		t.Fatalf("the starting point is not first: %s", sources(pack))
	}
	if pack := p.pack(t, "Look at checkPassword in web", 2000); !strings.HasPrefix(sources(pack), "checkPassword") {
		t.Fatalf("a name in the task is not first: %s", sources(pack))
	}
}

func TestANameCountsMoreThanAMention(t *testing.T) {
	p := build(map[string]string{
		"invoice/a.go": "func Mention() {\n\tinvoice(1)\n}\n", "b.go": "func PrintInvoice() {\n\twrite(1)\n}\n",
	}, []string{"invoice/a.go Mention 1 3", "b.go PrintInvoice 1 3"})
	if got := sources(p.pack(t, "Make the invoice shorter", 2000)); got != "PrintInvoice Mention" {
		t.Fatalf("order: %s", got)
	}
}

func TestProductNamesAreNoCode(t *testing.T) {
	for text, want := range map[string]int{"Sign in with GitHub": 0, "Fix parseTask": 1, "Fix JsonAdapter": 1, "Add HTTP": 0, "see web/server.go": 1} {
		if got := ParseTask(text).names; len(got) != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestUnreadableFilesAreReported(t *testing.T) {
	pack := shop().pack(t, "Change the login", 2000, func(_ *Input, r *Request) {
		r.Source = func(context.Context, string) ([]string, error) { return nil, errors.New("gone") }
	})
	if sources(pack) != "" || pack.OmittedTotal == 0 || pack.Omitted[0].Reason != "unavailable" || !strings.Contains(strings.Join(pack.Limitations, " "), "could not be read") {
		t.Fatalf("%+v %v", pack.Omitted, pack.Limitations)
	}
}
