package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/repository"
)

// tokenMargin is longer than any step may take.
const tokenMargin = 10 * time.Minute

// NeedsConnection reports whether credentials of this type must be connected
// to an account before they can be used.
func (e *Engine) NeedsConnection(credentialType string) bool { return e.oauth[credentialType] != nil }

// credential loads the credential chosen in a node's config, if any.
func (e *Engine) credential(ctx context.Context, workflowID string, t node.Type, config map[string]any) (*model.Credential, error) {
	for _, field := range t.Fields {
		id, _ := config[field.Name].(string)
		if field.Type != "credential" || id == "" {
			continue
		}
		c, err := e.credentials.ForWorkflow(ctx, workflowID, id)
		if errors.Is(err, repository.ErrNotFound) || err == nil && !slices.Contains(field.Credentials, c.Type) {
			return nil, failure{field.Label + ": the chosen credential no longer exists"}
		} else if errors.Is(err, repository.ErrUnreadable) {
			return nil, failure{field.Label + ": " + err.Error()}
		} else if err != nil {
			return nil, err
		}
		return &c, nil
	}
	return nil, nil
}

// authorize returns what a node needs to use the credential, and first renews
// a token that is about to expire. Workers may do that at the same time: every
// new token is valid, and the first to finish is the one that is kept.
func (e *Engine) authorize(ctx context.Context, c *model.Credential) (*node.Credential, error) {
	if c == nil {
		return nil, nil
	}
	oauth := e.oauth[c.Type]
	if oauth == nil {
		return &node.Credential{Type: c.Type, Values: c.Values}, nil
	}
	if c.Token == nil {
		return nil, node.Permanent(node.ErrDisconnected)
	}
	if time.Until(c.Token.ExpiresAt) < tokenMargin {
		requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		token, err := oauth.Refresh(requestCtx, e.client, c.Values, c.Token)
		disconnected := errors.Is(err, node.ErrDisconnected)
		if err != nil && !disconnected {
			return nil, fmt.Errorf("renew the connection to the account: %w", err)
		}
		// Has no effect if the user connected again in the meantime.
		if err := e.credentials.SetToken(ctx, *c, token); err != nil {
			slog.Warn("token not saved; it will be renewed again", "credential_id", c.ID, "error", err)
		}
		if disconnected {
			return nil, node.Permanent(node.ErrDisconnected)
		}
		token.Stored = c.Token.Stored
		c.Token = token
	}
	values := maps.Clone(c.Values)
	values["access_token"] = c.Token.AccessToken
	return &node.Credential{Type: c.Type, Values: values}, nil
}
