package routing

import (
	"embed"
	"net/http"
	"reflect"
	"strings"

	"slices"

	"github.com/martin3zra/forge/foundation"
	"github.com/martin3zra/forge/session"
	"github.com/romsar/gonertia/v3"
)

type PermissionKey struct{}

// HandlerFunc defines the function signature for a route handler.
type HandlerFunc func(*Context)

// Middleware defines a function that wraps a HandlerFunc.
type Middleware func(HandlerFunc) HandlerFunc

// Route represents an HTTP route by associating an HTTP method, a URL pattern,
// a final handler, and any middleware to be explicitly excluded.
type Route struct {
	Method     string
	Pattern    string
	Handler    HandlerFunc
	Excluded   []Middleware
	Wrapped    bool   // Indicates that the handler has been pre-wrapped.
	IsGrouped  bool   // Flag to indicate this route was registered in a group.
	Permission string // Stores the required permission for this route.
	static     bool   // A FileServer route: served even when the session store is down.
}

// WithoutMiddleware excludes the specified middleware from being applied
// on this route.
func (rt *Route) WithoutMiddleware(mw ...Middleware) *Route {
	rt.Excluded = append(rt.Excluded, mw...)
	return rt
}

func hasPermission(next HandlerFunc, permission string) HandlerFunc {
	return func(ctx *Context) {
		userPerms := ctx.Request.Context().Value(PermissionKey{}).(map[string]bool)

		if !userPerms[permission] && !userPerms["*"] {
			ctx.Error(foundation.Unauthorized{})
			return
		}

		next(ctx)
	}
}

func (rt *Route) Can(permission string) *Route {
	rt.Permission = permission

	// Inject a middleware that checks for this permission
	rt.Handler = hasPermission(rt.Handler, permission)

	return rt
}

func (rt *Route) Middleware(mws ...Middleware) *Route {
	for _, mw := range mws {
		// If the middleware is already excluded, skip it.
		if middlewareExcluded(mw, rt.Excluded) {
			continue
		}
		// Otherwise, wrap the handler with the middleware.
		rt.Handler = mw(rt.Handler)
	}
	return rt
}

// Router holds the collection of registered routes, an optional path prefix,
// and the middleware chain.
type Router struct {
	routes      []Route
	prefix      string
	middlewares []Middleware
	// groupExcluded holds middleware to _exclude_ from this router’s group.
	groupExcluded   []Middleware
	inertia         *gonertia.Inertia
	resources       embed.FS
	isGroupedRouter bool // CHANGE: true if this router was created via Group()
}

// New creates a new Router instance with an empty route list and middleware chain.
func New() *Router {
	return &Router{
		routes:          []Route{},
		prefix:          "",
		middlewares:     []Middleware{},
		isGroupedRouter: false,
	}
}

func (r *Router) RegisterResources(resources embed.FS) *Router {
	r.resources = resources
	return r
}

func (r *Router) RegisterInertia(i *gonertia.Inertia) *Router {
	r.inertia = i
	return r
}

// WithoutNextMiddleware removes (in place) the first occurrence of the specified middleware
// from the router's middleware slice.
func (r *Router) WithoutNextMiddleware(mw Middleware) *Router {
	for i := 0; i < len(r.middlewares); i++ {
		if getFunctionPointer(r.middlewares[i]) == getFunctionPointer(mw) {
			r.middlewares = append(r.middlewares[:i], r.middlewares[i+1:]...)
			break // remove only one occurrence.
		}
	}
	return r
}

// WithMiddleware appends the given middleware to the router's middleware chain (in place)
// and returns the same router.
func (r *Router) WithMiddleware(mws ...Middleware) *Router {
	r.middlewares = append(r.middlewares, mws...)
	return r
}

// WithoutGroupMiddleware marks the given middleware as excluded for every route in this group.
// (That is, routes registered in a group on this router will have the given middleware skipped.)
func (r *Router) WithoutGroupMiddleware(mw Middleware) *Router {
	r.groupExcluded = append(r.groupExcluded, mw)
	return r
}

