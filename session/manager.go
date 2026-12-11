package session

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/martin3zra/forge/foundation"
	"github.com/martin3zra/playsql"
	"github.com/romsar/gonertia/v3"
)

func NewSessionManager(
	store SessionStore,
	gcInterval,
	idleExpiration,
	absoluteExpiration time.Duration,
	cookieName string,
	domain string,
	secure bool,
	httpOnly bool,
) *SessionManager {
	manager := &SessionManager{
		store:              store,
		idleExpiration:     idleExpiration,
		absoluteExpiration: absoluteExpiration,
		cookieName:         cookieName,
		domain:             domain,
		secure:             secure,
		httpOnly:           httpOnly,
	}

	go manager.gc(gcInterval)

	return manager
}

// The gc method uses a ticker to run garbage collection at fixed intervals.
// On each tick, it calls the store's gc method, which is responsible
// for removing expired sessions:
func (m *SessionManager) gc(interval time.Duration) {
	ticker := time.NewTicker(interval)
	for range ticker.C {
		m.store.gc(m.idleExpiration, m.absoluteExpiration)
	}
}

// validate method that ensures a given session is valid for use:
func (m *SessionManager) validate(session *Session) bool {

	if time.Since(session.createdAt) > m.absoluteExpiration ||
		time.Since(session.lastActivityAt) > m.idleExpiration {

		// Delete the session from the store
		err := m.store.destroy(session.Id)
		if err != nil {
			panic(err)
		}

		return false
	}
	return true
}

func (m *SessionManager) Start(r *http.Request) (*Session, *http.Request) {
	var session *Session
	// Read from cookie
	cookie, err := r.Cookie(m.cookieName)
	if err == nil {
		session, err = m.store.read(cookie.Value)
		if err != nil && !errors.Is(err, playsql.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
			// The store can't be reached (the database is down or waking
			// up). The session may well exist, so don't replace it: an
			// empty stand-in carries the error, keeps the cookie's ID, and
			// is never saved or sent back. See StoreError.
			log.Printf("Failed to read session from store: %v", err)
			session = newSession()
			session.Id = cookie.Value
			session.storeErr = err
		}
	}

	// Generate a new session if the cookie is not present or the session is invalid
	if session == nil || (session.storeErr == nil && !m.validate(session)) {
		session = newSession()
	}

	// Attach the session to the request context
	ctx := context.WithValue(r.Context(), SessionContextKey{}, session)
	r = r.WithContext(ctx)

	return session, r
}

// save a session to the store after updating its lastActivityAt field:
func (m *SessionManager) save(session *Session) error {
	session.lastActivityAt = time.Now()

	err := m.store.write(session)
	if err != nil {
		log.Printf("Failed to write session to store: %v", err)
		return err
	}

	return nil
}

func (m *SessionManager) Migrate(session *Session) error {

	err := m.store.destroy(session.Id)
	if err != nil {
		return err
	}

	session.Id = generateSessionID()
	session.Put("csrf_token", generateCSRFToken())

	return nil
}

func (m *SessionManager) ReGenerate(r *http.Request, user foundation.Authenticatable, attrs map[string]any) error {
	sess := GetSession(r)
	err := m.Migrate(sess)
	if err != nil {
		log.Printf("error migrating session: %s\n", err)
		return err
	}

	sess.Put("user_id", user.GetAuthIdentifier())
	sess.Put("user", user)
	sess.Put("attrs", attrs)
	sess.ClearErrors()

	gonertia.SetProp(r.Context(), "csrf_token", sess.Get("csrf_token"))

	return nil
}

func (m *SessionManager) Invalidate(r *http.Request) error {
	sess := GetSession(r)
	err := m.Migrate(sess)
	if err != nil {
		log.Printf("error migrating session: %s\n", err)
		return err
	}

	sess.Put("user_id", float64(0))
	sess.Put("user", nil)

	return nil
}

