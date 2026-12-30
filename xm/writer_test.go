package xm

import "encoding/binary"

// testFile describes an XM file for testFile.encode.
type testFile struct {
	version     uint16
	headerSize  int // 0 means the usual size
	orders      []byte
	restart     int
	channels    int
	flags       int
	speed       int
	tempo       int
	patterns    []testPattern
	instruments []testInstrument
}

type testPattern struct {
	rows  int
	data  []byte
	extra int // more bytes in the header than usual
}

type testInstrument struct {
	name    string
	size    int // of the header; 0 means the usual size
	noteMap []byte
	fadeout int
	points  [][2]int // of the volume envelope
	flags   byte
	samples []testSample
}

type testSample struct {
	loopStart, loopLength uint32
	volume                byte
	finetune, relative    int8
	flags                 byte
	pan                   byte
	data                  []byte // as stored
	length                uint32 // 0 means the length of data
}

func newTestFile() *testFile {
	return &testFile{version: version, orders: []byte{0}, channels: 2, flags: flagLinear, speed: 6, tempo: 125}
}

func (f *testFile) encode() []byte {
	le := binary.LittleEndian
	b := make([]byte, headerSizeAt)
	copy(b, signature+"title")
	copy(b[38:], "tracker")
	le.PutUint16(b[58:], f.version)
	size := f.headerSize
	if size == 0 {
		size = headerFields + maxOrders
	}
	h := make([]byte, size)
	le.PutUint32(h, uint32(size))
	for i, v := range []int{
		len(f.orders), f.restart, f.channels, len(f.patterns), len(f.instruments), f.flags, f.speed, f.tempo,
	} {
		le.PutUint16(h[4+2*i:], uint16(v))
	}
	copy(h[headerFields:], f.orders)
	b = append(b, h...)
	for _, p := range f.patterns {
		b = le.AppendUint32(b, uint32(9+p.extra))
		b = append(b, 0)
		b = le.AppendUint16(b, uint16(p.rows))
		b = le.AppendUint16(b, uint16(len(p.data)))
		b = append(b, make([]byte, p.extra)...)
		b = append(b, p.data...)
	}
	for _, inst := range f.instruments {
		b = append(b, inst.encode()...)
	}
	return b
}

func (inst testInstrument) encode() []byte {
	le := binary.LittleEndian
	h := make([]byte, instrumentHeaderSize)
	copy(h[4:26], inst.name)
	le.PutUint16(h[27:], uint16(len(inst.samples)))
	le.PutUint32(h[29:], sampleHeaderSize)
	copy(h[33:], inst.noteMap)
	for i, p := range inst.points {
		le.PutUint16(h[129+4*i:], uint16(p[0]))
		le.PutUint16(h[131+4*i:], uint16(p[1]))
	}
	h[225] = byte(len(inst.points))
	h[233] = inst.flags
	le.PutUint16(h[239:], uint16(inst.fadeout))
	size := inst.size
	if size == 0 {
		size = len(h)
	}
	if size > len(h) {
		h = append(h, make([]byte, size-len(h))...)
	}
	h = h[:size]
	le.PutUint32(h, uint32(size))
	for _, s := range inst.samples {
		sh := make([]byte, sampleHeaderSize)
		length := s.length
		if length == 0 {
			length = uint32(len(s.data))
		}
		le.PutUint32(sh, length)
		le.PutUint32(sh[4:], s.loopStart)
		le.PutUint32(sh[8:], s.loopLength)
		sh[12], sh[13], sh[14], sh[15], sh[16] = s.volume, byte(s.finetune), s.flags, s.pan, byte(s.relative)
		copy(sh[18:], "sample")
		h = append(h, sh...)
	}
	for _, s := range inst.samples {
		h = append(h, s.data...)
	}
	return h
}
