package controller

import (
	"errors"
	"log/slog"
	"net/http"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/service"
)

type Credentials struct {
	credentials *service.Credentials
	types       []node.CredentialType
}

func NewCredentials(credentials *service.Credentials, types []node.CredentialType) *Credentials {
	return &Credentials{credentials, types}
}

func (c *Credentials) Routes(mux *http.ServeMux, requireUser func(http.HandlerFunc) http.HandlerFunc) {
	handle := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, requireUser(h)) }
	handle("GET /api/credential-types", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": c.types})
	})
	handle("GET /api/credentials", c.list)
	handle("POST /api/credentials", c.create)
	handle("GET /api/credentials/{id}", c.get)
	handle("PATCH /api/credentials/{id}", c.update)
	handle("DELETE /api/credentials/{id}", c.delete)
	handle("GET /api/credentials/{id}/connect", c.connect)
	handle("GET /api/oauth/callback", c.finishConnect)
}

func (c *Credentials) list(w http.ResponseWriter, r *http.Request) {
	items, err := c.credentials.List(r.Context(), currentUser(r).ID)
	respond[map[string]any](w, r, http.StatusOK)(map[string]any{"items": items, "next_cursor": nil}, err)
}

func (c *Credentials) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name, Type string
		Values     map[string]string
	}
	if readJSON(w, r, &body) {
		respond[model.Credential](w, r, http.StatusCreated)(
			c.credentials.Create(r.Context(), currentUser(r).ID, body.Name, body.Type, body.Values))
	}
}

func (c *Credentials) get(w http.ResponseWriter, r *http.Request) {
	respond[model.Credential](w, r, http.StatusOK)(c.credentials.Get(r.Context(), currentUser(r).ID, r.PathValue("id")))
}

func (c *Credentials) update(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string
		Values map[string]string
	}
	if readJSON(w, r, &body) {
		respond[model.Credential](w, r, http.StatusOK)(
			c.credentials.Update(r.Context(), currentUser(r).ID, r.PathValue("id"), body.Name, body.Values))
	}
}

func (c *Credentials) delete(w http.ResponseWriter, r *http.Request) {
	if err := c.credentials.Delete(r.Context(), currentUser(r).ID, r.PathValue("id")); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// connect sends the browser to the page where the user allows access.
func (c *Credentials) connect(w http.ResponseWriter, r *http.Request) {
	address, err := c.credentials.Connect(r.Context(), currentUser(r).ID, r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	http.Redirect(w, r, address, http.StatusFound)
}

// finishConnect receives the browser when it returns from that page.
func (c *Credentials) finishConnect(w http.ResponseWriter, r *http.Request) {
	result := "connected"
	err := c.credentials.FinishConnect(r.Context(), currentUser(r).ID, r.FormValue("state"), r.FormValue("code"))
	switch {
	case err == nil:
	case errors.Is(err, service.ErrConnectExpired):
		result = "expired"
	case errors.Is(err, service.ErrConnectDenied):
		result = "denied"
	default:
		result = "failed"
		slog.ErrorContext(r.Context(), "account not connected", "error", err)
	}
	http.Redirect(w, r, "/credentials?connection="+result, http.StatusSeeOther)
}
