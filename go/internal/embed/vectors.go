package embed

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
)

// VectorsMagic identifies the offline chunk-vectors file format.
const VectorsMagic = "TINYVEC1"

// LoadVectorsFile reads chunk vectors written offline (magic TINYVEC1):
// 8-byte magic, u32 count, u32 dim, then per chunk u32 id length, id bytes,
// and dim little-endian float16 values. It returns chunk id -> vector.
func LoadVectorsFile(path string) (map[string][]float32, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if len(data) < 16 || string(data[0:8]) != VectorsMagic {
		return nil, 0, errors.New("bad vectors file magic")
	}
	count := int(binary.LittleEndian.Uint32(data[8:12]))
	dim := int(binary.LittleEndian.Uint32(data[12:16]))
	if count < 0 || dim <= 0 || dim > 65535 {
		return nil, 0, fmt.Errorf("bad vectors header count=%d dim=%d", count, dim)
	}
	out := make(map[string][]float32, count)
	pos := 16
	for i := 0; i < count; i++ {
		if pos+4 > len(data) {
			return nil, 0, errors.New("vectors file truncated at id length")
		}
		idLen := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if idLen < 0 || pos+idLen > len(data) {
			return nil, 0, errors.New("vectors file truncated at id")
		}
		id := string(data[pos : pos+idLen])
		pos += idLen
		if pos+dim*2 > len(data) {
			return nil, 0, errors.New("vectors file truncated at vector")
		}
		vec := make([]float32, dim)
		for d := 0; d < dim; d++ {
			bits := binary.LittleEndian.Uint16(data[pos+d*2 : pos+d*2+2])
			vec[d] = float16ToFloat32(bits)
		}
		pos += dim * 2
		out[id] = vec
	}
	if pos != len(data) {
		return nil, 0, fmt.Errorf("vectors file has %d trailing bytes", len(data)-pos)
	}
	return out, dim, nil
}

// float16ToFloat32 decodes an IEEE 754 binary16 value.
func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1f)
	frac := uint32(h & 0x3ff)
	if exp == 0 {
		if frac == 0 {
			return math.Float32frombits(sign)
		}
		// Subnormal.
		for frac&0x400 == 0 {
			frac <<= 1
			exp--
		}
		exp++
		frac &= 0x3ff
	} else if exp == 31 {
		return math.Float32frombits(sign | 0x7f800000 | (frac << 13))
	}
	exp = exp + (127 - 15)
	return math.Float32frombits(sign | (exp << 23) | (frac << 13))
}

// Float16Bits encodes a float32 into binary16 (used by tests and tools).
func Float16Bits(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127 + 15
	frac := bits & 0x7fffff
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		frac |= 0x800000
		shift := uint(14 - exp)
		return sign | uint16(frac>>shift)
	}
	if exp >= 31 {
		if exp == 127+127-15+1 {
			return sign | 0x7c00
		}
		return sign | 0x7c00
	}
	return sign | uint16(exp<<10) | uint16(frac>>13)
}
