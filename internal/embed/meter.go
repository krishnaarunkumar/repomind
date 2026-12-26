package embed

import (
	"context"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// ErrLimit means that the tokens of this month are used up.
var ErrLimit = errors.New("the monthly limit for embeddings is reached")

type Usage interface {
	EmbeddedTokens(ctx context.Context) (int, error)
	RecordEmbedding(ctx context.Context, repoID int64, model, kind string, tokens int) error
}

// Meter counts what is sent and stops at a monthly limit. Several processes
// share the count, so together they can pass it by a request each.
type Meter struct {
	Provider
	usage Usage
	limit int
}

func NewMeter(p Provider, usage Usage, monthly int) *Meter {
	return &Meter{Provider: p, usage: usage, limit: monthly}
}

// For embeds texts of a repository.
func (m *Meter) For(ctx context.Context, repoID int64, kind Kind, texts []string) ([][]float32, error) {
	used, err := m.usage.EmbeddedTokens(ctx)
	if err != nil {
		return nil, err
	}
	expected := 0
	for _, t := range texts {
		expected += Estimate(t)
	}
	if used+expected > m.limit {
		return nil, fmt.Errorf("%w (%d of %d tokens used)", ErrLimit, used, m.limit)
	}
	vectors, tokens, err := m.Embed(ctx, kind, texts)
	if tokens > 0 { // Also when the answer was of no use.
		if recordErr := m.usage.RecordEmbedding(context.WithoutCancel(ctx), repoID, m.Model(), string(kind), tokens); recordErr != nil {
			return nil, recordErr
		}
	}
	return vectors, err
}

// Estimate guesses the tokens of a text, rather too many than too few.
func Estimate(text string) int { return int(math.Ceil(float64(utf8.RuneCountInString(text)) / 3)) }
