package session

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// downStore wraps a memStore and fails every read while down is set, like a
// database that stopped or is waking up.
type downStore struct {
	*memStore
	down bool
}

var errConnRefused = errors.New("dial tcp [::1]:5433: connect: connection refused")

func (s *downStore) read(id string) (*Session, error) {
	if s.down {
		return nil, errConnRefused
	}
	return s.memStore.read(id)
}

func (s *downStore) write(session *Session) error {
	if s.down {
		return errConnRefused
	}
	return s.memStore.write(session)
}

// While the store is down a visit goes on with a stand-in session that
// carries the error, a submit gets a 503 JSON, and neither touches the
// cookies. Once the store is back the same cookie finds the same session.
func TestStoreDownKeepsTheSession(t *testing.T) {
	store := &downStore{memStore: newMemStore()}
	m := testManager(store)

	var seen error
	h := m.Handle(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = StoreError(r)
		if seen == nil {
			GetSession(r).Put("user_id", float64(7))
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	sess, xsrf := visit(t, h, nil)
	store.down = true

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sess)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !errors.Is(seen, errConnRefused) {
		t.Fatalf("StoreError = %v, want the read error", seen)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("visit while down set cookies: %v", rec.Result().Cookies())
	}

	seen = nil
	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("X-XSRF-TOKEN", xsrf.Value)
	req.AddCookie(sess)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("submit while down: status %d, want 503", rec.Code)
	}
	if body := rec.Body.String(); body != `{"code":"service_unavailable","status":503}` {
		t.Errorf("body %q", body)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("submit while down set cookies: %v", rec.Result().Cookies())
	}

	store.down = false
	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("X-XSRF-TOKEN", xsrf.Value)
	req.AddCookie(sess)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != nil {
		t.Fatalf("after recovery: status %d, StoreError %v", rec.Code, seen)
	}
	if got := cookieNamed(rec, "sess"); got == nil || got.Value != sess.Value {
		t.Errorf("after recovery the session cookie changed: %v", got)
	}
	if s, _ := store.memStore.read(sess.Value); s == nil || s.Get("user_id") != float64(7) {
		t.Errorf("session lost its data: %v", s)
	}
}

// A session that doesn't exist is still replaced by a fresh one, with no
// store error.
func TestMissingSessionIsStillFresh(t *testing.T) {
	m := testManager(newMemStore())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "sess", Value: "gone"})
	s, r := m.Start(req)
	if StoreError(r) != nil || s.Id == "gone" {
		t.Fatalf("missing session: StoreError %v, id %q", StoreError(r), s.Id)
	}
}
