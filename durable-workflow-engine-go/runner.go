// runner.go: Step 3 from the article — the orchestrator.
// NOTE (correction vs. article): the article reused the *old* stepState
// (zero time on first run) for StartedAt after a step finished. We capture
// startedAt when the step begins so timestamps are correct.
package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// WorkflowRunner runs tasks in order, skipping completed steps
// (idempotency) and checkpointing state before/after every step.
type WorkflowRunner struct {
	tasks []WorkflowTask
	mu    sync.Mutex
}

func NewWorkflowRunner(tasks ...WorkflowTask) *WorkflowRunner {
	return &WorkflowRunner{tasks: tasks}
}

func (wr *WorkflowRunner) Run(ctx context.Context, order *Order) error {
	wr.mu.Lock()
	defer wr.mu.Unlock()

	fmt.Printf("\n▶️ Starting workflow for Order %s (Status: %s)\n", order.ID, order.Status)
	if order.Steps == nil {
		order.Steps = make(map[string]StepState)
	}

	for _, task := range wr.tasks {
		taskName := task.Name()
		if stepState, exists := order.Steps[taskName]; exists && stepState.Completed {
			fmt.Printf("☑️ Step '%s' already completed for Order %s. Skipping!\n", taskName, order.ID)
			continue
		}

		fmt.Printf("🚀 Executing step '%s' for Order %s...\n", taskName, order.ID)
		startedAt := time.Now()
		order.Steps[taskName] = StepState{StartedAt: startedAt}
		_ = SaveWorkflowState(order) // checkpoint BEFORE running (crash safety)

		if err := task.Execute(ctx, order); err != nil {
			order.LastError = err.Error()
			order.Attempts++
			order.Steps[taskName] = StepState{Error: err.Error(), StartedAt: startedAt, FinishedAt: time.Now()}
			_ = SaveWorkflowState(order)
			fmt.Printf("❌ Step '%s' failed for Order %s: %v\n", taskName, order.ID, err)
			return fmt.Errorf("workflow gave up at step '%s': %w", taskName, err)
		}

		order.Steps[taskName] = StepState{Completed: true, StartedAt: startedAt, FinishedAt: time.Now()}
		_ = SaveWorkflowState(order) // checkpoint AFTER success
		fmt.Printf("✅ Step '%s' completed for Order %s\n", taskName, order.ID)
	}

	order.Status = "Completed"
	_ = SaveWorkflowState(order)
	fmt.Printf("🎉 Workflow for Order %s finished successfully!\n", order.ID)
	return nil
}
