package s3m

import (
	"encoding/binary"
)

// testFile describes an S3M file for testFile.encode.
type testFile struct {
	name     string
	flags    uint16
	version  uint16
	ffi      uint16
	gv       byte
	speed    byte
	tempo    byte
	mv       byte
	panMark  byte
	settings [32]byte
	pans     [32]byte
	orders   []byte
	// instruments and patterns that are nil get a 0 parapointer.
	instruments []*testInstrument
	patterns    [][]byte
	// noTag leaves out SCRM, and numOrders, if set, overrides the order count.
	noTag     bool
	numOrders int
}

type testInstrument struct {
	typ       byte
	name      string
	filename  string
	volume    byte
	flags     byte
	c2spd     uint32
	length    uint32
	loopStart uint32
	loopEnd   uint32
	adlib     [12]byte
	data      []byte
	// tag overrides the SCRS or SCRI tag.
	tag *string
}

// newTestFile returns a signed-sample file with 4 enabled channels (left, right, left, right)
// and the remaining channels disabled.
func newTestFile() *testFile {
	f := &testFile{
		name: "test", version: 0x1320, ffi: 1, gv: 64, speed: 6, tempo: 125, mv: 0x80 | 48,
	}
	for i := range f.settings {
		f.settings[i] = 255
	}
	copy(f.settings[:], []byte{0, 8, 1, 9})
	return f
}

func align16(b []byte) []byte {
	for len(b)%16 != 0 {
		b = append(b, 0)
	}
	return b
}

func (f *testFile) encode() []byte {
	le := binary.LittleEndian
	b := make([]byte, headerSize)
	copy(b, f.name)
	b[0x1c] = 0x1a
	b[0x1d] = 16
	numOrders := len(f.orders)
	if f.numOrders != 0 {
		numOrders = f.numOrders
	}
	le.PutUint16(b[0x20:], uint16(numOrders))
	le.PutUint16(b[0x22:], uint16(len(f.instruments)))
	le.PutUint16(b[0x24:], uint16(len(f.patterns)))
	le.PutUint16(b[0x26:], f.flags)
	le.PutUint16(b[0x28:], f.version)
	le.PutUint16(b[0x2a:], f.ffi)
	if !f.noTag {
		copy(b[0x2c:], "SCRM")
	}
	b[0x30], b[0x31], b[0x32], b[0x33] = f.gv, f.speed, f.tempo, f.mv
	b[0x35] = f.panMark
	copy(b[0x40:], f.settings[:])
	b = append(b, f.orders...)
	insPtrs := len(b)
	b = append(b, make([]byte, 2*len(f.instruments))...)
	patPtrs := len(b)
	b = append(b, make([]byte, 2*len(f.patterns))...)
	if f.panMark == panTableMarker {
		b = append(b, f.pans[:]...)
	}

	headers := make([]int, len(f.instruments))
	for i, inst := range f.instruments {
		if inst == nil {
			continue
		}
		b = align16(b)
		headers[i] = len(b)
		le.PutUint16(b[insPtrs+2*i:], uint16(len(b)/16))
		h := make([]byte, instrumentSize)
		h[0] = inst.typ
		copy(h[1:13], inst.filename)
		le.PutUint32(h[0x10:], inst.length)
		le.PutUint32(h[0x14:], inst.loopStart)
		le.PutUint32(h[0x18:], inst.loopEnd)
		h[0x1c] = inst.volume
		h[0x1f] = inst.flags
		le.PutUint32(h[0x20:], inst.c2spd)
		copy(h[0x30:0x4c], inst.name)
		tag := "SCRS"
		if inst.typ >= InstrumentAdLibMelody {
			tag = "SCRI"
			copy(h[0x10:0x1c], inst.adlib[:])
		}
		if inst.tag != nil {
			tag = *inst.tag
		}
		copy(h[0x4c:], tag)
		b = append(b, h...)
	}
	for i, p := range f.patterns {
		if p == nil {
			continue
		}
		b = align16(b)
		le.PutUint16(b[patPtrs+2*i:], uint16(len(b)/16))
		b = le.AppendUint16(b, uint16(len(p)+2))
		b = append(b, p...)
	}
	for i, inst := range f.instruments {
		if inst == nil || inst.data == nil {
			continue
		}
		b = align16(b)
		seg := len(b) / 16
		b[headers[i]+0x0d] = byte(seg >> 16)
		le.PutUint16(b[headers[i]+0x0e:], uint16(seg))
		b = append(b, inst.data...)
	}
	return b
}

// packPattern packs rows of notes the way ST3 does, writing only nonempty cells.
func packPattern(rows [][]Note) []byte {
	var b []byte
	for _, row := range rows {
		for ch, n := range row {
			what := byte(ch)
			if n.Note != NoteNone || n.Instrument != 0 {
				what |= 0x20
			}
			if n.HasVolume {
				what |= 0x40
			}
			if n.Command != 0 {
				what |= 0x80
			}
			if what&0xe0 == 0 {
				continue
			}
			b = append(b, what)
			if what&0x20 != 0 {
				note := byte(255)
				switch n.Note {
				case NoteCut:
					note = 254
				case NoteNone:
				default:
					note = byte(n.Octave()<<4 | n.Semitone())
				}
				b = append(b, note, byte(n.Instrument))
			}
			if what&0x40 != 0 {
				b = append(b, byte(n.Volume))
			}
			if what&0x80 != 0 {
				b = append(b, byte(n.Command), byte(n.Info))
			}
		}
		b = append(b, 0)
	}
	return b
}