// FileServer registers a static file handler under the given URL prefix using the provided file system.
// You can obtain the correct http.FileSystem (via embed.FS or os.DirFS) using build flags before calling this method.
//
// For example, if you pass in a fileSystem that corresponds to the "public/build" directory,
// a URL request for "/build/assets/app.js" will be served from "assets/app.js" relative to that file system.
func (r *Router) FileServer(prefix string, fileSystem http.FileSystem) {
	// Ensure the prefix starts with "/" and ends with "/"
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix = prefix + "/"
	}

	// Create a file handler that strips the prefix from requests
	fileHandler := http.StripPrefix(prefix, http.FileServer(fileSystem))

	fileRoutePattern := prefix + ":filepath..."
	fileRoute := r.GET(fileRoutePattern, func(ctx *Context) {
		fileHandler.ServeHTTP(ctx.Response, ctx.Request)
	})
	fileRoute.static = true

	// Exclude every global middleware for the file route.
	for _, mw := range r.middlewares {
		fileRoute.WithoutMiddleware(mw)
	}
}

// GET registers a route for HTTP GET requests.
func (r *Router) GET(pattern string, handler HandlerFunc) *Route {
	return r.handle("GET", pattern, handler)
}

// POST registers a route for HTTP POST requests.
func (r *Router) POST(pattern string, handler HandlerFunc) *Route {
	return r.handle("POST", pattern, handler)
}

// PUT registers a route for HTTP PUT requests.
func (r *Router) PUT(pattern string, handler HandlerFunc) *Route {
	return r.handle("PUT", pattern, handler)
}

// DELETE registers a route for HTTP DELETE requests.
func (r *Router) DELETE(pattern string, handler HandlerFunc) *Route {
	return r.handle("DELETE", pattern, handler)
}

// handle is a helper function that registers a route for a specified HTTP method.
// It automatically prefixes the route pattern and inherits group-wide exclusions.
func (r *Router) handle(method, pattern string, handler HandlerFunc) *Route {
	fullPattern := r.prefix + pattern
	route := Route{
		Method:  method,
		Pattern: fullPattern,
		Handler: handler,
		// Each route copies the current group exclusion list.
		Excluded:  append([]Middleware{}, r.groupExcluded...),
		Wrapped:   false, // CHANGE: Global route; not pre-wrapped
		IsGrouped: false, // CHANGE: Mark as a global (non-group) route.
	}
	r.routes = append(r.routes, route)
	return &r.routes[len(r.routes)-1]
}

// GroupPrefix behaves like Prefix but applies the prefix only for the duration of the group.
// It temporarily updates the current router’s prefix, calls the callback, then restores the previous prefix.
// This way, your API remains clean and all routes are registered on the same underlying router.
func (r *Router) GroupPrefix(prefix string, fn func(rg *Router)) {
	savedPrefix := r.prefix
	// Compute new prefix by concatenating the current prefix and the given prefix.
	newPrefix := strings.TrimRight(r.prefix, "/") + "/" + strings.Trim(prefix, "/")
	if !strings.HasPrefix(newPrefix, "/") {
		newPrefix = "/" + newPrefix
	}
	r.prefix = newPrefix
	fn(r)
	r.prefix = savedPrefix
}

// Group creates a temporary child router for grouping routes, inheriting the
// parent's current middleware chain with nothing extra scoped to this group.
// Equivalent to GroupWithMiddleware(nil, fn); see that method for the details
// of how middleware is scoped and why a plain WithMiddleware(x).Group(fn)
// chain does not achieve the same scoping.
func (r *Router) Group(fn func(rg *Router)) {
	r.GroupWithMiddleware(nil, fn)
}

