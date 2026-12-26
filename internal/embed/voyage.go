// Package embed turns text into vectors whose distance reflects meaning. The
// text leaves this server, so nothing here runs unless a key is set and the
// owner of a repository agreed.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Dimensions is the length of every vector, and of the column that holds it.
const Dimensions = 1024

type Kind string

const (
	Document Kind = "document" // Code that is searched.
	Query    Kind = "query"
)

// Provider is a service that makes vectors.
type Provider interface {
	Model() string
	// Embed returns a vector for each text, and how many tokens were charged.
	Embed(ctx context.Context, kind Kind, texts []string) ([][]float32, int, error)
}

var (
	ErrKey         = errors.New("the embedding service does not accept the key")
	ErrBusy        = errors.New("the embedding service has too many requests at the moment")
	ErrUnavailable = errors.New("the embedding service did not answer")
	ErrRefused     = errors.New("the embedding service did not accept the text")
)

const (
	voyageURL   = "https://api.voyageai.com/v1/embeddings"
	attempts    = 4
	maxAnswer   = 64 << 20
	callTimeout = 60 * time.Second
)

// Voyage uses the service of Voyage AI.
type Voyage struct {
	key, model, url string
	wait            time.Duration // Before the second attempt; doubled each time.
	http            *http.Client
}

func NewVoyage(key, model string) *Voyage {
	return &Voyage{key: key, model: model, url: voyageURL, wait: time.Second, http: &http.Client{
		Timeout: callTimeout,
		// The key and the code must not follow to another address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// At sends requests to another address. Tests use it.
func (v *Voyage) At(url string, wait time.Duration) *Voyage {
	v.url, v.wait = url, wait
	return v
}

func (v *Voyage) Model() string { return v.model }

func (v *Voyage) Embed(ctx context.Context, kind Kind, texts []string) ([][]float32, int, error) {
	if len(texts) == 0 {
		return nil, 0, nil
	}
	body, err := json.Marshal(map[string]any{
		"input": texts, "model": v.model, "input_type": kind, "truncation": true, "output_dimension": Dimensions,
	})
	if err != nil {
		return nil, 0, err
	}
	var answer struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	wait := v.wait
	for n := 1; ; n++ {
		err = v.send(ctx, body, &answer)
		if err == nil || n == attempts || !errors.Is(err, ErrBusy) && !errors.Is(err, ErrUnavailable) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
	if err != nil {
		return nil, 0, err
	}
	out := make([][]float32, len(texts))
	for _, d := range answer.Data {
		if d.Index < 0 || d.Index >= len(out) || out[d.Index] != nil || len(d.Embedding) != Dimensions {
			return nil, answer.Usage.TotalTokens, ErrUnavailable
		}
		out[d.Index] = d.Embedding
	}
	if len(answer.Data) != len(texts) {
		return nil, answer.Usage.TotalTokens, ErrUnavailable
	}
	return out, answer.Usage.TotalTokens, nil
}

func (v *Voyage) send(ctx context.Context, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, bytes.NewReader(body))
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+v.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := v.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrUnavailable // The cause could contain the address, not the key, but helps nobody.
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
		if json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out) != nil {
			return ErrUnavailable
		}
		return nil
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden:
		return ErrKey
	case res.StatusCode == http.StatusTooManyRequests:
		return ErrBusy
	case res.StatusCode == http.StatusBadRequest:
		var problem struct {
			Detail string `json:"detail"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&problem)
		detail := strings.Join(strings.Fields(problem.Detail), " ")
		return fmt.Errorf("%w: %.200s", ErrRefused, detail)
	}
	return ErrUnavailable
}
