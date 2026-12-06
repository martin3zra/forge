package session

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// memStore is an in-memory SessionStore for tests.
type memStore struct {
	mu       sync.Mutex
	sessions map[string]*Session
}

func newMemStore() *memStore { return &memStore{sessions: map[string]*Session{}} }

func (s *memStore) read(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id], nil
}

func (s *memStore) write(session *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[session.Id] = session
	return nil
}

func (s *memStore) destroy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
	return nil
}

func (s *memStore) gc(time.Duration, time.Duration) error { return nil }

func testManager(store SessionStore) *SessionManager {
	return &SessionManager{
		store:              store,
		idleExpiration:     time.Hour,
		absoluteExpiration: 24 * time.Hour,
		cookieName:         "sess",
		httpOnly:           true,
	}
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// visit runs one GET and returns the session cookie and the XSRF cookie.
func visit(t *testing.T, h http.Handler, sessCookie *http.Cookie) (*http.Cookie, *http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if sessCookie != nil {
		req.AddCookie(sessCookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	sess, xsrf := cookieNamed(rec, "sess"), cookieNamed(rec, XSRFCookieName)
	if sess == nil || xsrf == nil {
		t.Fatalf("missing cookies: sess=%v xsrf=%v", sess, xsrf)
	}
	return sess, xsrf
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestXSRFCookieCarriesTheSessionToken(t *testing.T) {
	store := newMemStore()
	m := testManager(store)
	h := m.Handle(okHandler())

	sess, xsrf := visit(t, h, nil)
	if xsrf.HttpOnly {
		t.Error("XSRF-TOKEN must be readable by the page")
	}
	if xsrf.SameSite != http.SameSiteLaxMode || xsrf.Path != "/" {
		t.Errorf("XSRF-TOKEN SameSite=%v Path=%q", xsrf.SameSite, xsrf.Path)
	}
	stored, _ := store.read(sess.Value)
	if stored == nil || stored.Get("csrf_token") != xsrf.Value {
		t.Fatalf("cookie %q doesn't match the stored token", xsrf.Value)
	}
}

func TestXSRFCookieFollowsRotation(t *testing.T) {
	store := newMemStore()
	m := testManager(store)
	h := m.Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rotate" {
			if err := m.Migrate(GetSession(r)); err != nil {
				t.Fatal(err)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	sess, before := visit(t, h, nil)

	req := httptest.NewRequest(http.MethodGet, "/rotate", nil)
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	after := cookieNamed(rec, XSRFCookieName)
	if after == nil || after.Value == before.Value {
		t.Fatalf("XSRF-TOKEN didn't rotate: before %q, after %v", before.Value, after)
	}
}

func TestCSRFTokenSources(t *testing.T) {
	post := func(header map[string]string) func(token string) *http.Request {
		return func(token string) *http.Request {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			for k, v := range header {
				if v == "" {
					v = token
				}
				req.Header.Set(k, v)
			}
			return req
		}
	}
	cases := map[string]func(token string) *http.Request{
		"form field": func(token string) *http.Request {
			body := url.Values{"csrf_token": {token}}.Encode()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return req
		},
		"X-CSRF-Token":  post(map[string]string{"X-CSRF-Token": ""}),
		"X-XSRF-TOKEN":  post(map[string]string{"X-XSRF-TOKEN": ""}),
		"one of two ok": post(map[string]string{"X-CSRF-Token": "stale", "X-XSRF-TOKEN": ""}),
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			m := testManager(newMemStore())
			h := m.Handle(okHandler())
			sess, xsrf := visit(t, h, nil)

			req := build(xsrf.Value)
			req.AddCookie(sess)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status %d, want 204", rec.Code)
			}
		})
	}
}

func TestCSRFMismatchIs419JSONWithAFreshCookie(t *testing.T) {
	m := testManager(newMemStore())
	h := m.Handle(okHandler())
	sess, xsrf := visit(t, h, nil)

	req := httptest.NewRequest(http.MethodPut, "/", nil)
	req.Header.Set("X-CSRF-Token", "wrong")
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != StatusCSRFMismatch {
		t.Fatalf("status %d, want 419", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q", ct)
	}
	if body := rec.Body.String(); body != `{"code":"csrf_mismatch","status":419}` {
		t.Errorf("body %q", body)
	}
	if c := cookieNamed(rec, XSRFCookieName); c == nil || c.Value != xsrf.Value {
		t.Errorf("419 should carry the current token, got %v", c)
	}
}

// A session that expired (or was deleted) comes back as a fresh guest
// session on the 419; retrying with the cookies it set must pass.
func TestCSRFRetryAfterLostSessionPasses(t *testing.T) {
	store := newMemStore()
	m := testManager(store)
	h := m.Handle(okHandler())
	sess, xsrf := visit(t, h, nil)
	_ = store.destroy(sess.Value)

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("X-XSRF-TOKEN", xsrf.Value)
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != StatusCSRFMismatch {
		t.Fatalf("first try: status %d, want 419", rec.Code)
	}
	newSess, newXSRF := cookieNamed(rec, "sess"), cookieNamed(rec, XSRFCookieName)
	if newSess == nil || newXSRF == nil || newSess.Value == sess.Value {
		t.Fatalf("419 should set a fresh session: %v %v", newSess, newXSRF)
	}

	retry := httptest.NewRequest(http.MethodPost, "/", nil)
	retry.Header.Set("X-XSRF-TOKEN", newXSRF.Value)
	retry.AddCookie(newSess)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, retry)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("retry: status %d, want 204", rec.Code)
	}
}
