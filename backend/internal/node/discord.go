package node

import (
	"context"
	"net/http"
)

func discordWebhook() CredentialType {
	return CredentialType{
		Type: "discord", Label: "Discord channel", Description: "Posts messages to one Discord channel",
		Fields: []Field{{Name: "secret", Label: "Webhook URL", Type: "secret", Required: true,
			Help: "In the channel's settings, open Integrations, then Webhooks, and copy the URL."}},
		Check: matches(`^https://((canary|ptb)\.)?discord(app)?\.com/api/(v\d+/)?webhooks/\d+/[\w-]+$`,
			"must be a Discord webhook URL, such as https://discord.com/api/webhooks/…"),
	}
}

func discord(client *http.Client) Type {
	return Type{
		Type: "discord", Label: "Discord", Kind: "action", Outputs: []string{"main"},
		Icon:        "M4 5h16v12h-8l-5 4v-4H4zM9 11h.01M15 11h.01",
		Description: "Posts a message to a channel",
		Fields: []Field{
			{Name: "credential", Label: "Discord channel", Type: "credential", Credentials: []string{"discord"}, Required: true},
			{Name: "text", Label: "Message", Type: "textarea", Required: true, Help: "Up to 2,000 characters. It cannot notify @everyone or @here."},
		},
		Run: func(ctx context.Context, in Input) (Result, error) {
			body, err := callJSON(ctx, client, http.MethodPost, in.Credential.Values["secret"]+"?wait=true", nil, map[string]any{
				"content": Text(in.Config["text"]),
				// Text may come from outside, so it must not notify everyone.
				"allowed_mentions": map[string]any{"parse": []string{"users", "roles"}},
			})
			if err != nil {
				return Result{}, err
			}
			return Result{Output: map[string]any{"message_id": body["id"], "channel_id": body["channel_id"]}}, nil
		},
	}
}
