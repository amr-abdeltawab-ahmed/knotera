package node

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var spreadsheetLink = regexp.MustCompile(`/spreadsheets/d/([\w-]+)`)
var spreadsheetID = regexp.MustCompile(`^[\w-]+$`)

// Each service is a separate credential, so that each has only the access it needs.
func gmailAccount(redirectURL string) CredentialType {
	return google("gmail", "Gmail", "Sends email from your Google account. It cannot read your email", "Gmail API",
		"https://www.googleapis.com/auth/gmail.send", redirectURL)
}

func sheetsAccount(redirectURL string) CredentialType {
	return google("google_sheets", "Google Sheets", "Reads and changes the spreadsheets of your Google account", "Google Sheets API",
		"https://www.googleapis.com/auth/spreadsheets", redirectURL)
}

func google(name, label, description, api, scope, redirectURL string) CredentialType {
	return CredentialType{
		Type: name, Label: label, Description: description,
		Fields: []Field{
			{Name: "client_id", Label: "Client ID", Type: "text", Required: true,
				Help: "In Google Cloud, enable the " + api + " and create an OAuth client of the type Web application."},
			{Name: "secret", Label: "Client secret", Type: "secret", Required: true},
		},
		Check: func(values map[string]string) (string, string) {
			if !strings.HasSuffix(values["client_id"], ".apps.googleusercontent.com") {
				return "client_id", "must end with .apps.googleusercontent.com"
			}
			return "", ""
		},
		OAuth: &OAuth{
			RedirectURL:  redirectURL,
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			Scope:        scope,
			// Google returns a refresh token only with both of these.
			Params: map[string]string{"access_type": "offline", "prompt": "consent"},
		},
	}
}

func bearer(credential *Credential) map[string]string {
	return map[string]string{"Authorization": "Bearer " + credential.Values["access_token"]}
}

func gmail(client *http.Client) Type {
	return Type{
		Type: "gmail", Label: "Gmail", Kind: "action", Outputs: []string{"main"},
		Icon:        "M4 19V6l8 7 8-7v13",
		Description: "Sends a plain text email from a Google account",
		Fields: append([]Field{
			{Name: "credential", Label: "Google account", Type: "credential", Credentials: []string{"gmail"}, Required: true},
		}, messageFields...),
		Run: func(ctx context.Context, in Input) (Result, error) {
			to, err := parseRecipients(in.Config)
			if err != nil {
				return Result{}, err
			}
			// Gmail adds the sender and its own message ID.
			message := compose(nil, to, Text(in.Config["subject"]), Text(in.Config["body"]), "")
			body, err := callJSON(ctx, client, http.MethodPost, "https://gmail.googleapis.com/gmail/v1/users/me/messages/send",
				bearer(in.Credential), map[string]any{"raw": base64.URLEncoding.EncodeToString(message)})
			if err != nil {
				return Result{}, err
			}
			return Result{Output: map[string]any{"to": addresses(to), "message_id": body["id"]}}, nil
		},
	}
}

func sheetsAppend(client *http.Client) Type {
	return sheets(Type{
		Type: "sheets_append", Label: "Add Sheet Row", Description: "Adds rows to a Google Sheet",
		Icon: "M4 4h16v9H4zM4 8h16M10 4v9M12 16v6M9 19h6",
		Fields: []Field{
			{Name: "values", Label: "Values", Type: "json", Required: true,
				Help: `A JSON list with one value for each column, such as ["{{ trigger.body.name }}", 5]. A list of lists adds several rows. Formulas are added as text.`},
		},
		Run: func(ctx context.Context, in Input) (Result, error) {
			address, err := sheetAddress(in.Config)
			if err != nil {
				return Result{}, err
			}
			rows, err := sheetRows(in.Config["values"])
			if err != nil {
				return Result{}, err
			}
			// RAW, because values may come from outside: as formulas they could
			// send the sheet's content elsewhere.
			body, err := callJSON(ctx, client, http.MethodPost, address+":append?valueInputOption=RAW&insertDataOption=INSERT_ROWS",
				bearer(in.Credential), map[string]any{"values": rows})
			if err != nil {
				return Result{}, err
			}
			updates, _ := body["updates"].(map[string]any)
			return Result{Output: map[string]any{"range": updates["updatedRange"], "rows": updates["updatedRows"]}}, nil
		},
	})
}

func sheetsRead(client *http.Client) Type {
	return sheets(Type{
		Type: "sheets_read", Label: "Read Sheet", Description: "Reads rows from a Google Sheet", Pure: true,
		Icon: "M4 4h16v16H4zM4 9h16M4 14h16M10 4v16",
		Run: func(ctx context.Context, in Input) (Result, error) {
			address, err := sheetAddress(in.Config)
			if err != nil {
				return Result{}, err
			}
			body, err := callJSON(ctx, client, http.MethodGet, address+"?valueRenderOption=UNFORMATTED_VALUE", bearer(in.Credential), nil)
			if err != nil {
				return Result{}, err
			}
			rows, _ := body["values"].([]any) // missing if there are none
			if rows == nil {
				rows = []any{}
			}
			return Result{Output: map[string]any{"rows": rows}}, nil
		},
	})
}

// sheets adds what both nodes have in common.
func sheets(t Type) Type {
	t.Kind, t.Outputs = "action", []string{"main"}
	t.Fields = append([]Field{
		{Name: "credential", Label: "Google account", Type: "credential", Credentials: []string{"google_sheets"}, Required: true},
		{Name: "spreadsheet", Label: "Spreadsheet", Type: "text", Required: true, Help: "Its link or ID."},
		{Name: "range", Label: "Sheet or range", Type: "text", Default: "Sheet1", Required: true, Help: "For example: Sheet1 or Sheet1!A:C"},
	}, t.Fields...)
	return t
}

func sheetAddress(config map[string]any) (string, error) {
	id := strings.TrimSpace(Text(config["spreadsheet"]))
	if link := spreadsheetLink.FindStringSubmatch(id); link != nil {
		id = link[1]
	}
	if !spreadsheetID.MatchString(id) {
		return "", Permanent(errors.New("spreadsheet must be a Google Sheets link or ID"))
	}
	return "https://sheets.googleapis.com/v4/spreadsheets/" + id + "/values/" + url.PathEscape(Text(config["range"])), nil
}

// sheetRows accepts one row or a list of rows.
func sheetRows(value any) ([][]any, error) {
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, Permanent(errors.New(`values must be a JSON list, such as ["a", 1]`))
	}
	if _, several := list[0].([]any); !several {
		list = []any{list}
	}
	rows := make([][]any, len(list))
	for i, item := range list {
		row, ok := item.([]any)
		if !ok {
			return nil, Permanent(fmt.Errorf("values: row %d is not a list", i+1))
		}
		cells := make([]any, len(row))
		for j, cell := range row {
			switch cell.(type) {
			case nil, map[string]any, []any: // Google would skip null and refuse the others
				cells[j] = Text(cell)
			default:
				cells[j] = cell
			}
		}
		rows[i] = cells
	}
	return rows, nil
}
