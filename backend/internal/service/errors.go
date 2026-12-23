package service

import (
	"errors"

	"knotera/internal/model"
	"knotera/internal/repository"
)

var (
	ErrUnauthenticated    = errors.New("sign in required")
	ErrInvalidLogin       = errors.New("incorrect email or password")
	ErrRegistrationClosed = errors.New("registration is closed")
	ErrEmailTaken         = errors.New("email is already registered")
	ErrBadSignature       = errors.New("the webhook signature is missing or not valid")
	ErrFinished           = errors.New("the execution has already finished")
	ErrStaleVersion       = errors.New("the workflow was changed elsewhere since you opened it")

	ErrNotFound   = repository.ErrNotFound
	ErrUnreadable = repository.ErrUnreadable
)

// ValidationError lists every problem found in the input.
type ValidationError []model.Problem

func (ValidationError) Error() string { return "input is not valid" }
