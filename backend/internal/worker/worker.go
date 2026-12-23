// Package worker connects the job queue to the engine.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"knotera/internal/engine"
	"knotera/internal/model"
	"knotera/internal/repository"
)

const (
	taskType      = "execution"
	sweepInterval = 30 * time.Second
)

// Queue tells workers that an execution is ready. PostgreSQL holds the real
// state, so a lost message only delays the execution until the next sweep.
type Queue struct {
	client *asynq.Client
	name   string
}

func NewQueue(rdb *redis.Client, name string) *Queue {
	return &Queue{asynq.NewClientFromRedisClient(rdb), name}
}

// Enqueue announces an execution that can run after the given time. claim is
// its current claim number.
func (q *Queue) Enqueue(ctx context.Context, executionID string, claim int, after time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := q.client.EnqueueContext(ctx, asynq.NewTask(taskType, []byte(executionID)),
		asynq.Queue(q.name),
		asynq.TaskID(fmt.Sprintf("%s:%d", executionID, claim)), // no duplicates while queued
		asynq.ProcessIn(after),
		asynq.Timeout(engine.MaxDuration+time.Minute),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

type Worker struct {
	engine        *engine.Engine
	executions    *repository.Executions
	queue         *Queue
	server        *asynq.Server
	retentionDays int
}

// New creates a worker. It keeps finished executions for retentionDays, or
// forever if that is 0.
func New(rdb *redis.Client, queue *Queue, concurrency, retentionDays int, eng *engine.Engine, executions *repository.Executions) *Worker {
	server := asynq.NewServerFromRedisClient(rdb, asynq.Config{
		Concurrency: concurrency,
		Queues:      map[string]int{queue.name: 1},
		// How often delayed jobs are checked.
		DelayedTaskCheckInterval: time.Second,
		LogLevel:                 asynq.WarnLevel,
		ShutdownTimeout:          30 * time.Second,
		ErrorHandler: asynq.ErrorHandlerFunc(func(_ context.Context, task *asynq.Task, err error) {
			slog.Error("job failed", "execution_id", string(task.Payload()), "error", err)
		}),
	})
	return &Worker{eng, executions, queue, server, retentionDays}
}

// Run processes jobs until ctx is cancelled, then lets running ones finish.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.server.Start(asynq.HandlerFunc(w.process)); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	var loops sync.WaitGroup
	loops.Go(func() { every(ctx, sweepInterval, "sweep", w.Sweep) })
	loops.Go(func() { every(ctx, time.Second, "schedules", w.fireSchedules) })
	loops.Go(func() { every(ctx, time.Hour, "delete old executions", w.deleteOld) })
	loops.Wait()
	w.server.Shutdown()
	return nil
}

// every calls do now and then regularly until ctx is cancelled.
func every(ctx context.Context, interval time.Duration, name string, do func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := do(ctx); err != nil && ctx.Err() == nil {
			slog.Error("background task failed", "task", name, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) process(ctx context.Context, task *asynq.Task) error {
	id := string(task.Payload())
	resume, err := w.engine.Run(ctx, id)
	if err != nil || resume == nil {
		return err
	}
	// Slightly late, because a job that comes early finds nothing to do.
	if err := w.queue.Enqueue(ctx, id, resume.Claim, resume.After+100*time.Millisecond); err != nil {
		slog.Warn("enqueue failed; the sweeper will retry", "execution_id", id, "error", err)
	}
	return nil
}

func (w *Worker) fireSchedules(ctx context.Context) error {
	for {
		id, err := w.executions.FireSchedule(ctx, func(def model.Definition) *time.Time {
			next := w.engine.NextRun(def)
			if next == nil {
				slog.Error("schedule stopped: it has no valid next time")
			}
			return next
		})
		if errors.Is(err, repository.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := w.queue.Enqueue(ctx, id, 0, 0); err != nil {
			slog.Warn("enqueue failed; the sweeper will retry", "execution_id", id, "error", err)
		}
	}
}

func (w *Worker) deleteOld(ctx context.Context) error {
	if w.retentionDays == 0 {
		return nil
	}
	for {
		deleted, err := w.executions.DeleteOld(ctx, w.retentionDays)
		if err != nil || deleted == 0 {
			return err
		}
		slog.Info("deleted old executions", "count", deleted)
	}
}

// Sweep enqueues executions whose message was lost or whose worker died.
func (w *Worker) Sweep(ctx context.Context) error {
	overdue, err := w.executions.Overdue(ctx)
	if err != nil {
		return err
	}
	for _, exec := range overdue {
		if err := w.queue.Enqueue(ctx, exec.ID, exec.Claim, 0); err != nil {
			return err
		}
	}
	return nil
}
