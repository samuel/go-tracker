package mixer

import "testing"

func TestLoopDetector(t *testing.T) {
	d := NewLoopDetector([]int{64, 0, 100})
	for _, tt := range []struct {
		order, row int
		want       bool
	}{
		{0, 5, false},
		{0, 5, true},
		{2, 99, false},
		{2, 99, true},
		{2, 100, false}, // past the pattern
		{2, 100, false},
		{1, 0, false}, // no rows
		{1, 0, false},
		{3, 0, false}, // past the order list
		{-1, 0, false},
	} {
		if got := d.Visit(tt.order, tt.row); got != tt.want {
			t.Errorf("Visit(%d, %d) = %v, want %v", tt.order, tt.row, got, tt.want)
		}
	}
	if d.VisitState([]byte{1, 2}) || d.VisitState([]byte{1, 3}) {
		t.Error("new state reported as recorded")
	}
	if !d.VisitState([]byte{1, 2}) {
		t.Error("recorded state not reported")
	}
	d.Reset()
	if d.Visit(0, 5) {
		t.Error("row still visited after Reset")
	}
	if d.VisitState([]byte{1, 2}) {
		t.Error("state still recorded after Reset")
	}
}

func TestVoiceLoopChange(t *testing.T) {
	a, b := make([]float32, 100), make([]float32, 100)
	var v Voice
	v.Trigger(Sample{Left: a}, 0, 10)
	v.SetLoop(Sample{Left: a}, 20, 120) // clamped to the sample
	if s, start, end := v.Loop(); &s.Left[0] != &a[0] || start != 20 || end != 100 {
		t.Fatalf("loop = %d..%d, want 20..100", start, end)
	}
	v.SetLoop(Sample{Left: a}, 50, 50)
	if s, _, _ := v.Loop(); s.Left != nil {
		t.Fatal("empty loop kept")
	}

	// A playing loop that changes finishes its pass before the new loop starts.
	v.SetLoop(Sample{Left: a}, 0, 100)
	v.SetDelta(4)
	for v.Pos() < 99 && !v.Looping() {
		v.advance()
	}
	v.advance()
	if !v.Looping() {
		t.Fatal("loop not playing")
	}
	v.SetLoop(Sample{Left: b}, 0, 100)
	if v.Looping() {
		t.Error("still looping after the loop changed")
	}
	for range 30 {
		v.advance()
	}
	if &v.Sample().Left[0] != &b[0] {
		t.Error("new loop not playing after the old pass")
	}
}

func TestVoicePlayLoop(t *testing.T) {
	s := make([]float32, 10)
	var v Voice
	v.PlayLoop()
	if v.Playing() {
		t.Fatal("playing without a loop")
	}
	v.SetLoop(Sample{Left: s}, 2, 8)
	v.PlayLoop()
	if !v.Playing() || !v.Looping() || v.Pos() != 2 || v.End() != 8 {
		t.Errorf("playing %v looping %v pos %v end %v", v.Playing(), v.Looping(), v.Pos(), v.End())
	}
}
