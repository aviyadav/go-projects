// Package main — workflow.go: Step 1 from the article.
// Defines the workflow's data (Order/StepState) and the WorkflowTask
// interface that every step (Payment, Inventory, ...) must implement.
package main

import (
	"context"
	"fmt"
	"time"
)

// Order holds everything the workflow needs to know about one order.
type Order struct {
	ID        string               `json:"id"`
	Amount    float64              `json:"amount"`
	Status    string               `json:"status"` // Pending, Paid, Completed, ...
	CreatedAt time.Time            `json:"created_at"`
	Attempts  int                  `json:"attempts"`
	LastError string               `json:"last_error"`
	Steps     map[string]StepState `json:"steps"`
}

// StepState tracks one step: done? when? what error?
type StepState struct {
	Completed  bool      `json:"completed"`
	Error      string    `json:"error"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}

// WorkflowTask is implemented by every step in the workflow.
type WorkflowTask interface {
	Execute(ctx context.Context, order *Order) error
	Name() string
}

// PaymentTask simulates charging the customer.
type PaymentTask struct{}

func (p *PaymentTask) Name() string { return "PaymentProcessing" }

func (p *PaymentTask) Execute(ctx context.Context, order *Order) error {
	fmt.Printf("Executing Payment for Order %s...\n", order.ID)
	if order.ID == "FAIL-PAY" {
		return fmt.Errorf("simulated payment failure for order %s", order.ID)
	}
	time.Sleep(50 * time.Millisecond) // simulate network delay
	order.Status = "Paid"
	return nil
}

// InventoryUpdateTask simulates updating stock numbers.
type InventoryUpdateTask struct{}

func (i *InventoryUpdateTask) Name() string { return "InventoryUpdate" }

func (i *InventoryUpdateTask) Execute(ctx context.Context, order *Order) error {
	fmt.Printf("Executing Inventory Update for Order %s...\n", order.ID)
	if order.ID == "FAIL-INV" {
		return fmt.Errorf("simulated inventory update failure for order %s", order.ID)
	}
	time.Sleep(30 * time.Millisecond)
	return nil
}
