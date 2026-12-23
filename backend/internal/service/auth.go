package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"knotera/internal/model"
	"knotera/internal/repository"
)

const SessionTTL = 30 * 24 * time.Hour

type Auth struct {
	users       *repository.Users
	redis       *redis.Client
	allowSignup bool
	bcryptCost  int
	dummyHash   []byte
}

func NewAuth(users *repository.Users, rdb *redis.Client, allowSignup bool, bcryptCost int) (*Auth, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcryptCost)
	if err != nil {
		return nil, err
	}
	return &Auth{users: users, redis: rdb, allowSignup: allowSignup, bcryptCost: bcryptCost, dummyHash: hash}, nil
}

// Register creates a user and returns it with a new session token.
func (a *Auth) Register(ctx context.Context, email, password string) (model.User, string, error) {
	email = normalizeEmail(email)
	var invalid ValidationError
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
		invalid = append(invalid, model.Problem{Field: "email", Message: "must be a valid email address"})
	}
	if utf8.RuneCountInString(password) < 12 {
		invalid = append(invalid, model.Problem{Field: "password", Message: "must have at least 12 characters"})
	} else if len(password) > 72 { // bcrypt limit
		invalid = append(invalid, model.Problem{Field: "password", Message: "must be at most 72 bytes"})
	}
	if invalid != nil {
		return model.User{}, "", invalid
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), a.bcryptCost)
	if err != nil {
		return model.User{}, "", fmt.Errorf("hash password: %w", err)
	}
	user, err := a.users.Create(ctx, email, string(hash), !a.allowSignup)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return model.User{}, "", ErrRegistrationClosed
	case errors.Is(err, repository.ErrConflict):
		return model.User{}, "", ErrEmailTaken
	case err != nil:
		return model.User{}, "", fmt.Errorf("create user: %w", err)
	}
	return a.startSession(ctx, user)
}

func (a *Auth) Login(ctx context.Context, email, password string) (model.User, string, error) {
	user, err := a.users.ByEmail(ctx, normalizeEmail(email))
	hash := []byte(user.PasswordHash)
	if errors.Is(err, repository.ErrNotFound) {
		hash = a.dummyHash // same work either way, so timing does not reveal accounts
	} else if err != nil {
		return model.User{}, "", fmt.Errorf("find user: %w", err)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || err != nil {
		return model.User{}, "", ErrInvalidLogin
	}
	return a.startSession(ctx, user)
}

func (a *Auth) Logout(ctx context.Context, token string) error {
	return a.redis.Del(ctx, sessionKey(token)).Err()
}

// Authenticate returns the user who owns the session token.
func (a *Auth) Authenticate(ctx context.Context, token string) (model.User, error) {
	id, err := a.redis.Get(ctx, sessionKey(token)).Result()
	if errors.Is(err, redis.Nil) {
		return model.User{}, ErrUnauthenticated
	} else if err != nil {
		return model.User{}, fmt.Errorf("read session: %w", err)
	}
	user, err := a.users.ByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return model.User{}, ErrUnauthenticated
	}
	return user, err
}

func (a *Auth) startSession(ctx context.Context, user model.User) (model.User, string, error) {
	raw := make([]byte, 32)
	rand.Read(raw) // never fails
	token := hex.EncodeToString(raw)
	if err := a.redis.Set(ctx, sessionKey(token), user.ID, SessionTTL).Err(); err != nil {
		return model.User{}, "", fmt.Errorf("store session: %w", err)
	}
	return user, token, nil
}

// sessionKey hashes the token so that reading Redis does not expose sessions.
func sessionKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "session:" + hex.EncodeToString(sum[:])
}

func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }
