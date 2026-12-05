// Package miniengine is a tiny, dependency-free copy of the durable workflow
// engine that lives in the repository root.
//
// Why a copy? The real engine is `package main`, and Go cannot import a main
// package — so the programs in examples/ use this miniature version instead.
// It keeps the same three ideas, just with JSON files instead of a database:
//
//  1. checkpoint state BEFORE and AFTER every step (crash safety)
//  2. skip steps already marked Completed on resume (idempotency)
//  3. record every failure as an explicit error value (nothing swallowed)
package miniengine

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Order is the thing a workflow moves through its steps.
type Order struct {
	ID        string               `json:"id"`
	Amount    float64              `json:"amount"`
	Status    string               `json:"status"`
	CreatedAt time.Time            `json:"created_at"`
	Attempts  int                  `json:"attempts"`
	LastError string               `json:"last_error"`
	Steps     map[string]StepState `json:"steps"`
}

// NewOrder builds a Pending order with an empty step map.
func NewOrder(id string, amount float64) *Order {
	return &Order{
		ID:        id,
		Amount:    amount,
		Status:    "Pending",
		CreatedAt: time.Now(),
		Steps:     make(map[string]StepState),
	}
}

// StepState is the durable record of one step: done? when? what error?
type StepState struct {
	Completed  bool      `json:"completed"`
	Error      string    `json:"error"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}

// Status is a human-friendly label for a step's state.
func (s StepState) Status() string {
	switch {
	case s.Completed:
		return "completed"
	case s.Error != "":
		return "failed"
	case !s.StartedAt.IsZero():
		return "in-flight (interrupted)" // checkpointed, never finished
	default:
		return "not started"
	}
}

// Task is the whole extension point: implement Name + Execute and the runner
// can sequence it.
type Task interface {
	Name() string
	Execute(ctx context.Context, order *Order) error
}

// Runner executes tasks in order for one order at a time.
type Runner struct {
	tasks []Task
	store *Store

	mu sync.Mutex // one order at a time per Runner (same as the real engine)

	// Quiet silences the progress logging.
	Quiet bool
}

// NewRunner wires a store and an ordered list of tasks.
func NewRunner(store *Store, tasks ...Task) *Runner {
	return &Runner{tasks: tasks, store: store}
}

func (r *Runner) logf(format string, args ...any) {
	if !r.Quiet {
		fmt.Printf(format+"\n", args...)
	}
}

// Run drives order through every task, checkpointing as it goes. Steps already
// marked Completed are skipped, so calling Run again after a crash resumes
// instead of starting over.
func (r *Runner) Run(ctx context.Context, order *Order) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if order.Steps == nil {
		order.Steps = make(map[string]StepState)
	}
	r.logf("▶️  %s: starting workflow (status %s)", order.ID, order.Status)

	for _, task := range r.tasks {
		name := task.Name()

		if st, ok := order.Steps[name]; ok && st.Completed {
			r.logf("☑️  %s: step %q already completed — skipping", order.ID, name)
			continue
		}

		if err := ctx.Err(); err != nil {
			order.LastError = err.Error()
			_ = r.store.Save(order)
			return fmt.Errorf("workflow %s cancelled before step %q: %w", order.ID, name, err)
		}

		startedAt := time.Now()
		order.Steps[name] = StepState{StartedAt: startedAt}
		// Checkpoint BEFORE the work: if we die mid-step, the next run can see
		// that this step was in flight.
		if err := r.store.Save(order); err != nil {
			return fmt.Errorf("checkpointing %s before step %q: %w", order.ID, name, err)
		}
		r.logf("🚀 %s: executing step %q", order.ID, name)

		if err := task.Execute(ctx, order); err != nil {
			order.Attempts++
			order.LastError = err.Error()
			order.Steps[name] = StepState{Error: err.Error(), StartedAt: startedAt, FinishedAt: time.Now()}
			_ = r.store.Save(order)
			r.logf("❌ %s: step %q failed: %v", order.ID, name, err)
			return fmt.Errorf("workflow %s gave up at step %q: %w", order.ID, name, err)
		}

		order.Steps[name] = StepState{Completed: true, StartedAt: startedAt, FinishedAt: time.Now()}
		if err := r.store.Save(order); err != nil {
			return fmt.Errorf("checkpointing %s after step %q: %w", order.ID, name, err)
		}
		r.logf("✅ %s: step %q completed", order.ID, name)
	}

	order.Status = "Completed"
	order.LastError = ""
	if err := r.store.Save(order); err != nil {
		return fmt.Errorf("saving final state of %s: %w", order.ID, err)
	}
	r.logf("🎉 %s: workflow completed", order.ID)
	return nil
}

// PrintSteps prints a small table of an order's steps — handy in demos.
func PrintSteps(order *Order, taskNames []string) {
	fmt.Printf("   %-24s %-26s %s\n", "STEP", "STATE", "DURATION")
	for _, name := range taskNames {
		st, ok := order.Steps[name]
		if !ok {
			fmt.Printf("   %-24s %-26s %s\n", name, "not started", "-")
			continue
		}
		dur := "-"
		if !st.FinishedAt.IsZero() && !st.StartedAt.IsZero() {
			dur = st.FinishedAt.Sub(st.StartedAt).Round(time.Millisecond).String()
		}
		fmt.Printf("   %-24s %-26s %s\n", name, st.Status(), dur)
	}
}
