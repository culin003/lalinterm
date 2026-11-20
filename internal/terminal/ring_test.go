package terminal

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRing_Validation(t *testing.T) {
	t.Parallel()

	if _, err := NewRing(0, 100); !errors.Is(err, ErrInvalidRing) {
		t.Fatalf("NewRing(0 lines) error = %v", err)
	}
	if _, err := NewRing(100, 0); !errors.Is(err, ErrInvalidRing) {
		t.Fatalf("NewRing(0 bytes) error = %v", err)
	}
	if _, err := NewRing(2_000_000, 100); !errors.Is(err, ErrInvalidRing) {
		t.Fatalf("NewRing(large lines) error = %v", err)
	}
	if _, err := NewRing(100, 512<<20); !errors.Is(err, ErrInvalidRing) {
		t.Fatalf("NewRing(large bytes) error = %v", err)
	}
}

func TestRing_LineLimit(t *testing.T) {
	t.Parallel()

	ring, err := NewRing(3, 1<<20)
	if err != nil {
		t.Fatalf("NewRing() error = %v", err)
	}
	for i := 0; i < 5; i++ {
		ring.Push(fmt.Sprintf("line-%d", i))
	}

	want := []string{"line-2", "line-3", "line-4"}
	got := ring.Lines()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Lines() = %v, want %v", got, want)
	}
	if ring.Len() != 3 {
		t.Fatalf("Len() = %d", ring.Len())
	}
	if last := ring.Last(2); strings.Join(last, ",") != "line-3,line-4" {
		t.Fatalf("Last(2) = %v", last)
	}
	if last := ring.Last(0); last != nil {
		t.Fatalf("Last(0) = %v", last)
	}

	snapshot := ring.Lines()
	snapshot[0] = "mutated"
	if ring.Lines()[0] != "line-2" {
		t.Fatal("Lines() exposed the internal slice")
	}
}

func TestRing_ByteLimit(t *testing.T) {
	t.Parallel()

	ring, err := NewRing(100, 10)
	if err != nil {
		t.Fatalf("NewRing() error = %v", err)
	}
	ring.Push("abcd")
	ring.Push("efgh")
	ring.Push("ijkl")

	if got := strings.Join(ring.Lines(), ","); got != "efgh,ijkl" {
		t.Fatalf("Lines() = %q", got)
	}
	if ring.Bytes() != 8 {
		t.Fatalf("Bytes() = %d, want 8", ring.Bytes())
	}
}

func TestRing_LongLine(t *testing.T) {
	t.Parallel()

	ring, err := NewRing(10, 100)
	if err != nil {
		t.Fatalf("NewRing() error = %v", err)
	}
	ring.Push(strings.Repeat("x", 1000))

	line := ring.Lines()[0]
	if !strings.HasSuffix(line, "...") || len(line) > 100 {
		t.Fatalf("long line = %d bytes", len(line))
	}
	if ring.Bytes() > 100 {
		t.Fatalf("Bytes() = %d", ring.Bytes())
	}
}

func TestRing_Empty(t *testing.T) {
	t.Parallel()

	ring, err := NewRing(2, 100)
	if err != nil {
		t.Fatalf("NewRing() error = %v", err)
	}
	if ring.Len() != 0 || ring.Bytes() != 0 || ring.Lines() != nil || ring.Last(5) != nil {
		t.Fatal("empty ring returned data")
	}
}
