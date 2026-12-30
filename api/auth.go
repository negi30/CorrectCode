package main

// Site login. The judge runs other people's code on a small server, so a
// public deployment is password protected. nginx asks GET /api/auth/check
// (auth_request) before serving any page or API call; this file answers it.
//
// The session is a signed cookie: "<user>|<expiry>|<hmac>". No session table,
// nothing to clean up; changing SESSION_SECRET logs everyone out.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookie = "cc_session"
	sessionTTL    = 7 * 24 * time.Hour
)

type Auth struct {
	user, password string
	secret         []byte
}

// newAuth returns nil when no password is configured (local dev: site is open).
func newAuth() *Auth {
	pw := os.Getenv("BASIC_AUTH_PASSWORD")
	if pw == "" {
		return nil
	}
	a := &Auth{user: envOr("BASIC_AUTH_USER", "admin"), password: pw}
	if s := os.Getenv("SESSION_SECRET"); s != "" {
		a.secret = []byte(s)
	} else {
		a.secret = make([]byte, 32)
		_, _ = rand.Read(a.secret)
		log.Println("auth: SESSION_SECRET not set, logins reset when the API restarts")
	}
	return a
}

func (a *Auth) sign(payload string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *Auth) token(user string, exp time.Time) string {
	p := user + "|" + strconv.FormatInt(exp.Unix(), 10)
	return base64.RawURLEncoding.EncodeToString([]byte(p + "|" + a.sign(p)))
}

// valid reports whether the request carries an unexpired, correctly signed session.
func (a *Auth) valid(r *http.Request) (string, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", false
	}
	p := parts[0] + "|" + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(a.sign(p))) {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return parts[0], true
}

func eq(x, y string) bool {
	hx, hy := sha256.Sum256([]byte(x)), sha256.Sum256([]byte(y))
	return subtle.ConstantTimeCompare(hx[:], hy[:]) == 1
}

func setSession(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

// requireLogin makes the API check the session itself, so it stays protected even
// if something other than nginx can reach its port. These paths must stay open.
func (app *App) requireLogin(next http.Handler) http.Handler {
	open := map[string]bool{
		"/api/health": true, "/api/auth/check": true, "/api/me": true,
		"/api/login": true, "/api/logout": true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if app.auth != nil && !open[r.URL.Path] {
			if _, ok := app.auth.valid(r); !ok {
				writeError(w, http.StatusUnauthorized, "login required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// GET /api/auth/check : 204 = logged in (or login disabled), 401 = not.
func (app *App) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	if app.auth == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, ok := app.auth.valid(r); ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.WriteHeader(http.StatusUnauthorized)
}

// GET /api/me : who is logged in (for the top bar). Always 200; user is null if nobody.
func (app *App) handleMe(w http.ResponseWriter, r *http.Request) {
	if app.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil, "auth": false})
		return
	}
	if user, ok := app.auth.valid(r); ok {
		writeJSON(w, http.StatusOK, map[string]any{"user": user, "auth": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": nil, "auth": true}) // login needed
}

// POST /api/login {"username","password"}
func (app *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if app.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil})
		return
	}
	var req struct{ Username, Password string }
	if !decodeBody(w, r, &req) {
		return
	}
	userOK, passOK := eq(req.Username, app.auth.user), eq(req.Password, app.auth.password)
	if !userOK || !passOK {
		time.Sleep(700 * time.Millisecond) // slows down password guessing
		log.Printf("auth: failed login from %s", r.Header.Get("X-Real-IP"))
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	setSession(w, r, app.auth.token(app.auth.user, time.Now().Add(sessionTTL)), int(sessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{"user": app.auth.user})
}

// POST /api/logout
func (app *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	setSession(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
