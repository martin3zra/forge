package session

import (
	"net/http"
	"time"
)

func (w *sessionResponseWriter) Write(b []byte) (int, error) {
	writeCookieIfNecessary(w)

	return w.ResponseWriter.Write(b)
}

func (w *sessionResponseWriter) WriteHeader(statusCode int) {
	writeCookieIfNecessary(w)

	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *sessionResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func writeCookieIfNecessary(w *sessionResponseWriter) {
	if w.done {
		return
	}

	session, ok := w.request.Context().Value(SessionContextKey{}).(*Session)
	if !ok {
		panic("session not found in request context")
	}

	cookie := &http.Cookie{
		Name:     w.sessionManager.cookieName,
		Value:    session.Id,
		HttpOnly: w.sessionManager.httpOnly,
		Path:     "/",
		Secure:   w.sessionManager.secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(w.sessionManager.idleExpiration),
		MaxAge:   int(w.sessionManager.idleExpiration / time.Second),
	}

	// as we are using localhost, we don't need to set the domain
	// otherwise the cookie will not be set
	// cookie.Domain = w.domain

	http.SetCookie(w.ResponseWriter, cookie)

	// The current CSRF token, readable by the page, rewritten on every
	// response so that a token rotated in another tab reaches this one too.
	if token, ok := session.Get("csrf_token").(string); ok && token != "" {
		http.SetCookie(w.ResponseWriter, &http.Cookie{
			Name:     XSRFCookieName,
			Value:    token,
			HttpOnly: false,
			Path:     "/",
			Secure:   w.sessionManager.secure,
			SameSite: http.SameSiteLaxMode,
			Expires:  cookie.Expires,
			MaxAge:   cookie.MaxAge,
		})
	}

	w.done = true
}
