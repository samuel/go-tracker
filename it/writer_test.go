package it

import "encoding/binary"

// testFile describes an IT file for testFile.encode.
type testFile struct {
	version     uint16 // of the format
	flags       uint16
	special     uint16
	speed       byte
	tempo       byte
	orders      []byte
	instruments [][]byte
	samples     []testSample
	patterns    []testPattern
	extra       []byte // after the pointers
	message     string // at the end
}

type testPattern struct {
	rows int
	data []byte
}

type testSample struct {
	flags, convert      byte
	length              uint32
	loopStart, loopEnd  uint32
	susStart, susEnd    uint32
	volume, global, pan byte
	data                []byte // as stored
	vibrato             [4]byte
}

func newTestFile() *testFile {
	return &testFile{version: 0x214, flags: FlagStereo | FlagLinear, speed: 6, tempo: 125, orders: []byte{0, OrderEnd}}
}

func (f *testFile) encode() []byte {
	le := binary.LittleEndian
	b := make([]byte, headerSize)
	copy(b, signature+"title")
	for i, v := range []int{len(f.orders), len(f.instruments), len(f.samples), len(f.patterns), 0x214} {
		le.PutUint16(b[0x20+2*i:], uint16(v))
	}
	le.PutUint16(b[0x2A:], f.version)
	le.PutUint16(b[0x2C:], f.flags)
	le.PutUint16(b[0x2E:], f.special)
	copy(b[0x30:], []byte{128, 48, f.speed, f.tempo, 128})
	for i := range maxChannels {
		b[0x40+i], b[0x80+i] = 32, 64
	}
	b[0x41] = 100 | 0x80
	b = append(b, f.orders...)
	pointers := len(b)
	b = append(b, make([]byte, 4*(len(f.instruments)+len(f.samples)+len(f.patterns)))...)
	b = append(b, f.extra...)
	next := func(data []byte) {
		le.PutUint32(b[pointers:], uint32(len(b)))
		pointers += 4
		b = append(b, data...)
	}
	for _, inst := range f.instruments {
		next(inst)
	}
	for _, s := range f.samples {
		h := make([]byte, sampleSize)
		copy(h, "IMPS")
		h[17], h[18], h[19] = s.global, s.flags, s.volume
		copy(h[20:], "sample")
		h[46], h[47] = s.convert, s.pan
		for i, v := range []uint32{s.length, s.loopStart, s.loopEnd, 8363, s.susStart, s.susEnd} {
			le.PutUint32(h[48+4*i:], v)
		}
		le.PutUint32(h[72:], uint32(len(b)+sampleSize))
		copy(h[76:], s.vibrato[:])
		next(append(h, s.data...))
	}
	for _, p := range f.patterns {
		h := make([]byte, 8)
		le.PutUint16(h, uint16(len(p.data)))
		le.PutUint16(h[2:], uint16(p.rows))
		next(append(h, p.data...))
	}
	if f.message != "" {
		le.PutUint16(b[0x36:], uint16(len(f.message)))
		le.PutUint32(b[0x38:], uint32(len(b)))
		b = append(b, f.message...)
	}
	return b
}

// bitWriter writes numbers that start with their lowest bit.
type bitWriter struct {
	b    []byte
	used int // bits
}

func (w *bitWriter) write(v uint32, n int) {
	for i := range n {
		if w.used%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.used/8] |= byte(v>>i&1) << (w.used % 8)
		w.used++
	}
}

// compress encodes points of 8 or 16 bits. Sizes is a list of the number of bits to use for the points in
// turn, which must be enough for them.
func compress(points []int, width int, delta bool, sizes []int) []byte {
	var out []byte
	blockPoints, widthBits := blockSize*8/width, 3
	if width == 16 {
		widthBits = 4
	}
	mask := func(v, n int) uint32 { return uint32(v) & (1<<n - 1) }
	for start := 0; start < len(points); start += blockPoints {
		w := &bitWriter{}
		bits := width + 1
		var last, lastDifference int
		for i, v := range points[start:min(len(points), start+blockPoints)] {
			d := v - last
			last = v
			if delta {
				d, lastDifference = d-lastDifference, d
			}
			d = int(int32(uint32(d)<<(32-width)) >> (32 - width))
			size := sizes[i%len(sizes)]
			// The markers take some of the values.
			for size <= width {
				limit := 1 << (size - 1)
				if size > 6 {
					limit -= width / 2
				}
				if d > -limit && d < limit {
					break
				}
				size++
			}
			if size != bits {
				code := size - 1
				if size > bits {
					code--
				}
				switch {
				case bits <= 6:
					w.write(1<<(bits-1), bits)
					w.write(uint32(code), widthBits)
				case bits <= width:
					w.write(uint32(1<<(bits-1)-width/2+code), bits)
				default:
					w.write(uint32(1<<width|(size-1)), bits)
				}
				bits = size
			}
			if bits == width+1 {
				w.write(mask(d, width), bits)
			} else {
				w.write(mask(d, bits), bits)
			}
		}
		out = binary.LittleEndian.AppendUint16(out, uint16(len(w.b)))
		out = append(out, w.b...)
	}
	return out
}
