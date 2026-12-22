package integration

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/httpx"
	"github.com/novriyantoAli/mikrotik-login-page/backend/internal/pkg/testutil"
)

// publicRoutes are the only routes that do not answer for one buyer: the two
// Login Page reads, the health check, the signed gateway callback, the two steps
// of the Magic Link itself (the token is the credential there, ADR 0011), and the
// panel's own sign-in, which is bounded by its rate limits instead of a session
// (ADR 0024 §4).
var publicRoutes = []string{
	"GET /api/packages",
	"GET /api/active-period",
	"GET /api/health",
	"POST /api/payments/callback",
	"POST /api/auth/magic-link",
	"POST /api/auth/magic-link/exchange",
	"POST /api/admin/auth/login",
}

// adminRoutes answer for one admin, never for one buyer (ADR 0024 §2), so the
// buyer isolation table must not claim them. Their own isolation — cookie
// separation, the role matrix, revocation — is proven in admin_auth_test.go; this
// list keeps the coverage guard below honest about every route existing.
var adminRoutes = []string{
	"GET /api/admin/auth/session",
	"POST /api/admin/auth/logout",
	"POST /api/admin/auth/password",
	"GET /api/admin/admins",
	"POST /api/admin/admins",
	"POST /api/admin/admins/:id/password",
	"POST /api/admin/admins/:id/active",
	"GET /api/admin/packages",
	"POST /api/admin/packages",
	"PUT /api/admin/packages/:id",
	"POST /api/admin/packages/:id/active",
	"GET /api/admin/transactions",
	// Opening a PIN answers for one admin acting on one buyer's Transaction, and its
	// own matrix/budget tests live in admin_pin_test.go (ADR 0027 §4).
	"POST /api/admin/transactions/:id/pin",
	// The audit reader is owner/auditor only and read-only; its matrix and its
	// "no write path" test live in admin_audit_reader_test.go (ADR 0027 §3).
	"GET /api/admin/audit",
	// The subscriber list and its verification are open to every role and read-only;
	// their matrix and their "FreeRADIUS does not answer" test live in
	// admin_subscribers_test.go (ADR 0024 §3).
	"GET /api/admin/subscribers",
	"GET /api/admin/subscribers/:phone_number/verify",
}

// bodyAssertedRoutes are the routes the subtests below cover by asserting what the
// response body carries rather than a bare status, so they name their route here
// instead of in the status table. Every other session route is derived from the
// table itself (see isolationRoutes).
var bodyAssertedRoutes = []string{
	"GET /api/auth/session",
	"GET /api/transactions/channels",
	"POST /api/auth/logout",
}

// isolationCase is one row of the table: the request a buyer could send naming
// somebody else, and the status the API must answer.
type isolationCase struct {
	name   string
	method string
	path   string
	body   map[string]any
	want   int
	code   string
}

