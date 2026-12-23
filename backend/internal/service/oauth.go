package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"knotera/internal/node"
)

var (
	ErrConnectExpired = errors.New("the request to connect has expired")
	ErrConnectDenied  = errors.New("access was not allowed")
)

// connecting is kept in Redis while the user is at the other service. Its key
// is the state parameter, which only that user's browser receives.
type connecting struct{ UserID, CredentialID, Verifier string }

// Connect returns the page where the user allows access to their account.
func (s *Credentials) Connect(ctx context.Context, userID, id string) (string, error) {
	credential, err := s.repo.Get(ctx, userID, id)
	if err != nil {
		return "", err
	}
	t := s.find(credential.Type)
	if t == nil || t.OAuth == nil {
		return "", ErrNotFound
	}
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	record, err := json.Marshal(connecting{userID, id, verifier})
	if err != nil {
		return "", err
	}
	if err := s.redis.Set(ctx, "oauth:"+state, record, 10*time.Minute).Err(); err != nil {
		return "", fmt.Errorf("store state: %w", err)
	}
	return t.OAuth.Start(credential.Values, state, verifier), nil
}

// FinishConnect stores the token after the service sent the user back. A state
// works once, and only for the user who started. code is empty if they refused.
func (s *Credentials) FinishConnect(ctx context.Context, userID, state, code string) error {
	record, err := s.redis.GetDel(ctx, "oauth:"+state).Bytes()
	if errors.Is(err, redis.Nil) {
		return ErrConnectExpired
	} else if err != nil {
		return fmt.Errorf("read state: %w", err)
	}
	var started connecting
	if err := json.Unmarshal(record, &started); err != nil {
		return err
	}
	if started.UserID != userID {
		return ErrConnectExpired
	}
	if code == "" {
		return ErrConnectDenied
	}
	credential, err := s.repo.Get(ctx, userID, started.CredentialID)
	if err != nil {
		return err
	}
	t := s.find(credential.Type)
	if t == nil || t.OAuth == nil {
		return ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	token, err := t.OAuth.Exchange(ctx, s.client, credential.Values, code, started.Verifier)
	if errors.Is(err, node.ErrNoPermission) {
		return ErrConnectDenied
	} else if err != nil {
		return fmt.Errorf("connect account: %w", err)
	}
	credential.Token = nil // replace whatever is stored
	return s.repo.SetToken(ctx, credential, token)
}
