package ethol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

var ErrUnauthorized = errors.New("unauthorized: session expired")

// unauthorizedStatus wraps non-nil HTTP status failures of auth endpoints in
// ErrUnauthorized so callers can detect auth problems via errors.Is instead of
// string matching.
func unauthorizedStatus(status int, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: %w", ErrUnauthorized, err)
	}
	return err
}

type sessionRefresher interface {
	EnsureSession(context.Context) error
	MarkSessionExpired()
}

func withAuthRetry[T any](ctx context.Context, auth sessionRefresher, fn func() (T, error)) (T, error) {
	val, err := fn()
	if errors.Is(err, ErrUnauthorized) && auth != nil {
		auth.MarkSessionExpired()
		if reErr := auth.EnsureSession(ctx); reErr == nil {
			return fn()
		}
	}
	return val, err
}

type UserInfo struct {
	Nomor  int    `json:"nomor"`
	Nama   string `json:"nama"`
	NipNrp string `json:"nipnrp"`
}

type AuthManager struct {
	mu          sync.Mutex
	refreshMu   sync.Mutex
	client      *http.Client
	baseURL     string
	username    string
	password    string
	user        *UserInfo
	lastLogin   time.Time
	sessionPath string
	sessionNRP  string
}

const sessionRefreshInterval = 5 * time.Minute

func NewAuthManager(client *http.Client, baseURL, username, password string) *AuthManager {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &AuthManager{
		client:   client,
		baseURL:  strings.TrimRight(baseURL, "/"),
		username: username,
		password: password,
	}
}

func (a *AuthManager) LoadSession(path string) error {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	a.sessionPath = path
	nrp, err := LoadCookies(a.client.Jar, path, []string{a.baseURL, a.baseURL + "/api"}, a.username)
	a.sessionNRP = nrp
	return err
}

func (a *AuthManager) saveSession() {
	if a.sessionPath == "" {
		return
	}
	a.sessionNRP = a.User().NipNrp
	if err := SaveCookies(a.client.Jar, a.sessionPath, []string{a.baseURL, a.baseURL + "/api"}, a.username, a.sessionNRP); err != nil {
		slog.Warn("Failed to persist session cookies", "error", err)
	}
}

func (a *AuthManager) User() *UserInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.user == nil {
		return nil
	}
	user := *a.user
	return &user
}

func (a *AuthManager) Login(ctx context.Context) (*UserInfo, error) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	return a.loginLocked(ctx)
}

func (a *AuthManager) allowedCAS(u *url.URL) bool {
	if u.User != nil {
		return false
	}
	if u.Scheme == "https" && (u.Host == "login.pens.ac.id" || u.Host == "online.mis.pens.ac.id") {
		return true
	}
	return (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1") && a.baseURL == u.Scheme+"://"+u.Host
}

func (a *AuthManager) loginLocked(ctx context.Context) (*UserInfo, error) {
	slog.Info("Starting CAS SSO authentication")

	// 1. GET cas-redirect
	redirURL := a.baseURL + "/api/auth/cas-redirect"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, redirURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create redirect req: %w", err)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch cas redirect: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cas redirect failed: HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	devLog("CAS redirect success", "host", resp.Request.URL.Hostname())

	// 2. Stream-parse CAS form id="fm1"
	actionRel, formValues, err := extractCASForm(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("parse cas login form: %w", err)
	}
	devLog("CAS form parsed", "field_count", len(formValues))

	postURL, err := resp.Request.URL.Parse(actionRel)
	if err != nil {
		return nil, errors.New("invalid CAS action URL")
	}

	if !a.allowedCAS(resp.Request.URL) || !a.allowedCAS(postURL) {
		return nil, errors.New("untrusted CAS form destination")
	}
	// Fill form fields
	formValues.Set("username", a.username)
	formValues.Set("password", a.password)
	formValues.Set("_eventId", "submit")
	formValues.Set("submit", "LOGIN")

	// 3. POST credentials
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL.String(), strings.NewReader(formValues.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create cas post req: %w", err)
	}
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	loginClient := *a.client
	loginClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 || (next.Method == http.MethodPost && !a.allowedCAS(next.URL)) {
			return errors.New("rejected CAS redirect")
		}
		return nil
	}
	postResp, err := loginClient.Do(postReq)
	if err != nil {
		return nil, fmt.Errorf("CAS credential request failed: %w", err)
	}
	defer postResp.Body.Close()
	_, _ = io.Copy(io.Discard, postResp.Body)

	if postResp.StatusCode >= http.StatusBadRequest {
		return nil, unauthorizedStatus(postResp.StatusCode, "cas submit failed: HTTP %d (%s)", postResp.StatusCode, http.StatusText(postResp.StatusCode))
	}
	devLog("CAS credentials submitted", "status", postResp.StatusCode)

	// 4. Validate token
	user, err := a.fetchUserInfo(ctx)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	a.user = user
	a.lastLogin = time.Now()
	a.mu.Unlock()

	a.saveSession()
	slog.Info("Authentication successful", "user_present", user.Nama != "")
	return user, nil
}