// TestSessionEndpointsIsolatePhoneNumbers is #17's acceptance table. Every
// session-scoped endpoint appears here with a foreign Phone Number, so a new
// endpoint cannot ship without proving it cannot read or change another buyer's
// data (PRD point 13).
func TestSessionEndpointsIsolatePhoneNumbers(t *testing.T) {
	harness := testutil.NewAPIHarness(t)
	packageID := firstPackageID(t, harness)

	// Two real buyers, each with their own session and Transaction.
	ownCookie := newSessionCookie(t, harness, "081300000061", "198.51.100.61")
	foreignCookie := newSessionCookie(t, harness, "081300000062", "198.51.100.62")
	foreignTransaction := checkout(t, harness, foreignCookie, packageID, "BRIVA")

	ownPhone := "6281300000061"
	foreignPhone := "6281300000062"
	clientIP := "198.51.100.61"

	cases := []isolationCase{
		{
			name:   "account summary names a foreign Phone Number",
			method: http.MethodGet,
			path:   "/api/account?phone_number=" + foreignPhone,
			want:   http.StatusNotFound,
			code:   httpx.CodeNotFound,
		},
		{
			name:   "extend preview names a foreign Phone Number",
			method: http.MethodGet,
			path: "/api/account/extend-preview?package_id=" + uintString(packageID) +
				"&phone_number=" + foreignPhone,
			want: http.StatusNotFound,
			code: httpx.CodeNotFound,
		},
		{
			name:   "history names a foreign Phone Number",
			method: http.MethodGet,
			path:   "/api/transactions?phone_number=" + foreignPhone,
			want:   http.StatusNotFound,
			code:   httpx.CodeNotFound,
		},
		{
			name:   "checkout body names a foreign Phone Number",
			method: http.MethodPost,
			path:   "/api/transactions",
			body: map[string]any{
				"package_id": packageID, "channel": "BRIVA", "phone_number": foreignPhone,
			},
			want: http.StatusNotFound,
			code: httpx.CodeNotFound,
		},
		{
			name:   "another buyer's Transaction id",
			method: http.MethodGet,
			path:   "/api/transactions/" + uintString(foreignTransaction.ID),
			want:   http.StatusNotFound,
			code:   httpx.CodeNotFound,
		},
	}

	// The same requests naming the session's own Phone Number succeed, so a table
	// of only 404s cannot pass because an endpoint is simply broken.
	controls := []isolationCase{
		{
			name:   "account summary names the session's own Phone Number",
			method: http.MethodGet,
			path:   "/api/account?phone_number=" + ownPhone,
			want:   http.StatusOK,
		},
		{
			name:   "extend preview names the session's own Phone Number",
			method: http.MethodGet,
			path: "/api/account/extend-preview?package_id=" + uintString(packageID) +
				"&phone_number=" + ownPhone,
			want: http.StatusOK,
		},
		{
			name:   "history names the session's own Phone Number",
			method: http.MethodGet,
			path:   "/api/transactions?phone_number=" + ownPhone,
			want:   http.StatusOK,
		},
		{
			name:   "checkout body names the session's own Phone Number",
			method: http.MethodPost,
			path:   "/api/transactions",
			body: map[string]any{
				"package_id": packageID, "channel": "BRIVA", "phone_number": ownPhone,
			},
			want: http.StatusOK,
		},
	}

	t.Run("table covers every session route", func(t *testing.T) {
		assertIsolationTableCoversEverySessionRoute(t, harness.Engine, isolationRoutes(cases, controls))
	})

	for _, testCase := range append(cases, controls...) {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := harness.DoRequest(t, testCase.method, testCase.path,
				marshalBody(t, testCase.body), withCookie(ownCookie, clientIP))

			if recorder.Code != testCase.want {
				t.Fatalf("%s %s = %d, want %d (%s)",
					testCase.method, testCase.path, recorder.Code, testCase.want,
					recorder.Body.String())
			}
			if testCase.code != "" {
				if code := errorCode(t, recorder.Body.Bytes()); code != testCase.code {
					t.Fatalf("error code = %q, want %q", code, testCase.code)
				}
			}
			// A 404 must not carry the foreign identity back to the caller.
			if strings.Contains(recorder.Body.String(), foreignPhone) {
				t.Fatalf("the response echoes the other Phone Number: %s", recorder.Body.String())
			}
		})
	}

	t.Run("session reports only its own identity", func(t *testing.T) {
		recorder := harness.DoRequest(t, http.MethodGet,
			"/api/auth/session?phone_number="+foreignPhone, nil, withCookie(ownCookie, clientIP))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /api/auth/session = %d (%s)", recorder.Code, recorder.Body.String())
		}

		var body struct {
			Data struct {
				PhoneNumber string `json:"phone_number"`
			} `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode session: %v", err)
		}
		if body.Data.PhoneNumber != ownPhone {
			t.Fatalf("session phone_number = %q, want the cookie's %q",
				body.Data.PhoneNumber, ownPhone)
		}
	})

	t.Run("channels carry nothing owned by a buyer", func(t *testing.T) {
		// A channel list is shared vocabulary, not buyer data: naming a foreign
		// Phone Number must neither fail nor widen what comes back.
		recorder := harness.DoRequest(t, http.MethodGet,
			"/api/transactions/channels?phone_number="+foreignPhone, nil, withCookie(ownCookie, clientIP))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET /api/transactions/channels = %d (%s)", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), foreignPhone) ||
			strings.Contains(recorder.Body.String(), ownPhone) {
			t.Fatalf("a channel list carries a Phone Number: %s", recorder.Body.String())
		}
	})

	t.Run("logging out one buyer leaves the other signed in", func(t *testing.T) {
		if recorder := harness.DoRequest(t, http.MethodPost, "/api/auth/logout", nil,
			withCookie(foreignCookie, "198.51.100.62")); recorder.Code != http.StatusNoContent {
			t.Fatalf("foreign logout = %d (%s)", recorder.Code, recorder.Body.String())
		}

		// The buyer who logged out is gone…
		if recorder := harness.DoRequest(t, http.MethodGet, "/api/account", nil,
			withCookie(foreignCookie, "198.51.100.62")); recorder.Code != http.StatusUnauthorized {
			t.Fatalf("logged-out session = %d, want 401", recorder.Code)
		}
		// …and nobody else's session was touched.
		if recorder := harness.DoRequest(t, http.MethodGet, "/api/account", nil,
			withCookie(ownCookie, clientIP)); recorder.Code != http.StatusOK {
			t.Fatalf("the other buyer's session = %d, want it untouched (200)", recorder.Code)
		}
	})
}

// isolationRoutes is what the coverage guard believes the table covers: the route
// each row of both tables exercises, normalised to the router's own shape, plus
// the routes asserted by the body subtests. A new endpoint therefore has to bring a
// row — adding a name to a list cannot fake coverage anymore.
func isolationRoutes(tables ...[]isolationCase) []string {
	routes := make([]string, 0, len(bodyAssertedRoutes))
	for _, table := range tables {
		for _, testCase := range table {
			routes = append(routes, routePatternOf(testCase.method, testCase.path))
		}
	}
	return append(routes, bodyAssertedRoutes...)
}

// routePatternOf reduces a request path to the router's pattern: the query string
// is not part of a route, and a numeric segment is that route's `:id`.
func routePatternOf(method, requestPath string) string {
	withoutQuery, _, _ := strings.Cut(requestPath, "?")

	segments := strings.Split(withoutQuery, "/")
	for index, segment := range segments {
		if segment != "" && strings.Trim(segment, "0123456789") == "" {
			segments[index] = ":id"
		}
	}
	return method + " " + strings.Join(segments, "/")
}

// TestIsolationRoutePatternReducesAPathToItsRoute keeps the coverage guard honest:
// a derivation that produced the wrong pattern would flag every route as uncovered
// (or worse, match one by accident).
func TestIsolationRoutePatternReducesAPathToItsRoute(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"/api/account?phone_number=6281300000062":                     "GET /api/account",
		"/api/account/extend-preview?package_id=7&phone_number=62813": "GET /api/account/extend-preview",
		"/api/transactions/41":                                        "GET /api/transactions/:id",
		"/api/transactions":                                           "POST /api/transactions",
	}
	for requestPath, want := range cases {
		method := strings.Fields(want)[0]
		if got := routePatternOf(method, requestPath); got != want {
			t.Fatalf("routePatternOf(%q) = %q, want %q", requestPath, got, want)
		}
	}
}

// assertIsolationTableCoversEverySessionRoute fails when the router grows a route
// that no case covers, and when a covered route stops existing (a typo would
// otherwise hide a protected route).
func assertIsolationTableCoversEverySessionRoute(t *testing.T, engine *gin.Engine, routes []string) {
	t.Helper()

	registered := make(map[string]bool)
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = true
	}

	// Routes owned by another identity (the panel) are covered by their own tests;
	// everything else answers for a buyer and belongs in the table above.
	expected := make(map[string]bool, len(publicRoutes)+len(adminRoutes))
	for _, route := range append(append([]string{}, publicRoutes...), adminRoutes...) {
		expected[route] = true
		if !registered[route] {
			t.Fatalf("%q is listed as not buyer-scoped but the router does not register it", route)
		}
	}

	// Every other route answers for one buyer, so it belongs in the table above.
	sessionRoutes := make([]string, 0, len(registered))
	for route := range registered {
		if expected[route] {
			continue
		}
		sessionRoutes = append(sessionRoutes, route)
	}
	sort.Strings(sessionRoutes)

	covered := make(map[string]bool, len(routes))
	for _, route := range routes {
		covered[route] = true
	}
	for _, route := range sessionRoutes {
		if !covered[route] {
			t.Fatalf("route %q answers for one buyer but no case covers it: "+
				"add a row to TestSessionEndpointsIsolatePhoneNumbers", route)
		}
	}
	deleteAll(covered, sessionRoutes)
	if len(covered) > 0 {
		remaining := make([]string, 0, len(covered))
		for route := range covered {
			remaining = append(remaining, route)
		}
		sort.Strings(remaining)
		t.Fatalf("the isolation table names routes the router no longer serves: %v", remaining)
	}
}

func deleteAll(covered map[string]bool, routes []string) {
	for _, route := range routes {
		delete(covered, route)
	}
}

// marshalBody encodes a request body, or returns nil for the bodyless cases.
func marshalBody(t *testing.T, payload map[string]any) []byte {
	t.Helper()

	if payload == nil {
		return nil
	}
	return mustJSON(t, payload)
}
