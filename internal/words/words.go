// Package words splits code and sentences into comparable words, so that
// "rate limiting" in a task finds RateLimiter and rate_limit in code.
package words

import (
	"strings"
	"unicode"
)

const (
	shortest = 2
	longest  = 40
)

// Split returns the stems of the words in text, in order and with repeats.
// Identifiers are divided at capitals, digits and signs.
func Split(text string) []string {
	var out []string
	for _, w := range Parts(text) {
		out = append(out, Stem(w))
	}
	return out
}

// Parts is like Split without reducing the words to stems.
func Parts(text string) []string {
	var out []string
	runes := []rune(text)
	start := -1
	flush := func(end int) {
		if start >= 0 && end-start >= shortest && end-start <= longest {
			out = append(out, strings.ToLower(string(runes[start:end])))
		}
		start = -1
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) {
			flush(i)
			continue
		}
		if start >= 0 && unicode.IsUpper(r) {
			// "formFile" begins a word at F, "HTTPServer" at S.
			if unicode.IsLower(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1]) && unicode.IsUpper(runes[i-1]) {
				flush(i)
			}
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(runes))
	return out
}

// Set returns the different stems of text, at most limit of them.
func Set(text string, limit int) map[string]bool {
	out := make(map[string]bool)
	for _, w := range Split(text) {
		if len(out) >= limit {
			break
		}
		out[w] = true
	}
	return out
}

var endings = []string{"ization", "isation", "ations", "ation", "ators", "ator", "ating", "ated", "ates", "ate", "ings", "ing", "ions", "ion", "ment", "ments", "ers", "er", "ors", "or", "ed", "es", "ly", "s", "e"}

// Stem removes common English endings. It is rough on purpose: both sides are
// reduced in the same way, so only equal results matter.
func Stem(w string) string {
	if len(w) < 4 {
		return w
	}
	if s, ok := strings.CutSuffix(w, "ies"); ok && len(s) >= 2 {
		return s + "y"
	}
	if strings.HasSuffix(w, "ss") || strings.HasSuffix(w, "us") || strings.HasSuffix(w, "is") {
		return w
	}
	for _, end := range endings {
		s, ok := strings.CutSuffix(w, end)
		if !ok || len(s) < 3 || !strings.ContainsAny(s, "aeiouy") {
			continue
		}
		if n := len(s); end != "s" && end != "e" && s[n-1] == s[n-2] && !strings.ContainsRune("lsz", rune(s[n-1])) {
			s = s[:n-1] // running, run
		}
		return s
	}
	return w
}
