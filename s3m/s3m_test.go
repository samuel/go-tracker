package s3m

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"slices"
	"testing"
)

func decodeBytes(t *testing.T, b []byte, oversample int) *Module {
	t.Helper()
	m, err := Decode(bytes.NewReader(b), oversample)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func emptyRows(channels int) [][]Note {
	rows := make([][]Note, RowsPerPattern)
	for i := range rows {
		rows[i] = make([]Note, channels)
	}
	return rows
}

func TestRoundTrip(t *testing.T) {
	f := newTestFile()
	f.flags = FlagAmigaLimits
	f.orders = []byte{1, 0, OrderSkip, 1, OrderEnd}
	f.instruments = []*testInstrument{
		{typ: InstrumentSample, name: "lead", filename: "LEAD.SMP", volume: 48, flags: sampleLoop,
			c2spd: 8363, length: 4, loopStart: 1, loopEnd: 4, data: []byte{0, 64, 0x80, 0xc0}},
		nil,
	}
	rows := emptyRows(4)
	rows[0][0] = Note{Note: NewNote(4, 0), Instrument: 1, HasVolume: true, Volume: 32, Command: 1, Info: 3}
	rows[0][3] = Note{Note: NoteCut}
	rows[5][1] = Note{HasVolume: true, Volume: 0}
	rows[63][2] = Note{Command: 19, Info: 0xb2}
	f.patterns = [][]byte{packPattern(rows), nil}

	m := decodeBytes(t, f.encode(), 1)
	if m.Name != "test" || m.Version != 0x1320 || m.Flags != FlagAmigaLimits || m.GlobalVolume != 64 ||
		m.InitialSpeed != 6 || m.InitialTempo != 125 || m.MasterVolume != 48 || !m.Stereo {
		t.Errorf("header = %+v", m)
	}
	if !slices.Equal(m.Orders, []int{1, 0, OrderSkip, 1, OrderEnd}) {
		t.Errorf("orders = %v", m.Orders)
	}
	if got, want := m.Channels(), 4; got != want {
		t.Errorf("Channels() = %d, want %d", got, want)
	}
	for i, pan := range []int{3, 12, 3, 12} {
		if got := m.ChannelSettings[i].Pan; got != pan {
			t.Errorf("channel %d pan = %d, want %d", i, got, pan)
		}
	}
	if len(m.Instruments) != 2 {
		t.Fatalf("%d instruments, want 2", len(m.Instruments))
	}
	inst := m.Instruments[0]
	if inst.Name != "lead" || inst.Filename != "LEAD.SMP" || inst.Volume != 48 || inst.C2Spd != 8363 ||
		inst.Length != 4 || !inst.Loop || inst.LoopStart != 1 || inst.LoopEnd != 4 {
		t.Errorf("instrument = %+v", inst)
	}
	if want := []float32{0, 0.5, -1, -0.5}; !slices.Equal(inst.Sample, want) {
		t.Errorf("sample = %v, want %v", inst.Sample, want)
	}
	if m.Instruments[1].Type != InstrumentEmpty || m.Instruments[1].Sample != nil {
		t.Errorf("absent instrument = %+v", m.Instruments[1])
	}
	if len(m.Patterns) != 2 {
		t.Fatalf("%d patterns, want 2", len(m.Patterns))
	}
	for r := range RowsPerPattern {
		if !slices.Equal(m.Patterns[0][r], rows[r]) {
			t.Errorf("row %d = %v, want %v", r, m.Patterns[0][r], rows[r])
		}
		if !slices.Equal(m.Patterns[1][r], make([]Note, 4)) {
			t.Errorf("absent pattern row %d = %v", r, m.Patterns[1][r])
		}
	}
	if got, want := m.EffectsUsed(), []string{"A", "SB"}; !slices.Equal(got, want) {
		t.Errorf("EffectsUsed() = %q, want %q", got, want)
	}
}

func TestSampleFormats(t *testing.T) {
	for _, tt := range []struct {
		name  string
		ffi   uint16
		flags byte
		data  []byte
		want  []float32
	}{
		{"signed 8-bit", 1, 0, []byte{0x80, 0, 0x40}, []float32{-1, 0, 0.5}},
		{"unsigned 8-bit", 2, 0, []byte{0, 0x80, 0xc0}, []float32{-1, 0, 0.5}},
		{"unknown ffi is unsigned", 0, 0, []byte{0, 0x80, 0xc0}, []float32{-1, 0, 0.5}},
		{"signed 16-bit", 1, sample16Bit, []byte{0, 0x80, 0, 0, 0, 0x40}, []float32{-1, 0, 0.5}},
		{"unsigned 16-bit", 2, sample16Bit, []byte{0, 0, 0, 0x80, 0, 0xc0}, []float32{-1, 0, 0.5}},
		// All left frames, then all right frames.
		{"stereo", 1, sampleStereo, []byte{0x40, 0, 0x80, 1, 2, 3}, []float32{0.5, 0, -1}},
		{"stereo 16-bit", 2, sampleStereo | sample16Bit, []byte{0, 0xc0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0, 0}, []float32{0.5, 0, -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile()
			f.ffi = tt.ffi
			f.instruments = []*testInstrument{{typ: InstrumentSample, flags: tt.flags, volume: 64,
				c2spd: 8363, length: 3, data: tt.data}}
			inst := decodeBytes(t, f.encode(), 1).Instruments[0]
			if !slices.Equal(inst.Sample, tt.want) {
				t.Errorf("sample = %v, want %v", inst.Sample, tt.want)
			}
			if inst.Stereo != (tt.flags&sampleStereo != 0) || inst.Bits16 != (tt.flags&sample16Bit != 0) {
				t.Errorf("stereo %v 16-bit %v", inst.Stereo, inst.Bits16)
			}
		})
	}
}

func TestStereoSample(t *testing.T) {
	for _, tt := range []struct {
		name   string
		length uint32
		data   []byte
		left   []float32
		right  []float32
	}{
		{"complete", 3, []byte{0x40, 0, 0x80, 0x20, 0xc0, 0}, []float32{0.5, 0, -1}, []float32{0.25, -0.5, 0}},
		{"right side cut off", 3, []byte{0x40, 0, 0x80, 0x20}, []float32{0.5, 0, -1}, []float32{0.25, 0, 0}},
		{"no right side", 3, []byte{0x40, 0, 0x80}, []float32{0.5, 0, -1}, nil},
		{"left side cut off", 4, []byte{0x40, 0, 0x80}, []float32{0.5, 0, -1}, nil},
	} {
		f := newTestFile()
		f.instruments = []*testInstrument{{typ: InstrumentSample, flags: sampleStereo | sampleLoop, volume: 64,
			c2spd: 8363, length: tt.length, loopEnd: tt.length}}
		// The sample data is at the end of the file, without padding.
		b := f.encode()
		for len(b)%16 != 0 {
			b = append(b, 0)
		}
		inst := 16 * int(binary.LittleEndian.Uint16(b[headerSize+len(f.orders):]))
		b[inst+0x0d] = byte(len(b) / 16 >> 16)
		binary.LittleEndian.PutUint16(b[inst+0x0e:], uint16(len(b)/16))
		b = append(b, tt.data...)
		m := decodeBytes(t, b, 1)
		if got := m.Instruments[0]; !slices.Equal(got.Sample, tt.left) || !slices.Equal(got.RightSample, tt.right) {
			t.Errorf("%s: got %v and %v, want %v and %v", tt.name, got.Sample, got.RightSample, tt.left, tt.right)
		}
		got := decodeBytes(t, b, 2).Instruments[0]
		wantRight := 0
		if tt.right != nil {
			wantRight = got.Length
		}
		if len(got.RightSample) != wantRight || len(got.RightLoopSample) != wantRight || len(got.LoopSample) != got.Length {
			t.Errorf("%s: oversampled lengths %d, %d, %d", tt.name, len(got.RightSample), len(got.RightLoopSample), len(got.LoopSample))
		}
	}
}

func TestOversample(t *testing.T) {
	f := newTestFile()
	data := make([]byte, 100)
	for i := range data {
		data[i] = byte(int8(100 * math.Sin(float64(i)/5)))
	}
	f.instruments = []*testInstrument{{typ: InstrumentSample, flags: sampleLoop, volume: 64, c2spd: 8363,
		length: 100, loopStart: 10, loopEnd: 90, data: data}}
	inst := decodeBytes(t, f.encode(), 2).Instruments[0]
	if inst.Length != 200 || inst.LoopStart != 20 || inst.LoopEnd != 180 || len(inst.Sample) != 200 {
		t.Errorf("length %d loop %d-%d samples %d", inst.Length, inst.LoopStart, inst.LoopEnd, len(inst.Sample))
	}
	for i, v := range data {
		if got, want := inst.Sample[2*i], float32(int8(v))/128; math.Abs(float64(got-want)) > 1e-4 {
			t.Fatalf("frame %d = %v, want %v", i, got, want)
		}
	}
}

func TestOversampleLoop(t *testing.T) {
	const period = 16
	f := newTestFile()
	data := make([]byte, 4*period)
	want := make([]float64, 2*len(data))
	for i := range want {
		want[i] = 0.5 * math.Cos(math.Pi*float64(i)/period)
	}
	for i := range data {
		data[i] = byte(int8(math.Round(128 * want[2*i])))
	}
	f.instruments = []*testInstrument{{typ: InstrumentSample, flags: sampleLoop, volume: 64, c2spd: 8363,
		length: uint32(len(data)), loopStart: period, loopEnd: 3 * period, data: data}}
	inst := decodeBytes(t, f.encode(), 2).Instruments[0]
	if len(inst.LoopSample) != inst.LoopEnd {
		t.Fatalf("loop data has %d points, want %d", len(inst.LoopSample), inst.LoopEnd)
	}
	for i := inst.LoopStart; i < inst.LoopEnd; i++ {
		if got := float64(inst.LoopSample[i]); math.Abs(got-want[i]) > 0.01 {
			t.Errorf("loop point %d = %v, want %v", i, got, want[i])
		}
	}
}

func TestAdLib(t *testing.T) {
	f := newTestFile()
	f.settings[4] = 16 // AdLib melody channel 1
	regs := [12]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	f.instruments = []*testInstrument{{typ: InstrumentAdLibMelody, name: "organ", volume: 63, c2spd: 8363, adlib: regs}}
	m := decodeBytes(t, f.encode(), 1)
	inst := m.Instruments[0]
	if !inst.IsAdLib() || inst.Name != "organ" || inst.AdLib != regs || inst.Sample != nil || inst.Volume != 63 {
		t.Errorf("instrument = %+v", inst)
	}
	if m.Channels() != 5 || !m.ChannelSettings[4].AdLib() || m.ChannelSettings[0].AdLib() {
		t.Errorf("channels = %+v", m.ChannelSettings)
	}
}

func TestChannels(t *testing.T) {
	f := newTestFile()
	f.settings[1] = 255      // disabled
	f.settings[2] = 0x80 | 1 // disabled, keeping its setting
	f.settings[6] = 10
	f.panMark = panTableMarker
	f.pans[0] = 0x20 | 7
	f.pans[3] = 9 // no 0x20 bit: keeps the default
	rows := emptyRows(8)
	for ch := range 8 {
		rows[0][ch] = Note{Command: 1, Info: ch + 1}
	}
	f.patterns = [][]byte{packPattern(rows)}
	m := decodeBytes(t, f.encode(), 1)
	if m.Channels() != 7 {
		t.Fatalf("Channels() = %d, want 7", m.Channels())
	}
	for i, want := range []Channel{
		{Setting: 0, Pan: 7},
		{Setting: 255, Disabled: true, Pan: 8},
		{Setting: 0x81, Disabled: true, Pan: 3},
		{Setting: 9, Pan: 12},
		{Setting: 255, Disabled: true, Pan: 8},
		{Setting: 255, Disabled: true, Pan: 8},
		{Setting: 10, Pan: 12},
	} {
		if got := m.ChannelSettings[i]; got != want {
			t.Errorf("channel %d = %+v, want %+v", i, got, want)
		}
	}
	// Events on disabled channels and on channels past the last enabled one are dropped.
	for ch, n := range m.Patterns[0][0] {
		want := 0
		if !m.ChannelSettings[ch].Disabled {
			want = ch + 1
		}
		if n.Info != want {
			t.Errorf("channel %d info = %d, want %d", ch, n.Info, want)
		}
	}
}

func TestEventValues(t *testing.T) {
	f := newTestFile()
	f.instruments = []*testInstrument{{typ: InstrumentSample}, {typ: InstrumentSample}}
	p := []byte{
		0x20, 0x4c, 1, // channel 0: semitone 12 is dropped, the instrument is kept
		0x20 | 1, 0x30, 3, // instrument 3 is past the count
		0x40 | 2, 99, // volume clamped
		0x80 | 3, 27, 5, // command 27 dropped, parameter kept
		0,            // end of row 0
		0x20, 255, 2, // channel 0: no note, instrument 2
		0x80 | 1, 26, 0x40, // Z40 kept
		0,
	}
	f.patterns = [][]byte{p}
	m := decodeBytes(t, f.encode(), 1)
	row0, row1 := m.Patterns[0][0], m.Patterns[0][1]
	for _, tt := range []struct {
		got, want Note
	}{
		{row0[0], Note{Instrument: 1}},
		{row0[1], Note{Note: NewNote(3, 0)}},
		{row0[2], Note{HasVolume: true, Volume: 64}},
		{row0[3], Note{Info: 5}},
		{row1[0], Note{Instrument: 2}},
		{row1[1], Note{Command: 26, Info: 0x40}},
	} {
		if tt.got != tt.want {
			t.Errorf("note = %+v, want %+v", tt.got, tt.want)
		}
	}
}

func TestLoopPoints(t *testing.T) {
	for _, tt := range []struct {
		name               string
		flags              byte
		start, end         uint32
		loop               bool
		wantStart, wantEnd int
	}{
		{"valid", sampleLoop, 2, 8, true, 2, 8},
		{"flag off", 0, 2, 8, false, 0, 0},
		{"end past length", sampleLoop, 2, 11, true, 2, 10},
		{"huge end", sampleLoop, 2, 0xffffffff, true, 2, 10},
		{"start past length", sampleLoop, 10, 12, false, 0, 0},
		{"start not before end", sampleLoop, 8, 8, false, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile()
			f.instruments = []*testInstrument{{typ: InstrumentSample, flags: tt.flags, length: 10,
				loopStart: tt.start, loopEnd: tt.end, data: make([]byte, 10)}}
			inst := decodeBytes(t, f.encode(), 1).Instruments[0]
			if inst.Loop != tt.loop || inst.LoopStart != tt.wantStart || inst.LoopEnd != tt.wantEnd {
				t.Errorf("loop %v %d-%d, want %v %d-%d", inst.Loop, inst.LoopStart, inst.LoopEnd,
					tt.loop, tt.wantStart, tt.wantEnd)
			}
		})
	}
}

