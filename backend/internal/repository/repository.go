// Package repository contains all SQL.
package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// querier is a connection pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// one reads a single row into T, matching columns to field names.
func one[T any](ctx context.Context, db querier, sql string, args ...any) (T, error) {
	rows, _ := db.Query(ctx, sql, args...) // the error is also returned by rows
	value, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[T])
	return value, translate(err)
}

func many[T any](ctx context.Context, db querier, sql string, args ...any) ([]T, error) {
	rows, _ := db.Query(ctx, sql, args...)
	values, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[T])
	return values, translate(err)
}

// translate maps driver errors to the errors services check for.
func translate(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case "23505": // unique_violation
			return ErrConflict
		case "22P02": // invalid text, e.g. a malformed ID in a URL
			return ErrNotFound
		}
	}
	return err
}
