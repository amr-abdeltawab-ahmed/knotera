package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"knotera/internal/model"
)

const userColumns = "id, email, password_hash, created_at"

type Users struct{ db *pgxpool.Pool }

func NewUsers(db *pgxpool.Pool) *Users { return &Users{db} }

// Create inserts a user. With onlyFirst it returns ErrNotFound if any user
// already exists; the lock stops two concurrent "first" registrations.
func (r *Users) Create(ctx context.Context, email, hash string, onlyFirst bool) (model.User, error) {
	var user model.User
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('register'))"); err != nil {
			return err
		}
		var err error
		user, err = one[model.User](ctx, tx, `
			INSERT INTO users (email, password_hash)
			SELECT $1, $2 WHERE NOT $3 OR NOT EXISTS (SELECT 1 FROM users)
			RETURNING `+userColumns, email, hash, onlyFirst)
		return err
	})
	return user, err
}

func (r *Users) ByEmail(ctx context.Context, email string) (model.User, error) {
	return one[model.User](ctx, r.db, "SELECT "+userColumns+" FROM users WHERE email = $1", email)
}

func (r *Users) ByID(ctx context.Context, id string) (model.User, error) {
	return one[model.User](ctx, r.db, "SELECT "+userColumns+" FROM users WHERE id = $1", id)
}