// StatusCSRFMismatch is the status of a request refused by the CSRF check
// (Laravel's "419 Page Expired").
const StatusCSRFMismatch = 419

// XSRFCookieName is the cookie that carries the session's CSRF token to the
// page's JavaScript. Inertia's HTTP client reads it and sends it back as
// X-XSRF-TOKEN. It is not HttpOnly by design: the server still compares the
// header with the token stored in the session, so a planted cookie can't pass.
const XSRFCookieName = "XSRF-TOKEN"

func (m *SessionManager) Handle(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, rws := m.Start(r)

		// Add essential headers
		w.Header().Add("Vary", "Cookie")
		w.Header().Add("Cache-Control", `no-cache="Set-Cookie"`)

		if session.storeErr != nil {
			// The session store is down. A submit can't be checked or
			// saved, so it gets a 503 right here (JSON, for the client's
			// toast). A visit goes on with the stand-in session: the router
			// answers its pages with the 503 Error page and still serves
			// static files. Either way the cookie is left alone, so the
			// user is still signed in once the store is back.
			if isSubmit(r.Method) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":"service_unavailable","status":503}`))
				return
			}
			next.ServeHTTP(w, rws)
			return
		}

		sw := &sessionResponseWriter{
			ResponseWriter: w,
			sessionManager: m,
			request:        rws,
		}

		if isSubmit(r.Method) {
			if !m.verifyCSRFToken(rws, session) {
				// 419, as in Laravel: the client retries once with the token
				// from the XSRF-TOKEN cookie this response carries. The session
				// is saved so that a fresh one (the old one expired) matches the
				// cookie on that retry.
				m.save(session)
				sw.Header().Set("Content-Type", "application/json")
				sw.WriteHeader(StatusCSRFMismatch)
				_, _ = sw.Write([]byte(`{"code":"csrf_mismatch","status":419}`))
				return
			}
		}

		// Call the next handler and the new response writer and new request
		next.ServeHTTP(sw, rws)

		ip, _ := foundation.GetIpAddress(r)
		session.IpAddress = ip
		session.UserAgent = r.UserAgent()

		m.save(session)

		// Write the session cookie to the response if not already written
		writeCookieIfNecessary(sw)
	})
}

func isSubmit(method string) bool {
	return method == http.MethodPost ||
		method == http.MethodPut ||
		method == http.MethodPatch ||
		method == http.MethodDelete
}

// StoreError returns the error that kept the request's session from being
// read, or nil. Non-nil means the session store (usually the database) is
// unavailable and the request's session is an empty stand-in that will not
// be saved; the router answers such visits with 503.
func StoreError(r *http.Request) error {
	session, ok := r.Context().Value(SessionContextKey{}).(*Session)
	if !ok {
		return nil
	}
	return session.storeErr
}

// WithStoreError returns r carrying a stand-in session whose store read
// failed with err, as SessionManager.Handle sets up when the store is down.
// It is for tests of code that checks StoreError (the router, for one).
func WithStoreError(r *http.Request, err error) *http.Request {
	session := newSession()
	session.storeErr = err
	return r.WithContext(context.WithValue(r.Context(), SessionContextKey{}, session))
}

func (m *SessionManager) verifyCSRFToken(r *http.Request, session *Session) bool {
	sToken, ok := session.Get("csrf_token").(string)
	if !ok {
		return false
	}

	// Any of the three may carry the token: a form field, the header the app
	// sets from the shared prop, or the header Inertia's client sets from the
	// XSRF-TOKEN cookie. One match is enough.
	for _, token := range []string{
		r.FormValue("csrf_token"),
		r.Header.Get("X-CSRF-Token"),
		r.Header.Get("X-XSRF-TOKEN"),
	} {
		if token != "" && subtle.ConstantTimeCompare([]byte(sToken), []byte(token)) == 1 {
			return true
		}
	}
	return false
}

func (m *SessionManager) AgeFlash(session *Session) {
	session.ClearErrors()
	m.save(session)
}
