package controller

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"knotera/internal/model"
	"knotera/internal/service"
)

const (
	sessionCookie = "knotera_session"
	authLimit     = 10
	authWindow    = 5 * time.Minute
)

type Auth struct {
	auth         *service.Auth
	limiter      *service.Limiter
	secureCookie bool
	trustProxy   bool
}

func NewAuth(auth *service.Auth, limiter *service.Limiter, secureCookie, trustProxy bool) *Auth {
	return &Auth{auth, limiter, secureCookie, trustProxy}
}

func (c *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/register", c.limit(c.signIn(c.auth.Register, http.StatusCreated)))
	mux.HandleFunc("POST /api/auth/login", c.limit(c.signIn(c.auth.Login, http.StatusOK)))
	mux.HandleFunc("POST /api/auth/logout", c.logout)
	mux.HandleFunc("GET /api/auth/me", c.RequireUser(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, currentUser(r))
	}))
}

// signIn handles register and login, which differ only in the service call.
func (c *Auth) signIn(do func(ctx context.Context, email, password string) (model.User, string, error), status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Email, Password string }
		if !readJSON(w, r, &body) {
			return
		}
		user, token, err := do(r.Context(), body.Email, body.Password)
		if err != nil {
			fail(w, r, err)
			return
		}
		c.setCookie(w, token, int(service.SessionTTL.Seconds()))
		writeJSON(w, status, user)
	}
}

func (c *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := c.auth.Logout(r.Context(), cookie.Value); err != nil {
			fail(w, r, err)
			return
		}
	}
	c.setCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (c *Auth) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: c.secureCookie, SameSite: http.SameSiteLaxMode,
	})
}

func (c *Auth) limit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if forwarded := r.Header.Values("X-Forwarded-For"); c.trustProxy && len(forwarded) > 0 {
			// The last entry was added by our proxy; earlier ones can be forged.
			parts := strings.Split(forwarded[len(forwarded)-1], ",")
			ip = strings.TrimSpace(parts[len(parts)-1])
		}
		allowed, err := c.limiter.Allow(r.Context(), "auth:"+ip, authLimit, authWindow)
		if err != nil {
			fail(w, r, err)
			return
		}
		if !allowed {
			tooMany(w, authWindow)
			return
		}
		next(w, r)
	}
}

type userKey struct{}

func (c *Auth) RequireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			fail(w, r, service.ErrUnauthenticated)
			return
		}
		user, err := c.auth.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			fail(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	}
}

func currentUser(r *http.Request) model.User { return r.Context().Value(userKey{}).(model.User) }
