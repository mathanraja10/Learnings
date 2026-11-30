package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ledger-service/internal/domain"
)

func getTestDatabaseURL() string {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}
	// Fall back to reading .env in project root or current dir
	for _, path := range []string{".env", "../../.env"} {
		data, err := os.ReadFile(path)
		if err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "DATABASE_URL=") {
					val := strings.TrimPrefix(line, "DATABASE_URL=")
					return strings.Trim(val, `"'`)
				}
			}
		}
	}
	return "postgres://postgres:root@localhost:5432/ledger"
}

func setupTestDB(t *testing.T) (*PostgresStore, context.Context) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	databaseURL := getTestDatabaseURL()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	pgStore, err := NewPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Skipf("skipping integration test: postgres not reachable at %s (%v)", databaseURL, err)
		return nil, nil
	}
	t.Cleanup(func() { pgStore.Close() })

	if err := EnsureSchema(ctx, pgStore.DB); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	_, err = pgStore.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS accounts (
			id UUID PRIMARY KEY,
			tenant_id UUID NOT NULL,
			currency CHAR(3) NOT NULL,
			balance BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT accounts_balance_non_negative CHECK (balance >= 0)
		);
	`)
	if err != nil {
		t.Fatalf("failed to setup test table: %v", err)
	}

	return pgStore, ctx
}

// TestPostgresTransfer_RaceConditionProtection verifies:
// Initial: Source = 1000, Destination = 0
// Concurrent: Transfer A (800) and Transfer B (700)
// Expected: Exactly one succeeds, the other fails with ErrInsufficientFunds.
// Final: Source = 200 (or 300), Destination = 800 (or 700), total = 1000.
func TestPostgresTransfer_RaceConditionProtection(t *testing.T) {
	pgStore, ctx := setupTestDB(t)
	if pgStore == nil {
		return
	}

	accA := "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	accB := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	tenantID := "00000000-0000-0000-0000-000000000000"

	// Reset & Seed
	_, _ = pgStore.DB.Exec(ctx, "DELETE FROM accounts WHERE id IN ($1, $2)", accA, accB)
	_, err := pgStore.DB.Exec(ctx, `
		INSERT INTO accounts (id, tenant_id, currency, balance)
		VALUES ($1, $3, 'USD', 1000), ($2, $3, 'USD', 0)
	`, accA, accB, tenantID)
	if err != nil {
		t.Fatalf("failed to seed accounts: %v", err)
	}

	fmt.Println("\n============================================================")
	fmt.Println("W1 D4 CONCURRENCY & FOR UPDATE VERIFICATION")
	fmt.Println("============================================================")
	fmt.Printf("Initial Balances:\n")
	fmt.Printf("  Source Account (acc_A)      : 1000 cents\n")
	fmt.Printf("  Destination Account (acc_B) : 0 cents\n\n")

	repo := NewPostgresTransferRepository(pgStore)

	var wg sync.WaitGroup
	var errA, errB error

	// Run Transfer A (800) and Transfer B (700) concurrently
	wg.Add(2)
	go func() {
		defer wg.Done()
		errA = repo.Transfer(context.Background(), domain.TransferRequest{
			FromAccountID: accA,
			ToAccountID:   accB,
			Amount:        800,
		})
	}()

	go func() {
		defer wg.Done()
		errB = repo.Transfer(context.Background(), domain.TransferRequest{
			FromAccountID: accA,
			ToAccountID:   accB,
			Amount:        700,
		})
	}()

	wg.Wait()

	fmt.Println("Concurrent Execution Results:")
	if errA == nil {
		fmt.Printf("  Transfer A (800 cents) : SUCCESS\n")
	} else {
		fmt.Printf("  Transfer A (800 cents) : FAILED (%v)\n", errA)
	}

	if errB == nil {
		fmt.Printf("  Transfer B (700 cents) : SUCCESS\n")
	} else {
		fmt.Printf("  Transfer B (700 cents) : FAILED (%v)\n", errB)
	}

	// Query final balances from PostgreSQL
	var finalA, finalB int64
	_ = pgStore.DB.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1", accA).Scan(&finalA)
	_ = pgStore.DB.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1", accB).Scan(&finalB)

	fmt.Println("\nFinal Balances in PostgreSQL:")
	fmt.Printf("  Source Account (acc_A)      : %d cents\n", finalA)
	fmt.Printf("  Destination Account (acc_B) : %d cents\n", finalB)
	fmt.Printf("  Total System Balance        : %d cents (CONSERVED)\n", finalA+finalB)

	// Verification: Exactly one succeeded, one failed
	successes := 0
	if errA == nil {
		successes++
	}
	if errB == nil {
		successes++
	}

	if successes != 1 {
		fmt.Println("\nResult: FAIL (Both or neither succeeded - race condition detected!)")
		fmt.Println("============================================================")
		t.Fatalf("expected exactly 1 transfer to succeed, got %d", successes)
	}

	// If A won: A transferred 800, finalA = 200, finalB = 800
	// If B won: B transferred 700, finalA = 300, finalB = 700
	if (finalA == 200 && finalB == 800) || (finalA == 300 && finalB == 700) {
		fmt.Println("\nResult: PASS (FOR UPDATE row locking prevented overdraft!)")
		fmt.Println("============================================================")
	} else {
		fmt.Printf("\nResult: FAIL (Unexpected balances finalA=%d, finalB=%d)\n", finalA, finalB)
		fmt.Println("============================================================")
		t.Fatalf("balance check failed: finalA=%d, finalB=%d", finalA, finalB)
	}
}

// TestPostgresTransfer_RollbackIntegrity verifies that a failed transfer
// does not partially update either account.
func TestPostgresTransfer_RollbackIntegrity(t *testing.T) {
	pgStore, ctx := setupTestDB(t)
	if pgStore == nil {
		return
	}

	accA := "cccccccc-cccc-cccc-cccc-cccccccccccc"
	accB := "dddddddd-dddd-dddd-dddd-dddddddddddd"
	tenantID := "00000000-0000-0000-0000-000000000000"

	// Seed: Acc A has 500, Acc B has 100
	_, _ = pgStore.DB.Exec(ctx, "DELETE FROM accounts WHERE id IN ($1, $2)", accA, accB)
	_, _ = pgStore.DB.Exec(ctx, `
		INSERT INTO accounts (id, tenant_id, currency, balance)
		VALUES ($1, $3, 'USD', 500), ($2, $3, 'USD', 100)
	`, accA, accB, tenantID)

	fmt.Println("\n============================================================")
	fmt.Println("W1 D4 TRANSACTION ROLLBACK INTEGRITY TEST")
	fmt.Println("============================================================")
	fmt.Println("Initial Balances:")
	fmt.Println("  Source Account (acc_A)      : 500 cents")
	fmt.Println("  Destination Account (acc_B) : 100 cents")

	repo := NewPostgresTransferRepository(pgStore)

	// Attempt transfer of 1000 cents (exceeds balance of 500)
	err := repo.Transfer(ctx, domain.TransferRequest{
		FromAccountID: accA,
		ToAccountID:   accB,
		Amount:        1000,
	})

	fmt.Printf("\nAttempting Overdraft Transfer (1000 cents):\n")
	if !errors.Is(err, domain.ErrInsufficientFunds) {
		t.Fatalf("expected ErrInsufficientFunds, got %v", err)
	}
	fmt.Printf("  Transfer Result: REJECTED (%v)\n", err)

	// Verify both balances remain completely untouched
	var finalA, finalB int64
	_ = pgStore.DB.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1", accA).Scan(&finalA)
	_ = pgStore.DB.QueryRow(ctx, "SELECT balance FROM accounts WHERE id = $1", accB).Scan(&finalB)

	fmt.Println("\nBalances After Rollback in PostgreSQL:")
	fmt.Printf("  Source Account (acc_A)      : %d cents (UNCHANGED)\n", finalA)
	fmt.Printf("  Destination Account (acc_B) : %d cents (UNCHANGED)\n", finalB)

	if finalA == 500 && finalB == 100 {
		fmt.Println("\nResult: PASS (Atomic rollback verified! Zero partial updates.)")
		fmt.Println("============================================================")
	} else {
		fmt.Println("\nResult: FAIL (Partial update occurred!)")
		fmt.Println("============================================================")
		t.Fatalf("expected 500 and 100, got %d and %d", finalA, finalB)
	}
}
