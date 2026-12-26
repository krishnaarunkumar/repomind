package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"repomind/internal/domain"
	"repomind/internal/github"
	"repomind/internal/service"
)

// SignIn configures accounts. PublicURL is the address people open, because
// GitHub sends them back to it.
type SignIn struct {
	PublicURL     string
	WebhookSecret string
}

const (
	sessionCookie = "repomind_session"
	loginCookie   = "repomind_login"
	authPath      = "/api/v1/auth"
	callbackPath  = authPath + "/github/callback"
	actorKey      = "actor"
)

func (s *Server) setCookie(c *gin.Context, name, value, path string, age time.Duration) {
	seconds := int(age.Seconds())
	if value == "" {
		seconds = -1
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: name, Value: value, Path: path, MaxAge: seconds, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: strings.HasPrefix(s.signIn.PublicURL, "https://"),
	})
}

func cookie(c *gin.Context, name string) string {
	value, _ := c.Cookie(name)
	return value
}

// authenticate stops requests without a session. Every route that touches a
// workspace runs behind it.
func (s *Server) authenticate(c *gin.Context) {
	who, err := s.service.Session(c.Request.Context(), cookie(c, sessionCookie))
	if err != nil {
		s.respond(c, 0, nil, err)
		c.Abort()
		return
	}
	c.Set(actorKey, who)
}

// actor panics without authenticate, so a route that forgets it fails instead
// of acting for someone.
func actor(c *gin.Context) service.Actor { return c.MustGet(actorKey).(service.Actor) }

type sessionBody struct {
	SignInRequired bool         `json:"sign_in_required"`
	User           *domain.User `json:"user"`
	LocalSources   bool         `json:"local_sources"`
}

func (s *Server) getSession(c *gin.Context) {
	who, err := s.service.Session(c.Request.Context(), cookie(c, sessionCookie))
	var known *service.Error
	if errors.As(err, &known) && known.Kind == service.KindUnauthorized {
		who, err = service.Actor{}, nil
	}
	s.respond(c, http.StatusOK, sessionBody{s.service.SignInRequired(), who.User, s.service.LocalSources(who)}, err)
}

func (s *Server) startSignIn(c *gin.Context) {
	if !s.service.SignInRequired() {
		fail(c, http.StatusNotFound, "sign_in_disabled", "this server has no sign-in")
		return
	}
	// Cookies belong to a host. Starting on 127.0.0.1 and returning to
	// localhost would lose them.
	if public, err := url.Parse(s.signIn.PublicURL); err == nil && c.Request.Host != public.Host {
		c.Redirect(http.StatusFound, s.signIn.PublicURL+authPath+"/github/login")
		return
	}
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	s.setCookie(c, loginCookie, state+"."+verifier, authPath, 10*time.Minute)
	sum := sha256.Sum256([]byte(verifier))
	c.Redirect(http.StatusFound, s.service.SignInURL(s.signIn.PublicURL+callbackPath, state, base64.RawURLEncoding.EncodeToString(sum[:])))
}

func (s *Server) finishSignIn(c *gin.Context) {
	if !s.service.SignInRequired() {
		fail(c, http.StatusNotFound, "sign_in_disabled", "this server has no sign-in")
		return
	}
	state, verifier, _ := strings.Cut(cookie(c, loginCookie), ".")
	s.setCookie(c, loginCookie, "", authPath, 0)
	if c.Query("error") != "" {
		c.Redirect(http.StatusFound, "/?sign_in=cancelled")
		return
	}
	// The state proves that this browser started the sign-in, so nobody can be
	// signed in to another person's account by a link.
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(c.Query("state"))) != 1 {
		c.Redirect(http.StatusFound, "/?sign_in=expired")
		return
	}
	value, expires, err := s.service.SignIn(c.Request.Context(), c.Query("code"), s.signIn.PublicURL+callbackPath, verifier)
	if err != nil {
		s.log.Warn("sign-in failed", "error", err)
		c.Redirect(http.StatusFound, "/?sign_in=failed")
		return
	}
	s.setCookie(c, sessionCookie, value, "/", time.Until(expires))
	c.Redirect(http.StatusFound, "/")
}

func (s *Server) signOut(c *gin.Context) {
	err := s.service.SignOut(c.Request.Context(), cookie(c, sessionCookie))
	s.setCookie(c, sessionCookie, "", "/", 0)
	s.respond(c, http.StatusNoContent, nil, err)
}

func (s *Server) listGitHubRepositories(c *gin.Context) {
	found, err := s.service.GitHubRepositories(c.Request.Context(), actor(c))
	s.respond(c, http.StatusOK, found, err)
}

func (s *Server) listGitHubBranches(c *gin.Context) {
	found, err := s.service.GitHubBranches(c.Request.Context(), actor(c), c.Query("repository"))
	s.respond(c, http.StatusOK, found, err)
}

// receiveWebhook has no session. The signature is the proof, and it covers the
// exact bytes, so it is checked before anything is parsed.
func (s *Server) receiveWebhook(c *gin.Context) {
	if s.signIn.WebhookSecret == "" {
		fail(c, http.StatusNotFound, "webhook_disabled", "this server does not accept webhooks")
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "the request body could not be read")
		return
	}
	if !github.ValidSignature(s.signIn.WebhookSecret, body, c.GetHeader("X-Hub-Signature-256")) {
		fail(c, http.StatusUnauthorized, "invalid_signature", "the signature does not match")
		return
	}
	if c.GetHeader("X-GitHub-Event") != "push" {
		c.Status(http.StatusNoContent)
		return
	}
	var push github.Push
	if err := json.Unmarshal(body, &push); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "the request body is not valid JSON for this operation")
		return
	}
	s.respond(c, http.StatusNoContent, nil, s.service.Pushed(c.Request.Context(), push))
}

// limiter counts requests per caller and minute. It lives in memory, so each
// API process counts for itself.
type limiter struct {
	most int

	mu     sync.Mutex
	window time.Time
	counts map[string]int
}

func newLimiter(most int) *limiter { return &limiter{most: most, counts: make(map[string]int)} }

func (l *limiter) allow(caller string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.window) >= time.Minute {
		l.window = now
		clear(l.counts)
	}
	l.counts[caller]++
	return l.counts[caller] <= l.most
}

func (l *limiter) handle(c *gin.Context) {
	// The address of the connection. Headers can claim any address.
	if !l.allow(c.RemoteIP(), time.Now()) {
		c.Header("Retry-After", "60")
		fail(c, http.StatusTooManyRequests, "too_many_requests", "too many requests; wait a minute")
	}
}
