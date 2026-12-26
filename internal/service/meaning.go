package service

import (
	"context"
	"errors"

	"repomind/internal/contextpack"
	"repomind/internal/domain"
	"repomind/internal/embed"
)

// EnableEmbeddings connects the server with an embedding service. Nothing is
// sent before the owner of a repository turns search by meaning on.
func (s *Service) EnableEmbeddings(m *embed.Meter) { s.embeddings = m }

func (s *Service) ready(repo domain.Repo) domain.Repo {
	repo.Access = domain.AccessOK
	repo.MeaningAvailable = s.embeddings != nil
	return repo
}

// SetMeaning records whether code of a repository may be sent to the embedding
// service. Turning it off deletes the vectors.
func (s *Service) SetMeaning(ctx context.Context, who Actor, id int64, on bool) (domain.Repo, error) {
	repo, err := s.Repository(ctx, who, id)
	if err != nil {
		return repo, err
	}
	if on && s.embeddings == nil {
		return repo, conflict("embeddings_not_configured", "this server has no embedding service")
	}
	if on == repo.Meaning {
		return repo, nil
	}
	note := ""
	if on {
		note = "Index the repository again to prepare search by meaning."
	}
	if err := s.store.SetMeaning(ctx, who.Workspace, id, on, note); err != nil {
		return repo, err
	}
	repo.Meaning, repo.MeaningNote = on, note
	return repo, nil
}

const nearest = 40

// addMeaning looks for code that is close to the task in meaning. When it cannot,
// the pack says so and is made from words alone.
func (s *Service) addMeaning(ctx context.Context, repo domain.Repo, rev domain.Revision, task string, in *contextpack.Input) error {
	if !repo.Meaning || s.embeddings == nil {
		return nil
	}
	vectors, err := s.embeddings.For(ctx, repo.ID, embed.Query, []string{task})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		cause := embed.ErrUnavailable
		for _, known := range []error{embed.ErrLimit, embed.ErrKey, embed.ErrBusy, embed.ErrRefused} {
			if errors.Is(err, known) {
				cause = known
			}
		}
		in.Notes = append(in.Notes, "Search by meaning did not work, because "+cause.Error()+". Only words and relationships were used.")
		return nil
	}
	list, err := s.store.Nearest(ctx, repo.ID, rev.ID, s.embeddings.Model(), vectors[0], nearest)
	if err != nil {
		return err
	}
	if repo.MeaningNote != "" {
		in.Notes = append(in.Notes, repo.MeaningNote)
	}
	in.Meaning = make(map[int64]float64, len(list))
	for i, n := range list {
		if n.Similarity > 0 {
			in.Meaning[n.SymbolID] = 1 / (1 + float64(i)/8) // The order says more than the number.
		}
	}
	return nil
}
