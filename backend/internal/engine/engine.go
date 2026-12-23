// Package engine validates and executes workflows.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"knotera/internal/model"
	"knotera/internal/node"
	"knotera/internal/repository"
)

const (
	MaxDuration       = 15 * time.Minute // per claim
	heartbeatInterval = 20 * time.Second
	claimDuration     = 60 * time.Second // as in the repository's SQL
	defaultTimeout    = 30 * time.Second
	maxRecoveries     = 3
)

var errTimedOut = errors.New("execution took longer than 15 minutes")

type Engine struct {
	executions  *repository.Executions
	credentials *repository.Credentials
	types       map[string]node.Type
	oauth       map[string]*node.OAuth // by credential type
	client      *http.Client           // for renewing tokens
	retryDelay  time.Duration
}

func New(executions *repository.Executions, credentials *repository.Credentials, types []node.Type,
	credentialTypes []node.CredentialType, client *http.Client, retryDelay time.Duration) *Engine {
	e := &Engine{executions: executions, credentials: credentials, types: map[string]node.Type{},
		oauth: map[string]*node.OAuth{}, client: client, retryDelay: retryDelay}
	for _, t := range credentialTypes {
		e.oauth[t.Type] = t.OAuth
	}
	for _, t := range types {
		e.types[t.Type] = t
	}
	return e
}

// Type returns a node type; its fields are empty if it does not exist.
func (e *Engine) Type(name string) node.Type { return e.types[name] }

// Trigger returns the workflow's trigger node, or an empty node.
func (e *Engine) Trigger(def model.Definition) model.Node {
	for _, n := range def.Nodes {
		if e.IsTrigger(n.Type) {
			return n
		}
	}
	return model.Node{}
}

// NextRun returns when the workflow's schedule should start it next, or nil
// if it does not have a valid schedule.
func (e *Engine) NextRun(def model.Definition) *time.Time {
	trigger := e.Trigger(def)
	if trigger.Type != "schedule" {
		return nil
	}
	next, err := node.NextRun(trigger.Config, time.Now())
	if err != nil {
		return nil
	}
	return &next
}

func (e *Engine) IsTrigger(nodeType string) bool { return e.types[nodeType].Kind == "trigger" }

// failure is a problem in the workflow itself, as opposed to in Knotera.
type failure struct{ message string }

func (f failure) Error() string { return f.message }

// Resume says when a paused execution should be run again.
type Resume struct {
	Claim int
	After time.Duration
}

// Run executes the workflow if it is due and unowned, and otherwise does
// nothing. If the execution must wait, it returns when to run it again. It
// returns an error only for infrastructure problems.
func (e *Engine) Run(ctx context.Context, id string) (*Resume, error) {
	exec, err := e.executions.Claim(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("claim execution: %w", err)
	}
	log := slog.With("execution_id", id, "claim", exec.Claim)

	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	runCtx, cancelTimeout := context.WithTimeoutCause(runCtx, MaxDuration, errTimedOut)
	defer cancelTimeout()
	go e.heartbeat(runCtx, exec, cancel)

	wake, err := e.execute(runCtx, exec)
	cause := context.Cause(runCtx)

	status, message := model.Succeeded, (*string)(nil)
	failed, isFailure := errors.AsType[failure](err)
	switch {
	case err == nil && !wake.IsZero():
		after := max(time.Until(wake), 0)
		if err := e.executions.Suspend(runCtx, id, exec.Claim, after); errors.Is(err, repository.ErrLostClaim) {
			return nil, nil
		} else if err != nil {
			return nil, fmt.Errorf("suspend execution: %w", err)
		}
		return &Resume{exec.Claim, after}, nil
	case err == nil:
	case isFailure:
		status, message = model.Failed, &failed.message
	case errors.Is(cause, errTimedOut):
		text := errTimedOut.Error()
		status, message = model.Failed, &text
	case errors.Is(err, repository.ErrLostClaim), errors.Is(cause, repository.ErrLostClaim):
		log.Warn("stopped: cancelled or claimed by another worker")
		return nil, nil
	default: // e.g. shutdown or a database error; recovered when the claim expires
		return nil, fmt.Errorf("execution interrupted: %w", err)
	}

	finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelFinish()
	if err := e.executions.Finish(finishCtx, id, exec.Claim, status, message); err != nil && !errors.Is(err, repository.ErrLostClaim) {
		return nil, fmt.Errorf("finish execution: %w", err)
	}
	log.Info("execution finished", "status", status)
	return nil, nil
}

// heartbeat keeps the claim alive and stops the run once it is lost.
func (e *Engine) heartbeat(ctx context.Context, exec model.Execution, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	extended := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		started := time.Now()
		beatCtx, done := context.WithTimeout(ctx, 5*time.Second)
		err := e.executions.Heartbeat(beatCtx, exec.ID, exec.Claim)
		done()
		if err == nil {
			extended = started
		} else if errors.Is(err, repository.ErrLostClaim) || time.Since(extended)+heartbeatInterval >= claimDuration {
			cancel(repository.ErrLostClaim)
			return
		}
	}
}

