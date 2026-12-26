// Package contextpack chooses the code that matters for a task and fits it
// into a number of tokens. It has no access to files or the database, uses no
// AI, and gives the same result for the same input.
package contextpack

import (
	"math"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"repomind/internal/domain"
	"repomind/internal/graph"
	"repomind/internal/words"
)

// term is a word of the task.
type term struct {
	word   string // As written.
	stem   string
	weight float64
	idf    float64
	df     int
}

var common = func() map[string]bool {
	out := make(map[string]bool)
	for _, w := range strings.Fields(`a about above after all allow also always an and any are as at avoid be because been before being below between both but by can cannot
		could did do does doing done each either else ever every existing feat few fix fixes fixed for from get gets give had has have having how i if implement improve in
		instead into is it its just keep let like make makes many may more most must my need needs new no none not now of off on once only or other our out over own per
		please properly remove same should so some still such support than that the their them then there these they this those through to too under until up update use used
		uses using very want was way we were what when where which while who why will with within without work works would yet you your add adds added adding change changes
		changed chore refactor breaking behavior behaviour code issue bug problem`) {
		out[w] = true
		out[words.Stem(w)] = true
	}
	for _, w := range strings.Fields("test tests feature docs api") {
		delete(out, w)
	}
	return out
}()

// related holds words that programmers use for the same thing. A match counts
// less than one of the word itself.
var related = func() map[string][]string {
	out := make(map[string][]string)
	for _, group := range []string{
		"auth authentication authorization login signin session", "config configuration settings options", "db database sql store", "repo repository", "msg message",
		"err error failure", "req request", "res response reply", "ctx context", "param parameter argument arg", "delete remove", "dir directory folder", "init initialize setup",
		"env environment", "doc documentation comment", "url uri link address", "fn func function", "img image", "btn button", "nav navigation menu", "limit throttle quota",
		"async concurrent parallel", "log logging logger", "path route", "ui interface dashboard page screen", "cli command flag",
	} {
		list := words.Split(group)
		for _, w := range list {
			for _, o := range list {
				if o != w && !slices.Contains(out[w], o) {
					out[w] = append(out[w], o)
				}
			}
		}
	}
	return out
}()

// products look like names in code but usually mean the product.
var products = map[string]bool{
	"github": true, "gitlab": true, "javascript": true, "typescript": true, "postgresql": true, "mysql": true, "sqlite": true, "mongodb": true, "graphql": true,
	"oauth": true, "openapi": true, "youtube": true, "linkedin": true, "macos": true, "ios": true, "iphone": true, "nodejs": true, "webassembly": true, "devops": true,
	"rest": true, "vscode": true, "openai": true, "powershell": true, "dynamodb": true,
}

var identifier = regexp.MustCompile("[A-Za-z_][A-Za-z0-9_]*(?:[./:#-]+[A-Za-z0-9_]+)*")

// Task is what the words of a request say about the code to look for.
type Task struct {
	terms []term
	// names are parts that look like code: a path, or a name in the style of an
	// identifier.
	names     []string
	aboutTest bool
}

func ParseTask(text string) Task {
	t := Task{}
	tests := false // "Add a cache and tests" is about a cache.
	seen := make(map[string]bool)
	for _, w := range words.Parts(text) {
		stem := words.Stem(w)
		if w == "test" || w == "tests" || w == "testing" {
			tests = true
			continue
		}
		if common[w] || len(stem) < 2 || seen[stem] {
			continue
		}
		seen[stem] = true
		t.terms = append(t.terms, term{word: w, stem: stem, weight: 1})
	}
	if t.aboutTest = tests && len(t.terms) < 3; t.aboutTest {
		t.terms = append(t.terms, term{word: "test", stem: "test", weight: 1})
	}
	for _, main := range slices.Clone(t.terms) {
		for _, other := range related[main.stem] {
			if !seen[other] {
				seen[other] = true
				t.terms = append(t.terms, term{word: other, stem: other, weight: 0.35})
			}
		}
	}
	for _, m := range identifier.FindAllString(text, -1) {
		inner := strings.ToLower(m[1:]) != m[1:] && strings.ToUpper(m) != m // parseTask, but not Add or HTTP.
		if inner && !products[strings.ToLower(m)] || strings.ContainsAny(m, "_./:#") {
			t.names = append(t.names, strings.ToLower(strings.Trim(m, "./:#-")))
		}
	}
	return t
}

