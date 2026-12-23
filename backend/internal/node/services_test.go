package node

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// service returns a client whose requests all get the same answer, and the
// last request with its decoded body.
func service(status int, answer string) (*http.Client, *http.Request, map[string]any) {
	last, body := &http.Request{}, map[string]any{}
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: transport(func(req *http.Request) (*http.Response, error) {
			*last = *req
			clear(body)
			if req.Body != nil {
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
			}
			return &http.Response{
				StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(answer)),
				Header: http.Header{"Content-Type": {"application/json"}, "Location": {"https://elsewhere.example"}}, Request: req,
			}, nil
		}),
	}, last, body
}

// The answers follow the examples in each service's documentation.
var services = map[string]struct {
	node            func(*http.Client) Type
	secret          string
	config          map[string]any
	answer          string
	url, authorized string
	payload, output map[string]any
}{
	"slack": {
		slack, "xoxb-1-secret", map[string]any{"channel": "#alerts", "text": "<!channel> <https://a.example|link> é"},
		`{"ok": true, "channel": "C1", "ts": "1503435956.000247", "message": {}}`,
		"https://slack.com/api/chat.postMessage", "Bearer xoxb-1-secret",
		map[string]any{"channel": "#alerts", "text": "&lt;!channel> <https://a.example|link> é"},
		map[string]any{"channel": "C1", "ts": "1503435956.000247"},
	},
	"discord": {
		discord, "https://discord.com/api/webhooks/1/secret", map[string]any{"text": "@everyone hi"},
		`{"id": "99", "channel_id": "7", "content": "@everyone hi"}`,
		"https://discord.com/api/webhooks/1/secret?wait=true", "",
		map[string]any{"content": "@everyone hi", "allowed_mentions": map[string]any{"parse": []any{"users", "roles"}}},
		map[string]any{"message_id": "99", "channel_id": "7"},
	},
	"telegram": {
		telegram, "123:secret", map[string]any{"chat": -1001234567890.0, "text": 42.0}, // whole expressions keep their type
		`{"ok": true, "result": {"message_id": 5, "chat": {"id": -1001234567890}}}`,
		"https://api.telegram.org/bot123:secret/sendMessage", "",
		map[string]any{"chat_id": "-1001234567890", "text": "42"},
		map[string]any{"message_id": 5.0},
	},
	"github issue": {
		githubIssue, "github_pat_secret", map[string]any{"repository": "octo/hello.world", "title": "Broken", "body": nil},
		`{"id": 1, "number": 1347, "html_url": "https://github.com/octo/hello.world/issues/1347"}`,
		"https://api.github.com/repos/octo/hello.world/issues", "Bearer github_pat_secret",
		map[string]any{"title": "Broken", "body": ""},
		map[string]any{"id": 1.0, "number": 1347.0, "url": "https://github.com/octo/hello.world/issues/1347"},
	},
	"github comment": {
		githubComment, "github_pat_secret", map[string]any{"repository": "octo/hello", "number": 1347.0, "body": "Me too"},
		`{"id": 2, "html_url": "https://github.com/octo/hello/issues/1347#issuecomment-2"}`,
		"https://api.github.com/repos/octo/hello/issues/1347/comments", "Bearer github_pat_secret",
		map[string]any{"body": "Me too"},
		map[string]any{"id": 2.0, "url": "https://github.com/octo/hello/issues/1347#issuecomment-2"},
	},
}

func TestServices(t *testing.T) {
	for name, test := range services {
		t.Run(name, func(t *testing.T) {
			input := Input{Config: test.config, Credential: &Credential{Values: map[string]string{"secret": test.secret}}}
			client, req, payload := service(200, test.answer)
			result, err := test.node(client).Run(t.Context(), input)
			if err != nil || !reflect.DeepEqual(result.Output, any(test.output)) {
				t.Errorf("output %v (%v), want %v", result.Output, err, test.output)
			}
			if req.Method != "POST" || req.URL.String() != test.url || req.Header.Get("Authorization") != test.authorized || req.Header.Get("User-Agent") == "" {
				t.Errorf("unexpected request: %s %s %v", req.Method, req.URL, req.Header)
			}
			if !reflect.DeepEqual(payload, test.payload) {
				t.Errorf("sent %v, want %v", payload, test.payload)
			}

			for _, failing := range []struct {
				status    int
				answer    string
				permanent bool
				message   string
			}{
				{400, `{"message": "too long"}`, true, "too long"},
				{401, `{"ok": false, "description": "Unauthorized token"}`, true, "Unauthorized token"},
				{429, `{"message": "slow down"}`, false, "slow down"},
				{503, `not JSON`, false, "Service Unavailable"},
				{301, `{"message": "Moved"}`, true, "301"}, // a renamed repository
				{200, `not JSON`, true, "unexpected response"},
			} {
				client, _, _ := service(failing.status, failing.answer)
				_, err := test.node(client).Run(t.Context(), input)
				if err == nil || IsPermanent(err) != failing.permanent || !strings.Contains(err.Error(), failing.message) {
					t.Errorf("status %d: got %v (permanent: %v)", failing.status, err, IsPermanent(err))
				}
			}

			offline := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}
			if _, err := test.node(offline).Run(t.Context(), input); err == nil || IsPermanent(err) || strings.Contains(err.Error(), "secret") {
				t.Errorf("got %v, want a temporary error without the secret", err)
			}
		})
	}
}

