// Example: building your own workflow out of the Task interface.
// Run: go run ./examples/customtasks
//
// The engine has exactly one extension point: implement
//
//	Name() string
//	Execute(ctx context.Context, order *Order) error
//
// and hand the task to the runner in the order you want it executed. This
// example builds a five-step "order fulfillment" pipeline that way, then shows
// what happens when an early step rejects the order.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"durable-workflow-engine/examples/internal/miniengine"
)

// ErrInvalidOrder is a sentinel for the validation step.
var ErrInvalidOrder = errors.New("invalid order")

// --- five small steps --------------------------------------------------------

type validateOrderTask struct{}

func (validateOrderTask) Name() string { return "ValidateOrder" }

func (validateOrderTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   🔍 validating %s (%.2f)\n", o.ID, o.Amount)
	if o.Amount <= 0 {
		return fmt.Errorf("%w: %s has amount %.2f", ErrInvalidOrder, o.ID, o.Amount)
	}
	time.Sleep(20 * time.Millisecond)
	return nil
}

type chargePaymentTask struct{}

func (chargePaymentTask) Name() string { return "ChargePayment" }

func (chargePaymentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   💳 charging %.2f for %s\n", o.Amount, o.ID)
	time.Sleep(50 * time.Millisecond)
	o.Status = "Paid"
	return nil
}

type reserveInventoryTask struct{}

func (reserveInventoryTask) Name() string { return "ReserveInventory" }

func (reserveInventoryTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   📦 reserving stock for %s\n", o.ID)
	time.Sleep(40 * time.Millisecond)
	o.Status = "Allocated"
	return nil
}

type createShipmentTask struct{}

func (createShipmentTask) Name() string { return "CreateShipment" }

func (createShipmentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   🚚 creating shipment for %s\n", o.ID)
	time.Sleep(40 * time.Millisecond)
	o.Status = "Shipped"
	return nil
}

type sendEmailTask struct{}

func (sendEmailTask) Name() string { return "SendConfirmationEmail" }

func (sendEmailTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   ✉️  emailing confirmation for %s\n", o.ID)
	time.Sleep(30 * time.Millisecond)
	o.Status = "Confirmed"
	return nil
}

// fulfillmentPipeline is the whole workflow definition: an ordered slice of
// tasks. Adding a step is a one-line change here plus a new small type above.
func fulfillmentPipeline() []miniengine.Task {
	return []miniengine.Task{
		validateOrderTask{},
		chargePaymentTask{},
		reserveInventoryTask{},
		createShipmentTask{},
		sendEmailTask{},
	}
}

func names(tasks []miniengine.Task) []string {
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.Name())
	}
	return out
}

// --- demo --------------------------------------------------------------------

func main() {
	dir, err := os.MkdirTemp("", "dwe-customtasks-")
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

	tasks := fulfillmentPipeline()
	stepNames := names(tasks)
	runner := miniengine.NewRunner(store, tasks...)

	// 1. Happy path: all five steps run in order.
	fmt.Println("\n--- 1. Valid order: all five steps ---")
	order := miniengine.NewOrder("order-1001", 199.99)
	if err := store.Save(order); err != nil {
		fmt.Printf("cannot save order: %v\n", err)
		os.Exit(1)
	}
	if err := runner.Run(context.Background(), order); err != nil {
		fmt.Printf("unexpected failure: %v\n", err)
	}
	fmt.Printf("   → status %q\n", order.Status)
	miniengine.PrintSteps(order, stepNames)

	// 2. Validation rejects the order: nothing after it runs.
	fmt.Println("\n--- 2. Invalid order: pipeline stops at step 1 ---")
	bad := miniengine.NewOrder("order-1002", -5.00)
	if err := store.Save(bad); err != nil {
		fmt.Printf("cannot save order: %v\n", err)
		os.Exit(1)
	}
	err = runner.Run(context.Background(), bad)
	fmt.Printf("   → run error: %v\n", err)
	fmt.Printf("   → status %q, attempts %d\n", bad.Status, bad.Attempts)
	if errors.Is(err, ErrInvalidOrder) {
		fmt.Println("   → errors.Is matched the sentinel through the runner's wrapping")
	}

	// 3. Fix the data and resume: the failed step runs again, later steps follow.
	fmt.Println("\n--- 3. Fix the amount and resume ---")
	fixed, err := store.Load("order-1002")
	if err != nil {
		fmt.Printf("cannot reload state: %v\n", err)
		os.Exit(1)
	}
	fixed.Amount = 42.00
	if err := store.Save(fixed); err != nil {
		fmt.Printf("cannot save fixed order: %v\n", err)
		os.Exit(1)
	}
	if err := runner.Run(context.Background(), fixed); err != nil {
		fmt.Printf("resume failed: %v\n", err)
	}
	fmt.Printf("   → status %q\n", fixed.Status)
	miniengine.PrintSteps(fixed, stepNames)

	fmt.Println("\n✅ The Task interface is the whole extension point.")
}
