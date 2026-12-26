// Package github talks to GitHub as a GitHub App. It reads repositories and
// never writes to them.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The text of these errors is shown to users. Errors from the HTTP client are
// never passed on, because their text contains URLs with temporary tokens.
var (
	ErrNotFound     = errors.New("GitHub has no such repository, branch or commit, or does not allow access to it")
	ErrUnauthorized = errors.New("GitHub no longer accepts this sign-in")
	ErrRateLimited  = errors.New("GitHub's request limit is used up; try again later")
	ErrUnavailable  = errors.New("GitHub could not be reached or gave an unexpected answer")
)

const (
	callTimeout = 15 * time.Second
	maxAnswer   = 16 << 20
	perPage     = 100
	maxPages    = 10
)

type Config struct {
	AppID        string
	ClientID     string
	ClientSecret string
	Key          *rsa.PrivateKey
	// APIURL and WebURL are GitHub's own unless a test replaces them.
	APIURL string
	WebURL string
}

type Client struct {
	cfg  Config
	http *http.Client

	mu   sync.Mutex
	slug string
}

func New(cfg Config) *Client {
	if cfg.APIURL == "" {
		cfg.APIURL = "https://api.github.com"
	}
	if cfg.WebURL == "" {
		cfg.WebURL = "https://github.com"
	}
	api, _ := url.Parse(cfg.APIURL)
	return &Client{cfg: cfg, http: &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Archives are served by codeload. No answer can send RepoMind elsewhere.
		if len(via) >= 5 || req.URL.Scheme != api.Scheme || (req.URL.Host != api.Host && req.URL.Host != "codeload.github.com") {
			return errors.New("refused redirect")
		}
		return nil
	}}}
}

// ReadKey loads the private key that GitHub generated for the app.
func ReadKey(path string) (*rsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("%w; docs/GITHUB.md explains how to let the containers read it", err)
	}
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("the file is not a PEM private key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("the file does not contain a valid private key")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the private key is not an RSA key")
	}
	return key, nil
}

type User struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
}

type Repository struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
}

// Token is a user's access to GitHub. It allows only what both the user and
// the app may do.
type Token struct {
	Value   string
	Expires time.Time
}

// SignInURL is where a user approves the app. challenge is the PKCE challenge.
func (c *Client) SignInURL(callback, state, challenge string) string {
	return c.cfg.WebURL + "/login/oauth/authorize?" + url.Values{
		"client_id": {c.cfg.ClientID}, "redirect_uri": {callback}, "state": {state},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}.Encode()
}

// Exchange turns the code from a sign-in into a token.
func (c *Client) Exchange(ctx context.Context, code, callback, verifier string) (Token, error) {
	form := url.Values{
		"client_id": {c.cfg.ClientID}, "client_secret": {c.cfg.ClientSecret}, "code": {code},
		"redirect_uri": {callback}, "code_verifier": {verifier},
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.WebURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return Token{}, ErrUnavailable
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&out) != nil {
		return Token{}, ErrUnavailable
	}
	// GitHub answers 200 with an error field for a wrong or used code.
	if out.AccessToken == "" {
		return Token{}, ErrUnauthorized
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = int64((8 * time.Hour).Seconds())
	}
	return Token{Value: out.AccessToken, Expires: time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)}, nil
}

func (c *Client) User(ctx context.Context, token string) (User, error) {
	var u User
	err := c.get(ctx, "/user", token, &u)
	return u, err
}

// InstalledRepositories lists what the user shared with the app. The second
// result is true when there are more than could be read.
func (c *Client) InstalledRepositories(ctx context.Context, token string) ([]Repository, bool, error) {
	repos := make([]Repository, 0)
	more := false
	for page := 1; ; page++ {
		var found struct {
			Installations []struct {
				ID int64 `json:"id"`
			} `json:"installations"`
		}
		if err := c.get(ctx, fmt.Sprintf("/user/installations?per_page=%d&page=%d", perPage, page), token, &found); err != nil {
			return nil, false, err
		}
		for _, in := range found.Installations {
			for p := 1; ; p++ {
				var list struct {
					Repositories []Repository `json:"repositories"`
				}
				path := fmt.Sprintf("/user/installations/%d/repositories?per_page=%d&page=%d", in.ID, perPage, p)
				if err := c.get(ctx, path, token, &list); err != nil {
					return nil, false, err
				}
				repos = append(repos, list.Repositories...)
				if len(list.Repositories) < perPage {
					break
				}
				if p == maxPages {
					more = true
					break
				}
			}
		}
		if len(found.Installations) < perPage {
			break
		}
		if page == maxPages {
			more = true
			break
		}
	}
	slices.SortFunc(repos, func(a, b Repository) int {
		return strings.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName))
	})
	return repos, more, nil
}

// Repository reads a repository with the access of token.
func (c *Client) Repository(ctx context.Context, token, fullName string) (Repository, error) {
	var r Repository
	err := c.get(ctx, "/repos/"+escape(fullName), token, &r)
	return r, err
}

