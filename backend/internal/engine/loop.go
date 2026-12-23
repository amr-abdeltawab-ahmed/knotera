package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"knotera/internal/model"
	"knotera/internal/node"
)

const maxItems = 1000

// loopBodies maps each node inside a loop to that loop. A loop's body is
// everything that can be reached from its item port.
func (e *Engine) loopBodies(def model.Definition) map[string]string {
	bodies := map[string]string{}
	for _, edge := range def.Edges {
		if edge.SourcePort == node.LoopItem && e.isLoop(def, edge.Source) {
			for id := range reachableFrom(def, edge.Target) {
				bodies[id] = edge.Source
			}
		}
	}
	return bodies
}

func (e *Engine) isLoop(def model.Definition, id string) bool {
	for _, n := range def.Nodes {
		if n.ID == id {
			return n.Type == node.LoopType
		}
	}
	return false
}

// checkLoops reports steps that are partly inside a loop.
func (e *Engine) checkLoops(def model.Definition, add func(id, field, message string)) {
	bodies := e.loopBodies(def)
	for _, n := range def.Nodes {
		if n.Type == node.LoopType && bodies[n.ID] != "" {
			add(n.ID, "", "A loop cannot contain another loop")
		}
	}
	for _, edge := range def.Edges {
		loop := bodies[edge.Target]
		if loop != "" && bodies[edge.Source] != loop && !(edge.Source == loop && edge.SourcePort == node.LoopItem) {
			add(edge.Target, "", "This step is inside a loop, so only the loop's Item output and other steps inside it can lead to it")
		}
	}
}

// runLoop runs the body once for each item, in order. If the body must wait,
// it returns when to continue. The state is saved only at the start and the
// end: the rows of the body show how far the loop has come.
func (e *Engine) runLoop(ctx context.Context, p pass, n model.Node, state model.NodeExecution) (model.NodeExecution, time.Time, error) {
	var wake time.Time
	if state.Status != model.Running {
		state = model.NodeExecution{NodeID: n.ID, Iteration: p.iteration, Status: model.Running, Attempt: 1}
		config, err := resolveConfig(e.types[n.Type], n, p.scope)
		if err == nil {
			state.Input, err = encode(config)
		}
		if err == nil {
			if items, ok := config["items"].([]any); !ok {
				err = errors.New("items must be a list")
			} else if len(items) > maxItems {
				err = fmt.Errorf("the list has %d items, more than the limit of %d", len(items), maxItems)
			}
		}
		if err != nil {
			state, err = e.failNode(ctx, p, n, state, err)
			return state, wake, err
		}
		if err := e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, state); err != nil {
			return state, wake, err
		}
	}
	// Read back rather than resolved again, so the items cannot change after a restart.
	var input struct{ Items []any }
	if err := json.Unmarshal(state.Input, &input); err != nil {
		return state, wake, err
	}

	var body []string
	for id, loop := range p.loops {
		if loop == n.ID {
			body = append(body, id)
		}
	}
	if len(body) > 0 {
		last, err := e.executions.LastIteration(ctx, p.exec.ID, body)
		if err != nil {
			return state, wake, err
		}
		port := node.LoopItem
		for i := max(last, 0); i < len(input.Items); i++ {
			// A long loop pauses in time, so that it is not stopped as stuck.
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < MaxDuration/3 {
				return state, time.Now(), nil
			}
			round := p
			round.loop, round.iteration = n.ID, i
			round.results = map[string]model.NodeExecution{n.ID: {Status: model.Succeeded, Port: &port}}
			round.outputs = maps.Clone(p.outputs)
			round.outputs[n.ID] = map[string]any{"item": input.Items[i], "index": i}
			round.scope = newScope(p.scope["trigger"], round.outputs)
			wake, err := e.walk(ctx, round)
			if failed, ok := errors.AsType[failure](err); ok {
				err = failure{describe(n, fmt.Sprintf("item %d: %s", i+1, failed.message))}
			}
			if err != nil || !wake.IsZero() {
				return state, wake, err
			}
		}
	}

	done := node.LoopDone
	state.Status, state.Port = model.Succeeded, &done
	var err error
	if state.Output, err = encode(map[string]any{"count": len(input.Items)}); err != nil {
		return state, wake, err
	}
	return state, wake, e.executions.SaveNode(ctx, p.exec.ID, p.exec.Claim, state)
}
