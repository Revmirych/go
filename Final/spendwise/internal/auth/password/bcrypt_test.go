package password_test

import (
	"errors"
	"testing"

	"github.com/spendwise/spendwise/internal/auth/password"
)

func TestBcryptHashAndCompare(t *testing.T) {
	t.Parallel()

	hasher := password.NewBcrypt(4) // minimum cost keeps the test fast

	hash, err := hasher.Hash("secret123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if hash == "secret123" || len(hash) < 20 {
		t.Fatalf("hash = %q, want a bcrypt hash", hash)
	}

	if err := hasher.Compare(hash, "secret123"); err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if err := hasher.Compare(hash, "another-password"); !errors.Is(err, password.ErrMismatch) {
		t.Fatalf("Compare(wrong) = %v, want ErrMismatch", err)
	}
	if err := hasher.Compare("not-a-hash", "secret123"); err == nil {
		t.Fatal("Compare must reject an invalid hash")
	}
}

func TestBcryptProducesDifferentSalts(t *testing.T) {
	t.Parallel()

	hasher := password.NewBcrypt(4)
	first, err := hasher.Hash("secret123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	second, err := hasher.Hash("secret123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if first == second {
		t.Fatal("two hashes of the same password must differ (random salt)")
	}
}

func TestBcryptCostFallback(t *testing.T) {
	t.Parallel()

	// An out-of-range cost must not panic and must still produce a valid hash.
	hasher := password.NewBcrypt(0)
	hash, err := hasher.Hash("secret123")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if err := hasher.Compare(hash, "secret123"); err != nil {
		t.Fatalf("Compare: %v", err)
	}
}
