// Example: retries with exponential backoff — and knowing when NOT to retry.
// Run: go run ./examples/retries
//
// This is the article's "Step 4" idea applied to the engine: wrap a Task in a
// retry loop, but only retry *transient* errors. Two Go tools decide that:
//
//	errors.Is(err, ErrGatewayTimeout)      → same sentinel value → retry
//	errors.As(err, &declined)              → typed business error → stop
//
// The wrapper is itself a Task, so the runner needs no changes at all.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"durable-workflow-engine/examples/internal/miniengine"
)

// ErrGatewayTimeout is a sentinel: one shared value, so errors.Is can match it
// even after it has been wrapped with extra context.
var ErrGatewayTimeout = errors.New("payment gateway timeout")

// CardDeclinedError is a *business* failure: retrying will never help.
type CardDeclinedError struct {
	OrderID string
	Reason  string
}

func (e *CardDeclinedError) Error() string {
	return fmt.Sprintf("card declined for %s: %s", e.OrderID, e.Reason)
}

// isTransient is the whole retry policy in one function.
func isTransient(err error) bool {
	var declined *CardDeclinedError
	if errors.As(err, &declined) {
		return false // business rule: do not hammer the gateway
	}
	return errors.Is(err, ErrGatewayTimeout)
}

// --- the retry wrapper -------------------------------------------------------

// retryTask decorates any Task with retries. Because it implements Task, the
// runner treats it exactly like the wrapped step.
type retryTask struct {
	inner    miniengine.Task
	maxTries int
	base     time.Duration // first backoff; doubles each attempt
}

func (r *retryTask) Name() string { return r.inner.Name() }

func (r *retryTask) Execute(ctx context.Context, order *miniengine.Order) error {
	var lastErr error
	for attempt := 1; attempt <= r.maxTries; attempt++ {
		err := r.inner.Execute(ctx, order)
		if err == nil {
			if attempt > 1 {
				fmt.Printf("   ✅ %s succeeded on attempt %d\n", r.Name(), attempt)
			}
			return nil
		}
		lastErr = err

		if !isTransient(err) {
			fmt.Printf("   🛑 %s: permanent error, not retrying (%v)\n", r.Name(), err)
			return fmt.Errorf("%s failed permanently: %w", r.Name(), err)
		}
		if attempt == r.maxTries {
			break
		}

		backoff := r.base << (attempt - 1) // 50ms, 100ms, 200ms, ...
		fmt.Printf("   ⏳ %s: transient error (%v) — retry %d/%d in %s\n",
			r.Name(), err, attempt, r.maxTries-1, backoff)

		// Wait, but stay cancellable: a cancelled context must not sleep on.
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return fmt.Errorf("%s retry aborted: %w", r.Name(), ctx.Err())
		}
	}
	return fmt.Errorf("%s gave up after %d attempts: %w", r.Name(), r.maxTries, lastErr)
}

// --- steps used by the demo --------------------------------------------------

// flakyPaymentTask times out twice, then works — like a gateway having a bad
// minute.
type flakyPaymentTask struct {
	failures int // how many times to time out before succeeding
	calls    int
}

func (p *flakyPaymentTask) Name() string { return "PaymentProcessing" }

func (p *flakyPaymentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	p.calls++
	if p.calls <= p.failures {
		return fmt.Errorf("charging %s: %w", o.ID, ErrGatewayTimeout)
	}
	fmt.Printf("   💳 charged %.2f for %s\n", o.Amount, o.ID)
	o.Status = "Paid"
	return nil
}

// decliningPaymentTask always returns a business error.
type decliningPaymentTask struct{}

func (decliningPaymentTask) Name() string { return "PaymentProcessing" }

func (decliningPaymentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	return &CardDeclinedError{OrderID: o.ID, Reason: "insufficient funds"}
}

// deadGatewayTask never recovers.
type deadGatewayTask struct{}

func (deadGatewayTask) Name() string { return "PaymentProcessing" }

