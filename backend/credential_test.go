package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func (c *client) createCredential(credentialType string, values map[string]string) string {
	c.t.Helper()
	body, _ := json.Marshal(object{"name": "My " + credentialType, "type": credentialType, "values": values})
	return decode(c.t, c.expect(201, "POST", "/api/credentials", string(body)))["id"].(string)
}

func TestCredentials(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	const secret = "s3cret-password"
	id := c.createCredential("smtp", map[string]string{
		"host": "smtp.example.com", "port": "587", "security": "STARTTLS", "username": "ada", "password": secret, "from": "a@example.com"})
	path := "/api/credentials/" + id

	var stored string
	if err := c.db.QueryRow(context.Background(), `SELECT encode(data, 'escape') || credentials::text FROM credentials`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, secret) || strings.Contains(stored, "smtp.example.com") {
		t.Error("values are stored unencrypted")
	}

	// Changing one value keeps the others, including the secret that the API does not show.
	updated := c.expect(200, "PATCH", path, `{"name": "Mail", "values": {"host": "mail.example.com"}}`)
	for _, res := range []string{updated.Body.String(), c.expect(200, "GET", path, "").Body.String(), c.expect(200, "GET", "/api/credentials", "").Body.String()} {
		if strings.Contains(res, secret) || strings.Contains(res, `"password"`) || !strings.Contains(res, `"Mail"`) {
			t.Errorf("unexpected response: %s", res)
		}
	}
	if values := decode(t, updated)["values"].(object); values["host"] != "mail.example.com" || values["username"] != "ada" {
		t.Errorf("unexpected values: %v", values)
	}

	for _, invalid := range []string{
		`{"name": "x", "type": "nope", "values": {}}`,
		`{"name": "", "type": "http_basic", "values": {"username": "a", "password": "b"}}`,
		`{"name": "x", "type": "http_basic", "values": {"username": "a"}}`,
		`{"name": "x", "type": "http_basic", "values": {"username": "a", "password": "b", "extra": "c"}}`,
		`{"name": "x", "type": "http_header", "values": {"name": "Bad Name", "value": "b"}}`,
		`{"name": "x", "type": "http_header", "values": {"name": "X-Key", "value": "a\r\nEvil: b"}}`,
		`{"name": "x", "type": "webhook_signature", "values": {"header": "X-Sig", "secret": "short"}}`,
	} {
		c.expect(422, "POST", "/api/credentials", invalid)
	}
	c.expect(422, "PATCH", path, `{"name": "Mail", "values": {"password": "x", "security": "None"}}`)

	stranger := c.other()
	stranger.expect(201, "POST", "/api/auth/register", credentials("eve@example.com", password))
	stranger.expect(404, "GET", path, "")
	stranger.expect(404, "PATCH", path, `{"name": "Mine"}`)
	stranger.expect(404, "DELETE", path, "")

	// Ciphertext that was changed, or moved to another user, is rejected.
	c.sql(`UPDATE credentials SET data = set_byte(data, 20, get_byte(data, 20) # 1)`)
	if body := c.expect(500, "GET", path, "").Body.String(); !strings.Contains(body, "ENCRYPTION_KEY") {
		t.Errorf("unhelpful error: %s", body)
	}
	c.sql(`UPDATE credentials SET data = set_byte(data, 20, get_byte(data, 20) # 1)`)
	c.expect(200, "GET", path, "")
	c.sql(`UPDATE credentials SET user_id = (SELECT id FROM users WHERE email = 'eve@example.com')`)
	stranger.expect(500, "GET", path, "")
}