func TestSlackErrors(t *testing.T) {
	for code, permanent := range map[string]bool{"invalid_auth": true, "not_in_channel": true, "ratelimited": false, "internal_error": false} {
		client, _, _ := service(200, `{"ok": false, "error": "`+code+`"}`)
		_, err := slack(client).Run(t.Context(), Input{Credential: &Credential{}})
		if err == nil || IsPermanent(err) != permanent {
			t.Errorf("%s: got %v (permanent: %v)", code, err, IsPermanent(err))
		}
	}
}

func TestGitHubInput(t *testing.T) {
	client, req, _ := service(200, `{}`)
	issue := githubIssue(client)
	for name, valid := range map[string]bool{
		"octo/hello": true, "octo/.github": true, "octo/a.b-c_d": true, "octo/..hidden": true,
		"octo": false, "octo/..": false, "octo/.": false, "../x": false, "a/b/c": false, "octo/hello?x": false, "octo/a b": false, "": false,
	} {
		config := map[string]any{"repository": name}
		if field, _ := issue.Check(config); (field == "") != valid {
			t.Errorf("%q: check returned %q", name, field)
		}
		if _, err := issue.Run(t.Context(), Input{Config: config, Credential: &Credential{}}); (err == nil) != valid || (err != nil && !IsPermanent(err)) {
			t.Errorf("%q: got %v", name, err)
		}
	}
	if field, _ := issue.Check(map[string]any{"repository": "{{ trigger.body.repository }}"}); field != "" {
		t.Error("an expression was rejected")
	}
	for number, path := range map[any]string{"#42": "/repos/o/r/issues/42/comments", 7.0: "/repos/o/r/issues/7/comments", "0": "", "1/../..": "", "1.5": ""} {
		*req = http.Request{}
		_, err := githubComment(client).Run(t.Context(), Input{Config: map[string]any{"repository": "o/r", "number": number}, Credential: &Credential{}})
		if (err == nil) != (path != "") || (path != "" && req.URL.Path != path) {
			t.Errorf("%v: got %v (%v)", number, req.URL, err)
		}
	}
}

// TestTypes checks the rules that every node and credential must follow.
func TestTypes(t *testing.T) {
	credentials := map[string]CredentialType{}
	for _, c := range CredentialTypes("") {
		if _, exists := credentials[c.Type]; exists {
			t.Errorf("credential %s exists twice", c.Type)
		}
		credentials[c.Type] = c
		// Every stored secret must be hidden if a server repeats it.
		used := Credential{Type: c.Type, Values: map[string]string{}}
		for _, field := range c.Fields {
			used.Values[field.Name] = "value-of-" + field.Name
		}
		for _, field := range c.Fields {
			if field.Type == "secret" && used.RedactText(used.Values[field.Name]) != "[hidden]" {
				t.Errorf("credential %s: %s is not redacted; name it \"secret\" or add it to secrets()", c.Type, field.Name)
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range All(nil, nil) {
		if seen[n.Type] {
			t.Errorf("node %s exists twice", n.Type)
		}
		seen[n.Type] = true
		if n.Label == "" || n.Description == "" || n.Icon == "" || n.Fields == nil || len(n.Outputs) == 0 || !slices.Contains([]string{"trigger", "logic", "action"}, n.Kind) {
			t.Errorf("node %s is incomplete", n.Type)
		}
		if (n.Run == nil) != (n.Kind == "trigger" || n.Type == LoopType) {
			t.Errorf("node %s: only triggers and loops have no Run", n.Type)
		}
		for _, field := range n.Fields {
			if field.Type != "credential" {
				continue
			}
			if field.Name != "credential" {
				t.Errorf("node %s: the credential field must be named \"credential\"", n.Type)
			}
			for _, name := range field.Credentials {
				if _, ok := credentials[name]; !ok {
					t.Errorf("node %s: unknown credential %s", n.Type, name)
				}
			}
		}
	}
}

func TestServiceCredentials(t *testing.T) {
	valid := map[string][]string{
		"slack":    {"xoxb-123-abc", "xoxe.xoxb-1-abc"},
		"discord":  {"https://discord.com/api/webhooks/123/a-B_c", "https://discordapp.com/api/v10/webhooks/123/abc"},
		"telegram": {"123456:ABC-def_1"},
		"github":   {"github_pat_11ABC_def", "ghp_abc"},
	}
	invalid := map[string][]string{
		"slack":    {"abc", "xoxb-1\nX: y"},
		"discord":  {"https://discord.com.evil.example/api/webhooks/1/a", "http://discord.com/api/webhooks/1/a", "https://discord.com/api/webhooks/1/a?x=1"},
		"telegram": {"123", "123:abc/../x"},
		"github":   {"Bearer ghp_abc", ""},
	}
	for _, c := range CredentialTypes("") {
		for _, secret := range valid[c.Type] {
			if _, message := c.Check(map[string]string{"secret": secret}); message != "" {
				t.Errorf("%s: %q was rejected: %s", c.Type, secret, message)
			}
		}
		for _, secret := range invalid[c.Type] {
			if field, _ := c.Check(map[string]string{"secret": secret}); field != "secret" {
				t.Errorf("%s: %q was accepted", c.Type, secret)
			}
		}
	}
}
