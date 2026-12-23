package repository

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"knotera/internal/model"
)

// ErrUnreadable means a credential was altered or encrypted with another key.
var ErrUnreadable = errors.New("credential cannot be decrypted; check that ENCRYPTION_KEY has not changed")

const credentialColumns = "c.id, c.user_id, c.name, c.type, c.data, c.token, c.token IS NOT NULL AS connected, c.created_at, c.updated_at"

// Credentials encrypts values on the way in and decrypts them on the way out.
type Credentials struct {
	db   *pgxpool.Pool
	aead cipher.AEAD
}

// NewCredentials needs a 32-byte key.
func NewCredentials(db *pgxpool.Pool, key []byte) (*Credentials, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &Credentials{db, aead}, err
}

type credentialRow struct {
	model.Credential
	Data           []byte
	EncryptedToken []byte `db:"token"`
}

// binding ties ciphertext to its row, so it cannot be copied to another one.
func binding(id, userID, credentialType string) []byte {
	return []byte(id + "|" + userID + "|" + credentialType)
}

// tokenSuffix keeps a token from being decrypted as values, or the reverse.
const tokenSuffix = "|token"

func (r *Credentials) seal(id, userID, credentialType string, value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return r.aead.Seal(nil, nil, plain, binding(id, userID, credentialType)), nil
}

func (r *Credentials) open(row credentialRow, err error) (model.Credential, error) {
	if err != nil {
		return model.Credential{}, err
	}
	plain, err := r.aead.Open(nil, nil, row.Data, binding(row.ID, row.UserID, row.Type))
	if err != nil {
		return row.Credential, ErrUnreadable
	}
	if err := json.Unmarshal(plain, &row.Values); err != nil {
		return row.Credential, err
	}
	if row.EncryptedToken != nil {
		if plain, err = r.aead.Open(nil, nil, row.EncryptedToken, binding(row.ID, row.UserID, row.Type+tokenSuffix)); err != nil {
			return row.Credential, ErrUnreadable
		}
		row.Token = &model.Token{Stored: row.EncryptedToken}
		err = json.Unmarshal(plain, row.Token)
	}
	return row.Credential, err
}

// List returns credentials without their values.
func (r *Credentials) List(ctx context.Context, userID string) ([]model.Credential, error) {
	return many[model.Credential](ctx, r.db, `
		SELECT id, name, type, token IS NOT NULL AS connected, created_at, updated_at FROM credentials c WHERE user_id = $1 ORDER BY lower(name), id`, userID)
}

func (r *Credentials) Get(ctx context.Context, userID, id string) (model.Credential, error) {
	return r.open(one[credentialRow](ctx, r.db, `
		SELECT `+credentialColumns+` FROM credentials c WHERE c.user_id = $1 AND c.id = $2`, userID, id))
}

// ForWorkflow returns a credential only if it belongs to the workflow's owner.
func (r *Credentials) ForWorkflow(ctx context.Context, workflowID, id string) (model.Credential, error) {
	return r.open(one[credentialRow](ctx, r.db, `
		SELECT `+credentialColumns+` FROM credentials c JOIN workflows w ON w.user_id = c.user_id
		WHERE w.id = $1 AND c.id = $2`, workflowID, id))
}

func (r *Credentials) Create(ctx context.Context, userID, name, credentialType string, values map[string]string) (string, error) {
	var id string
	if err := r.db.QueryRow(ctx, "SELECT uuidv7()").Scan(&id); err != nil { // encryption needs the ID
		return "", err
	}
	data, err := r.seal(id, userID, credentialType, values)
	if err != nil {
		return "", err
	}
	_, err = r.db.Exec(ctx, `INSERT INTO credentials (id, user_id, name, type, data) VALUES ($1, $2, $3, $4, $5)`,
		id, userID, name, credentialType, data)
	return id, translate(err)
}

func (r *Credentials) Update(ctx context.Context, userID string, c model.Credential) error {
	data, err := r.seal(c.ID, userID, c.Type, c.Values)
	if err != nil {
		return err
	}
	tag, err := r.db.Exec(ctx, `UPDATE credentials SET name = $3, data = $4, updated_at = now() WHERE user_id = $1 AND id = $2`,
		userID, c.ID, c.Name, data)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return translate(err)
}

// SetToken stores a token, or removes it if token is nil. If c has a token,
// this has no effect unless that one is still stored.
func (r *Credentials) SetToken(ctx context.Context, c model.Credential, token *model.Token) error {
	var sealed, old []byte
	if token != nil {
		var err error
		if sealed, err = r.seal(c.ID, c.UserID, c.Type+tokenSuffix, token); err != nil {
			return err
		}
	}
	if c.Token != nil {
		old = c.Token.Stored
	}
	_, err := r.db.Exec(ctx, `UPDATE credentials SET token = $2 WHERE id = $1 AND ($3::bytea IS NULL OR token = $3)`, c.ID, sealed, old)
	return err
}

// UsedBy returns the names of active workflows that use the credential.
func (r *Credentials) UsedBy(ctx context.Context, userID, id string) ([]string, error) {
	rows, err := many[struct{ Name string }](ctx, r.db, `
		SELECT w.name FROM workflows w JOIN workflow_versions v ON v.id = w.active_version_id
		WHERE w.user_id = $1 AND EXISTS (
			SELECT 1 FROM jsonb_array_elements(v.definition->'nodes') n WHERE n->'config'->>'credential' = $2
		) ORDER BY w.name`, userID, id)
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
	}
	return names, err
}

func (r *Credentials) Delete(ctx context.Context, userID, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM credentials WHERE user_id = $1 AND id = $2`, userID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return translate(err)
}
