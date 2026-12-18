package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/matryer/is"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
)

// TestGuardNilVerifierIsPublic verifies Guard(nil) returns a nil rest.MidFunc —
// a no-op the Handle seam and ChainMiddleware skip — so a caller can build it
// unconditionally and routes stay public when auth is disabled.
func TestGuardNilVerifierIsPublic(t *testing.T) {
	is := is.New(t)

	is.Equal(Guard(nil), nil)          // nil verifier -> nil middleware
	is.Equal(Guard(nil, "admin"), nil) // roles don't matter when the verifier is nil
}

// TestGuardEnforcesAuthAndRole verifies a built Guard rejects a missing token
// (Unauthenticated) and a valid token lacking the role (PermissionDenied), and
// passes a valid token carrying the role.
func TestGuardEnforcesAuthAndRole(t *testing.T) {
	is := is.New(t)

	guard := Guard(testVerifier(t), "admin")
	is.True(guard != nil) // built when a verifier is present

	ok := func(_ context.Context, _ *http.Request) rest.ResponseEncoder {
		return rest.JSON("ok")
	}
	h := guard(ok)

	// No token -> Unauthenticated.
	resp := h(context.Background(), httptest.NewRequest(http.MethodPost, "/x", nil))
	e, isErr := resp.(*errs.Error)
	is.True(isErr)                         // rejected
	is.Equal(e.Code, errs.Unauthenticated) // missing token

	// Valid token without the role -> PermissionDenied.
	viewer := signHMAC(t, jwt.MapClaims{
		"sub": "u", "iss": "test-iss", "roles": []any{"viewer"},
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+viewer)
	resp = h(context.Background(), req)
	e, isErr = resp.(*errs.Error)
	is.True(isErr)                          // rejected
	is.Equal(e.Code, errs.PermissionDenied) // wrong role

	// Valid admin token -> passes through to the handler.
	admin := signHMAC(t, jwt.MapClaims{
		"sub": "u", "iss": "test-iss", "roles": []any{"admin"},
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	req = httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp = h(context.Background(), req)
	_, isErr = resp.(*errs.Error)
	is.True(!isErr) // authorized
}

// TestGuardNoRolesIsAuthOnly verifies Guard(v) with no roles is an
// authentication-only guard: any valid token passes, regardless of roles.
func TestGuardNoRolesIsAuthOnly(t *testing.T) {
	is := is.New(t)

	h := Guard(testVerifier(t))(func(_ context.Context, _ *http.Request) rest.ResponseEncoder {
		return rest.JSON("ok")
	})

	// A valid token with no matching roles still passes (auth-only).
	tok := signHMAC(t, jwt.MapClaims{
		"sub": "u", "iss": "test-iss", "roles": []any{"viewer"},
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	_, isErr := h(context.Background(), req).(*errs.Error)
	is.True(!isErr) // authenticated -> allowed

	// No token -> still rejected.
	_, isErr = h(context.Background(), httptest.NewRequest(http.MethodPost, "/x", nil)).(*errs.Error)
	is.True(isErr) // unauthenticated -> rejected
}

// TestRequireRoleAppNoRolesDenies verifies RequireRoleApp with no roles denies an
// authenticated principal (deny-by-default), unlike Guard which routes around it.
func TestRequireRoleAppNoRolesDenies(t *testing.T) {
	is := is.New(t)

	h := RequireRoleApp()(func(_ context.Context, _ *http.Request) rest.ResponseEncoder {
		return rest.JSON("ok")
	})

	ctx := WithPrincipal(context.Background(), &Principal{Subject: "u", Roles: []string{"admin"}})
	e, isErr := h(ctx, httptest.NewRequest(http.MethodPost, "/x", nil)).(*errs.Error)
	is.True(isErr)                          // authenticated but no roles configured
	is.Equal(e.Code, errs.PermissionDenied) // denied by default
}

// signedBy signs a token of the test verifier for sub with roles.
func signedBy(t *testing.T, sub string, roles ...any) string {
	t.Helper()
	return signHMAC(t, jwt.MapClaims{
		"sub": sub, "iss": "test-iss", "roles": roles,
		"exp": time.Now().Add(time.Hour).Unix(),
	})
}

// guardCode runs a request through h and returns the code of its error,
// errs.OK when the request passes.
func guardCode(h rest.HandlerFunc, r *http.Request) errs.Code {
	if e, ok := h(r.Context(), r).(*errs.Error); ok {
		return e.Code
	}
	return errs.OK
}

// GuardWith takes the token with Token, in place of the bearer header.
func TestGuardWithToken(t *testing.T) {
	is := is.New(t)
	h := GuardWith(GuardConfig{
		Verifier: testVerifier(t),
		Token: func(r *http.Request) (string, bool) {
			return APIKey(r, "X-Api-Key")
		},
	})(okHandler)

	r := httptest.NewRequest(http.MethodPost, "/x", nil)
	r.Header.Set("X-Api-Key", signedBy(t, "u"))
	is.Equal(guardCode(h, r), errs.OK)

	r = httptest.NewRequest(http.MethodPost, "/x", nil)
	r.Header.Set("Authorization", "Bearer "+signedBy(t, "u"))
	resp := h(r.Context(), r)
	e, isErr := resp.(*errs.Error)
	is.True(isErr)
	is.Equal(e.Code, errs.Unauthenticated)
	is.Equal(e.Message, "missing token") // not a bearer token it asks for
}

// With both Roles and Allow set, a principal needs both: one of the roles,
// and the yes of Allow (the rule of an admin or the user themselves, Allow
// alone, is in ExampleGuardWith).
func TestGuardWithRolesAndAllow(t *testing.T) {
	is := is.New(t)
	h := GuardWith(GuardConfig{
		Verifier: testVerifier(t),
		Roles:    []string{"editor"},
		Allow: func(r *http.Request, p *Principal) bool {
			return p.Subject == r.PathValue("id")
		},
	})(okHandler)

	put := func(id string, roles ...any) *http.Request {
		r := httptest.NewRequest(http.MethodPut, "/users/"+id, nil)
		r.SetPathValue("id", id)
		r.Header.Set("Authorization", "Bearer "+signedBy(t, "u1", roles...))
		return r
	}
	is.Equal(guardCode(h, put("u1", "editor")), errs.OK)
	is.Equal(guardCode(h, put("u2", "editor")), errs.PermissionDenied) // Allow says no
	is.Equal(guardCode(h, put("u1", "viewer")), errs.PermissionDenied) // no role
}

func okHandler(_ context.Context, _ *http.Request) rest.ResponseEncoder {
	return rest.JSON("ok")
}
