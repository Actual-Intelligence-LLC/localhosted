package notice

import "testing"

func TestWarnfRecordsAndCopies(t *testing.T) {
	Reset()
	Warnf("one %d", 1)
	Warnf("two")

	got := Warnings()
	if len(got) != 2 || got[0] != "one 1" || got[1] != "two" {
		t.Fatalf("Warnings() = %q", got)
	}
	got[0] = "mutated"
	if Warnings()[0] != "one 1" {
		t.Fatal("Warnings() returned the internal slice")
	}

	Reset()
	if len(Warnings()) != 0 {
		t.Fatal("Reset did not clear warnings")
	}
}
