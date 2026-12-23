package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"knotera/internal/worker"
)

const password = "correct horse battery"

// client calls the handler from its own IP address and keeps its session cookie.
type client struct {
	t       *testing.T
	handler http.Handler
	ip      string
	cookie  *http.Cookie
	db      *pgxpool.Pool
	newJobs func() *worker.Worker // a worker, as another instance would have
}

func (c *client) do(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = c.ip + ":1234"
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	res := httptest.NewRecorder()
	c.handler.ServeHTTP(res, req)
	for _, cookie := range res.Result().Cookies() {
		c.cookie = cookie
	}
	return res
}

func (c *client) expect(status int, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	res := c.do(method, path, body, headers...)
	if res.Code != status {
		c.t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, status, res.Body)
	}
	return res
}

func (c *client) other() *client {
	return &client{t: c.t, handler: c.handler, ip: randomIP(), db: c.db}
}

func randomIP() string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf("[2001:db8::%x:%x:%x:%x]", b[0:2], b[2:4], b[4:6], b[6:8])
}

func credentials(email, password string) string {
	b, _ := json.Marshal(map[string]string{"email": email, "password": password})
	return string(b)
}

// newApp runs the real application against a new, temporary database.
func newApp(t *testing.T, allowSignup bool, change ...func(*config)) *client {
	t.Helper()
	ctx := context.Background()
	adminURL := cmp.Or(os.Getenv("TEST_DATABASE_URL"), "postgres://knotera:knotera@localhost:5432/knotera")
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("tests need the Docker services: %v", err)
	}
	name := "test_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		admin.Close(ctx)
	})

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	cfg := config{
		databaseURL:   u.String(),
		redisURL:      cmp.Or(os.Getenv("TEST_REDIS_URL"), "redis://localhost:6379/15"),
		allowSignup:   allowSignup,
		publicURL:     "http://knotera.test",
		concurrency:   5,
		retentionDays: 7,
		encryptionKey: make([]byte, 32),
		retryDelay:    time.Millisecond,
		queue:         name, // tests share Redis but not a queue
		// Test servers listen on loopback, over IPv4 only.
		allowedPrivate: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
		bcryptCost:     bcrypt.MinCost, // the race detector makes real hashing very slow
	}
	for _, f := range change {
		f(&cfg)
	}
	db, rdb, err := connect(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := asynq.NewInspectorFromRedisClient(rdb).DeleteQueue(name, true); err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
			t.Error(err)
		}
		db.Close()
		rdb.Close()
	})
	handler, _, err := build(cfg, db, rdb)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, handler: handler, ip: randomIP(), db: db, newJobs: func() *worker.Worker {
		_, jobs, err := build(cfg, db, rdb)
		if err != nil {
			t.Fatal(err)
		}
		return jobs
	}}
}

func TestSession(t *testing.T) {
	t.Parallel()
	c := newApp(t, false)
	c.expect(200, "GET", "/healthz", "")
	c.expect(401, "GET", "/api/auth/me", "")

	res := c.expect(201, "POST", "/api/auth/register", credentials(" Ada@Example.com ", password))
	if body := res.Body.String(); !strings.Contains(body, `"ada@example.com"`) || strings.Contains(body, "password") {
		t.Errorf("unexpected user body: %s", body)
	}
	if !c.cookie.HttpOnly || c.cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("unsafe cookie: %v", c.cookie)
	}
	c.expect(200, "GET", "/api/auth/me", "")

	old := c.cookie
	c.expect(204, "POST", "/api/auth/logout", "")
	c.cookie = old // the server must reject it even if the browser kept it
	c.expect(401, "GET", "/api/auth/me", "")

	c.expect(401, "POST", "/api/auth/login", credentials("ada@example.com", "wrong password"))
	c.expect(401, "POST", "/api/auth/login", credentials("nobody@example.com", password))
	c.expect(200, "POST", "/api/auth/login", credentials("ADA@example.com", password))
	c.expect(200, "GET", "/api/auth/me", "")
}

func TestRegistration(t *testing.T) {
	t.Parallel()

	t.Run("only one of several concurrent first users wins", func(t *testing.T) {
		t.Parallel()
		app := newApp(t, false)
		codes := make([]int, 5)
		var wg sync.WaitGroup
		for i := range codes {
			c := app.other()
			wg.Go(func() {
				codes[i] = c.do("POST", "/api/auth/register", credentials(fmt.Sprintf("u%d@example.com", i), password)).Code
			})
		}
		wg.Wait()
		created := 0
		for _, code := range codes {
			if code == 201 {
				created++
			} else if code != 403 {
				t.Errorf("unexpected status %d", code)
			}
		}
		if created != 1 {
			t.Errorf("created %d users, want 1: %v", created, codes)
		}
	})

	t.Run("open signup", func(t *testing.T) {
		t.Parallel()
		c := newApp(t, true)
		c.expect(201, "POST", "/api/auth/register", credentials("a@example.com", password))
		c.expect(201, "POST", "/api/auth/register", credentials("b@example.com", password))
		c.expect(409, "POST", "/api/auth/register", credentials("A@example.com", password))
		c.expect(422, "POST", "/api/auth/register", credentials("not an email", "short"))
		c.expect(422, "POST", "/api/auth/register", credentials("c@example.com", strings.Repeat("x", 73)))
	})
}

func TestRequestProtection(t *testing.T) {
	t.Parallel()
	c := newApp(t, false)
	login := credentials("a@example.com", password)

	c.expect(403, "POST", "/api/auth/login", login, "Sec-Fetch-Site", "cross-site")
	c.expect(415, "POST", "/api/auth/login", login, "Content-Type", "text/plain")
	c.expect(400, "POST", "/api/auth/login", "{")
	c.expect(413, "POST", "/api/auth/login", credentials("a@example.com", strings.Repeat("x", 1<<20)))

	for range 7 { // three attempts were counted above; the cross-site one was not
		c.expect(401, "POST", "/api/auth/login", login)
	}
	if res := c.expect(429, "POST", "/api/auth/login", login); res.Header().Get("Retry-After") == "" {
		t.Error("Retry-After is missing")
	}
	c.other().expect(401, "POST", "/api/auth/login", login)
}

func TestLoadConfig(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "postgres://x", "REDIS_URL": "redis://x", "PUBLIC_URL": "https://x.example",
		"ENCRYPTION_KEY": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	cfg, err := loadConfig(func(k string) string { return env[k] })
	if err != nil || !cfg.https || cfg.port != "8080" || cfg.allowSignup {
		t.Errorf("unexpected config %+v, error %v", cfg, err)
	}

	env = map[string]string{"PUBLIC_URL": "nope", "ALLOW_SIGNUP": "maybe", "ENCRYPTION_KEY": "c2hvcnQ="}
	_, err = loadConfig(func(k string) string { return env[k] })
	for _, name := range []string{"DATABASE_URL", "REDIS_URL", "PUBLIC_URL", "ALLOW_SIGNUP", "ENCRYPTION_KEY"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
}
