// Example: a REAL process crash, then a resume from disk.
// Run: go run ./examples/crashrecovery
//
// How it works: this program re-executes itself as a child process. The child
// runs the workflow and dies in the middle of the last step with os.Exit —
// no deferred cleanup, no final save, exactly like a killed container or a
// power cut. The parent then loads the state that survived on disk and resumes.
//
// What to look for in the output:
//   - the child charged the customer ONCE
//   - the parent sees CreateShipment as "in-flight (interrupted)"
//   - the resume SKIPS payment and inventory, and only runs shipment
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"durable-workflow-engine/examples/internal/miniengine"
)

const (
	orderID     = "order-crash"
	crashEnv    = "CRASH_DEMO" // "1" → we are the doomed child process
	stateDirEnv = "STATE_DIR"  // shared state directory for parent and child
)

var stepNames = []string{"PaymentProcessing", "InventoryUpdate", "CreateShipment"}

// --- the three steps ---------------------------------------------------------

type paymentTask struct{}

func (paymentTask) Name() string { return "PaymentProcessing" }

func (paymentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   💳 charging %.2f for %s\n", o.Amount, o.ID)
	time.Sleep(60 * time.Millisecond)
	o.Status = "Paid"
	return nil
}

type inventoryTask struct{}

func (inventoryTask) Name() string { return "InventoryUpdate" }

func (inventoryTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   📦 reserving stock for %s\n", o.ID)
	time.Sleep(40 * time.Millisecond)
	return nil
}

// crashingShipmentTask dies on purpose. The runner has already checkpointed
// "CreateShipment started" — that is the only trace left behind.
type crashingShipmentTask struct{}

func (crashingShipmentTask) Name() string { return "CreateShipment" }

func (crashingShipmentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Println("   💥 simulated hard crash: process dies mid-step (os.Exit — no cleanup!)")
	os.Exit(3)
	return nil // unreachable
}

// shipmentTask is the healthy version used when we resume.
type shipmentTask struct{}

func (shipmentTask) Name() string { return "CreateShipment" }

func (shipmentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	fmt.Printf("   🚚 creating shipment label for %s\n", o.ID)
	time.Sleep(40 * time.Millisecond)
	o.Status = "Shipped"
	return nil
}

// --- driver ------------------------------------------------------------------

func main() {
	dir := os.Getenv(stateDirEnv)
	if dir == "" {
		var err error
		dir, err = os.MkdirTemp("", "dwe-crashrecovery-")
		if err != nil {
			fmt.Printf("cannot create temp state dir: %v\n", err)
			os.Exit(1)
		}
		defer os.RemoveAll(dir)
	}

	if os.Getenv(crashEnv) == "1" {
		runChild(dir)
		return
	}
	runParent(dir)
}

// runChild is the process that will crash half-way through the workflow.
func runChild(dir string) {
	store, err := miniengine.NewStore(dir)
	if err != nil {
		fmt.Printf("child: %v\n", err)
		os.Exit(1)
	}
	order, err := store.Load(orderID)
	if err != nil {
		fmt.Printf("child: %v\n", err)
		os.Exit(1)
	}
	runner := miniengine.NewRunner(store, paymentTask{}, inventoryTask{}, crashingShipmentTask{})
	if err := runner.Run(context.Background(), order); err != nil {
		fmt.Printf("child: %v\n", err)
		os.Exit(1)
	}
}

func runParent(dir string) {
	store, err := miniengine.NewStore(dir)
	if err != nil {
		fmt.Printf("cannot open state dir: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("🗂️  state directory: %s\n", dir)

	// 1. Create the order and persist it before any work starts.
	order := miniengine.NewOrder(orderID, 249.00)
	if err := store.Save(order); err != nil {
		fmt.Printf("cannot save order: %v\n", err)
		os.Exit(1)
	}

	// 2. Run the workflow in a child process that will crash mid-step.
	fmt.Println("\n--- Run #1: child process (will crash during CreateShipment) ---")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), crashEnv+"=1", stateDirEnv+"="+dir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()

	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
		fmt.Println("child finished unexpectedly — the demo did not crash")
		os.Exit(1)
	case errors.As(runErr, &exitErr):
		fmt.Printf("\n--- child died with exit code %d ---\n", exitErr.ExitCode())
	default:
		fmt.Printf("could not run child process: %v\n", runErr)
		os.Exit(1)
	}

	// 3. Inspect what survived on disk.
	fmt.Println("\n--- State on disk after the crash ---")
	crashed, err := store.Load(orderID)
	if err != nil {
		fmt.Printf("state was lost: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("   order %s — status %q, attempts %d, last error %q\n",
		crashed.ID, crashed.Status, crashed.Attempts, crashed.LastError)
	miniengine.PrintSteps(crashed, stepNames)

	// 4. Resume with a healthy shipment step. Payment and inventory are NOT
	//    re-run — the customer is never charged twice.
	fmt.Println("\n--- Run #2: resume in a fresh process ---")
	resumed, err := store.Load(orderID)
	if err != nil {
		fmt.Printf("cannot reload state: %v\n", err)
		os.Exit(1)
	}
	runner := miniengine.NewRunner(store, paymentTask{}, inventoryTask{}, shipmentTask{})
	if err := runner.Run(context.Background(), resumed); err != nil {
		fmt.Printf("resume failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("\n--- Final state ---")
	final, err := store.Load(orderID)
	if err != nil {
		fmt.Printf("cannot reload state: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("   order %s — status %q\n", final.ID, final.Status)
	miniengine.PrintSteps(final, stepNames)
	fmt.Println("\n✅ Durable: the crash cost us at most the one step that was in flight.")
}
