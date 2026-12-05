// Example: many workflows in parallel, all durable.
// Run: go run ./examples/concurrent
//
// Goroutines let independent orders progress at the same time; the checkpoint
// files keep every one of them resumable. One order is deliberately flaky —
// after the parallel pass we reload it from disk and finish it, without
// re-running the steps that already completed.
//
// Note: each worker gets its OWN runner. A Runner holds a mutex and runs one
// order at a time (the real engine does the same), so sharing a single runner
// across goroutines would serialize everything.
package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"durable-workflow-engine/examples/internal/miniengine"
)

const (
	numOrders  = 8
	numWorkers = 4
)

var stepNames = []string{"PaymentProcessing", "InventoryUpdate", "CreateShipment"}

// --- steps -------------------------------------------------------------------

type paymentTask struct{}

func (paymentTask) Name() string { return "PaymentProcessing" }

func (paymentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	time.Sleep(40 * time.Millisecond)
	o.Status = "Paid"
	return nil
}

type inventoryTask struct{}

func (inventoryTask) Name() string { return "InventoryUpdate" }

func (inventoryTask) Execute(ctx context.Context, o *miniengine.Order) error {
	time.Sleep(30 * time.Millisecond)
	return nil
}

// flakyShipmentTask fails the first time it sees a given order ID, then works —
// a stand-in for a carrier API having a bad minute.
type flakyShipmentTask struct {
	mu     sync.Mutex
	failed map[string]bool
}

func (f *flakyShipmentTask) Name() string { return "CreateShipment" }

func (f *flakyShipmentTask) Execute(ctx context.Context, o *miniengine.Order) error {
	f.mu.Lock()
	alreadyFailed := f.failed[o.ID]
	if !alreadyFailed {
		f.failed[o.ID] = true
	}
	f.mu.Unlock()

	if !alreadyFailed && o.ID == "order-0004" {
		time.Sleep(20 * time.Millisecond)
		return fmt.Errorf("carrier API unavailable for %s", o.ID)
	}
	time.Sleep(30 * time.Millisecond)
	o.Status = "Shipped"
	return nil
}

// --- demo --------------------------------------------------------------------

func main() {
	dir, err := os.MkdirTemp("", "dwe-concurrent-")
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

	// Seed every order on disk first, so a crash before the workers start still
	// leaves a record of the work that was requested.
	orders := make([]*miniengine.Order, 0, numOrders)
	for i := 1; i <= numOrders; i++ {
		o := miniengine.NewOrder(fmt.Sprintf("order-%04d", i), float64(50+i*10))
		if err := store.Save(o); err != nil {
			fmt.Printf("cannot save %s: %v\n", o.ID, err)
			os.Exit(1)
		}
		orders = append(orders, o)
	}

	shipment := &flakyShipmentTask{failed: make(map[string]bool)}
	newRunner := func() *miniengine.Runner {
		r := miniengine.NewRunner(store, paymentTask{}, inventoryTask{}, shipment)
		r.Quiet = true // workers print their own summary lines instead
		return r
	}

	// --- pass 1: run everything in parallel ---
	fmt.Printf("\n--- Pass 1: %d orders across %d workers ---\n", numOrders, numWorkers)
	jobs := make(chan *miniengine.Order)
	errs := make(chan error, numOrders)
	var wg sync.WaitGroup

	start := time.Now()
	for w := 1; w <= numWorkers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			runner := newRunner()
			for order := range jobs {
				started := time.Now()
				err := runner.Run(context.Background(), order)
				if err != nil {
					errs <- err
					fmt.Printf("   worker %d  ❌ %s failed after %s: %v\n",
						workerID, order.ID, time.Since(started).Round(time.Millisecond), err)
					continue
				}
				fmt.Printf("   worker %d  ✅ %s completed in %s\n",
					workerID, order.ID, time.Since(started).Round(time.Millisecond))
			}
		}(w)
	}
	for _, o := range orders {
		jobs <- o
	}
	close(jobs)
	wg.Wait()
	close(errs)
	elapsed := time.Since(start)

	failed := make([]error, 0)
	for err := range errs {
		failed = append(failed, err)
	}
	fmt.Printf("   pass 1 took %s (%d orders × ~100ms of work each, run in parallel)\n",
		elapsed.Round(time.Millisecond), numOrders)

	// --- pass 2: resume whatever failed, from disk ---
	if len(failed) > 0 {
		fmt.Printf("\n--- Pass 2: resuming %d failed workflow(s) from saved state ---\n", len(failed))
		for _, order := range orders {
			saved, err := store.Load(order.ID)
			if err != nil {
				fmt.Printf("   cannot reload %s: %v\n", order.ID, err)
				continue
			}
			if saved.Status == "Completed" {
				continue
			}
			fmt.Printf("   ▶️  %s — reloading: payment=%s, inventory=%s, shipment=%s\n",
				saved.ID,
				saved.Steps["PaymentProcessing"].Status(),
				saved.Steps["InventoryUpdate"].Status(),
				saved.Steps["CreateShipment"].Status())
			runner := newRunner()
			if err := runner.Run(context.Background(), saved); err != nil {
				fmt.Printf("   ❌ %s still failing: %v\n", saved.ID, err)
				continue
			}
			fmt.Printf("   ✅ %s completed on resume\n", saved.ID)
		}
	}

	// --- verification: read every order back from disk ---
	fmt.Println("\n--- Final state on disk ---")
	ids := make([]string, 0, len(orders))
	for _, o := range orders {
		ids = append(ids, o.ID)
	}
	sort.Strings(ids)

	allDone := true
	for _, id := range ids {
		saved, err := store.Load(id)
		if err != nil {
			fmt.Printf("   %s: state missing (%v)\n", id, err)
			allDone = false
			continue
		}
		done := 0
		for _, name := range stepNames {
			if saved.Steps[name].Completed {
				done++
			}
		}
		fmt.Printf("   %-12s status=%-10s steps=%d/%d attempts=%d\n",
			saved.ID, saved.Status, done, len(stepNames), saved.Attempts)
		if saved.Status != "Completed" || done != len(stepNames) {
			allDone = false
		}
	}

	if !allDone {
		fmt.Println("\n❌ some workflows did not finish")
		os.Exit(1)
	}
	fmt.Println("\n✅ Parallel on the outside, durable on the inside.")
}
