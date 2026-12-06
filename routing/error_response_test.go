package routing_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/martin3zra/forge/foundation"
	"github.com/martin3zra/forge/routing"
	"github.com/romsar/gonertia/v3"
)

func testInertia(t *testing.T) *gonertia.Inertia {
	t.Helper()
	i, err := gonertia.New(`<html><body>{{ .inertia }}</body></html>`)
	if err != nil {
		t.Fatalf("gonertia.New: %v", err)
	}
	return i
}

func inertiaRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("X-Inertia", "true")
	return req
}

// A failed submit answers JSON without X-Inertia, so Inertia's client hands
// it to httpException (a toast) instead of its white modal or a page swap.
func TestErrorOnSubmitIsJSON(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := httptest.NewRecorder()
			ctx := &routing.Context{Response: rec, Request: inertiaRequest(method, "/x"), Inertia: testInertia(t)}

			ctx.Error(foundation.Unauthorized{})

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status %d, want 403", rec.Code)
			}
			if rec.Header().Get("X-Inertia") != "" {
				t.Error("a submit error must not be an Inertia response")
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}
			if body["error"] != "forbidden" || body["status"] != float64(403) {
				t.Errorf("body %v", body)
			}
			if _, leaked := body["message"]; leaked {
				t.Error("production must not send the error message")
			}
		})
	}
}

func TestErrorOnSubmitIncludesMessageInDev(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	rec := httptest.NewRecorder()
	ctx := &routing.Context{Response: rec, Request: inertiaRequest(http.MethodPost, "/x"), Inertia: testInertia(t)}

	ctx.Error(errors.New("boom"))

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"message"`) {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
}

// A failed visit still renders the Error/Index page with its real status.
func TestErrorOnVisitRendersErrorPage(t *testing.T) {
	rec := httptest.NewRecorder()
	ctx := &routing.Context{Response: rec, Request: inertiaRequest(http.MethodGet, "/x"), Inertia: testInertia(t)}

	ctx.Error(foundation.Unauthorized{})

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403", rec.Code)
	}
	if rec.Header().Get("X-Inertia") != "true" || !strings.Contains(rec.Body.String(), `"component":"Error/Index"`) {
		t.Fatalf("want the Error/Index Inertia page, got headers %v body %q", rec.Header(), rec.Body.String())
	}
}

func TestRouterNotFoundAndMethodNotAllowed(t *testing.T) {
	r := routing.New().RegisterInertia(testInertia(t))
	r.GET("/only-get", func(ctx *routing.Context) { ctx.Text(http.StatusOK, "ok") })

	cases := []struct {
		name, method, path string
		status             int
		inertiaPage        bool
	}{
		{"visit unknown path", http.MethodGet, "/nope", http.StatusNotFound, true},
		{"submit unknown path", http.MethodPost, "/nope", http.StatusNotFound, false},
		{"submit wrong method", http.MethodPost, "/only-get", http.StatusMethodNotAllowed, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, inertiaRequest(tc.method, tc.path))
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			isPage := rec.Header().Get("X-Inertia") == "true"
			if isPage != tc.inertiaPage {
				t.Errorf("Inertia page=%v, want %v (body %q)", isPage, tc.inertiaPage, rec.Body.String())
			}
		})
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, inertiaRequest(http.MethodPost, "/only-get"))
	if rec.Header().Get("Allow") != "GET" {
		t.Errorf("Allow %q", rec.Header().Get("Allow"))
	}
}

func TestRouterWithoutInertiaStaysPlain(t *testing.T) {
	r := routing.New()
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Not Found") {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
}
