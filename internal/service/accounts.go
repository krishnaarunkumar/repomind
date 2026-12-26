package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"repomind/internal/domain"
	"repomind/internal/github"
	"repomind/internal/store/postgres"
)

// Actor is who an operation is for. The zero value may see nothing.
type Actor struct {
	Workspace int64
	User      *domain.User
	// token is the user's own access to GitHub.
	token string
	// session identifies the row of the session.
	session []byte
}

// Owner acts for the default workspace. It is used when the server has no
// sign-in, and by commands on the server itself.
func Owner() Actor { return Actor{Workspace: postgres.DefaultWorkspace} }

// accessTime is how long an answer from GitHub about access is trusted.
const accessTime = 5 * time.Minute

type hub struct {
	client *github.Client
	cipher cipher.AEAD

	mu     sync.Mutex
	access map[string]time.Time
}

// EnableGitHub turns on sign-in and GitHub repositories. Tokens in the database
// are encrypted with a key derived from the app's key, so a copy of the
// database alone gives no access to GitHub.
func (s *Service) EnableGitHub(client *github.Client, key *rsa.PrivateKey) error {
	secret, err := hkdf.Key(sha256.New, x509.MarshalPKCS1PrivateKey(key), nil, "repomind session tokens", 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return err
	}
	s.hub = &hub{client: client, cipher: aead, access: make(map[string]time.Time)}
	return nil
}

func (s *Service) SignInRequired() bool { return s.hub != nil }

// SignInURL is where the browser goes to sign in.
func (s *Service) SignInURL(callback, state, challenge string) string {
	return s.hub.client.SignInURL(callback, state, challenge)
}

// SignIn finishes a sign-in and returns the value for the session cookie.
func (s *Service) SignIn(ctx context.Context, code, callback, verifier string) (string, time.Time, error) {
	token, err := s.hub.client.Exchange(ctx, code, callback, verifier)
	if err != nil {
		return "", time.Time{}, githubError(err)
	}
	who, err := s.hub.client.User(ctx, token.Value)
	if err != nil {
		return "", time.Time{}, githubError(err)
	}
	if who.ID == 0 || who.Login == "" {
		return "", time.Time{}, githubError(github.ErrUnavailable)
	}
	if who.Name == "" {
		who.Name = who.Login
	}
	user, err := s.store.SignIn(ctx, who.ID, who.Login, who.Name)
	if err != nil {
		return "", time.Time{}, err
	}
	cookie := rand.Text() + rand.Text()
	hash := sha256.Sum256([]byte(cookie))
	// The session is part of the sealed data, so a token cannot be moved to
	// another row.
	sealed := s.hub.cipher.Seal(nil, nil, []byte(token.Value), hash[:])
	return cookie, token.Expires, s.store.CreateSession(ctx, user.ID, hash[:], sealed, token.Expires)
}

var errSignedOut = &Error{KindUnauthorized, "sign_in_required", "sign in to continue"}

// Session returns who a session cookie belongs to.
func (s *Service) Session(ctx context.Context, cookie string) (Actor, error) {
	if s.hub == nil {
		return Owner(), nil
	}
	if cookie == "" {
		return Actor{}, errSignedOut
	}
	hash := sha256.Sum256([]byte(cookie))
	user, sealed, err := s.store.Session(ctx, hash[:])
	if errors.Is(err, domain.ErrNotFound) {
		return Actor{}, errSignedOut
	}
	if err != nil {
		return Actor{}, err
	}
	token, err := s.hub.cipher.Open(nil, nil, sealed, hash[:])
	if err != nil {
		return Actor{}, errSignedOut // The app's key was replaced.
	}
	return Actor{Workspace: user.Workspace, User: &user, token: string(token), session: hash[:]}, nil
}

func (s *Service) SignOut(ctx context.Context, cookie string) error {
	hash := sha256.Sum256([]byte(cookie))
	return s.store.DeleteSession(ctx, hash[:])
}

// LocalSources reports whether who may add directories of the server. Only the
// default workspace may, because they are the files of whoever runs it.
func (s *Service) LocalSources(who Actor) bool {
	return len(s.localRoots) > 0 && who.Workspace == postgres.DefaultWorkspace
}

func githubError(err error) error {
	switch {
	case errors.Is(err, github.ErrNotFound):
		return &Error{KindNotFound, "not_on_github", err.Error()}
	case errors.Is(err, github.ErrUnauthorized):
		return errSignedOut
	case errors.Is(err, github.ErrRateLimited):
		return &Error{KindUnavailable, "github_rate_limited", err.Error()}
	case errors.Is(err, github.ErrUnavailable):
		return &Error{KindUnavailable, "github_unavailable", err.Error()}
	}
	return err
}

// refused also ends the session when GitHub no longer accepts its token, for
// example because the user removed the app. The user can then sign in again.
func (s *Service) refused(ctx context.Context, who Actor, err error) error {
	if errors.Is(err, github.ErrUnauthorized) {
		if err := s.store.DeleteSession(ctx, who.session); err != nil {
			return err
		}
	}
	return githubError(err)
}

