package node

import (
	"context"
	"net/http"
)

func telegramToken() CredentialType {
	return CredentialType{
		Type: "telegram", Label: "Telegram bot", Description: "Sends messages as your Telegram bot",
		Fields: []Field{{Name: "secret", Label: "Bot token", Type: "secret", Required: true,
			Help: "Send /newbot to @BotFather in Telegram and copy the token it gives you."}},
		Check: matches(`^\d+:[\w-]+$`, "must be a bot token, such as 123456:ABC…"),
	}
}

func telegram(client *http.Client) Type {
	return Type{
		Type: "telegram", Label: "Telegram", Kind: "action", Outputs: []string{"main"},
		Icon:        "M21 4 3 11l6 3 2 6 4-4 4 3zM9 14l12-10",
		Description: "Sends a message to a chat",
		Fields: []Field{
			{Name: "credential", Label: "Telegram bot", Type: "credential", Credentials: []string{"telegram"}, Required: true},
			{Name: "chat", Label: "Chat", Type: "text", Required: true,
				Help: "A chat ID, or the @name of a public channel. A person must message the bot before it can write to them."},
			{Name: "text", Label: "Message", Type: "textarea", Required: true, Help: "Up to 4,096 characters."},
		},
		Run: func(ctx context.Context, in Input) (Result, error) {
			body, err := callJSON(ctx, client, http.MethodPost, "https://api.telegram.org/bot"+in.Credential.Values["secret"]+"/sendMessage", nil,
				map[string]any{"chat_id": Text(in.Config["chat"]), "text": Text(in.Config["text"])})
			if err != nil {
				return Result{}, err
			}
			message, _ := body["result"].(map[string]any)
			return Result{Output: map[string]any{"message_id": message["message_id"]}}, nil
		},
	}
}