// Branches lists branch names. The second result is true when there are more.
func (c *Client) Branches(ctx context.Context, token, fullName string) ([]string, bool, error) {
	names := make([]string, 0)
	for page := 1; page <= maxPages; page++ {
		var list []struct {
			Name string `json:"name"`
		}
		if err := c.get(ctx, fmt.Sprintf("/repos/%s/branches?per_page=%d&page=%d", escape(fullName), perPage, page), token, &list); err != nil {
			return nil, false, err
		}
		for _, b := range list {
			names = append(names, b.Name)
		}
		if len(list) < perPage {
			return names, false, nil
		}
	}
	return names, true, nil
}

// Commit returns the full ID of a branch or commit.
func (c *Client) Commit(ctx context.Context, token, fullName, ref string) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	err := c.get(ctx, "/repos/"+escape(fullName)+"/commits/"+escape(ref)+"?per_page=1", token, &out)
	if err == nil && !validSHA(out.SHA) {
		err = ErrUnavailable
	}
	return out.SHA, err
}

// File returns a file at a commit.
func (c *Client) File(ctx context.Context, token, fullName, path, commit string) ([]byte, error) {
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := c.get(ctx, "/repos/"+escape(fullName)+"/contents/"+escape(path)+"?ref="+url.QueryEscape(commit), token, &out); err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return nil, ErrNotFound // Larger than 1 MB, or not a file.
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return nil, ErrUnavailable
	}
	return raw, nil
}

func validSHA(s string) bool {
	return len(s) >= 40 && strings.Trim(s, "0123456789abcdef") == ""
}

// InstallURL is where a user chooses the repositories the app may read.
func (c *Client) InstallURL(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slug == "" {
		jwt, err := c.jwt()
		if err != nil {
			return "", err
		}
		var app struct {
			Slug string `json:"slug"`
		}
		if err := c.get(ctx, "/app", jwt, &app); err != nil {
			return "", err
		}
		c.slug = app.Slug
	}
	return c.cfg.WebURL + "/apps/" + url.PathEscape(c.slug) + "/installations/new", nil
}

// repositoryToken returns a token that can only read the contents of one
// repository, or an empty one when the app is not installed there. A public
// repository can be read without a token.
func (c *Client) repositoryToken(ctx context.Context, fullName string, id int64) (string, error) {
	jwt, err := c.jwt()
	if err != nil {
		return "", err
	}
	var installation struct {
		ID int64 `json:"id"`
	}
	err = c.get(ctx, "/repos/"+escape(fullName)+"/installation", jwt, &installation)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var token struct {
		Token string `json:"token"`
	}
	err = c.call(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installation.ID), jwt,
		map[string]any{"repository_ids": []int64{id}, "permissions": map[string]string{"contents": "read"}}, &token)
	return token.Token, err
}

// jwt proves to GitHub that this is the app. It is valid for minutes.
func (c *Client) jwt() (string, error) {
	now := time.Now().Unix()
	encode := base64.RawURLEncoding.EncodeToString
	claims, err := json.Marshal(map[string]any{"iat": now - 60, "exp": now + 540, "iss": c.cfg.AppID})
	if err != nil {
		return "", err
	}
	text := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	sum := sha256.Sum256([]byte(text))
	signature, err := rsa.SignPKCS1v15(rand.Reader, c.cfg.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("the GitHub App key cannot sign")
	}
	return text + "." + encode(signature), nil
}

func (c *Client) get(ctx context.Context, path, token string, out any) error {
	return c.call(ctx, http.MethodGet, path, token, nil, out)
}

func (c *Client) call(ctx context.Context, method, path, token string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.send(ctx, method, path, token, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out) != nil {
		return ErrUnavailable
	}
	return nil
}

// send returns only successful answers; the caller closes the body.
func (c *Client) send(ctx context.Context, method, path, token string, body any) (*http.Response, error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.APIURL+path, payload)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "repomind")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	limited := res.Header.Get("X-RateLimit-Remaining") == "0" || res.Header.Get("Retry-After") != ""
	switch {
	case res.StatusCode == http.StatusTooManyRequests, res.StatusCode == http.StatusForbidden && limited:
		return nil, ErrRateLimited
	case res.StatusCode == http.StatusUnauthorized:
		return nil, ErrUnauthorized
	case slices.Contains([]int{403, 404, 409, 422, 451}, res.StatusCode):
		return nil, ErrNotFound // 409 is an empty repository, 422 an unknown ref.
	}
	return nil, ErrUnavailable
}

// escape keeps the slashes that separate path segments.
func escape(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// ValidSignature checks that a webhook was sent by someone who knows secret.
func ValidSignature(secret string, body []byte, header string) bool {
	given, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(given, mac.Sum(nil))
}

// Push is the part of a push event that RepoMind uses.
type Push struct {
	Ref        string     `json:"ref"`
	Deleted    bool       `json:"deleted"`
	Repository Repository `json:"repository"`
}

// Branch is the branch that was pushed, or empty for a tag or a deletion.
func (p Push) Branch() string {
	branch, ok := strings.CutPrefix(p.Ref, "refs/heads/")
	if !ok || p.Deleted {
		return ""
	}
	return branch
}
