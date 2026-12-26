package github

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Limits for one download. An archive can grow a thousandfold when unpacked, so
// the unpacked size is limited too.
type Limits struct {
	Archive  int64
	Unpacked int64
	Entries  int
	// File is the most that is written of one file. One byte more is kept, so
	// that the scanner can report the file as too large.
	File int64
}

func DefaultLimits(maxFileBytes int64) Limits {
	return Limits{Archive: 1 << 30, Unpacked: 4 << 30, Entries: 500_000, File: maxFileBytes}
}

var ErrTooLarge = errors.New("the repository is too large to download")

// Download writes the files of a branch or commit into dir and returns the
// commit. id guards against another repository that took over the name. Only
// files that keep accepts are written.
//
// GitHub's archive replaces a clone: no Git runs, and links, hooks and
// repository settings never reach the disk.
func (c *Client) Download(ctx context.Context, fullName string, id int64, ref, dir string, keep func(string) bool, limits Limits) (string, error) {
	token, err := c.repositoryToken(ctx, fullName, id)
	if err != nil {
		return "", err
	}
	repo, err := c.Repository(ctx, token, fullName)
	if err != nil {
		return "", err
	}
	if repo.ID != id {
		return "", errors.New("another repository now has this name on GitHub; remove this one and add it again")
	}
	commit, err := c.Commit(ctx, token, repo.FullName, ref)
	if err != nil {
		return "", err
	}
	res, err := c.send(ctx, http.MethodGet, "/repos/"+escape(repo.FullName)+"/tarball/"+commit, token, nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	return commit, unpack(ctx, res.Body, dir, keep, limits)
}

// limited fails, instead of ending quietly, when more than left bytes are read.
type limited struct {
	r    io.Reader
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

func unpack(ctx context.Context, archive io.Reader, dir string, keep func(string) bool, limits Limits) error {
	// Every write goes through root, which refuses to leave dir.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	broken := func(err error) error {
		switch {
		case errors.Is(err, ErrTooLarge):
			return ErrTooLarge
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, new(*fs.PathError)):
			return fmt.Errorf("unpack the repository: %w", err) // Such as a full disk.
		}
		return errors.New("the download from GitHub was incomplete or damaged")
	}
	zip, err := gzip.NewReader(&limited{archive, limits.Archive})
	if err != nil {
		return broken(err)
	}
	files := tar.NewReader(&limited{zip, limits.Unpacked})
	for entries := 0; ; entries++ {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return broken(err)
		}
		if entries >= limits.Entries {
			return ErrTooLarge
		}
		if header.Typeflag != tar.TypeReg {
			continue // Directories are made when needed. Links are never followed.
		}
		// The archive puts everything into one directory named after the commit.
		// Git never writes a path with "..", so one that has it is an attack.
		_, name, ok := strings.Cut(header.Name, "/")
		if !ok || name != path.Clean(name) || !filepath.IsLocal(filepath.FromSlash(name)) || !keep(name) {
			continue
		}
		name = filepath.FromSlash(name)
		if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return fmt.Errorf("unpack the repository: %w", err)
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return fmt.Errorf("unpack the repository: %w", err)
		}
		_, err = io.Copy(f, io.LimitReader(files, limits.File+1))
		if closeErr := f.Close(); closeErr != nil && err == nil {
			return fmt.Errorf("unpack the repository: %w", closeErr)
		}
		if err != nil {
			return broken(err)
		}
	}
}
