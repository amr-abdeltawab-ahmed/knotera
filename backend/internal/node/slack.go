package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func slackToken() CredentialType {
	return CredentialType{
		Type: "slack", Label: "Slack bot", Description: "Posts messages as your Slack app",
		Fields: []Field{{Name: "secret", Label: "Bot token", Type: "secret", Required: true,
			Help: "Create an app at api.slack.com/apps, give it the chat:write permission, and install it. The token starts with xoxb-."}},
		Check: matches(`^xox[\w.-]+$`, "must be a Slack token, such as xoxb-…"),
	}
}

func slack(client *http.Client) Type {
	return Type{
		Type: "slack", Label: "Slack", Kind: "action", Outputs: []string{"main"},
		Icon:        "M10 3 8 21M16 3l-2 18M4 9h17M3 15h17",
		Description: "Posts a message to a channel",
		Fields: []Field{
			{Name: "credential", Label: "Slack bot", Type: "credential", Credentials: []string{"slack"}, Required: true},
			{Name: "channel", Label: "Channel", Type: "text", Required: true, Help: "A name such as #alerts, or a channel ID. Invite the bot to the channel first."},
			{Name: "text", Label: "Message", Type: "textarea", Required: true, Help: "Up to 4,000 characters. It cannot notify @channel or @here."},
		},
		Run: func(ctx context.Context, in Input) (Result, error) {
			body, err := callJSON(ctx, client, http.MethodPost, "https://slack.com/api/chat.postMessage",
				map[string]string{"Authorization": "Bearer " + in.Credential.Values["secret"]},
				map[string]any{
					"channel": Text(in.Config["channel"]),
					// Text may come from outside, so it must not notify everyone.
					"text": strings.ReplaceAll(Text(in.Config["text"]), "<!", "&lt;!"),
				})
			if err != nil {
				return Result{}, err
			}
			if body["ok"] != true { // Slack reports most errors with status 200
				err := fmt.Errorf("Slack refused the message: %s", Text(body["error"]))
				switch body["error"] {
				case "ratelimited", "rate_limited", "internal_error", "fatal_error", "service_unavailable", "request_timeout":
					return Result{}, err
				case "not_in_channel", "channel_not_found":
					err = errors.New("Slack cannot find the channel, or the bot is not in it; invite the bot to the channel")
				}
				return Result{}, Permanent(err)
			}
			return Result{Output: map[string]any{"channel": body["channel"], "ts": body["ts"]}}, nil
		},
	}
}