// checkAccess asks GitHub whether who may still read a repository. RepoMind
// holds a copy of private code, so having added it once is not enough. When
// GitHub cannot answer, the repository stays closed.
func (s *Service) checkAccess(ctx context.Context, who Actor, repo domain.Repo) error {
	if repo.Provider == domain.ProviderLocal {
		return nil
	}
	if s.hub == nil || who.token == "" {
		return conflict("github_not_configured", "GitHub is not set up on this server")
	}
	sum := sha256.Sum256([]byte(who.token))
	key := string(sum[:]) + strconv.FormatInt(repo.ID, 10)
	s.hub.mu.Lock()
	until := s.hub.access[key]
	s.hub.mu.Unlock()
	if time.Now().Before(until) {
		return nil
	}
	found, err := s.hub.client.Repository(ctx, who.token, repo.Path)
	if err != nil || found.ID != repo.GitHubID {
		if err == nil || errors.Is(err, github.ErrNotFound) {
			return &Error{KindNotFound, "no_access", "GitHub does not give you access to this repository"}
		}
		return s.refused(ctx, who, err)
	}
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	now := time.Now()
	for k, t := range s.hub.access {
		if now.After(t) {
			delete(s.hub.access, k)
		}
	}
	s.hub.access[key] = now.Add(accessTime)
	return nil
}

// GitHubRepository is a repository that the user can add.
type GitHubRepository struct {
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	Added         bool   `json:"added"`
}

type GitHubRepositories struct {
	Repositories []GitHubRepository `json:"repositories"`
	Truncated    bool               `json:"truncated"`
	// InstallURL is where the user chooses what the app may read.
	InstallURL string `json:"install_url"`
}

func (s *Service) requireGitHub(who Actor) error {
	if s.hub == nil || who.token == "" {
		return conflict("github_not_configured", "GitHub is not set up on this server")
	}
	return nil
}

// GitHubRepositories lists what the user shared with the app.
func (s *Service) GitHubRepositories(ctx context.Context, who Actor) (GitHubRepositories, error) {
	out := GitHubRepositories{Repositories: make([]GitHubRepository, 0)}
	if err := s.requireGitHub(who); err != nil {
		return out, err
	}
	var err error
	if out.InstallURL, err = s.hub.client.InstallURL(ctx); err != nil {
		return out, s.refused(ctx, who, err)
	}
	found, more, err := s.hub.client.InstalledRepositories(ctx, who.token)
	if err != nil {
		return out, s.refused(ctx, who, err)
	}
	mine, err := s.store.ListRepos(ctx, who.Workspace)
	if err != nil {
		return out, err
	}
	added := make(map[int64]bool)
	for _, r := range mine {
		added[r.GitHubID] = true
	}
	for _, r := range found {
		out.Repositories = append(out.Repositories, GitHubRepository{r.FullName, r.Private, r.DefaultBranch, added[r.ID]})
	}
	out.Truncated = more
	return out, nil
}

var (
	repositoryName = regexp.MustCompile(`^(?:(?:https://)?github\.com/)?([A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}?)(?:\.git)?/?$`)
	refPattern     = regexp.MustCompile(`^[^\s~^:?*\[\\\x00-\x1f\x7f-]?[^\s~^:?*\[\\\x00-\x1f\x7f]{1,254}$`)
)

func parseRepository(text string) (string, error) {
	m := repositoryName.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil || strings.HasSuffix(m[1], "/.") || strings.HasSuffix(m[1], "/..") {
		return "", invalid("invalid_repository", "enter a GitHub repository as owner/name or as its address")
	}
	return m[1], nil
}

func checkRef(ref string) error {
	if !refPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "-") {
		return invalid("invalid_ref", "enter a branch name or a commit ID")
	}
	return nil
}

type Branches struct {
	Branches      []string `json:"branches"`
	DefaultBranch string   `json:"default_branch"`
	Truncated     bool     `json:"truncated"`
}

func (s *Service) GitHubBranches(ctx context.Context, who Actor, repository string) (Branches, error) {
	if err := s.requireGitHub(who); err != nil {
		return Branches{}, err
	}
	name, err := parseRepository(repository)
	if err != nil {
		return Branches{}, err
	}
	repo, err := s.hub.client.Repository(ctx, who.token, name)
	if err != nil {
		return Branches{}, s.refused(ctx, who, err)
	}
	names, more, err := s.hub.client.Branches(ctx, who.token, repo.FullName)
	return Branches{names, repo.DefaultBranch, more}, s.refused(ctx, who, err)
}

// AddGitHubRepository adds any repository the user can read. An empty ref means
// the default branch.
func (s *Service) AddGitHubRepository(ctx context.Context, who Actor, repository, ref string) (domain.Repo, error) {
	if err := s.requireGitHub(who); err != nil {
		return domain.Repo{}, err
	}
	name, err := parseRepository(repository)
	if err != nil {
		return domain.Repo{}, err
	}
	found, err := s.hub.client.Repository(ctx, who.token, name)
	if err != nil {
		return domain.Repo{}, s.refused(ctx, who, err)
	}
	if ref == "" {
		ref = found.DefaultBranch
	}
	if err := s.checkRefExists(ctx, who, found.FullName, ref); err != nil {
		return domain.Repo{}, err
	}
	_, short, _ := strings.Cut(found.FullName, "/")
	repo, err := s.store.CreateGitHubRepo(ctx, who.Workspace, found.ID, found.FullName, short, ref, found.Private)
	if errors.Is(err, domain.ErrConflict) {
		return repo, conflict("repo_exists", "this repository is already registered")
	}
	repo.Access = domain.AccessOK
	return repo, err
}

func (s *Service) checkRefExists(ctx context.Context, who Actor, fullName, ref string) error {
	if err := checkRef(ref); err != nil {
		return err
	}
	_, err := s.hub.client.Commit(ctx, who.token, fullName, ref)
	if errors.Is(err, github.ErrNotFound) {
		return invalid("unknown_ref", "this repository has no such branch or commit")
	}
	return s.refused(ctx, who, err)
}

// Pushed handles a push event whose signature has been checked.
func (s *Service) Pushed(ctx context.Context, push github.Push) error {
	branch := push.Branch()
	if branch == "" || push.Repository.ID == 0 {
		return nil
	}
	return s.store.MarkPushed(ctx, push.Repository.ID, branch)
}