// Stems are the words to look up in the index of the code.
func (t Task) Stems() []string {
	out := make([]string, 0, len(t.terms))
	for _, w := range t.terms {
		out = append(out, w.stem)
	}
	return out
}

// Input is everything the choice depends on.
type Input struct {
	Task  Task
	Graph *graph.Graph
	Files []domain.FileMeta
	// InCode lists the words of the task that the code of a symbol has, and
	// InFile those outside any symbol of a file.
	InCode map[int64][]string
	InFile map[int64][]string
	// Meaning holds how close a symbol is to the task by an embedding model, from
	// 0 to 1. It is empty without one.
	Meaning map[int64]float64
	// Notes are limits that the caller knows of.
	Notes []string
	// Focus is what the user chose to start from.
	Focus     map[int64]bool
	Languages []string
	// Together counts, for a file, the share of its commits that also changed
	// another one.
	Together func(file string) map[string]float64
}

// candidate is a symbol with what speaks for it.
type candidate struct {
	symbol     domain.Symbol
	match      float64 // By its own words.
	score      float64
	reasons    []reason
	file       bool // The lines of a file outside its symbols.
	confidence domain.Confidence
	test       bool
}

type reason struct {
	text   string
	weight float64
}

func (c *candidate) add(weight float64, text string) {
	c.score += weight
	c.reasons = append(c.reasons, reason{text, weight})
}

func (c *candidate) why() []string {
	sort.SliceStable(c.reasons, func(i, j int) bool { return c.reasons[i].weight > c.reasons[j].weight })
	var out []string
	for _, r := range c.reasons {
		if !slices.Contains(out, r.text) && len(out) < 4 {
			out = append(out, r.text)
		}
	}
	return out
}

// Weights of the places where a word can be. They were chosen by replaying
// commits of public projects; see docs/architecture.md.
const (
	inName      = 3.0
	inQualified = 1.2
	inPath      = 1.8
	inSignature = 0.7
	inDoc       = 0.8
	inBody      = 0.7
	saturation  = 1.6

	seeds        = 14   // Matches whose relationships are followed.
	calleeShare  = 0.32 // Of the score of the match.
	callerShare  = 0.26
	baseShare    = 0.3
	parentShare  = 0.25
	guessShare   = 0.4  // Of the share, when the relationship is only probable.
	fileShare    = 0.12 // Of the other good matches in the same file.
	habitShare   = 0.3  // For files that changed together with a match.
	testDiscount = 0.45
)

