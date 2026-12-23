package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// google answers the requests that Knotera sends to Google.
type google struct {
	mu      sync.Mutex
	revoked bool
	scope   string
	forms   []url.Values
	sent    []string // authorization headers of sent emails
}

func (g *google) RoundTrip(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	raw, _ := io.ReadAll(req.Body)
	status, answer := 200, object{}
	switch req.URL.Host + req.URL.Path {
	case "oauth2.googleapis.com/token":
		form, _ := url.ParseQuery(string(raw))
		g.forms = append(g.forms, form)
		if g.revoked {
			status, answer = 400, object{"error": "invalid_grant"}
			break
		}
		answer = object{"access_token": fmt.Sprintf("access-%d", len(g.forms)), "expires_in": 60, "scope": g.scope}
		if form.Get("grant_type") == "authorization_code" {
			answer["refresh_token"] = "refresh-secret"
		}
	case "gmail.googleapis.com/gmail/v1/users/me/messages/send":
		var body struct{ Raw string }
		json.Unmarshal(raw, &body)
		message, _ := base64.URLEncoding.DecodeString(body.Raw)
		g.sent = append(g.sent, req.Header.Get("Authorization"))
		answer = object{"id": "m1", "echo": string(message)}
	default:
		status = 404
	}
	encoded, _ := json.Marshal(answer)
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Request: req,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(encoded)))}, nil
}

func TestConnectAccount(t *testing.T) {
	t.Parallel()
	const scope = "https://www.googleapis.com/auth/gmail.send"
	fake := &google{scope: scope}
	c := signedIn(t, func(cfg *config) { cfg.transport = fake })
	c.expect(422, "POST", "/api/credentials", `{"name": "x", "type": "gmail", "values": {"client_id": "x", "secret": "y"}}`)
	id := c.createCredential("gmail", map[string]string{"client_id": "x.apps.googleusercontent.com", "secret": "client-secret"})
	definition := flow([]string{"start webhook", `mail gmail {"credential": "` + id + `", "to": "a@example.com", "subject": "Hi", "body": "Hello"}`}, "start:main>mail")

	path, _ := c.createWorkflow()
	c.expect(201, "POST", path+"/versions", `{"base_version": 1, "definition": `+definition+`}`)
	if body := c.expect(422, "POST", path+"/activate", `{"version": 2}`).Body.String(); !strings.Contains(body, "not connected") {
		t.Errorf("unhelpful message: %s", body)
	}

	start := func() url.Values {
		t.Helper()
		location, err := url.Parse(c.expect(302, "GET", "/api/credentials/"+id+"/connect", "").Header().Get("Location"))
		if err != nil || location.Host != "accounts.google.com" {
			t.Fatalf("unexpected address %v (%v)", location, err)
		}
		return location.Query()
	}
	finish := func(user *client, query, want string) {
		t.Helper()
		if got := user.expect(303, "GET", "/api/oauth/callback?"+query, "").Header().Get("Location"); got != "/credentials?connection="+want {
			t.Errorf("%s: got %s, want %s", query, got, want)
		}
	}
	query := start()
	if query.Get("scope") != scope || query.Get("redirect_uri") != "http://knotera.test/api/oauth/callback" ||
		query.Get("access_type") != "offline" || query.Get("code_challenge") == "" || strings.Contains(fmt.Sprint(query), "client-secret") {
		t.Errorf("unexpected parameters: %v", query)
	}

	stranger := c.other()
	stranger.expect(201, "POST", "/api/auth/register", credentials("eve@example.com", password))
	stranger.expect(404, "GET", "/api/credentials/"+id+"/connect", "")
	finish(c, "state=unknown&code=x", "expired")
	finish(stranger, "state="+query.Get("state")+"&code=x", "expired")
	finish(c, "state="+start().Get("state")+"&error=access_denied", "denied")
	fake.scope = "something else"
	finish(c, "state="+start().Get("state")+"&code=x", "denied")
	fake.scope = scope
	if len(fake.forms) != 1 {
		t.Errorf("%d codes were exchanged, want 1", len(fake.forms))
	}
	state := start().Get("state")
	finish(c, "state="+state+"&code=good", "connected")
	finish(c, "state="+state+"&code=good", "expired") // works once
	if form := fake.forms[1]; form.Get("code") != "good" || form.Get("code_verifier") == "" || form.Get("client_secret") != "client-secret" {
		t.Errorf("unexpected exchange: %v", form)
	}

	list := c.expect(200, "GET", "/api/credentials", "").Body.String()
	var stored string
	if err := c.db.QueryRow(context.Background(), `SELECT encode(token, 'escape') FROM credentials`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list, `"connected":true`) || strings.Contains(list+stored, "refresh-secret") {
		t.Errorf("unexpected list or readable token: %s", list)
	}
	// Editing keeps the connection.
	c.expect(200, "PATCH", "/api/credentials/"+id, `{"name": "Mail"}`)

	// The token is always about to expire, so executions renew it, also at the same time.
	hook := c.activate(definition)
	c.startWorker()
	ids := make([]string, 5)
	for i := range ids {
		ids[i] = c.trigger(hook, `{}`)
	}
	for _, id := range ids {
		if exec, _ := c.finished(id); exec["status"] != "succeeded" || strings.Contains(fmt.Sprint(exec), "access-") {
			t.Errorf("unexpected execution: %v", exec)
		}
	}
	fake.mu.Lock()
	for _, header := range fake.sent {
		if !strings.HasPrefix(header, "Bearer access-") {
			t.Errorf("unexpected authorization %q", header)
		}
	}
	if last := fake.forms[len(fake.forms)-1]; len(fake.sent) != 5 || last.Get("refresh_token") != "refresh-secret" {
		t.Errorf("sent %d emails; last token request %v", len(fake.sent), last)
	}
	fake.revoked = true
	fake.mu.Unlock()

	if exec, _ := c.finished(c.trigger(hook, `{}`)); exec["status"] != "failed" || !strings.Contains(exec["error"].(string), "not connected") {
		t.Errorf("unexpected execution: %v", exec["error"])
	}
	if list := c.expect(200, "GET", "/api/credentials", "").Body.String(); !strings.Contains(list, `"connected":false`) {
		t.Errorf("a revoked account is still shown as connected: %s", list)
	}
}