func TestTruncatedSample(t *testing.T) {
	f := newTestFile()
	f.instruments = []*testInstrument{
		{typ: InstrumentSample, flags: sampleLoop, length: 10, loopStart: 2, loopEnd: 10, data: make([]byte, 10)},
	}
	b := f.encode()
	m := decodeBytes(t, b[:len(b)-4], 1)
	if inst := m.Instruments[0]; inst.Length != 6 || len(inst.Sample) != 6 || !inst.Loop || inst.LoopEnd != 6 {
		t.Errorf("length %d samples %d loop %v end %d, want 6, 6, true, 6", inst.Length, len(inst.Sample),
			inst.Loop, inst.LoopEnd)
	}
	if inst := decodeBytes(t, b[:len(b)-8], 1).Instruments[0]; inst.Length != 2 || inst.Loop {
		t.Errorf("length %d loop %v, want 2, false", inst.Length, inst.Loop)
	}
	// A data pointer past the end of the file leaves the sample empty.
	binary.LittleEndian.PutUint16(b[len(b)-10-instrumentSize+0x0e:], 0xffff)
	if inst := decodeBytes(t, b, 1).Instruments[0]; inst.Length != 0 || inst.Sample != nil {
		t.Errorf("length %d samples %d, want empty", inst.Length, len(inst.Sample))
	}
}

