package model

import "time"

// Credential holds decrypted values. The service removes the secret ones
// before a credential leaves the backend.
type Credential struct {
	ID     string            `json:"id"`
	UserID string            `json:"-"`
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Values map[string]string `json:"values" db:"-"`
	// Connected and Token are only used by types that connect to an account.
	Connected bool      `json:"connected"`
	Token     *Token    `json:"-" db:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Token gives access to an account at another service.
type Token struct {
	AccessToken, RefreshToken string
	ExpiresAt                 time.Time
	// Stored is the token as read from the database, to detect changes.
	Stored []byte `json:"-"`
}