func TestHTTPCredential(t *testing.T) {
	t.Parallel()
	const token = "tok-123456789"
	server := newTarget(t, func(w http.ResponseWriter, r *http.Request, _ int) { // echoes the secret everywhere
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		json.NewEncoder(w).Encode(object{"seen": r.Header.Get("Authorization"), token: []string{"key " + token}})
	})
	c := signedIn(t)
	bearer := c.createCredential("http_header", map[string]string{"name": "Authorization", "value": "Bearer " + token})
	basic := c.createCredential("http_basic", map[string]string{"username": "ada", "password": "basic-password"})
	withCredential := func(id string) string {
		return strings.Replace(chain(server.URL, ""), `"method": "POST"`, `"method": "POST", "credential": "`+id+`"`, 1)
	}
	c.startWorker()

	exec, nodes := c.finished(c.trigger(c.activate(withCredential(bearer)), `{"id": 1, "amount": 500}`))
	if exec["status"] != "succeeded" || server.requests[0].Header.Get("Authorization") != "Bearer "+token {
		t.Fatalf("%v, sent %q", exec["error"], server.requests[0].Header.Get("Authorization"))
	}
	if history := fmt.Sprint(exec); strings.Contains(history, token) || !strings.Contains(history, "[hidden]") {
		t.Errorf("the secret is in the history: %v", nodes["http_1"])
	}
	_, _ = c.finished(c.trigger(c.activate(withCredential(basic)), `{"id": 1, "amount": 500}`))
	if user, pass, _ := server.requests[1].BasicAuth(); user != "ada" || pass != "basic-password" {
		t.Errorf("unexpected basic auth: %s %s", user, pass)
	}

	// An active workflow protects its credential.
	if body := c.expect(409, "DELETE", "/api/credentials/"+bearer, "").Body.String(); !strings.Contains(body, "Orders") {
		t.Errorf("the message does not name the workflow: %s", body)
	}

	// Another user cannot use it, nor can a step that needs a different type.
	stranger := c.other()
	stranger.expect(201, "POST", "/api/auth/register", credentials("eve@example.com", password))
	for user, id := range map[*client]string{stranger: bearer, c: c.createCredential("webhook_signature", map[string]string{"header": "X-Sig", "secret": strings.Repeat("s", 16)})} {
		path, _ := user.createWorkflow()
		user.expect(201, "POST", path+"/versions", `{"base_version": 1, "definition": `+withCredential(id)+`}`)
		user.expect(422, "POST", path+"/activate", `{"version": 2}`)
	}
}

func TestMissingCredentialFailsExecution(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	id := c.createCredential("http_basic", map[string]string{"username": "ada", "password": "basic-password"})
	hook := c.activate(strings.Replace(chain(server.URL, ""), `"method": "POST"`, `"method": "POST", "credential": "`+id+`"`, 1))
	c.sql(`DELETE FROM credentials`)
	c.startWorker()
	exec, _ := c.finished(c.trigger(hook, `{"id": 1, "amount": 500}`))
	if exec["status"] != "failed" || !strings.Contains(exec["error"].(string), "no longer exists") || server.count() != 0 {
		t.Errorf("unexpected execution: %v after %d requests", exec, server.count())
	}
}

func TestWebhookSignature(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	const secret = "0123456789abcdef"
	id := c.createCredential("webhook_signature", map[string]string{"header": "X-Hub-Signature-256", "secret": secret})
	hook := c.activate(strings.Replace(chain("http://127.0.0.1:1", ""), `"config": {}`, `"config": {"credential": "`+id+`"}`, 1))

	body := `{"id":  1}` // the exact bytes are signed, including the spaces
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	signature := hex.EncodeToString(mac.Sum(nil))

	c.expect(202, "POST", hook, body, "X-Hub-Signature-256", "sha256="+signature)
	c.expect(202, "POST", hook, body, "X-Hub-Signature-256", signature)
	c.expect(401, "POST", hook, body)
	c.expect(401, "POST", hook, body, "X-Hub-Signature-256", "sha256=")
	c.expect(401, "POST", hook, body, "X-Hub-Signature-256", "sha256=zz")
	c.expect(401, "POST", hook, `{"id": 1}`, "X-Hub-Signature-256", "sha256="+signature)
	c.sql(`DELETE FROM credentials`)
	c.expect(401, "POST", hook, body, "X-Hub-Signature-256", "sha256="+signature) // never falls back to unchecked
}
