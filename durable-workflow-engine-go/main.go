// main.go: Step 3 (continued) — three demo scenarios from the article.
// NOTE (corrections vs. article):
//   - "os" import was missing in the article snippet.
//   - Scenario 3 used ID "order-003", which never triggers the simulated
//     inventory failure (only "FAIL-INV" does) and then tried to load
//     "order-003" while the file was saved as "FAIL-INV.json". We start it
//     as "FAIL-INV" so the failure actually happens, then rename on retry.
package main

import (
	"context"
	"fmt"
	"log"
	"time"
)

func main() {
	// 1. Load database config (config.json; DATABASE_URL overrides for Postgres).
	cfg, err := LoadConfig("config.json")
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	// 2. Open the database and install it as the active store.
	dbStore, err := OpenStore(cfg)
	if err != nil {
		log.Fatalf("database error: %v", err)
	}
	defer dbStore.Close()
	SetStore(dbStore)

	// 3. Clean demo run: wipe any previous state.
	if err := dbStore.ClearAll(); err != nil {
		log.Fatalf("clearing state: %v", err)
	}

	paymentTask := &PaymentTask{}
	inventoryTask := &InventoryUpdateTask{}
	runner := NewWorkflowRunner(paymentTask, inventoryTask)

	// --- Scenario 1: everything succeeds ---
	order1 := &Order{ID: "order-001", Amount: 100.00, Status: "Pending", CreatedAt: time.Now(), Steps: make(map[string]StepState)}
	_ = SaveWorkflowState(order1)
	fmt.Println("--- Running Order-001 (Success) ---")
	if err := runner.Run(context.Background(), order1); err != nil {
		fmt.Printf("Well, workflow for order-001 ultimately failed: %v\n", err)
	}
	fmt.Printf("Final state for Order-001: %+v\n", *order1)

	// --- Scenario 2: payment fails, then we "restart" and retry ---
	order2 := &Order{ID: "FAIL-PAY", Amount: 50.00, Status: "Pending", CreatedAt: time.Now(), Steps: make(map[string]StepState)}
	_ = SaveWorkflowState(order2)
	fmt.Println("\n--- Running Order-002 (Simulated Payment Failure) ---")
	if err := runner.Run(context.Background(), order2); err != nil {
		fmt.Printf("Workflow for order-002 failed as expected at payment: %v\n", err)
	}
	fmt.Println("\n--- Restarting Workflow for Order-002 (after the hiccup) ---")
	loadedOrder2, loadErr := LoadWorkflowState("FAIL-PAY")
	if loadErr != nil {
		fmt.Printf("Couldn't load state for FAIL-PAY: %v\n", loadErr)
		return
	}
	if err := runner.Run(context.Background(), loadedOrder2); err != nil {
		fmt.Printf("Hmm, workflow for order-002 failed again: %v\n", err)
	}
	fmt.Printf("Final state for Order-002 (after retry attempt): %+v\n", *loadedOrder2)

	// --- Scenario 3: partial completion — payment done, inventory fails ---
	order3 := &Order{ID: "FAIL-INV", Amount: 75.00, Status: "Pending", CreatedAt: time.Now(), Steps: make(map[string]StepState)}
	_ = SaveWorkflowState(order3)
	fmt.Println("\n--- Running Order-003 (Simulated Inventory Failure) ---")
	// Simulate a crash right after payment: mark payment as already done.
	order3.Steps[paymentTask.Name()] = StepState{Completed: true, StartedAt: time.Now().Add(-1 * time.Minute), FinishedAt: time.Now().Add(-30 * time.Second)}
	_ = SaveWorkflowState(order3)
	if err := runner.Run(context.Background(), order3); err != nil {
		fmt.Printf("Workflow for order-003 failed, just as expected, at inventory update: %v\n", err)
	}
	fmt.Println("\n--- Restarting Workflow for Order-003 (after that inventory issue) ---")
	loadedOrder3, loadErr := LoadWorkflowState("FAIL-INV")
	if loadErr != nil {
		fmt.Printf("Couldn't load state for FAIL-INV: %v\n", loadErr)
		return
	}
	loadedOrder3.ID = "order-003-resolved" // inventory "fixed" — ID no longer triggers failure
	if err := runner.Run(context.Background(), loadedOrder3); err != nil {
		fmt.Printf("Workflow for order-003 failed AGAIN after inventory: %v\n", err)
	}
	fmt.Printf("Final state for Order-003 (after retry attempt): %+v\n", *loadedOrder3)
}