// GroupWithMiddleware creates a temporary child router for grouping routes,
// scoping mws to exactly the routes registered inside fn — directly, or via
// further nested Group/GroupWithMiddleware calls — without leaking onto
// routes registered on r before or after this call.
//
// Prefer this over the r.WithMiddleware(mws...).Group(fn) chain: WithMiddleware
// mutates r.middlewares in place, so by the time Group reads it, the mutation
// has already happened and nothing is left to genuinely restore afterward —
// mws ends up applied to every route r registers for the rest of its life,
// including ones registered before this call in source order (they're only
// pre-wrapped once their own enclosing Group's callback returns). Passing mws
// as a parameter here means r.middlewares is never touched, so there's nothing
// to leak or restore.
func (r *Router) GroupWithMiddleware(mws []Middleware, fn func(rg *Router)) {
	child := &Router{
		routes: []Route{},
		prefix: r.prefix,
		// The child sees the parent's full chain plus whatever's scoped to this
		// group. Routes are only ever wrapped once (see the Wrapped check below),
		// so inheriting the whole chain here — rather than starting empty for
		// already-grouped parents — no longer risks double-wrapping.
		middlewares:     append(append([]Middleware{}, r.middlewares...), mws...),
		groupExcluded:   append([]Middleware{}, r.groupExcluded...),
		inertia:         r.inertia,
		resources:       r.resources,
		isGroupedRouter: true,
	}

	// Execute the group's callback on the child router.
	fn(child)

	// Pre-wrap each route in the child router that isn't already wrapped. A
	// route can already be wrapped here because child.routes includes ones
	// merged in from a nested Group/GroupWithMiddleware call made inside fn —
	// those were already given their correct (deeper) middleware chain by that
	// nested call, and must not be wrapped a second time.
	for i, route := range child.routes {
		if route.Wrapped {
			continue
		}
		effective := route.Handler
		for j := len(child.middlewares) - 1; j >= 0; j-- {
			mw := child.middlewares[j]
			if middlewareExcluded(mw, route.Excluded) {
				continue
			}
			effective = mw(effective)
		}
		child.routes[i].Handler = effective
		child.routes[i].Wrapped = true   // Mark as pre-wrapped.
		child.routes[i].IsGrouped = true // Mark that this route comes from a group.
	}

	// Merge the child's routes back into the parent's route table. r.middlewares
	// and r.groupExcluded were never mutated, so there is nothing to restore.
	r.routes = append(r.routes, child.routes...)
}

// ServeHTTP implements the http.Handler interface.
//
// When an Inertia instance is registered, every request runs through
// gonertia's middleware. It sets "Vary: X-Inertia", forces a full reload
// with a 409 when the client's asset version is stale, and turns a 302
// after PUT/PATCH/DELETE into a 303. Without "Vary: X-Inertia" the browser
// caches the JSON of an Inertia visit under the page's URL, then shows that
// JSON as the whole page on Back/Forward or tab restore.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if r.inertia == nil {
		r.dispatch(w, req)
		return
	}

	// gonertia sets Vary (overwriting), so keep what outer middleware
	// already put there, such as the session manager's "Vary: Cookie".
	prior := append([]string(nil), w.Header().Values("Vary")...)

	r.inertia.Middleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for _, v := range prior {
			if !slices.Contains(w.Header().Values("Vary"), v) {
				w.Header().Add("Vary", v)
			}
		}
		r.dispatch(w, req)
	})).ServeHTTP(w, req)
}

