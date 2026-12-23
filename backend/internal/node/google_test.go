package node

import (
	"encoding/base64"
	"net/mail"
	"reflect"
	"strings"
	"testing"
)

func googleInput(config map[string]any) Input {
	return Input{Config: config, Credential: &Credential{Values: map[string]string{"access_token": "token-1"}}}
}

func TestGmail(t *testing.T) {
	client, req, payload := service(200, `{"id": "m1"}`)
	result, err := gmail(client).Run(t.Context(), googleInput(map[string]any{"to": "Ada <ada@example.com>", "subject": "Hi\r\nBcc: eve@example.com", "body": "Grüße"}))
	if err != nil || !reflect.DeepEqual(result.Output, map[string]any{"to": []any{"ada@example.com"}, "message_id": "m1"}) {
		t.Fatalf("got %v (%v)", result.Output, err)
	}
	raw, err := base64.URLEncoding.DecodeString(payload["raw"].(string))
	if err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil || message.Header.Get("To") == "" || message.Header.Get("Bcc") != "" || message.Header.Get("From") != "" {
		t.Errorf("unexpected message (%v): %s", err, raw)
	}
	if req.Header.Get("Authorization") != "Bearer token-1" {
		t.Errorf("unexpected authorization %q", req.Header.Get("Authorization"))
	}

	client, _, _ = service(403, `{"error": {"code": 403, "message": "Gmail API is disabled"}}`)
	if _, err := gmail(client).Run(t.Context(), googleInput(map[string]any{"to": "a@example.com"})); !IsPermanent(err) || !strings.Contains(err.Error(), "Gmail API is disabled") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSheetsAppend(t *testing.T) {
	client, req, payload := service(200, `{"updates": {"updatedRange": "Sheet1!A2:B2", "updatedRows": 1}}`)
	config := map[string]any{"spreadsheet": "https://docs.google.com/spreadsheets/d/abc-1_x/edit#gid=0", "range": "My Sheet!A:C"}
	for name, test := range map[string]struct{ values, want any }{
		"one row":      {[]any{"=EVIL()", 5.0, nil, map[string]any{"a": 1.0}}, []any{[]any{"=EVIL()", 5.0, "", `{"a":1}`}}},
		"several rows": {[]any{[]any{"a"}, []any{true}}, []any{[]any{"a"}, []any{true}}},
		"not a list":   {"a", nil},
		"empty":        {[]any{}, nil},
		"mixed":        {[]any{[]any{"a"}, "b"}, nil},
	} {
		clear(payload)
		config["values"] = test.values
		_, err := sheetsAppend(client).Run(t.Context(), googleInput(config))
		if !reflect.DeepEqual(payload["values"], test.want) || (err == nil) != (test.want != nil) {
			t.Errorf("%s: sent %v (%v), want %v", name, payload["values"], err, test.want)
		}
	}
	want := "https://sheets.googleapis.com/v4/spreadsheets/abc-1_x/values/My%20Sheet%21A:C:append?valueInputOption=RAW&insertDataOption=INSERT_ROWS"
	if got := req.URL.String(); strings.ReplaceAll(got, "!", "%21") != want {
		t.Errorf("got %s, want %s", got, want)
	}
	config["spreadsheet"] = "../../evil"
	if _, err := sheetsAppend(client).Run(t.Context(), googleInput(config)); !IsPermanent(err) {
		t.Errorf("a malformed ID was accepted: %v", err)
	}
}

func TestSheetsRead(t *testing.T) {
	config := map[string]any{"spreadsheet": "abc", "range": "Sheet1"}
	for answer, want := range map[string]any{`{"values": [["a", 1]]}`: []any{[]any{"a", 1.0}}, `{"range": "Sheet1!A1:Z1"}`: []any{}} {
		client, req, _ := service(200, answer)
		result, err := sheetsRead(client).Run(t.Context(), googleInput(config))
		if err != nil || req.Method != "GET" || !reflect.DeepEqual(result.Output, map[string]any{"rows": want}) {
			t.Errorf("%s: got %v (%v)", answer, result.Output, err)
		}
	}
}