func (e *Engine) execute(ctx context.Context, exec model.Execution) (wake time.Time, err error) {
	if exec.Recoveries > maxRecoveries {
		return wake, failure{"stopped after being interrupted too many times"}
	}
	sorted, ok := sortNodes(*exec.Definition)
	if !ok {
		return wake, failure{"the workflow contains a cycle"}
	}
	trigger, err := decode(exec.TriggerData)
	if err != nil {
		return wake, err
	}
	outputs := map[string]any{}
	return e.walk(ctx, pass{
		exec: exec, sorted: sorted, loops: e.loopBodies(*exec.Definition), iteration: model.OutsideLoop,
		results: map[string]model.NodeExecution{}, outputs: outputs, scope: newScope(trigger, outputs),
	})
}

// pass is one walk over the graph: over the nodes outside loops, or over the
// body of one loop for one item.
type pass struct {
	exec      model.Execution
	sorted    []model.Node      // all nodes of the workflow
	loops     map[string]string // the loop that each node is inside
	loop      string            // the loop whose body this pass runs, or ""
	iteration int
	results   map[string]model.NodeExecution
	outputs   map[string]any
	scope     map[string]any // refers to outputs
}

// walk runs every node that can run. If some paths are waiting, it returns
// the time when the first of them can continue.
func (e *Engine) walk(ctx context.Context, p pass) (wake time.Time, err error) {
	saved, err := e.executions.Nodes(ctx, p.exec.ID, p.iteration)
	if err != nil {
		return wake, err
	}
	for _, result := range saved {
		if p.loops[result.NodeID] != p.loop {
			continue // another loop has the same iteration numbers
		}
		p.results[result.NodeID] = result
		if result.Status == model.Succeeded {
			if p.outputs[result.NodeID], err = decode(result.Output); err != nil {
				return wake, err
			}
		}
	}

	waiting := map[string]bool{} // nodes that wait, and all that depend on them
	waitFor := func(id string, until time.Time) {
		waiting[id] = true
		if wake.IsZero() || until.Before(wake) {
			wake = until
		}
	}
	for _, n := range p.sorted {
		if p.loops[n.ID] != p.loop {
			continue
		}
		result := p.results[n.ID]
		previous, blocked := incoming(p, n.ID, waiting)
		switch {
		case result.Status == model.Succeeded, result.Status == model.Skipped:
			continue
		case result.Status == model.Failed: // interrupted before the execution was marked failed
			return wake, failure{describe(n, *result.Error)}
		case blocked:
			waiting[n.ID] = true
			continue
		case result.Status == model.Waiting:
			// Handled below.
		case e.IsTrigger(n.Type):
			port := "main"
			result = model.NodeExecution{NodeID: n.ID, Iteration: p.iteration, Status: model.Succeeded, Attempt: 1, Output: p.exec.TriggerData, Port: &port}
			err = e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, result)
		case len(previous) == 0:
			result = model.NodeExecution{NodeID: n.ID, Iteration: p.iteration, Status: model.Skipped, Attempt: 1}
			err = e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, result)
		case n.Type == node.LoopType:
			var until time.Time
			if result, until, err = e.runLoop(ctx, p, n, result); err == nil && !until.IsZero() {
				waitFor(n.ID, until)
				continue
			}
		default:
			result, err = e.runNode(ctx, p, n, result, previous)
		}
		if err != nil {
			return wake, err
		}
		if result.Status == model.Waiting {
			var pause pause
			if err := json.Unmarshal(result.Output, &pause); err != nil {
				return wake, err
			}
			if time.Now().Before(pause.Until) {
				waitFor(n.ID, pause.Until)
				continue
			}
			port := "main"
			result.Status, result.Port = model.Succeeded, &port
			if err := e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, result); err != nil {
				return wake, err
			}
		}
		p.results[n.ID] = result
		if result.Status == model.Succeeded {
			if p.outputs[n.ID], err = decode(result.Output); err != nil {
				return wake, err
			}
		}
	}
	return wake, nil
}

// pause is the output of a node that waits.
type pause struct {
	Until time.Time `json:"until"`
}

// incoming returns the outputs of finished nodes that selected an edge into
// id, and whether any node before it is still waiting.
func incoming(p pass, id string, waiting map[string]bool) (previous map[string]any, blocked bool) {
	previous = map[string]any{}
	for _, edge := range p.exec.Definition.Edges {
		if edge.Target != id {
			continue
		}
		blocked = blocked || waiting[edge.Source]
		if source := p.results[edge.Source]; source.Status == model.Succeeded && *source.Port == edge.SourcePort {
			previous[edge.Source] = p.outputs[edge.Source]
		}
	}
	return previous, blocked
}