func TestPostgresNode(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	db := c.db.Config().ConnConfig
	id := c.createCredential("postgres", map[string]string{"host": "127.0.0.1", "port": fmt.Sprint(db.Port),
		"database": db.Database, "username": db.User, "password": db.Password, "security": "None"})
	c.sql(`CREATE TABLE people (id int PRIMARY KEY, name text, big bigint, price numeric, tags jsonb, born date, ok bool)`)
	c.startWorker()
	run := func(query, parameters string) (object, object) {
		t.Helper()
		config, _ := json.Marshal(object{"credential": id, "query": query, "parameters": json.RawMessage(parameters)})
		exec, nodes := c.finished(c.trigger(c.activate(flow([]string{"start webhook", "db postgres " + string(config)}, "start:main>db")),
			`{"name": "x'); DROP TABLE people; --", "id": 7}`))
		output, _ := nodes["db"]["output"].(object)
		return exec, output
	}

	exec, output := run(`INSERT INTO people VALUES ($1, $2, 9007199254740993, 19.90, $3, '2026-01-02', $4) RETURNING *`,
		`["{{ trigger.body.id }}", "{{ trigger.body.name }}", {"a": [1]}, true]`)
	want := object{"count": 1.0, "rows": []any{object{"id": 7.0, "name": "x'); DROP TABLE people; --", "big": "9007199254740993",
		"price": 19.9, "tags": object{"a": []any{1.0}}, "born": "2026-01-02", "ok": true}}}
	if !reflect.DeepEqual(output, want) {
		t.Errorf("got %v (%v), want %v", output, exec["error"], want)
	}
	if _, output := run(`SELECT name FROM people WHERE name = $1`, `[null]`); !reflect.DeepEqual(output, object{"count": 0.0, "rows": []any{}}) {
		t.Errorf("unexpected empty result: %v", output)
	}

	for query, message := range map[string]string{
		`SELECT nope`:                  "nope",
		`SELECT 1; DELETE FROM people`: "multiple commands",
		`INSERT INTO people (id) SELECT generate_series(100, 1200) RETURNING id`: "LIMIT",
	} {
		if exec, _ := run(query, `[]`); exec["status"] != "failed" || !strings.Contains(exec["error"].(string), message) {
			t.Errorf("%s: %v %v", query, exec["status"], exec["error"])
		}
	}
	var count int
	if err := c.db.QueryRow(context.Background(), `SELECT count(*) FROM people`).Scan(&count); err != nil || count != 1 {
		t.Errorf("a failed query left %d rows, want 1 (%v)", count, err)
	}

	path, _ := c.createWorkflow()
	c.expect(201, "POST", path+"/versions", `{"base_version": 1, "definition": `+
		flow([]string{"start webhook", `db postgres {"credential": "` + id + `", "query": "SELECT '{{ trigger.body.name }}'"}`}, "start:main>db")+`}`)
	c.expect(422, "POST", path+"/activate", `{"version": 2}`)
}
