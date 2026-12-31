package mixer

import (
	"math"
	"slices"
	"testing"
)

func TestStereoSample(t *testing.T) {
	left, right := slices.Repeat([]float32{0.5}, 50), slices.Repeat([]float32{-0.25}, 50)
	stereo, mono := Sample{Left: left, Right: right}, Sample{Left: left}
	for _, tt := range []struct {
		name                string
		sample, loop        Sample
		leftGain, rightGain float32
		width               float32
		want                [4]float32 // both sides in the sample, then in the loop
	}{
		{"mono", mono, mono, 0.5, 1, 1, [4]float32{0.25, 0.5, 0.25, 0.5}},
		{"surround", mono, mono, 0.5, -0.5, 1, [4]float32{0.25, -0.25, 0.25, -0.25}},
		{"stereo", stereo, stereo, 1, 1, 1, [4]float32{0.5, -0.25, 0.5, -0.25}},
		{"stereo on the left", stereo, stereo, 1, 0, 1, [4]float32{0.5, 0, 0.5, 0}},
		{"width 0", stereo, stereo, 1, 1, 0, [4]float32{0.125, 0.125, 0.125, 0.125}},
		{"width 0.5", stereo, stereo, 1, 1, 0.5, [4]float32{0.3125, -0.0625, 0.3125, -0.0625}},
		{"mono loop", stereo, mono, 1, 1, 1, [4]float32{0.5, -0.25, 0.5, 0.5}},
		{"stereo loop", mono, stereo, 1, 1, 1, [4]float32{0.5, 0.5, 0.5, -0.25}},
	} {
		for _, mode := range allInterpolations {
			v := &Voice{}
			v.Trigger(tt.sample, 0, 50)
			v.SetLoop(tt.loop, 0, 50)
			v.SetDelta(1)
			v.SetVolume(1)
			v.SetGains(tt.leftGain, tt.rightGain)
			l, r := make([]float32, 100), make([]float32, 100)
			v.mix(l, r, mode, tt.width, &block{})
			got := [4]float32{l[25], r[25], l[75], r[75]}
			for i := range got {
				if math.Abs(float64(got[i]-tt.want[i])) > 1e-5 {
					t.Errorf("%s, mode %d: got %v, want %v", tt.name, mode, got, tt.want)
					break
				}
			}
		}
	}
}

func TestLinearPan(t *testing.T) {
	for _, tt := range []struct{ pan, left, right float32 }{
		{-1, 1, 0}, {0, 0.5, 0.5}, {1, 0, 1}, {0.5, 0.25, 0.75}, {-3, 1, 0}, {3, 0, 1},
	} {
		if l, r := LinearPan(tt.pan); l != tt.left || r != tt.right {
			t.Errorf("LinearPan(%v) = %v, %v; want %v, %v", tt.pan, l, r, tt.left, tt.right)
		}
	}
}
