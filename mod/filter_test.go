package mod

import (
	"math"
	"testing"

	"github.com/samuel/gomod/internal/rendertest"
	"github.com/samuel/gomod/mixer"
)

// filterGain returns the gain of the filter in dB for a sine.
func filterGain(f *amigaFilter, rate int, freq float64) float64 {
	in := make([]float32, rate)
	out := make([]float32, rate)
	for i := range in {
		in[i] = float32(math.Sin(2 * math.Pi * freq * float64(i) / float64(rate)))
		left, right := f.Filter(in[i], -in[i])
		out[i] = (left - right) / 2
	}
	// Skip the start, where the filters settle.
	return 20 * math.Log10(rendertest.RMS(out[rate/2:])/rendertest.RMS(in[rate/2:]))
}

func TestAmigaFilterResponse(t *testing.T) {
	const (
		ledCutoff = 3090.5
		ledQ      = 0.660
		lowCutoff = 4421.0
	)
	onePole := func(ratio float64) float64 { return -10 * math.Log10(1+ratio*ratio) }
	led := func(f float64) float64 {
		w := f / ledCutoff
		return -10 * math.Log10((1-w*w)*(1-w*w)+w*w/(ledQ*ledQ))
	}
	for _, tt := range []struct {
		name  string
		model mixer.AmigaModel
		led   bool
		want  func(f float64) float64
	}{
		{"none", mixer.AmigaNone, false, func(float64) float64 { return 0 }},
		{"none with LED filter", mixer.AmigaNone, true, led},
		{"A500", mixer.AmigaA500, false, func(f float64) float64 { return onePole(f/lowCutoff) + onePole(5.128/f) }},
		{"A500 with LED filter", mixer.AmigaA500, true, func(f float64) float64 { return onePole(f/lowCutoff) + onePole(5.128/f) + led(f) }},
		{"A1200", mixer.AmigaA1200, false, func(f float64) float64 { return onePole(5.319 / f) }},
	} {
		for _, rate := range []int{44100, 48000, 96000} {
			f := newAmigaFilter(rate, tt.model)
			f.setLED(tt.led)
			for _, freq := range []float64{5, 100, 1000, 3090, 4421, 10000} {
				if got, want := filterGain(f, rate, freq), tt.want(freq); math.Abs(got-want) > 0.3 {
					t.Errorf("%s at %d Hz: gain at %v Hz is %.2f dB, want %.2f", tt.name, rate, freq, got, want)
				}
			}
		}
	}
}

func TestAmigaFilterStable(t *testing.T) {
	for _, rate := range []int{500, 1000, 6000, 6200, 8000, 8900, 11025, 22050, 192000} {
		for _, model := range []mixer.AmigaModel{mixer.AmigaNone, mixer.AmigaA500, mixer.AmigaA1200} {
			f := newAmigaFilter(rate, model)
			f.setLED(true)
			var peak float64
			for i := range 20000 {
				in := float32(1 - i/50%2*2) // a square wave
				left, right := f.Filter(in, -in)
				peak = max(peak, math.Abs(float64(left)), math.Abs(float64(right)))
			}
			if !(peak < 4) {
				t.Errorf("model %d at %d Hz: peak %v", model, rate, peak)
			}
		}
	}
}

func TestLEDFilterCommand(t *testing.T) {
	m := testMod(1, nil, [][]Note{{ext(0, 0)}, {ext(0, 1)}})
	p := newTestPlayer(t, m, nil)
	if p.amigaFilter.led {
		t.Error("the LED filter starts on")
	}
	tickN(t, p, 1)
	if !p.amigaFilter.led {
		t.Error("E00 doesn't turn the LED filter on")
	}
	tickN(t, p, DefaultSpeed)
	if p.amigaFilter.led {
		t.Error("E01 doesn't turn the LED filter off")
	}
}

func TestOversampledLoop(t *testing.T) {
	// A short loop sounds the same at both ratios.
	const period = 16
	for _, start := range []int{0, period} {
		inst := Instrument{Volume: 64, Length: start + 2*period, RepeatStart: start, RepeatLength: 2 * period}
		for i := range inst.Length {
			inst.Sample = append(inst.Sample, float32(math.Round(64*math.Cos(2*math.Pi*float64(i)/period)))/128)
		}
		m := testMod(1, nil, [][]Note{{{Instrument: 1, Period: 428}}})
		m.Type = "1CHN"
		m.Instruments = append(m.Instruments, &inst)
		var out [2][]float32
		for i, ratio := range []int{1, 2} {
			inst := inst
			inst.oversample(ratio)
			m.Instruments[0] = &inst
			m.Upsampling = ratio
			p := newTestPlayer(t, m, &mixer.PlayerOptions{Interpolation: mixer.Sinc})
			left, _ := rendertest.Render(t, p, 44100, 10)
			out[i] = left[4410:44100]
		}
		noise := rendertest.RMS(rendertest.Diff(out[0], out[1])) / rendertest.RMS(out[0])
		if db := 20 * math.Log10(noise); db > -55 {
			t.Errorf("loop at %d: the ratios differ by %.1f dB, want at most -55", start, db)
		}
	}
}
