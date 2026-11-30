package routing_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/martin3zra/forge/routing"
	"github.com/romsar/gonertia/v3"
)

func newInertiaRouter(t *testing.T, opts ...gonertia.Option) *routing.Router {
	t.Helper()
	i, err := gonertia.New(`<html><body>{{ .inertia }}</body></html>`, opts...)
	if err != nil {
		t.Fatalf("gonertia.New: %v", err)
	}
	r := routing.New()
	r.RegisterInertia(i)
	r.GET("/page", func(ctx *routing.Context) {
		ctx.Render("Page", map[string]any{})
	})
	r.PUT("/page", func(ctx *routing.Context) {
		http.Redirect(ctx.Response, ctx.Request, "/page", http.StatusFound)
	})
	return r
}

// withVaryCookie stands in for the session manager, which adds
// "Vary: Cookie" before calling the router.
func withVaryCookie(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Cookie")
		next.ServeHTTP(w, r)
	})
}

func TestInertiaResponsesVaryOnXInertia(t *testing.T) {
	h := withVaryCookie(newInertiaRouter(t))

	for name, inertia := range map[string]bool{"html": false, "json": true} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/page", nil)
			if inertia {
				req.Header.Set("X-Inertia", "true")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			vary := rec.Header().Values("Vary")
			for _, want := range []string{"X-Inertia", "Cookie"} {
				if !slices.Contains(vary, want) {
					t.Errorf("Vary = %v, missing %q", vary, want)
				}
			}
		})
	}
}

func TestInertiaStaleAssetVersionForcesReload(t *testing.T) {
	h := newInertiaRouter(t, gonertia.WithVersion("v2"))

	req := httptest.NewRequest(http.MethodGet, "/page", nil)
	req.Header.Set("X-Inertia", "true")
	req.Header.Set("X-Inertia-Version", "stale")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if got := rec.Header().Get("X-Inertia-Location"); got != "/page" {
		t.Errorf("X-Inertia-Location = %q, want /page", got)
	}
}

func TestInertiaRedirectAfterPutIsSeeOther(t *testing.T) {
	h := newInertiaRouter(t)

	req := httptest.NewRequest(http.MethodPut, "/page", nil)
	req.Header.Set("X-Inertia", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
}

func TestRouterWithoutInertiaSetsNoVary(t *testing.T) {
	r := routing.New()
	r.GET("/plain", func(ctx *routing.Context) { ctx.Response.WriteHeader(http.StatusNoContent) })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/plain", nil))

	if v := rec.Header().Values("Vary"); len(v) != 0 {
		t.Errorf("Vary = %v, want none", v)
	}
}
