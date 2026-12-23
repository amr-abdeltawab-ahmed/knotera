package controller

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/service"
)

const (
	webhookLimit  = 120
	webhookWindow = time.Minute
)

type Executions struct {
	executions *service.Executions
	limiter    *service.Limiter
}

func NewExecutions(executions *service.Executions, limiter *service.Limiter) *Executions {
	return &Executions{executions, limiter}
}

func (c *Executions) Routes(mux *http.ServeMux, requireUser func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /hooks/{token}", c.webhook)
	mux.HandleFunc("GET /api/workflows/{id}/executions", requireUser(c.list))
	mux.HandleFunc("GET /api/executions/{id}", requireUser(c.get))
	mux.HandleFunc("POST /api/executions/{id}/cancel", requireUser(c.cancel))
	mux.HandleFunc("POST /api/executions/{id}/rerun", requireUser(c.rerun))
}

func (c *Executions) list(w http.ResponseWriter, r *http.Request) {
	cursor, limit := readPage(r)
	var status *string
	if value := r.FormValue("status"); value != "" {
		status = &value
	}
	items, err := c.executions.List(r.Context(), currentUser(r).ID, r.PathValue("id"), status, cursor, limit+1)
	if err != nil {
		fail(w, r, err)
		return
	}
	writePage(w, items, limit, func(e model.Execution) string { return e.ID })
}

func (c *Executions) get(w http.ResponseWriter, r *http.Request) {
	var iteration *int
	if number, err := strconv.Atoi(r.FormValue("iteration")); err == nil {
		iteration = &number
	}
	respond[model.Execution](w, r, http.StatusOK)(c.executions.Get(r.Context(), currentUser(r).ID, r.PathValue("id"), iteration))
}

func (c *Executions) cancel(w http.ResponseWriter, r *http.Request) {
	respond[model.Execution](w, r, http.StatusOK)(c.executions.Cancel(r.Context(), currentUser(r).ID, r.PathValue("id")))
}

func (c *Executions) rerun(w http.ResponseWriter, r *http.Request) {
	id, err := c.executions.Repeat(r.Context(), currentUser(r).ID, r.PathValue("id"))
	respond[map[string]string](w, r, http.StatusAccepted)(map[string]string{"execution_id": id}, err)
}

func (c *Executions) webhook(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	target, err := c.executions.WebhookTarget(r.Context(), token)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !c.allowWebhook(r.Context(), target.WorkflowID) {
		tooMany(w, webhookWindow)
		return
	}
	var key *string
	if value := r.Header.Get("Idempotency-Key"); value != "" {
		if len(value) > 255 || model.CleanText(value) != value {
			writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key is not valid", nil)
			return
		}
		key = &value
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody)) // signatures cover the exact bytes
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Request body is too large", nil)
		return
	}
	if err := c.executions.VerifySignature(r.Context(), target, r.Header, raw); err != nil {
		fail(w, r, err)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var body any
	if !readJSON(w, r, &body) {
		return
	}

	headers := r.Header.Clone()
	headers.Del("Authorization")
	headers.Del("Cookie")
	query := map[string]any{}
	for name, values := range r.URL.Query() {
		query[name] = values[0]
	}
	id, err := c.executions.StartWebhook(r.Context(), target,
		map[string]any{"headers": node.Headers(headers), "query": query, "body": body}, key)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"execution_id": id})
}

// allowWebhook applies the rate limit. If Redis is down it allows the request:
// losing an event is worse than briefly not limiting.
func (c *Executions) allowWebhook(ctx context.Context, workflowID string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	allowed, err := c.limiter.Allow(ctx, "webhook:"+workflowID, webhookLimit, webhookWindow)
	if err != nil {
		slog.Warn("webhook rate limit skipped", "error", err)
	}
	return allowed || err != nil
}
