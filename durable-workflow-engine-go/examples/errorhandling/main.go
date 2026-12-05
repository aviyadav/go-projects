// Standalone example #2 from the article: explicit error handling.
// Run: go run ./examples/errorhandling
//
// NOTE (correction vs. article): the article compared errors with
// errors.Is(err, errors.New("network timeout...")). errors.New creates a
// brand-new error each call, so Is() never matches. The idiomatic fix is a
// package-level sentinel error (ErrNetworkTimeout) that you wrap/compare.
package main

import (
	"errors"
	"fmt"
	"time"
)

// ErrNetworkTimeout is a sentinel: one shared value, so errors.Is can match it.
var ErrNetworkTimeout = errors.New("network timeout during payment")

type PaymentFailedError struct {
	OrderID string
	Reason  string
}

func (e *PaymentFailedError) Error() string {
	return fmt.Sprintf("payment failed for order %s: %s", e.OrderID, e.Reason)
}

func processPayment(orderID string, amount float64) error {
	if orderID == "order-456" {
		return &PaymentFailedError{OrderID: orderID, Reason: "insufficient funds"}
	}
	if orderID == "order-789" {
		return fmt.Errorf("processPayment: %w", ErrNetworkTimeout) // wrap with context
	}
	fmt.Printf("💳 Successfully processed payment for %s (%.2f)\n", orderID, amount)
	return nil
}

func main() {
	orders := map[string]float64{
		"order-123": 99.99,
		"order-456": 25.00, // custom business error -> do not retry
		"order-789": 50.00, // transient network error -> retry later
	}
	for id, amount := range orders {
		fmt.Printf("Attempting to process order %s...\n", id)
		err := processPayment(id, amount)
		if err != nil {
			var paymentErr *PaymentFailedError
			if errors.As(err, &paymentErr) {
				fmt.Printf("❌ Business error for %s: %s. Not retrying this one.\n", paymentErr.OrderID, paymentErr.Reason)
			} else if errors.Is(err, ErrNetworkTimeout) {
				fmt.Printf("⚠️ Transient error for %s: %s. Retrying soon...\n", id, err.Error())
			} else {
				fmt.Printf("🔥 Unexpected error for %s: %v. Time to investigate!\n", id, err)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}
