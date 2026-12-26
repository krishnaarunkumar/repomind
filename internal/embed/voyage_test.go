package embed

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVoyage(t *testing.T) {
	var seen map[string]any
	calls := 0
	answer := func(w http.ResponseWriter, n int) { w.WriteHeader(n) }
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("the key is missing")
		}
		seen = nil
		_ = json.NewDecoder(r.Body).Decode(&seen)
		answer(w, calls)
	}))
	defer s.Close()
	v := NewVoyage("secret", "voyage-code-4").At(s.URL, time.Millisecond)
	good := func(w http.ResponseWriter, _ int) {
		one, two := make([]float32, Dimensions), make([]float32, Dimensions)
		one[0], two[0] = 1, 2
		// The order of the answer is not the order of the question.
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 1, "embedding": two}, map[string]any{"index": 0, "embedding": one}}, "usage": map[string]int{"total_tokens": 7}})
	}
	answer = good
	got, tokens, err := v.Embed(t.Context(), Document, []string{"a", "b"})
	if err != nil || tokens != 7 || got[0][0] != 1 || got[1][0] != 2 {
		t.Fatalf("%v %d", err, tokens)
	}
	if seen["input_type"] != "document" || seen["model"] != "voyage-code-4" || seen["output_dimension"] != float64(Dimensions) {
		t.Fatalf("request: %v", seen)
	}
	for _, tt := range []struct {
		status, calls int
		want          error
	}{{401, 1, ErrKey}, {400, 1, ErrRefused}, {429, attempts, ErrBusy}, {503, attempts, ErrUnavailable}, {302, attempts, ErrUnavailable}} {
		calls = 0
		answer = func(w http.ResponseWriter, _ int) {
			w.Header().Set("Location", "https://example.com/")
			w.WriteHeader(tt.status)
		}
		if _, _, err := v.Embed(t.Context(), Query, []string{"a"}); !errors.Is(err, tt.want) || calls != tt.calls {
			t.Errorf("status %d: %v after %d calls", tt.status, err, calls)
		}
	}
	calls = 0
	answer = func(w http.ResponseWriter, n int) {
		if n < 3 {
			w.WriteHeader(429)
			return
		}
		good(w, n)
	}
	if _, _, err := v.Embed(t.Context(), Query, []string{"a", "b"}); err != nil || calls != 3 {
		t.Errorf("after two refusals: %v, %d calls", err, calls)
	}
	answer = good // Two vectors for one text.
	if _, _, err := v.Embed(t.Context(), Query, []string{"a"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a wrong number of vectors: %v", err)
	}
}
