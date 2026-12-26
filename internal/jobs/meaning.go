package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"repomind/internal/domain"
	"repomind/internal/embed"
	"repomind/internal/indexer"
)

const (
	batchTexts  = 100
	batchTokens = 80_000 // The service takes 120,000 at once from its large models.
)

// UseEmbeddings lets the worker prepare search by meaning for repositories
// whose owner turned it on.
func (w *Worker) UseEmbeddings(m *embed.Meter) { w.embeddings = m }

// saveMeaning makes the vectors that a new index lacks. The index is useful
// without them, so a problem is recorded and shown, and does not fail the job.
func (w *Worker) saveMeaning(ctx context.Context, repo domain.Repo, dir string, rev int64, progress indexer.Progress) error {
	if !repo.Meaning {
		return nil
	}
	if w.embeddings == nil {
		return w.store.SetMeaningNote(ctx, repo.ID, "No embedding service is set up on this server.")
	}
	model := w.embeddings.Model()
	missing, err := w.store.MissingVectors(ctx, repo.ID, rev, model)
	if err != nil {
		return err
	}
	sort.Slice(missing, func(i, j int) bool {
		return missing[i].File < missing[j].File || missing[i].File == missing[j].File && missing[i].ID < missing[j].ID
	})
	done := 0
	note := ""
	for start := 0; start < len(missing); {
		var texts, hashes []string
		tokens, end := 0, start
		lines, file := []string(nil), ""
		for ; end < len(missing) && len(texts) < batchTexts && tokens < batchTokens; end++ {
			s := missing[end]
			if s.File != file {
				lines, file = readLines(dir, s.File), s.File
			}
			text := indexer.MeaningText(s, lines)
			texts, hashes = append(texts, text), append(hashes, indexer.MeaningHash(text))
			tokens += embed.Estimate(text)
		}
		progress("learning meaning", done, len(missing), len(missing))
		vectors, err := w.embeddings.For(ctx, repo.ID, embed.Document, texts)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			w.log.Warn("could not make embeddings", "repository", repo.ID, "error", err)
			note = fmt.Sprintf("Search by meaning covers only part of the code: %d of %d new pieces are missing, because %s.", len(missing)-done, len(missing), reason(err))
			break
		}
		if err := w.store.SaveVectors(ctx, repo.ID, model, hashes, vectors); err != nil {
			return err
		}
		done += len(texts)
		start = end
	}
	if err := w.store.DropOldVectors(ctx, repo.ID, model); err != nil {
		return err
	}
	return w.store.SetMeaningNote(ctx, repo.ID, note)
}

func reason(err error) string {
	for _, known := range []error{embed.ErrLimit, embed.ErrKey, embed.ErrBusy, embed.ErrRefused} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return embed.ErrUnavailable.Error()
}

// readLines reads a file the way the indexer does.
func readLines(dir, name string) []string {
	f, err := os.OpenInRoot(dir, filepath.FromSlash(name))
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		return nil
	}
	return strings.Split(strings.ToValidUTF8(string(raw), "?"), "\n")
}
