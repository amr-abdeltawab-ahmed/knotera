package controller

import (
	"net/http"
	"strconv"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/service"
)

type Workflows struct {
	workflows *service.Workflows
	types     []node.Type
}

func NewWorkflows(workflows *service.Workflows, types []node.Type) *Workflows {
	return &Workflows{workflows, types}
}

func (c *Workflows) Routes(mux *http.ServeMux, requireUser func(http.HandlerFunc) http.HandlerFunc) {
	handle := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, requireUser(h)) }
	handle("GET /api/node-types", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": c.types})
	})
	handle("GET /api/workflows", c.list)
	handle("POST /api/workflows", c.create)
	handle("GET /api/workflows/{id}", c.get)
	handle("PATCH /api/workflows/{id}", c.rename)
	handle("DELETE /api/workflows/{id}", c.delete)
	handle("GET /api/workflows/{id}/versions", c.versions)
	handle("POST /api/workflows/{id}/versions", c.save)
	handle("GET /api/workflows/{id}/versions/{version}", c.version)
	handle("POST /api/workflows/{id}/activate", c.activate)
	handle("POST /api/workflows/{id}/deactivate", c.deactivate)
	handle("POST /api/workflows/{id}/webhook-token", c.regenerateToken)
	handle("POST /api/workflows/{id}/run", c.run)
}

// respond writes the value returned by a service call, or its error.
func respond[T any](w http.ResponseWriter, r *http.Request, status int) func(T, error) {
	return func(value T, err error) {
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, status, value)
	}
}

func (c *Workflows) list(w http.ResponseWriter, r *http.Request) {
	cursor, limit := readPage(r)
	items, err := c.workflows.List(r.Context(), currentUser(r).ID, cursor, limit+1)
	if err != nil {
		fail(w, r, err)
		return
	}
	writePage(w, items, limit, func(w model.Workflow) string { return w.ID })
}

func (c *Workflows) create(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if readJSON(w, r, &body) {
		respond[model.Workflow](w, r, http.StatusCreated)(c.workflows.Create(r.Context(), currentUser(r).ID, body.Name))
	}
}

func (c *Workflows) get(w http.ResponseWriter, r *http.Request) {
	respond[model.Workflow](w, r, http.StatusOK)(c.workflows.Get(r.Context(), currentUser(r).ID, r.PathValue("id")))
}

func (c *Workflows) rename(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	if readJSON(w, r, &body) {
		respond[model.Workflow](w, r, http.StatusOK)(c.workflows.Rename(r.Context(), currentUser(r).ID, r.PathValue("id"), body.Name))
	}
}

func (c *Workflows) delete(w http.ResponseWriter, r *http.Request) {
	if err := c.workflows.Delete(r.Context(), currentUser(r).ID, r.PathValue("id")); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Workflows) versions(w http.ResponseWriter, r *http.Request) {
	cursor, limit := readPage(r)
	items, err := c.workflows.Versions(r.Context(), currentUser(r).ID, r.PathValue("id"), cursor, limit+1)
	if err != nil {
		fail(w, r, err)
		return
	}
	writePage(w, items, limit, func(v model.WorkflowVersion) string { return v.ID })
}

func (c *Workflows) save(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseVersion int `json:"base_version"`
		Definition  model.Definition
	}
	if readJSON(w, r, &body) {
		respond[model.WorkflowVersion](w, r, http.StatusCreated)(
			c.workflows.Save(r.Context(), currentUser(r).ID, r.PathValue("id"), body.BaseVersion, body.Definition))
	}
}

func (c *Workflows) version(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.ParseInt(r.PathValue("version"), 10, 32)
	if err != nil {
		fail(w, r, service.ErrNotFound)
		return
	}
	respond[model.WorkflowVersion](w, r, http.StatusOK)(c.workflows.Version(r.Context(), currentUser(r).ID, r.PathValue("id"), int(number)))
}

func (c *Workflows) activate(w http.ResponseWriter, r *http.Request) {
	var body struct{ Version int32 }
	if readJSON(w, r, &body) {
		respond[model.Workflow](w, r, http.StatusOK)(c.workflows.Activate(r.Context(), currentUser(r).ID, r.PathValue("id"), int(body.Version)))
	}
}

func (c *Workflows) deactivate(w http.ResponseWriter, r *http.Request) {
	respond[model.Workflow](w, r, http.StatusOK)(c.workflows.Deactivate(r.Context(), currentUser(r).ID, r.PathValue("id")))
}

func (c *Workflows) run(w http.ResponseWriter, r *http.Request) {
	var body struct{ Data any }
	if readJSON(w, r, &body) {
		id, err := c.workflows.Run(r.Context(), currentUser(r).ID, r.PathValue("id"), body.Data)
		respond[map[string]string](w, r, http.StatusAccepted)(map[string]string{"execution_id": id}, err)
	}
}

func (c *Workflows) regenerateToken(w http.ResponseWriter, r *http.Request) {
	respond[model.Workflow](w, r, http.StatusOK)(c.workflows.RegenerateToken(r.Context(), currentUser(r).ID, r.PathValue("id")))
}
