package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"knotera/internal/safenet"
)

func httpRequest(client *http.Client) Type {
	return Type{
		Type: "http", Label: "HTTP Request", Kind: "action", Outputs: []string{"main"},
		Icon:        "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c-5 5-5 13 0 18 5-5 5-13 0-18z",
		Description: "Calls a web API",
		Fields: []Field{
			{Name: "method", Label: "Method", Type: "select", Options: []string{"GET", "POST", "PUT", "PATCH", "DELETE"}, Required: true},
			{Name: "url", Label: "URL", Type: "text", Required: true},
			{Name: "credential", Label: "Authentication", Type: "credential", Credentials: []string{"http_header", "http_basic"},
				Help: "Sent to the server in the URL, so make sure you trust it."},
			{Name: "headers", Label: "Headers", Type: "json",
				Help: "A JSON object. Values are shown in execution history, so put secrets in a credential instead."},
			{Name: "body", Label: "Body", Type: "json", Help: "Sent as JSON. Not used for GET."},
		},
		Run: func(ctx context.Context, in Input) (Result, error) { return sendRequest(ctx, client, in) },
	}
}

func sendRequest(ctx context.Context, client *http.Client, in Input) (Result, error) {
	method, _ := in.Config["method"].(string)
	address, _ := in.Config["url"].(string)
	if u, err := url.Parse(address); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Result{}, Permanent(errors.New("URL must be a full http or https address"))
	}

	var body io.Reader
	if value := in.Config["body"]; value != nil && method != http.MethodGet {
		encoded, err := json.Marshal(value)
		if err != nil {
			return Result{}, Permanent(err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return Result{}, Permanent(err)
	}
	req.Header.Set("User-Agent", "Knotera")
	req.Header.Set("Idempotency-Key", in.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if value := in.Config["headers"]; value != nil {
		headers, ok := value.(map[string]any)
		if !ok {
			return Result{}, Permanent(errors.New("headers must be a JSON object"))
		}
		for name, value := range headers {
			req.Header.Set(name, fmt.Sprint(value))
			if strings.EqualFold(name, "Host") {
				req.Host = fmt.Sprint(value)
			}
		}
	}

	if in.Credential != nil {
		in.Credential.authorize(req)
	}

	res, err := do(client, req)
	if res == nil {
		return Result{}, err
	}
	return Result{Output: map[string]any{"status": res.status, "headers": res.headers, "body": res.body}}, err
}

type response struct {
	status  int
	headers map[string]any
	body    any
}

// do sends a request. If the server answers with an error status, it returns
// both the response and an error.
func do(client *http.Client, req *http.Request) (*response, error) {
	res, err := client.Do(req)
	if err != nil {
		if wrapped, ok := errors.AsType[*url.Error](err); ok {
			err = wrapped.Err // without the URL, which can contain a secret
		}
		if errors.Is(err, safenet.ErrBlocked) {
			err = Permanent(err)
		}
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxOutput+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(raw) > MaxOutput {
		return nil, Permanent(errors.New("response is larger than 1 MiB"))
	}
	if res.StatusCode >= 400 {
		err = fmt.Errorf("server responded with %s", res.Status)
		if res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout && res.StatusCode != http.StatusTooManyRequests {
			err = Permanent(err)
		}
	}
	return &response{res.StatusCode, Headers(res.Header), decodeBody(res.Header.Get("Content-Type"), raw)}, err
}

// callJSON calls a service's API and returns the JSON object it responds with.
// A nil payload sends no body. Errors include the service's own explanation.
func callJSON(ctx context.Context, client *http.Client, method, address string, headers map[string]string, payload any) (map[string]any, error) {
	var content io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, Permanent(err)
		}
		content = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, content)
	if err != nil {
		return nil, Permanent(errors.New("the service's address is not valid")) // err would contain the address
	}
	req.Header.Set("User-Agent", "Knotera")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	res, err := do(client, req)
	if res == nil {
		return nil, err
	}
	body, isObject := res.body.(map[string]any)
	if err != nil {
		if nested, ok := body["error"].(map[string]any); ok { // as Google does
			body = nested
		}
		for _, name := range []string{"message", "description", "error"} {
			if text, _ := body[name].(string); text != "" {
				return nil, fmt.Errorf("%w: %s", err, text)
			}
		}
		return nil, err
	}
	if res.status >= 300 || !isObject { // redirects are not followed, so nothing was done
		return nil, Permanent(fmt.Errorf("unexpected response with status %d", res.status))
	}
	return body, nil
}

func decodeBody(contentType string, raw []byte) any {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType == "application/json" || strings.HasSuffix(mediaType, "+json") {
		var value any
		if json.Unmarshal(raw, &value) == nil {
			return value
		}
	}
	return string(raw)
}

// Headers converts HTTP headers to JSON with lowercase names.
func Headers(h http.Header) map[string]any {
	out := make(map[string]any, len(h))
	for name, values := range h {
		out[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	return out
}