func TestShortPattern(t *testing.T) {
	f := newTestFile()
	// Row 0 has a note, row 1 ends in the middle of an event, and data after 64 rows is
	// ignored.
	f.patterns = [][]byte{
		{0x80, 1, 2, 0, 0x80, 1},
		append(bytes.Repeat([]byte{0}, 64), 0x80, 1, 2, 0),
	}
	m := decodeBytes(t, f.encode(), 1)
	if got := m.Patterns[0][0][0]; got != (Note{Command: 1, Info: 2}) {
		t.Errorf("row 0 = %+v", got)
	}
	for p, rows := range m.Patterns {
		for r, row := range rows {
			for ch, n := range row {
				if (p != 0 || r != 0 || ch != 0) && n != (Note{}) {
					t.Errorf("pattern %d row %d channel %d = %+v, want empty", p, r, ch, n)
				}
			}
		}
	}
}

func TestMalformed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		modify func(*testFile)
		bytes  func([]byte) []byte
		want   error
	}{
		{name: "no SCRM", modify: func(f *testFile) { f.noTag = true }, want: ErrInvalidFormat},
		{name: "wrong type", bytes: func(b []byte) []byte { b[0x1d] = 17; return b }, want: ErrInvalidFormat},
		{name: "short header", bytes: func(b []byte) []byte { return b[:headerSize-1] }, want: ErrInvalidFormat},
		{name: "too many orders", bytes: func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[0x20:], 257)
			return b
		}},
		{name: "order list past the end", modify: func(f *testFile) { f.numOrders = 200 }},
		{name: "pan table past the end", modify: func(f *testFile) { f.panMark = panTableMarker },
			bytes: func(b []byte) []byte { return b[:headerSize+10] }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile()
			f.instruments = []*testInstrument{{typ: InstrumentSample}}
			f.patterns = [][]byte{{0x80, 1, 2, 0}}
			if tt.modify != nil {
				tt.modify(f)
			}
			b := f.encode()
			if tt.bytes != nil {
				b = tt.bytes(b)
			}
			_, err := Decode(bytes.NewReader(b), 1)
			if err == nil {
				t.Fatal("no error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDamagedInstrument(t *testing.T) {
	scri := "SCRI"
	le := binary.LittleEndian
	for _, tt := range []struct {
		name     string
		modify   func(*testFile)
		bytes    func([]byte)
		wantType int
		wantName string
		wantLen  int
	}{
		{name: "header past the end", bytes: func(b []byte) { le.PutUint16(b[headerSize+1:], 0x1000) }},
		{name: "unknown type", modify: func(f *testFile) { f.instruments[0].typ = 8 }, wantName: "bad"},
		// ST3 goes by the type and doesn't check the tags.
		{name: "sample without a tag", modify: func(f *testFile) { f.instruments[0].tag = new(string) },
			wantType: InstrumentSample, wantName: "bad", wantLen: 4},
		{name: "sample tagged SCRI", modify: func(f *testFile) { f.instruments[0].tag = &scri },
			wantType: InstrumentSample, wantName: "bad", wantLen: 4},
		{name: "AdLib without a tag", modify: func(f *testFile) {
			f.instruments[0].typ = InstrumentAdLibMelody
			f.instruments[0].tag = new(string)
		}, wantType: InstrumentAdLibMelody, wantName: "bad"},
		{name: "no data pointer", modify: func(f *testFile) { f.instruments[0].data = nil },
			wantType: InstrumentSample, wantName: "bad"},
		{name: "huge length", modify: func(f *testFile) { f.instruments[0].length = 0xffffffff },
			wantType: InstrumentSample, wantName: "bad", wantLen: 20},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile()
			f.orders = []byte{0}
			// The second sample starts 16 bytes after the first.
			f.instruments = []*testInstrument{
				{typ: InstrumentSample, name: "bad", length: 4, data: make([]byte, 4)},
				{typ: InstrumentSample, name: "good", length: 4, data: make([]byte, 4)},
			}
			f.patterns = [][]byte{{0x80, 1, 2, 0}}
			if tt.modify != nil {
				tt.modify(f)
			}
			b := f.encode()
			if tt.bytes != nil {
				tt.bytes(b)
			}
			m := decodeBytes(t, b, 1)
			if inst := m.Instruments[0]; inst.Type != tt.wantType || inst.Name != tt.wantName || len(inst.Sample) != tt.wantLen {
				t.Errorf("instrument type %d name %q samples %d, want %d, %q, %d", inst.Type, inst.Name,
					len(inst.Sample), tt.wantType, tt.wantName, tt.wantLen)
			}
			if inst := m.Instruments[1]; inst.Name != "good" || len(inst.Sample) != 4 {
				t.Errorf("next instrument %q has %d samples", inst.Name, len(inst.Sample))
			}
			if got := m.Patterns[0][0][0]; got != (Note{Command: 1, Info: 2}) {
				t.Errorf("note = %+v", got)
			}
			if _, err := NewPlayer(m, 44100, nil); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestDamagedPattern(t *testing.T) {
	want := Note{Command: 1, Info: 2}
	for _, tt := range []struct {
		name  string
		bytes func(b []byte) []byte
		want  Note
	}{
		{"offset past the end", func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[headerSize:], 0x1000)
			return b
		}, Note{}},
		{"packed length past the end", func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[len(b)-6:], 100)
			return b
		}, want},
		{"cut off", func(b []byte) []byte { return b[:len(b)-1] }, want},
		{"cut in the length", func(b []byte) []byte { return b[:len(b)-5] }, Note{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newTestFile()
			f.patterns = [][]byte{{0x80, 1, 2, 0}}
			m := decodeBytes(t, tt.bytes(f.encode()), 1)
			if len(m.Patterns) != 1 || len(m.Patterns[0]) != RowsPerPattern {
				t.Fatalf("patterns = %v", m.Patterns)
			}
			if got := m.Patterns[0][0][0]; got != tt.want {
				t.Errorf("note = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMusicFiles(t *testing.T) {
	for _, path := range []string{"../music/2ND_PM.S3M", "../music/SATELL.S3M", "../music/2nd_reality.s3m"} {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			t.Skipf("%s not found", path)
		} else if err != nil {
			t.Fatal(err)
		}
		m := decodeBytes(t, b, 2)
		if m.Channels() == 0 || len(m.Orders) == 0 || len(m.Patterns) == 0 {
			t.Errorf("%s: channels %d orders %d patterns %d", path, m.Channels(), len(m.Orders), len(m.Patterns))
		}
		for i, inst := range m.Instruments {
			if len(inst.Sample) != inst.Length || (inst.Loop && inst.LoopEnd > inst.Length) {
				t.Errorf("%s: instrument %d length %d samples %d loop end %d", path, i+1, inst.Length,
					len(inst.Sample), inst.LoopEnd)
			}
		}
	}
}
