package store

import (
	"context"
	"testing"
)

// What one ledger keeps to bring back stays its own when SQLite gives the
// deleted entry's id to an entry in another ledger, which is deleted too.
func TestUndoKeptPerLedger(t *testing.T) {
	ctx := context.Background()
	st, a := newStore(t)
	b, err := st.CreateUser(ctx, "b@example.com", "", "password1", false)
	if err != nil {
		t.Fatal(err)
	}
	la, lb := personal(t, st, a), personal(t, st, b)

	mine, err := st.CreateEntries(ctx, lb, []EntryInput{entry("Rent", "Home", 900, "2026-12-01", "Card")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteEntries(ctx, lb, []int64{mine[0].ID}); err != nil {
		t.Fatal(err)
	}
	theirs, err := st.CreateEntries(ctx, la, []EntryInput{entry("Coffee", "Food", 3, "2026-12-02", "Card")})
	if err != nil {
		t.Fatal(err)
	}
	if theirs[0].ID != mine[0].ID {
		t.Skipf("ids weren't reused (%d, %d): nothing to test", mine[0].ID, theirs[0].ID)
	}
	if _, err := st.DeleteEntries(ctx, la, []int64{theirs[0].ID}); err != nil {
		t.Fatal(err)
	}
	back, err := st.RestoreEntries(ctx, lb, []int64{mine[0].ID})
	if err != nil || len(back) != 1 || back[0].Name != "Rent" {
		t.Fatalf("restore in b: %+v %v", back, err)
	}
	// And a's own is still there to bring back, once its id is free again.
	if _, err := st.DeleteEntries(ctx, lb, []int64{mine[0].ID}); err != nil {
		t.Fatal(err)
	}
	back, err = st.RestoreEntries(ctx, la, []int64{theirs[0].ID})
	if err != nil || len(back) != 1 || back[0].Name != "Coffee" {
		t.Fatalf("restore in a: %+v %v", back, err)
	}
}