func (deadGatewayTask) Execute(ctx context.Context, o *miniengine.Order) error {
	return fmt.Errorf("charging: %w", ErrGatewayTimeout)
}

type inventoryTask struct{}

func (inventoryTask) Name() string { return "InventoryUpdate" }

func (inventoryTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   📦 reserved stock for %s\n", o.ID)
	time.Sleep(30 * time.Millisecond)
	return nil
}

// --- demo --------------------------------------------------------------------

func main() {
	dir, err := os.MkdirTemp("", "dwe-retries-")
	if err != nil {
		fmt.Printf("cannot create temp state dir: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)

	store, err := miniengine.NewStore(dir)
	if err != nil {
		fmt.Printf("cannot open state dir: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("🗂️  state directory: %s\n", dir)

	// 1. Transient failures → retried, workflow completes.
	fmt.Println("\n--- 1. Flaky gateway: 2 timeouts, then success ---")
	order1 := miniengine.NewOrder("order-retry", 120.00)
	runner1 := miniengine.NewRunner(store,
		&retryTask{inner: &flakyPaymentTask{failures: 2}, maxTries: 4, base: 50 * time.Millisecond},
		inventoryTask{},
	)
	if err := runner1.Run(context.Background(), order1); err != nil {
		fmt.Printf("unexpected failure: %v\n", err)
	} else {
		fmt.Printf("   → status %q, runner attempts %d (retries happened inside the wrapper)\n",
			order1.Status, order1.Attempts)
	}

	// 2. Business failure → no retries, workflow stops immediately.
	fmt.Println("\n--- 2. Declined card: permanent, do not retry ---")
	order2 := miniengine.NewOrder("order-declined", 80.00)
	runner2 := miniengine.NewRunner(store,
		&retryTask{inner: decliningPaymentTask{}, maxTries: 4, base: 50 * time.Millisecond},
		inventoryTask{},
	)
	err = runner2.Run(context.Background(), order2)
	fmt.Printf("   → run error: %v\n", err)
	fmt.Printf("   → status %q, attempts %d, last error %q\n",
		order2.Status, order2.Attempts, order2.LastError)

	// The runner stored a wrapped error; errors.As still finds the typed cause,
	// which is how a caller decides "alert a human" vs "try again later".
	var declined *CardDeclinedError
	if errors.As(err, &declined) {
		fmt.Printf("   → classified as business error (%s) — no retry, tell the customer\n", declined.Reason)
	}

	// 3. Transient forever → retries are exhausted, then the workflow fails.
	fmt.Println("\n--- 3. Dead gateway: retries exhausted ---")
	order3 := miniengine.NewOrder("order-exhausted", 60.00)
	runner3 := miniengine.NewRunner(store,
		&retryTask{inner: deadGatewayTask{}, maxTries: 3, base: 40 * time.Millisecond},
		inventoryTask{},
	)
	err = runner3.Run(context.Background(), order3)
	fmt.Printf("   → run error: %v\n", err)
	fmt.Printf("   → status %q, attempts %d\n", order3.Status, order3.Attempts)

	// 4. Cancellation during backoff → we stop waiting and keep the checkpoint.
	fmt.Println("\n--- 4. Context cancelled while waiting to retry ---")
	order4 := miniengine.NewOrder("order-cancelled", 45.00)
	runner4 := miniengine.NewRunner(store,
		&retryTask{inner: deadGatewayTask{}, maxTries: 5, base: 2 * time.Second},
		inventoryTask{},
	)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err = runner4.Run(ctx, order4)
	fmt.Printf("   → run error: %v\n", err)

	saved, loadErr := store.Load("order-cancelled")
	if loadErr != nil {
		fmt.Printf("   → state not found: %v\n", loadErr)
		return
	}
	fmt.Printf("   → saved anyway: status %q, last error %q\n", saved.Status, saved.LastError)
	miniengine.PrintSteps(saved, []string{"PaymentProcessing", "InventoryUpdate"})

	fmt.Println("\n✅ Retry only what is transient; let the runner checkpoint the rest.")
}
