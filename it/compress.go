package it

import (
	"encoding/binary"

	"github.com/samuel/gomod/mixer"
)

// blockSize is the size in bytes of the data in a compressed block.
const blockSize = 32768

// decompressSample decodes a sample with the compression of version 2.14, or 2.15 if delta is set. The right
// side of a stereo sample follows the whole left side. Points past the end of the data are missing.
func decompressSample(b []byte, length int, bits16, stereo, delta bool) mixer.Sample {
	left, rest := decompressSide(b, length, bits16, delta)
	s := mixer.Sample{Left: left}
	if stereo && len(rest) > 0 {
		right, _ := decompressSide(rest, length, bits16, delta)
		s.Right = make([]float32, len(left))
		copy(s.Right, right)
	}
	return s
}

// decompressSide decodes the blocks of one side and returns the data that follows them.
func decompressSide(b []byte, length int, bits16, delta bool) (out []float32, rest []byte) {
	width, points := 8, blockSize
	if bits16 {
		width, points = 16, blockSize/2
	}
	for len(out) < length && len(b) > 2 {
		size := int(binary.LittleEndian.Uint16(b))
		b = b[2:]
		size = min(size, len(b))
		out = decompressBlock(out, b[:size], min(points, length-len(out)), width, delta)
		b = b[size:]
	}
	return out, b
}

// bitReader reads numbers that start with their lowest bit.
type bitReader struct {
	b   []byte
	pos int // in bits
}

// read returns the next n bits, up to 17, or false if the data ends before them.
func (r *bitReader) read(n int) (uint32, bool) {
	if r.pos+n > 8*len(r.b) {
		return 0, false
	}
	var v uint32
	for i, b := range r.b[r.pos/8 : (r.pos+n+7)/8] {
		v |= uint32(b) << (8 * i)
	}
	v = v >> (r.pos % 8) & (1<<n - 1)
	r.pos += n
	return v, true
}

// decompressBlock appends up to points points to out. The data has the differences between points with a
// number of bits that changes. Width is the size of a point, 8 or 16 bits.
func decompressBlock(out []float32, b []byte, points, width int, delta bool) []float32 {
	r := bitReader{b: b}
	scale := 1 / float32(int(1)<<(width-1))
	// widthBits is the size of a new number of bits after the marker of a short number.
	widthBits := 3
	if width == 16 {
		widthBits = 4
	}
	var point, sum int32
	bits := width + 1
	for points > 0 {
		v, ok := r.read(bits)
		if !ok {
			break
		}
		// Each range of sizes marks a new number of bits in its own way.
		newBits := 0
		switch {
		case bits <= 6:
			if v == 1<<(bits-1) {
				n, ok := r.read(widthBits)
				if !ok {
					return out
				}
				newBits = int(n) + 1
			}
		case bits <= width:
			// The values around the most negative one are markers.
			first := uint32(1)<<(bits-1) - uint32(width)/2
			if v >= first && v < first+uint32(width) {
				newBits = int(v-first) + 1
			}
		case v&(1<<width) != 0:
			bits = int(v&0xFF) + 1
			if bits > width+1 {
				return out
			}
			continue
		}
		if newBits > 0 {
			// The current number of bits isn't in the list.
			if newBits >= bits {
				newBits++
			}
			bits = newBits
			continue
		}
		if bits < width {
			v = uint32(int32(v<<(32-bits)) >> (32 - bits))
		}
		point += int32(v)
		value := point
		if delta {
			sum += point
			value = sum
		}
		out = append(out, float32(value<<(32-width)>>(32-width))*scale)
		points--
	}
	return out
}
