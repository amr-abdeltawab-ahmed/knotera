package node

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"knotera/internal/model"
)

var (
	// ErrDisconnected means the user must connect the account again.
	ErrDisconnected = errors.New("the account is not connected; connect it on the Credentials page")
	// ErrNoPermission means the user did not allow what the credential needs.
	ErrNoPermission = errors.New("the permission was not granted")
)

// OAuth describes how to connect an account. The credential must have the
// fields "client_id" and "secret". Nodes find the token in "access_token".
type OAuth struct {
	RedirectURL  string            `json:"redirect_url"`
	AuthorizeURL string            `json:"-"`
	TokenURL     string            `json:"-"`
	Scope        string            `json:"-"`
	Params       map[string]string `json:"-"` // extra parameters for AuthorizeURL
}

// Start returns the page where the user allows access. verifier is a secret
// that Exchange must repeat.
func (o *OAuth) Start(credential map[string]string, state, verifier string) string {
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {credential["client_id"]}, "redirect_uri": {o.RedirectURL},
		"scope": {o.Scope}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	for name, value := range o.Params {
		query.Set(name, value)
	}
	return o.AuthorizeURL + "?" + query.Encode()
}

// Exchange turns the code from the redirect into a token.
func (o *OAuth) Exchange(ctx context.Context, client *http.Client, credential map[string]string, code, verifier string) (*model.Token, error) {
	token, scope, err := o.request(ctx, client, credential, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {o.RedirectURL}, "code_verifier": {verifier}})
	if err != nil {
		return nil, err
	}
	if scope != "" && !slices.Contains(strings.Fields(scope), o.Scope) {
		return nil, ErrNoPermission // users can clear the checkbox
	}
	if token.RefreshToken == "" {
		return nil, errors.New("the service did not return a refresh token")
	}
	return token, nil
}

// Refresh returns a token with a new expiry.
func (o *OAuth) Refresh(ctx context.Context, client *http.Client, credential map[string]string, old *model.Token) (*model.Token, error) {
	token, _, err := o.request(ctx, client, credential, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {old.RefreshToken}})
	if err != nil {
		return nil, err
	}
	if token.RefreshToken == "" {
		token.RefreshToken = old.RefreshToken
	}
	return token, nil
}

func (o *OAuth) request(ctx context.Context, client *http.Client, credential map[string]string, form url.Values) (token *model.Token, scope string, err error) {
	form.Set("client_id", credential["client_id"])
	form.Set("client_secret", credential["secret"])
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := do(client, req)
	if res == nil {
		return nil, "", err
	}
	body, _ := res.body.(map[string]any)
	if body["error"] == "invalid_grant" { // expired, revoked, or already used
		return nil, "", ErrDisconnected
	}
	if err != nil {
		return nil, "", fmt.Errorf("%w: %s %s", err, Text(body["error"]), Text(body["error_description"]))
	}
	token = &model.Token{}
	token.AccessToken, _ = body["access_token"].(string)
	token.RefreshToken, _ = body["refresh_token"].(string)
	seconds, _ := body["expires_in"].(float64)
	token.ExpiresAt = time.Now().Add(time.Duration(seconds) * time.Second)
	if token.AccessToken == "" {
		return nil, "", Permanent(fmt.Errorf("unexpected token response with status %d", res.status))
	}
	scope, _ = body["scope"].(string)
	return token, scope, nil
}