// dispatch matches the request to a route and runs it. For routes not
// pre-wrapped (i.e. registered on the global router), it applies the
// parent's middleware chain dynamically.
func (r *Router) dispatch(w http.ResponseWriter, req *http.Request) {
	path := cleanPath(req.URL.Path)
	method := req.Method
	var allowedMethods []string

	for _, route := range r.routes {
		if ok, _ := MatchRoute(route.Pattern, path); ok {
			if !slices.Contains(allowedMethods, route.Method) {
				allowedMethods = append(allowedMethods, route.Method)
			}
			if route.Method != method {
				continue
			}
			_, params := MatchRoute(route.Pattern, path)
			ctx := &Context{
				Response:  w,
				Request:   req,
				Params:    params,
				Inertia:   r.inertia,
				resources: r.resources,
			}

			// The session store is down (see session.StoreError): every
			// page needs the session, so answer 503 before any middleware
			// reads it. Static files don't, so the Error page's own assets
			// still load.
			if !route.static {
				if err := session.StoreError(req); err != nil {
					ctx.Error(foundation.ServiceUnavailable{Err: err})
					return
				}
			}
			finalHandler := route.Handler

			// Only wrap global middleware if the route was not registered in a group.
			if !route.IsGrouped {
				for i := len(r.middlewares) - 1; i >= 0; i-- {
					mw := r.middlewares[i]
					if middlewareExcluded(mw, route.Excluded) {
						continue
					}
					finalHandler = mw(finalHandler)
				}
			}
			finalHandler(ctx)
			return
		}
	}

	// The router's own 404 and 405 go through ctx.Error like any handler's
	// error: an Error page for a visit, JSON for a submit, never the plain
	// text Inertia would show in its modal.
	// Without Inertia (an API router) they stay plain.
	status := http.StatusNotFound
	if len(allowedMethods) > 0 {
		w.Header().Set("Allow", strings.Join(allowedMethods, ", "))
		status = http.StatusMethodNotAllowed
	}
	if r.inertia == nil {
		http.Error(w, http.StatusText(status), status)
		return
	}
	ctx := &Context{Response: w, Request: req, Inertia: r.inertia, resources: r.resources}
	ctx.Error(statusError(status))
}

// Routes returns a slice of strings listing all registered routes.
func (r *Router) Routes() []string {
	var list []string
	for _, route := range r.routes {
		list = append(list, route.Method+" "+route.Pattern)
	}
	return list
}

// getFunctionPointer returns the pointer of a middleware function using reflection.
// It is used for comparing function identity.
func getFunctionPointer(mw Middleware) uintptr {
	return reflect.ValueOf(mw).Pointer()
}

// middlewareExcluded checks whether a middleware is in the given excluded list.
func middlewareExcluded(mw Middleware, excluded []Middleware) bool {
	for _, ex := range excluded {
		if getFunctionPointer(mw) == getFunctionPointer(ex) {
			return true
		}
	}
	return false
}

// cleanPath normalizes the URL path, removing trailing slashes (except the root).
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// MatchRoute checks if a request path matches a route pattern and returns any captured parameters.
func MatchRoute(pattern, urlPath string) (bool, map[string]string) {
	pattern = strings.Trim(pattern, "/")
	urlPath = strings.Trim(urlPath, "/")

	patternParts := strings.Split(pattern, "/")
	pathParts := strings.Split(urlPath, "/")
	params := make(map[string]string)

	// Check if last pattern part is a catch-all (ends with '...')
	catchAll := false
	catchAllParam := ""
	if len(patternParts) > 0 {
		last := patternParts[len(patternParts)-1]
		if strings.HasPrefix(last, ":") && strings.HasSuffix(last, "...") {
			catchAll = true
			catchAllParam = last[1 : len(last)-3] // Remove ':' and '...'
			patternParts = patternParts[:len(patternParts)-1]
		}
	}

	// For non catch-all, the segments must match exactly.
	if !catchAll && len(patternParts) != len(pathParts) {
		return false, nil
	}
	// For catch-all, ensure that at least the fixed segments match.
	if catchAll && len(pathParts) < len(patternParts) {
		return false, nil
	}

	for i, part := range patternParts {
		if strings.HasPrefix(part, ":") {
			paramName := part[1:]
			params[paramName] = pathParts[i]
		} else if part != pathParts[i] {
			return false, nil
		}
	}
	if catchAll {
		params[catchAllParam] = strings.Join(pathParts[len(patternParts):], "/")
	}

	return true, params
}
