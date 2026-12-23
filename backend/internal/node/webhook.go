package node

func webhook() Type {
	return Type{
		Type: "webhook", Label: "Webhook", Kind: "trigger", Outputs: []string{"main"}, Pure: true,
		Icon:        "M13 2 4 14h7l-1 8 9-12h-7l1-8z",
		Description: "Starts when a URL receives a JSON POST request",
		Fields: []Field{{
			Name: "credential", Label: "Signature check", Type: "credential", Credentials: []string{"webhook_signature"},
			Help: "Rejects requests that are not signed with your secret.",
		}},
	}
}
