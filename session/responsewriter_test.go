package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The Secure flag follows the manager's setting alone: behind a
// TLS-terminating proxy the request is plain HTTP, and the cookie must
// still be Secure.
func TestSessionCookieSecureFollowsSetting(t *testing.T) {
	for _, secure := range []bool{true, false} {
		m := &SessionManager{cookieName: "s", idleExpiration: time.Hour, secure: secure, httpOnly: true}
		r := httptest.NewRequest(http.MethodGet, "http://app.internal/", nil) // no TLS
		r = r.WithContext(context.WithValue(r.Context(), SessionContextKey{}, &Session{Id: "abc"}))
		rec := httptest.NewRecorder()

		w := &sessionResponseWriter{ResponseWriter: rec, sessionManager: m, request: r}
		w.WriteHeader(http.StatusOK)

		var found bool
		for _, c := range rec.Result().Cookies() {
			if c.Name != "s" {
				continue
			}
			found = true
			if c.Secure != secure {
				t.Errorf("secure=%v: cookie Secure=%v", secure, c.Secure)
			}
		}
		if !found {
			t.Fatalf("secure=%v: no session cookie", secure)
		}
	}
}