// failNode records a failed node and returns the failure for the execution.
func (e *Engine) failNode(ctx context.Context, p pass, n model.Node, state model.NodeExecution, err error) (model.NodeExecution, error) {
	message := model.CleanText(err.Error())
	state.Status, state.Error = model.Failed, &message
	if err := e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, state); err != nil {
		return state, err
	}
	return state, failure{describe(n, message)}
}

// runNode runs a node with retries. previous is its saved state, which has the
// status "running" if an earlier worker was interrupted.
func (e *Engine) runNode(ctx context.Context, p pass, n model.Node, previous model.NodeExecution, inputs map[string]any) (model.NodeExecution, error) {
	t, ok := e.types[n.Type]
	if !ok {
		return previous, failure{describe(n, "unknown node type "+n.Type)}
	}
	state := model.NodeExecution{NodeID: n.ID, Iteration: p.iteration, Status: model.Running, Attempt: previous.Attempt + 1}
	save := func() error { return e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, state) }
	fail := func(err error) (model.NodeExecution, error) { return e.failNode(ctx, p, n, state, err) }

	attempts := max(n.MaxAttempts, 1)
	if previous.Status == model.Running && state.Attempt > attempts {
		if !t.Pure {
			state.Attempt, state.Input = previous.Attempt, previous.Input
			return fail(errors.New("interrupted: the action may or may not have completed"))
		}
		state.Attempt = attempts
	}

	config, err := resolveConfig(t, n, p.scope)
	if err == nil {
		state.Input, err = encode(config)
	}
	if err != nil {
		return fail(err)
	}
	saved, err := e.credential(ctx, p.exec.WorkflowID, t, config)
	if _, ok := errors.AsType[failure](err); ok {
		return fail(err)
	} else if err != nil {
		return state, err
	}
	key := p.exec.ID + ":" + n.ID
	if p.iteration != model.OutsideLoop {
		key += ":" + strconv.Itoa(p.iteration)
	}
	input := node.Input{Config: config, Previous: inputs, Key: key}
	timeout := defaultTimeout
	if n.TimeoutSeconds > 0 {
		timeout = time.Duration(n.TimeoutSeconds) * time.Second
	}

	for ; ; state.Attempt++ {
		// Recorded before acting, so recovery knows the action may have happened.
		if err := save(); err != nil {
			return state, err
		}
		var result node.Result
		credential, runErr := e.authorize(ctx, saved)
		if runErr == nil {
			input.Credential = credential
			result, runErr = run(ctx, t, input, timeout)
		}
		if ctx.Err() != nil {
			return state, ctx.Err() // the run was stopped; this is not the node's fault
		}
		if runErr != nil {
			if text := runErr.Error(); credential.RedactText(text) != text {
				permanent := node.IsPermanent(runErr)
				if runErr = errors.New(credential.RedactText(text)); permanent {
					runErr = node.Permanent(runErr)
				}
			}
		}
		if runErr == nil && !result.WaitUntil.IsZero() {
			if state.Output, err = encode(pause{result.WaitUntil.UTC()}); err != nil {
				return state, err
			}
			state.Status = model.Waiting
			return state, save()
		}
		if result.Output != nil {
			if state.Output, err = encode(credential.Redact(result.Output)); err != nil {
				return fail(errors.Join(runErr, err))
			}
		}
		if runErr == nil {
			port := result.Port
			if port == "" {
				port = "main"
			}
			state.Status, state.Port = model.Succeeded, &port
			return state, save()
		}
		if node.IsPermanent(runErr) || state.Attempt >= attempts {
			return fail(runErr)
		}
		message := model.CleanText(runErr.Error())
		state.Error = &message
		if err := save(); err != nil {
			return state, err
		}
		delay := e.retryDelay << (state.Attempt - 1)
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-time.After(delay + rand.N(delay/2+1)):
		}
		state.Error, state.Output = nil, nil
	}
}

func run(ctx context.Context, t node.Type, input node.Input, timeout time.Duration) (result node.Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("node panicked", "type", t.Type, "panic", p)
			err = node.Permanent(errors.New("internal error in node"))
		}
	}()
	nodeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err = t.Run(nodeCtx, input)
	if err != nil && nodeCtx.Err() != nil && ctx.Err() == nil {
		err = fmt.Errorf("timed out after %s", timeout)
	}
	return result, err
}

func describe(n model.Node, message string) string {
	name := n.Name
	if name == "" {
		name = n.ID
	}
	return name + ": " + message
}

// encode prepares a value for storage and enforces the size limit.
func encode(value any) (json.RawMessage, error) {
	encoded, err := json.Marshal(model.Clean(value))
	if err == nil && len(encoded) > 2*node.MaxOutput { // JSON escaping can enlarge a 1 MiB response
		err = errors.New("data is too large")
	}
	return encoded, err
}

func decode(raw json.RawMessage) (value any, err error) {
	if raw == nil {
		return nil, nil
	}
	err = json.Unmarshal(raw, &value)
	return value, err
}
