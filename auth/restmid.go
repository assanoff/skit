package auth

import (
	"context"
	"net/http"
	"slices"

	"github.com/assanoff/skit/errs"
	"github.com/assanoff/skit/rest"
)

// AuthenticateApp is the rest.MidFunc form of Authenticate: it extracts and
// verifies the bearer token and stores the resulting Principal in the context,
// then calls the next handler. Unlike Authenticate it does not write to the
// ResponseWriter; it returns an *errs.Error (Unauthenticated) so the failure
// flows through the typed handler chain and is encoded by rest.Respond. Use it
// as a per-route guard via the rest.Handle seam:
//
//	handle("POST /widgets", h.create, auth.AuthenticateApp(verifier))
func AuthenticateApp(v Verifier) rest.MidFunc {
	return guard(v, BearerToken, "missing bearer token", nil)
}

// guard verifies the token that token takes from a request, then asks allow,
// when set, whether the principal may make it; missing is the message of a
// request without a token.
func guard(
	v Verifier,
	token func(*http.Request) (string, bool),
	missing string,
	allow func(*http.Request, *Principal) bool,
) rest.MidFunc {
	return func(next rest.HandlerFunc) rest.HandlerFunc {
		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
			tok, ok := token(r)
			if !ok {
				return errs.Newf(errs.Unauthenticated, "%s", missing).
					WithMessageID("auth.missing_token")
			}
			p, err := v.Verify(ctx, tok)
			if err != nil {
				return errs.Wrapf(errs.Unauthenticated, err, "invalid token").
					WithMessageID("auth.invalid_token")
			}
			if allow != nil && !allow(r, p) {
				return errs.Newf(errs.PermissionDenied, "insufficient permissions").
					WithMessageID("auth.forbidden")
			}
			return next(WithPrincipal(ctx, p), r)
		}
	}
}

// OptionalApp is the rest.MidFunc form of Optional: it stores the Principal when
// a valid bearer token is present but never rejects the request. Pair it with
// RequireAuthenticatedApp or RequireRoleApp to enforce access per route.
func OptionalApp(v Verifier) rest.MidFunc {
	return func(next rest.HandlerFunc) rest.HandlerFunc {
		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
			if token, ok := BearerToken(r); ok {
				if p, err := v.Verify(ctx, token); err == nil {
					ctx = WithPrincipal(ctx, p)
				}
			}
			return next(ctx, r)
		}
	}
}

// RequireAuthenticatedApp is the rest.MidFunc form of RequireAuthenticated: it
// rejects requests that carry no Principal with Unauthenticated. Place it after
// OptionalApp, or use AuthenticateApp which both verifies and requires.
func RequireAuthenticatedApp() rest.MidFunc {
	return func(next rest.HandlerFunc) rest.HandlerFunc {
		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
			if _, ok := PrincipalFromContext(ctx); !ok {
				return errs.Newf(errs.Unauthenticated, "authentication required").
					WithMessageID("auth.required")
			}
			return next(ctx, r)
		}
	}
}

// RequireRoleApp is the rest.MidFunc form of RequireRole: it rejects requests
// whose Principal lacks at least one of roles — Unauthenticated when no
// principal is present, PermissionDenied when one is present without a required
// role. Called with no roles it denies every request (PermissionDenied); use
// RequireAuthenticatedApp for an authentication-only guard.
func RequireRoleApp(roles ...string) rest.MidFunc {
	return func(next rest.HandlerFunc) rest.HandlerFunc {
		return func(ctx context.Context, r *http.Request) rest.ResponseEncoder {
			p, ok := PrincipalFromContext(ctx)
			if !ok {
				return errs.Newf(errs.Unauthenticated, "authentication required").
					WithMessageID("auth.required")
			}
			if len(roles) == 0 || !p.HasAnyRole(roles...) {
				return errs.Newf(errs.PermissionDenied, "insufficient permissions").
					WithMessageID("auth.forbidden")
			}
			return next(ctx, r)
		}
	}
}

// Guard is the common case sealed into one rest.MidFunc: a single value
// verifies the bearer token, stores the Principal, and requires at least one
// of roles (authentication alone when no roles are given), as AuthenticateApp
// and RequireRoleApp do together. GuardWith takes the token and the rule of
// one's own.
//
// It returns nil when v is nil — a no-op that the rest.Handle seam and
// ChainMiddleware skip — so a caller can build it unconditionally and stay public
// when auth is disabled (the verifier is nil). Build it where you have the
// verifier and apply it at any level: a single route via the Handle seam, a group
// via router.WithApp, or the whole router via UseApp.
//
//	guard := auth.Guard(verifier, "admin") // nil (public) when verifier is nil
//	handle("POST /widgets", h.create, guard)
func Guard(v Verifier, roles ...string) rest.MidFunc {
	return GuardWith(GuardConfig{Verifier: v, Roles: roles})
}

// GuardConfig configures GuardWith; only Verifier is needed.
type GuardConfig struct {
	// Verifier checks the token. Nil makes GuardWith return nil, a guard that
	// lets every request through: auth is disabled.
	Verifier Verifier
	// Roles are the roles a principal needs one of; with none, any verified
	// principal passes.
	Roles []string
	// Token takes the token from a request; BearerToken by default. A request
	// without one is Unauthenticated.
	Token func(r *http.Request) (string, bool)
	// Allow, when set, decides whether the principal may make the request;
	// false is PermissionDenied. With Roles set too, a principal needs both.
	// It sees the request, so a rule can read its path or method — but
	// PathValue is empty on a route without the wildcard, as Subject is in a
	// token without "sub": compare them only when they are set, and only on
	// the routes whose wildcard names a user. A check that
	// needs storage belongs in the core, since a failed lookup here could only
	// answer 403.
	Allow func(r *http.Request, p *Principal) bool
}

// GuardWith is Guard with the token and the rule of one's own: it takes the
// token with cfg.Token, verifies it, checks cfg.Roles and asks cfg.Allow,
// and stores the Principal for the handler.
//
//	guard := auth.GuardWith(auth.GuardConfig{
//	    Verifier: verifier,
//	    Token: func(r *http.Request) (string, bool) {
//	        return auth.APIKey(r, "X-API-Key")
//	    },
//	    Allow: func(r *http.Request, p *auth.Principal) bool {
//	        return p.HasRole("admin") ||
//	            (p.Subject != "" && p.Subject == r.PathValue("id"))
//	    },
//	})
//	handle("PUT /users/{id}", h.update, guard)
func GuardWith(cfg GuardConfig) rest.MidFunc {
	if cfg.Verifier == nil {
		return nil
	}
	allow := cfg.Allow
	if len(cfg.Roles) > 0 {
		roles, also := slices.Clone(cfg.Roles), cfg.Allow
		allow = func(r *http.Request, p *Principal) bool {
			return p.HasAnyRole(roles...) && (also == nil || also(r, p))
		}
	}
	if cfg.Token == nil {
		return guard(cfg.Verifier, BearerToken, "missing bearer token", allow)
	}
	return guard(cfg.Verifier, cfg.Token, "missing token", allow)
}
