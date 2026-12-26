package words

import (
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	for text, want := range map[string]string{
		"parseHTTPRequest": "pars http request", "rate_limit2x": "rat limit", "HTMLReport.run()": "html report run", "a b cd": "cd", "": "",
		"Größe ändern": "größe ändern",
	} {
		if got := strings.Join(Split(text), " "); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestRelatedWordsHaveOneStem(t *testing.T) {
	for _, group := range []string{
		"limit limits limiting limited limiter", "cache caches caching cached", "index indexes indexer indexing", "authenticate authentication authenticating",
		"run running runs runner", "entry entries", "validate validation validator", "connect connection connections", "parse parser parsing",
	} {
		list := strings.Fields(group)
		for _, w := range list {
			if Stem(w) != Stem(list[0]) {
				t.Errorf("%s gives %s, %s gives %s", w, Stem(w), list[0], Stem(list[0]))
			}
		}
	}
	for _, w := range []string{"class", "status", "user", "this", "use"} {
		if len(Stem(w)) < 3 {
			t.Errorf("%s becomes %s", w, Stem(w))
		}
	}
	if got := Set("limit limits other", 1); len(got) != 1 || !slices.Contains([]string{"limit"}, Stem("limits")) {
		t.Errorf("%v", got)
	}
}
