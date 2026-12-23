package node

import (
	"encoding/base64"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

// CredentialType describes secrets that nodes can use. Nodes refer to a
// credential in a config field that must be named "credential".
type CredentialType struct {
	Type        string  `json:"type"`
	Label       string  `json:"label"`
	Description string  `json:"description"`
	Fields      []Field `json:"fields"`
	// Check returns the name of an invalid field and what is wrong with it.
	Check func(values map[string]string) (field, message string) `json:"-"`
	// OAuth is set for types that the user connects to an account.
	OAuth *OAuth `json:"oauth,omitempty"`
}

// Credential is a decrypted credential given to a node.
type Credential struct {
	Type   string
	Values map[string]string
}

// CredentialTypes returns every type. redirectURL is where services send the
// user back after connecting an account.
func CredentialTypes(redirectURL string) []CredentialType {
	return []CredentialType{
		{
			Type: "http_header", Label: "API key or token", Description: "Sent as an HTTP header",
			Fields: []Field{
				{Name: "name", Label: "Header", Type: "text", Default: "Authorization", Required: true},
				{Name: "value", Label: "Value", Type: "secret", Required: true, Help: "For a bearer token, enter Bearer followed by a space and the token."},
			},
			Check: func(v map[string]string) (string, string) {
				if !headerName.MatchString(v["name"]) {
					return "name", "is not a valid header name"
				}
				if strings.ContainsFunc(v["value"], unicode.IsControl) {
					return "value", "must not contain line breaks"
				}
				return "", ""
			},
		},
		{
			Type: "http_basic", Label: "Username and password", Description: "HTTP basic authentication",
			Fields: []Field{
				{Name: "username", Label: "Username", Type: "text", Required: true},
				{Name: "password", Label: "Password", Type: "secret", Required: true},
			},
		},
		{
			Type: "smtp", Label: "Email account (SMTP)", Description: "Sends email through your mail server",
			Fields: []Field{
				{Name: "host", Label: "Server", Type: "text", Required: true, Help: "For example: smtp.example.com"},
				{Name: "port", Label: "Port", Type: "text", Default: "587", Required: true},
				{Name: "security", Label: "Encryption", Type: "select", Options: []string{"STARTTLS", "TLS", "None"}, Required: true,
					Help: "STARTTLS usually uses port 587 and TLS port 465. None works only without a username."},
				{Name: "username", Label: "Username", Type: "text"},
				{Name: "password", Label: "Password", Type: "secret"},
				{Name: "from", Label: "Send from", Type: "text", Required: true, Help: "For example: Knotera <alerts@example.com>"},
			},
			Check: func(v map[string]string) (string, string) {
				if port, err := strconv.Atoi(v["port"]); err != nil || port < 1 || port > 65535 {
					return "port", "must be a number from 1 to 65535"
				}
				if _, err := mail.ParseAddress(v["from"]); err != nil {
					return "from", "must be a valid email address"
				}
				if v["security"] == "None" && v["username"] != "" {
					return "security", "must be STARTTLS or TLS when there is a username"
				}
				return "", ""
			},
		},
		{
			Type: "webhook_signature", Label: "Webhook signing secret", Description: "Checks that requests come from the sender you expect",
			Fields: []Field{
				{Name: "header", Label: "Signature header", Type: "text", Default: "X-Hub-Signature-256", Required: true,
					Help: "It must contain the hex HMAC-SHA256 of the request body, as GitHub sends it."},
				{Name: "secret", Label: "Secret", Type: "secret", Required: true},
			},
			Check: func(v map[string]string) (string, string) {
				if !headerName.MatchString(v["header"]) {
					return "header", "is not a valid header name"
				}
				if len(v["secret"]) < 16 {
					return "secret", "must have at least 16 characters"
				}
				return "", ""
			},
		},
		slackToken(), discordWebhook(), telegramToken(), githubToken(),
		gmailAccount(redirectURL), sheetsAccount(redirectURL), postgresDatabase(),
	}
}

// matches returns a Check for credentials whose only field is "secret".
func matches(pattern, message string) func(map[string]string) (string, string) {
	valid := regexp.MustCompile(pattern)
	return func(values map[string]string) (string, string) {
		if !valid.MatchString(values["secret"]) {
			return "secret", message
		}
		return "", ""
	}
}

func (c *Credential) authorize(req *http.Request) {
	switch c.Type {
	case "http_header":
		req.Header.Set(c.Values["name"], c.Values["value"])
	case "http_basic":
		req.SetBasicAuth(c.Values["username"], c.Values["password"])
	}
}

// Redact removes the credential's secrets from a decoded JSON value, in case a
// server repeats them in its response.
func (c *Credential) Redact(value any) any {
	if c == nil {
		return value
	}
	switch v := value.(type) {
	case string:
		return c.RedactText(v)
	case []any:
		for i := range v {
			v[i] = c.Redact(v[i])
		}
	case map[string]any:
		for key, item := range v {
			if clean := c.RedactText(key); clean != key {
				delete(v, key)
				key = clean
			}
			v[key] = c.Redact(item)
		}
	}
	return value
}

func (c *Credential) RedactText(text string) string {
	if c == nil {
		return text
	}
	for _, secret := range c.secrets() {
		if len(secret) >= 4 { // hiding shorter ones would only garble the text
			text = strings.ReplaceAll(text, secret, "[hidden]")
		}
	}
	return text
}

// secrets returns what Redact hides.
func (c *Credential) secrets() []string {
	switch c.Type {
	case "http_header":
		value := c.Values["value"]
		_, token, _ := strings.Cut(value, " ") // the part after "Bearer"
		return []string{value, token}
	case "http_basic", "smtp":
		pair := c.Values["username"] + ":" + c.Values["password"]
		return []string{base64.StdEncoding.EncodeToString([]byte(pair)), c.Values["password"]}
	}
	return []string{c.Values["secret"], c.Values["password"], c.Values["access_token"]}
}