func (a *AuthManager) fetchUserInfo(ctx context.Context) (*UserInfo, error) {
	valURL := a.baseURL + "/api/auth/validasi-token"
	valReq, err := http.NewRequestWithContext(ctx, http.MethodGet, valURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create validate token req: %w", err)
	}

	valResp, err := a.client.Do(valReq)
	if err != nil {
		return nil, fmt.Errorf("validate token request: %w", err)
	}
	defer valResp.Body.Close()

	if valResp.StatusCode != http.StatusOK {
		return nil, unauthorizedStatus(valResp.StatusCode, "token validation failed: HTTP %d", valResp.StatusCode)
	}

	var user UserInfo
	if err := json.NewDecoder(io.LimitReader(valResp.Body, 64*1024)).Decode(&user); err != nil {
		return nil, fmt.Errorf("decode user info: %w", err)
	}
	if user.Nomor <= 0 || strings.TrimSpace(user.NipNrp) == "" || strings.TrimSpace(user.Nama) == "" {
		return nil, errors.New("missing authenticated identity")
	}
	login, _, _ := strings.Cut(a.username, "@")
	if login != "" && strings.Trim(login, "0123456789") == "" && login != user.NipNrp {
		return nil, errors.New("authenticated account mismatch")
	}
	devLog("CAS token validated", "user_present", user.Nama != "", "identifier_present", user.NipNrp != "")
	return &user, nil
}

// RestoreSession validates persisted session cookies and populates user info
// without a full CAS login. It returns an error when the session is invalid.
func (a *AuthManager) RestoreSession(ctx context.Context) (*UserInfo, error) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	user, err := a.fetchUserInfo(ctx)
	if err != nil {
		return nil, err
	}
	login, _, _ := strings.Cut(a.username, "@")
	if a.sessionNRP != "" {
		login = a.sessionNRP
	}
	if !strings.EqualFold(login, user.NipNrp) {
		return nil, errors.New("session account mismatch")
	}
	a.mu.Lock()
	a.user = user
	a.lastLogin = time.Now()
	a.mu.Unlock()
	a.saveSession()
	devLog("Session restored from persisted cookies", "user_present", user.Nama != "")
	return user, nil
}

type cookieResetter interface {
	Reset() error
}

// Relogin forces re-authentication with CAS SSO, resetting session cookies and user info.
func (a *AuthManager) Relogin(ctx context.Context) (*UserInfo, error) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	a.mu.Lock()
	if a.client != nil && a.client.Jar != nil {
		cr, ok := a.client.Jar.(cookieResetter)
		if !ok {
			a.mu.Unlock()
			return nil, errors.New("cookie jar does not support reset")
		}
		if err := cr.Reset(); err != nil {
			a.mu.Unlock()
			return nil, fmt.Errorf("reset cookie jar: %w", err)
		}
	}
	a.user = nil
	a.lastLogin = time.Time{}
	a.mu.Unlock()

	return a.loginLocked(ctx)
}

func (a *AuthManager) EnsureSession(ctx context.Context) error {
	start := time.Now()
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	a.mu.Lock()
	hasUser := a.user != nil
	last := a.lastLogin
	a.mu.Unlock()

	if hasUser && start.Sub(last) < sessionRefreshInterval {
		return nil
	}

	if !hasUser {
		_, err := a.loginLocked(ctx)
		return err
	}

	refreshURL := a.baseURL + "/api/auth/refresh"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshURL, nil)
	if err != nil {
		return fmt.Errorf("create refresh req: %w", err)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("refresh session: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode == http.StatusOK {
		devLog("Session refresh success", "status", resp.StatusCode)
		a.mu.Lock()
		a.lastLogin = time.Now()
		a.mu.Unlock()
		a.saveSession()
		return nil
	}
	devLog("Session refresh returned non-200", "status", resp.StatusCode)

	if resp.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("refresh session failed: HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	// 4xx: session expired or invalid, re-authenticate via full login
	_, err = a.loginLocked(ctx)
	return err
}

// MarkSessionExpired forces the next EnsureSession call to refresh authentication.
func (a *AuthManager) MarkSessionExpired() {
	a.mu.Lock()
	a.lastLogin = time.Time{}
	a.mu.Unlock()
}

func extractCASForm(r io.Reader) (string, url.Values, error) {
	z := html.NewTokenizer(r)
	var (
		inForm bool
		action string
		values = make(url.Values)
	)

	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if err := z.Err(); errors.Is(err, io.EOF) {
				if action == "" && len(values) == 0 {
					return "", nil, errors.New("CAS form fm1 not found")
				}
				return action, values, nil
			}
			return "", nil, z.Err()

		case html.StartTagToken, html.SelfClosingTagToken:
			tagName, _ := z.TagName()
			if !inForm && bytes.Equal(tagName, []byte("form")) {
				var isFM1 bool
				var formAction string
				for {
					key, val, more := z.TagAttr()
					if bytes.Equal(key, []byte("id")) && bytes.Equal(val, []byte("fm1")) {
						isFM1 = true
					}
					if bytes.Equal(key, []byte("action")) {
						formAction = string(val)
					}
					if !more {
						break
					}
				}
				if isFM1 {
					inForm = true
					action = formAction
				}
			} else if inForm && bytes.Equal(tagName, []byte("input")) {
				var name, val string
				for {
					key, value, more := z.TagAttr()
					if bytes.Equal(key, []byte("name")) {
						name = string(value)
					}
					if bytes.Equal(key, []byte("value")) {
						val = string(value)
					}
					if !more {
						break
					}
				}
				if name != "" {
					values.Set(name, val)
				}
			}

		case html.EndTagToken:
			tagName, _ := z.TagName()
			if inForm && bytes.Equal(tagName, []byte("form")) {
				return action, values, nil
			}
		}
	}
}
