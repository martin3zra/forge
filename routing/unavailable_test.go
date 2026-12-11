package routing_test

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"syscall"
	"testing"
	"testing/fstest"

	"github.com/martin3zra/forge/routing"
	"github.com/martin3zra/forge/session"
)

// While the session store is down, a page answers the 503 Error page
// without running its handler or middleware, and static files still load.
func TestStoreDownAnswers503ButServesFiles(t *testing.T) {
	r := routing.New().RegisterInertia(testInertia(t))
	ran := false
	r.WithMiddleware(func(next routing.HandlerFunc) routing.HandlerFunc {
		return func(ctx *routing.Context) { ran = true; next(ctx) }
	})
	r.GET("/page", func(ctx *routing.Context) { ran = true; ctx.Text(http.StatusOK, "ok") })
	r.FileServer("/build/", http.FS(fstest.MapFS{"app.js": {Data: []byte("js")}}))

	down := errors.New("connection refused")

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, session.WithStoreError(inertiaRequest(http.MethodGet, "/page"), down))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("X-Inertia") != "true" {
		t.Fatalf("page: status %d, X-Inertia %q", rec.Code, rec.Header().Get("X-Inertia"))
	}
	if ran {
		t.Error("the page's middleware or handler ran while the store was down")
	}

	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, session.WithStoreError(httptest.NewRequest(http.MethodGet, "/build/app.js", nil), down))
	if rec.Code != http.StatusOK || rec.Body.String() != "js" {
		t.Fatalf("static file: status %d body %q", rec.Code, rec.Body.String())
	}
}

// A query that can't reach the database is a 503, on a visit and a submit.
func TestErrorMapsUnreachableDBTo503(t *testing.T) {
	err := fmt.Errorf("playsql: begin: %w", &net.OpError{Op: "dial", Net: "tcp",
		Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		ctx := &routing.Context{Response: rec, Request: inertiaRequest(method, "/x"), Inertia: testInertia(t)}
		ctx.Error(err)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503", method, rec.Code)
		}
	}
}
