package service

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/redis/go-redis/v9"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/repository"
)

type Credentials struct {
	repo   *repository.Credentials
	types  []node.CredentialType
	redis  *redis.Client
	client *http.Client
}

func NewCredentials(repo *repository.Credentials, types []node.CredentialType, rdb *redis.Client, client *http.Client) *Credentials {
	return &Credentials{repo, types, rdb, client}
}

// InUseError stops a credential from being deleted under a running workflow.
type InUseError []string

func (e InUseError) Error() string {
	return "This credential is used by active workflows: " + strings.Join(e, ", ")
}

func (s *Credentials) List(ctx context.Context, userID string) ([]model.Credential, error) {
	return s.repo.List(ctx, userID)
}

// Get returns a credential without its secret values.
func (s *Credentials) Get(ctx context.Context, userID, id string) (model.Credential, error) {
	credential, err := s.repo.Get(ctx, userID, id)
	if err != nil {
		return model.Credential{}, err
	}
	public := map[string]string{}
	if t := s.find(credential.Type); t != nil {
		for _, field := range t.Fields {
			if field.Type != "secret" {
				public[field.Name] = credential.Values[field.Name]
			}
		}
	}
	credential.Values = public
	return credential, nil
}

func (s *Credentials) Create(ctx context.Context, userID, name, credentialType string, values map[string]string) (model.Credential, error) {
	name, err := checkName(name)
	if err != nil {
		return model.Credential{}, err
	}
	if err := s.check(credentialType, values); err != nil {
		return model.Credential{}, err
	}
	id, err := s.repo.Create(ctx, userID, name, credentialType, values)
	if err != nil {
		return model.Credential{}, err
	}
	return s.Get(ctx, userID, id)
}

// Update replaces the given values and keeps the others.
func (s *Credentials) Update(ctx context.Context, userID, id, name string, values map[string]string) (model.Credential, error) {
	credential, err := s.repo.Get(ctx, userID, id)
	if err != nil {
		return model.Credential{}, err
	}
	if credential.Name, err = checkName(name); err != nil {
		return model.Credential{}, err
	}
	for field, value := range values {
		credential.Values[field] = value
	}
	if err := s.check(credential.Type, credential.Values); err != nil {
		return model.Credential{}, err
	}
	if err := s.repo.Update(ctx, userID, credential); err != nil {
		return model.Credential{}, err
	}
	return s.Get(ctx, userID, id)
}

func (s *Credentials) Delete(ctx context.Context, userID, id string) error {
	names, err := s.repo.UsedBy(ctx, userID, id)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return InUseError(names)
	}
	return s.repo.Delete(ctx, userID, id)
}

func (s *Credentials) find(credentialType string) *node.CredentialType {
	i := slices.IndexFunc(s.types, func(t node.CredentialType) bool { return t.Type == credentialType })
	if i < 0 {
		return nil
	}
	return &s.types[i]
}

func (s *Credentials) check(credentialType string, values map[string]string) error {
	t := s.find(credentialType)
	if t == nil {
		return ValidationError{{Field: "type", Message: "is not a known credential type"}}
	}
	var problems ValidationError
	known := map[string]bool{}
	for _, field := range t.Fields {
		known[field.Name] = true
		value := values[field.Name]
		switch {
		case value == "" && field.Required:
			problems = append(problems, model.Problem{Field: field.Name, Message: "is required"})
		case len(value) > 8<<10:
			problems = append(problems, model.Problem{Field: field.Name, Message: "is too long"})
		case value != "" && field.Type == "select" && !slices.Contains(field.Options, value):
			problems = append(problems, model.Problem{Field: field.Name, Message: "is not one of the options"})
		}
	}
	for name := range values {
		if !known[name] {
			problems = append(problems, model.Problem{Field: name, Message: fmt.Sprintf("is not used by %s", t.Label)})
		}
	}
	if problems == nil && t.Check != nil {
		if field, message := t.Check(values); field != "" {
			problems = ValidationError{{Field: field, Message: message}}
		}
	}
	if problems != nil {
		return problems
	}
	return nil
}
