package memory_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/AndreeJait/go-corekit/idempotency"
	"github.com/AndreeJait/go-corekit/idempotency/idempotencytest"
	"github.com/AndreeJait/go-corekit/idempotency/memory"
)

func TestSuite(t *testing.T) {
	idempotencytest.Run(t, func(*testing.T) idempotency.Store { return memory.New() })
}

func Example() {
	store := memory.New()
	charge := func(context.Context) ([]byte, error) {
		fmt.Println("charging card")
		return []byte(`{"payment_id":"p-1"}`), nil
	}

	// The client sends the same request twice (for example after a timeout).
	for range 2 {
		res, err := idempotency.Do(context.Background(), store, "payment:req-123", 24*time.Hour, charge)
		fmt.Println(string(res), err)
	}
	// Output:
	// charging card
	// {"payment_id":"p-1"} <nil>
	// {"payment_id":"p-1"} <nil>
}
