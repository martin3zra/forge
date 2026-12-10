package foundation

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHashCost(t *testing.T) {
	if got := HashCost(); got != DefaultHashCost || DefaultHashCost != 14 {
		t.Fatalf("default cost = %d, want 14", got)
	}
	t.Cleanup(func() { hashCost.Store(0) })

	SetHashCost(bcrypt.MinCost)
	h := NewHashable().Make("secret")
	if cost, err := bcrypt.Cost([]byte(h)); err != nil || cost != bcrypt.MinCost {
		t.Fatalf("cost of hash = %d, %v; want %d", cost, err, bcrypt.MinCost)
	}
	if !NewHashable().Check("secret", h) || NewHashable().Check("other", h) {
		t.Fatal("Check disagrees with Make")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("SetHashCost(99) did not panic")
		}
	}()
	SetHashCost(99)
}