// rank scores the symbols, the best first.
func rank(in Input) ([]*candidate, []domain.ContextTerm) {
	all := make(map[int64]*candidate)
	var order []*candidate
	in.Graph.Symbols(func(s domain.Symbol) {
		if len(in.Languages) == 0 || slices.Contains(in.Languages, s.Language) {
			c := &candidate{symbol: s, test: in.Graph.InTest(s), confidence: domain.ConfidenceConfirmed}
			all[s.ID] = c
			order = append(order, c)
		}
	})
	sort.Slice(order, func(i, j int) bool { return order[i].symbol.ID < order[j].symbol.ID })

	for _, f := range in.Files {
		if len(in.Languages) > 0 && !slices.Contains(in.Languages, f.Language) || f.LineCount == 0 {
			continue
		}
		s := domain.Symbol{ID: -f.ID, FileID: f.ID, Kind: domain.KindModule, Name: path.Base(f.RelPath), QualifiedName: f.RelPath, File: f.RelPath,
			Language: f.Language, StartLine: 1, EndLine: f.LineCount}
		order = append(order, &candidate{symbol: s, file: true, test: graph.IsTestFile(f.RelPath, f.Language), confidence: domain.ConfidenceConfirmed})
	}

	terms := slices.Clone(in.Task.terms)
	index := make(map[string]int, len(terms))
	for i, t := range terms {
		index[t.stem] = i
	}
	places := []string{"name", "path", "description", "code"}
	hits := make([]map[int][4]float64, len(order)) // By term, then place.
	for n, c := range order {
		s := c.symbol
		h := make(map[int][4]float64)
		put := func(list []string, place int, weight float64) {
			for _, w := range list {
				if i, ok := index[w]; ok {
					p := h[i]
					p[place] = max(p[place], weight)
					h[i] = p
				}
			}
		}
		if c.file {
			// The name of a file is no better evidence than that of a symbol in it.
			put(words.Split(s.File), 1, inPath*0.5)
			put(in.InFile[s.FileID], 3, inBody)
			for i := range h {
				if h[i][3] == 0 {
					delete(h, i) // Nothing outside the symbols matches.
				}
			}
			hits[n] = h
			continue
		}
		put(words.Split(s.Name), 0, inName)
		put(words.Split(s.ParentQualifiedName), 0, inQualified)
		put(words.Split(s.File), 1, inPath)
		put(words.Split(s.Signature), 2, inSignature)
		put(words.Split(s.Doc), 2, inDoc)
		put(in.InCode[s.ID], 3, inBody)
		for i := range h {
			terms[i].df++
		}
		hits[n] = h
	}
	total := float64(len(order))
	for i := range terms {
		terms[i].idf = math.Log(1 + (total-float64(terms[i].df)+0.5)/(float64(terms[i].df)+0.5))
	}
	for n, c := range order {
		main, matched := 0.0, 0.0
		var best [4]float64
		var said []string
		for i := range terms { // In order, so that sums do not depend on a map.
			p, ok := hits[n][i]
			t := terms[i]
			if t.weight == 1 {
				main += t.idf
			}
			if !ok {
				continue
			}
			sum := p[0] + p[1] + p[2] + p[3]
			value := t.weight * t.idf * sum / (sum + saturation)
			c.match += value
			if t.weight == 1 {
				matched += t.idf
			}
			for place := range p {
				best[place] += value * p[place] / sum
			}
			said = append(said, t.word)
		}
		if c.match == 0 {
			continue
		}
		if main > 0 {
			c.match *= 0.45 + 0.55*matched/main // Better two words than one of them twice.
		}
		top := 0
		for place := range best {
			if best[place] > best[top] {
				top = place
			}
		}
		if len(said) > 5 {
			said = said[:5]
		}
		c.add(c.match, places[top]+" matches "+strings.Join(said, ", "))
	}
	for _, c := range order {
		if near := in.Meaning[c.symbol.ID]; near > 0 {
			c.match += near * 6
			c.add(near*6, "similar meaning")
		}
		if name := in.Task.named(c.symbol); name != "" && !c.file {
			c.match += 14
			c.add(14, "the task names "+name)
		}
		if in.Focus[c.symbol.ID] {
			c.match += 30
			c.add(30, "chosen as the starting point")
		}
		if c.test && !in.Task.aboutTest && !in.Focus[c.symbol.ID] {
			c.match *= testDiscount
			c.score *= testDiscount
		}
	}
	spread(in, all, order)

	var out []*candidate
	for _, c := range order {
		if c.score > 0 {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	var said []domain.ContextTerm
	for _, t := range terms {
		if t.weight == 1 {
			said = append(said, domain.ContextTerm{Word: t.word, Matches: t.df})
		}
	}
	return out, said
}

// named reports the part of the task that is the name or path of a symbol.
func (t Task) named(s domain.Symbol) string {
	file, name, qualified := strings.ToLower(s.File), strings.ToLower(s.Name), strings.ToLower(s.QualifiedName)
	for _, n := range t.names {
		if n == name || strings.HasSuffix(qualified, "."+n) || strings.HasSuffix(qualified, "::"+n) {
			return n
		}
		if strings.Contains(path.Base(n), ".") && (n == file || strings.HasSuffix(file, "/"+n)) {
			return n
		}
	}
	return ""
}

// spread gives a part of the score of the best matches to what they are
// connected with.
func spread(in Input, all map[int64]*candidate, order []*candidate) {
	best := slices.Clone(order)
	sort.SliceStable(best, func(i, j int) bool { return best[i].match > best[j].match })
	byFile := make(map[string]float64)
	for i, c := range best {
		if c.match <= 0 || i >= 60 {
			break
		}
		byFile[c.symbol.File] += c.match
	}
	give := func(id int64, from *candidate, share float64, confidence domain.Confidence, text string) {
		c := all[id]
		if c == nil || c == from {
			return
		}
		if confidence == domain.ConfidenceProbable {
			share *= guessShare
			text = "may " + text
		}
		if c.test && !in.Task.aboutTest {
			share *= testDiscount
		}
		if c.match == 0 && confidence == domain.ConfidenceProbable && c.score == 0 {
			c.confidence = domain.ConfidenceProbable
		} else if confidence == domain.ConfidenceConfirmed {
			c.confidence = confidence
		}
		// Many weak relationships must not add up to a match.
		if gain := from.match * share; gain > 0 {
			for _, r := range c.reasons {
				if r.text == text || strings.HasPrefix(r.text, strings.Fields(text)[0]+" ") && r.weight >= gain {
					return
				}
			}
			c.add(gain, text)
		}
	}
	for i, c := range best {
		if i >= seeds || c.match <= 0 {
			break
		}
		if c.file {
			continue
		}
		into, from := in.Graph.Neighbours(c.symbol.ID)
		busy := 1 / (1 + math.Log1p(float64(len(into))/8)) // Everybody calls a helper.
		for _, e := range from {
			if e.Kind == domain.RelationCalls {
				uses, _ := in.Graph.Neighbours(*e.DstSymbolID)
				give(*e.DstSymbolID, c, calleeShare/(1+math.Log1p(float64(len(uses))/8)), e.Confidence, "used by "+c.symbol.Name)
			} else {
				give(*e.DstSymbolID, c, baseShare, e.Confidence, "extended by "+c.symbol.Name)
			}
		}
		for _, e := range into {
			if e.Kind == domain.RelationCalls {
				give(*e.SrcSymbolID, c, callerShare*busy, e.Confidence, "uses "+c.symbol.Name)
			} else {
				give(*e.SrcSymbolID, c, baseShare*busy, e.Confidence, "extends "+c.symbol.Name)
			}
		}
		if c.symbol.ParentSymbolID != nil {
			give(*c.symbol.ParentSymbolID, c, parentShare, domain.ConfidenceConfirmed, "contains "+c.symbol.Name)
		}
	}
	for _, c := range order {
		if others := byFile[c.symbol.File] - c.match; c.match > 0 && others > 0 {
			c.add(fileShare*others/(1+others/20), "other matches in the same file")
		}
	}
	if in.Together == nil {
		return
	}
	type fileScore struct {
		file  string
		score float64
	}
	var files []fileScore
	for f, s := range byFile {
		files = append(files, fileScore{f, s})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].score > files[j].score || files[i].score == files[j].score && files[i].file < files[j].file
	})
	for _, f := range files[:min(3, len(files))] {
		habits := in.Together(f.file)
		for _, c := range order {
			if share := habits[c.symbol.File]; share > 0 && c.match > 0 {
				c.add(c.match*share*habitShare, "often changed together with "+path.Base(f.file))
			}
		}
	}
}
