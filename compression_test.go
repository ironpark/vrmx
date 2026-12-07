package vrmx

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/bits"
	"strings"
	"testing"
)

// --- Meshopt test encoder helpers (spec-compliant reference encoders for round-trip verification) ---

func zigzag8(v byte) byte {
	s := int8(v)
	return byte((uint8(s) << 1) ^ uint8(s>>7))
}

func zigzag16(v uint16) uint16 {
	s := int16(v)
	return (uint16(s) << 1) ^ uint16(s>>15)
}

func zigzag32(v uint32) uint32 {
	s := int32(v)
	return (uint32(s) << 1) ^ uint32(s>>31)
}

func encodeTestVByte(dst []byte, v uint32) []byte {
	for {
		b := byte(v & 127)
		v >>= 7
		if v == 0 {
			return append(dst, b)
		}
		dst = append(dst, b|128)
	}
}

func encodeTestMeshoptBytesGroup(grp []byte, bitWidth int) []byte {
	switch bitWidth {
	case 0:
		return nil
	case 8:
		out := make([]byte, meshoptByteGroupSize)
		copy(out, grp)
		return out
	case 1:
		var out []byte
		var escapes []byte
		var b0, b1 byte
		for i := 0; i < 8; i++ {
			if grp[i] != 0 {
				b0 |= 1 << uint(i)
				escapes = append(escapes, grp[i])
			}
		}
		for i := 0; i < 8; i++ {
			if grp[8+i] != 0 {
				b1 |= 1 << uint(i)
				escapes = append(escapes, grp[8+i])
			}
		}
		out = append(out, b0, b1)
		out = append(out, escapes...)
		return out
	case 2:
		var out []byte
		var escapes []byte
		for i := 0; i < 4; i++ {
			var packed byte
			for j := 0; j < 4; j++ {
				v := grp[i*4+j]
				if v >= 3 {
					escapes = append(escapes, v)
					v = 3
				}
				packed = (packed << 2) | (v & 3)
			}
			out = append(out, packed)
		}
		out = append(out, escapes...)
		return out
	case 4:
		var out []byte
		var escapes []byte
		for i := 0; i < 8; i++ {
			v0 := grp[i*2+0]
			v1 := grp[i*2+1]
			if v0 >= 15 {
				escapes = append(escapes, v0)
				v0 = 15
			}
			if v1 >= 15 {
				escapes = append(escapes, v1)
				v1 = 15
			}
			out = append(out, ((v0&15)<<4)|(v1&15))
		}
		out = append(out, escapes...)
		return out
	default:
		panic("unexpected bitWidth")
	}
}

func measureTestMeshoptBytesGroup(grp []byte, bitWidth int) int {
	if bitWidth == 0 {
		for _, b := range grp {
			if b != 0 {
				return 1 << 30
			}
		}
		return 0
	}
	if bitWidth == 8 {
		return meshoptByteGroupSize
	}
	sentinel := byte((1 << uint(bitWidth)) - 1)
	size := (meshoptByteGroupSize * bitWidth) / 8
	for _, b := range grp {
		if b >= sentinel {
			size++
		}
	}
	return size
}

func encodeTestMeshoptBytesLane(lane []byte, bitTable [4]int) []byte {
	numGroups := len(lane) / meshoptByteGroupSize
	headerSize := (numGroups + 3) / 4
	header := make([]byte, headerSize)
	var payload []byte

	for g := 0; g < numGroups; g++ {
		grp := lane[g*meshoptByteGroupSize : (g+1)*meshoptByteGroupSize]
		bestK := 3
		bestSize := measureTestMeshoptBytesGroup(grp, bitTable[bestK])
		for k := 0; k < 3; k++ {
			if sz := measureTestMeshoptBytesGroup(grp, bitTable[k]); sz < bestSize {
				bestK = k
				bestSize = sz
			}
		}
		header[g/4] |= byte(bestK) << ((g & 3) * 2)
		payload = append(payload, encodeTestMeshoptBytesGroup(grp, bitTable[bestK])...)
	}

	return append(header, payload...)
}

func encodeTestMeshoptVertexBuffer(vertices []byte, count, stride, version int, baseline []byte, channelModes []byte) []byte {
	out := []byte{byte(meshoptVertexHeader | version)}
	var lastVertex [256]byte
	if len(baseline) == stride {
		copy(lastVertex[:stride], baseline)
	}
	blockSize := meshoptVertexBlockSize(stride)
	numChannels := stride / 4

	for offset := 0; offset < count; {
		blockCount := count - offset
		if blockCount > blockSize {
			blockCount = blockSize
		}
		alignedCount := (blockCount + meshoptByteGroupSize - 1) &^ (meshoptByteGroupSize - 1)
		blockSrc := vertices[offset*stride : (offset+blockCount)*stride]

		if version == 0 {
			for k := 0; k < stride; k++ {
				lane := make([]byte, alignedCount)
				p := lastVertex[k]
				for i := 0; i < blockCount; i++ {
					v := blockSrc[i*stride+k]
					lane[i] = zigzag8(v - p)
					p = v
				}
				lastVertex[k] = p
				out = append(out, encodeTestMeshoptBytesLane(lane, meshoptBitsV0)...)
			}
		} else {
			ctrlOffset := len(out)
			out = append(out, make([]byte, numChannels)...)
			for c := 0; c < numChannels; c++ {
				base := c * 4
				var lanes [4][]byte
				for j := 0; j < 4; j++ {
					lanes[j] = make([]byte, alignedCount)
				}

				mode := byte(0)
				param := 0
				if len(channelModes) == numChannels {
					mode = channelModes[c] & 3
					param = int(channelModes[c] >> 4)
				}

				switch mode {
				case 0:
					for j := 0; j < 4; j++ {
						k := base + j
						p := lastVertex[k]
						for i := 0; i < blockCount; i++ {
							v := blockSrc[i*stride+k]
							lanes[j][i] = zigzag8(v - p)
							p = v
						}
						lastVertex[k] = p
					}
				case 1:
					for half := 0; half < 2; half++ {
						k := base + half*2
						p := binary.LittleEndian.Uint16(lastVertex[k : k+2])
						for i := 0; i < blockCount; i++ {
							v := binary.LittleEndian.Uint16(blockSrc[i*stride+k : i*stride+k+2])
							d := zigzag16(v - p)
							lanes[half*2][i] = byte(d)
							lanes[half*2+1][i] = byte(d >> 8)
							p = v
						}
						binary.LittleEndian.PutUint16(lastVertex[k:k+2], p)
					}
				case 2:
					p := binary.LittleEndian.Uint32(lastVertex[base : base+4])
					for i := 0; i < blockCount; i++ {
						v := binary.LittleEndian.Uint32(blockSrc[i*stride+base : i*stride+base+4])
						d := bits.RotateLeft32(v^p, param)
						lanes[0][i] = byte(d)
						lanes[1][i] = byte(d >> 8)
						lanes[2][i] = byte(d >> 16)
						lanes[3][i] = byte(d >> 24)
						p = v
					}
					binary.LittleEndian.PutUint32(lastVertex[base:base+4], p)
				}

				for j := 0; j < 4; j++ {
					allZero := true
					for i := 0; i < blockCount; i++ {
						if lanes[j][i] != 0 {
							allZero = false
							break
						}
					}
					var ctrl byte
					if allZero {
						ctrl = 2
					} else {
						enc0 := encodeTestMeshoptBytesLane(lanes[j], meshoptBitsV1C0)
						enc1 := encodeTestMeshoptBytesLane(lanes[j], meshoptBitsV1C1)
						switch {
						case len(enc0) < blockCount && len(enc0) <= len(enc1):
							ctrl = 0
							out = append(out, enc0...)
						case len(enc1) < blockCount:
							ctrl = 1
							out = append(out, enc1...)
						default:
							ctrl = 3
							out = append(out, lanes[j][:blockCount]...)
						}
					}
					out[ctrlOffset+c] |= ctrl << (j * 2)
				}
			}
		}

		offset += blockCount
	}

	// Append tail.
	if version == 0 {
		tailSize := stride
		if tailSize < meshoptTailMinSizeV0 {
			tailSize = meshoptTailMinSizeV0
		}
		tail := make([]byte, tailSize)
		if len(baseline) == stride {
			copy(tail[tailSize-stride:], baseline)
		}
		out = append(out, tail...)
	} else {
		tailSize := stride + numChannels
		if tailSize < meshoptTailMinSizeV1 {
			tailSize = meshoptTailMinSizeV1
		}
		tail := make([]byte, tailSize)
		if len(baseline) == stride {
			copy(tail[tailSize-numChannels-stride:tailSize-numChannels], baseline)
		}
		if len(channelModes) == numChannels {
			copy(tail[tailSize-numChannels:], channelModes)
		}
		out = append(out, tail...)
	}

	return out
}

func encodeTestMeshoptIndexBuffer(indices []uint32, version int) []byte {
	// Standard meshoptimizer codeaux table (matches meshoptimizer kCodeAuxTable).
	codeauxTable := [16]byte{
		0x00, 0x76, 0x87, 0x56, 0x67, 0x78, 0xa9, 0x86,
		0x65, 0x89, 0x68, 0x98, 0x01, 0x69, 0x00, 0x00,
	}

	var edgefifo [16][2]uint32
	for i := range edgefifo {
		edgefifo[i] = [2]uint32{^uint32(0), ^uint32(0)}
	}
	var vertexfifo [16]uint32
	for i := range vertexfifo {
		vertexfifo[i] = ^uint32(0)
	}
	edgefifoOffset := 0
	vertexfifoOffset := 0

	pushEdge := func(a, b uint32) {
		edgefifo[edgefifoOffset] = [2]uint32{a, b}
		edgefifoOffset = (edgefifoOffset + 1) & 15
	}
	pushVertex := func(v uint32) {
		vertexfifo[vertexfifoOffset] = v
		vertexfifoOffset = (vertexfifoOffset + 1) & 15
	}
	findEdge := func(a, b uint32) int {
		for i := 0; i < 15; i++ {
			e := edgefifo[(edgefifoOffset-1-i)&15]
			if e[0] == a && e[1] == b {
				return i
			}
		}
		return -1
	}
	findVertex := func(v uint32, maxIdx int) int {
		for i := 1; i < maxIdx; i++ {
			if vertexfifo[(vertexfifoOffset-1-i)&15] == v {
				return i
			}
		}
		return -1
	}
	findVertexFresh := func(v uint32) int {
		for i := 1; i < 15; i++ {
			if vertexfifo[(vertexfifoOffset-i)&15] == v {
				return i
			}
		}
		return -1
	}

	fecmax := 15
	if version >= 1 {
		fecmax = 13
	}

	triCount := len(indices) / 3
	code := make([]byte, 0, triCount)
	var data []byte
	var next, last uint32

	encodeIdx := func(v uint32) {
		d := v - last
		last = v
		data = encodeTestVByte(data, zigzag32(d))
	}

	for i := 0; i < len(indices); i += 3 {
		a, b, c := indices[i], indices[i+1], indices[i+2]

		if fe := findEdge(a, b); fe >= 0 {
			var fec int
			switch {
			case c == next:
				fec = 0
				next++
				pushVertex(c)
			case findVertex(c, fecmax) > 0:
				fec = findVertex(c, fecmax)
			case version >= 1 && c == last-1:
				fec = 13
				last = c
				pushVertex(c)
			case version >= 1 && c == last+1:
				fec = 14
				last = c
				pushVertex(c)
			default:
				fec = 15
				encodeIdx(c)
				pushVertex(c)
			}
			code = append(code, byte((fe<<4)|fec))
			pushEdge(c, b)
			pushEdge(a, c)
			continue
		}

		// Fresh triangle (>= 0xf0).
		var fea, feb, fec int
		if a == next {
			fea = 0
			next++
		} else {
			fea = 15
		}

		if b == next {
			feb = 0
			next++
		} else if idx := findVertexFresh(b); idx > 0 {
			feb = idx
		} else {
			feb = 15
		}

		if c == next {
			fec = 0
			next++
		} else if idx := findVertexFresh(c); idx > 0 {
			fec = idx
		} else {
			fec = 15
		}

		codeaux := byte((feb << 4) | fec)
		// Check codeaux table for fea == 0.
		tableHit := -1
		if fea == 0 {
			for t := 0; t < 14; t++ {
				if codeauxTable[t] == codeaux {
					tableHit = t
					break
				}
			}
		}

		if tableHit >= 0 {
			code = append(code, byte(0xf0|tableHit))
		} else {
			// Avoid unintended codeaux == 0x00 reset when fea == 15.
			if codeaux == 0 {
				if feb == 0 {
					next--
					feb = 15
				}
				if fec == 0 {
					next--
					fec = 15
				}
				codeaux = byte((feb << 4) | fec)
			}
			if fea == 0 {
				code = append(code, 0xfe)
			} else {
				code = append(code, 0xff)
			}
			data = append(data, codeaux)
		}

		if fea == 15 {
			encodeIdx(a)
		}
		if feb == 15 {
			encodeIdx(b)
		}
		if fec == 15 {
			encodeIdx(c)
		}

		pushVertex(a)
		if feb == 0 || feb == 15 {
			pushVertex(b)
		}
		if fec == 0 || fec == 15 {
			pushVertex(c)
		}
		pushEdge(b, a)
		pushEdge(c, b)
		pushEdge(a, c)
	}

	out := make([]byte, 0, 1+len(code)+len(data)+16)
	out = append(out, byte(meshoptIndexHeader|version))
	out = append(out, code...)
	out = append(out, data...)
	out = append(out, codeauxTable[:]...)
	return out
}

func encodeTestMeshoptIndexSequence(indices []uint32, version int) []byte {
	out := []byte{byte(meshoptSequenceHeader | version)}
	var last [2]uint32
	for i, idx := range indices {
		baseline := uint32(i & 1)
		d := idx - last[baseline]
		last[baseline] = idx
		v := (zigzag32(d) << 1) | baseline
		out = encodeTestVByte(out, v)
	}
	// 4 trailing zero bytes.
	out = append(out, 0, 0, 0, 0)
	return out
}

// --- Meshopt unit tests ---

func TestMeshoptVertexBufferV0(t *testing.T) {
	strides := []int{4, 12, 32, 48}
	counts := []int{0, 1, 15, 16, 17, 100, 300}

	for _, stride := range strides {
		for _, count := range counts {
			raw := make([]byte, count*stride)
			for i := 0; i < count; i++ {
				for k := 0; k < stride; k++ {
					switch k % 4 {
					case 0:
						raw[i*stride+k] = 42 // constant -> 0-bit group
					case 1:
						raw[i*stride+k] = byte(i % 2) // tiny delta -> 2-bit group
					case 2:
						raw[i*stride+k] = byte((i * 3) & 0xff) // small delta -> 4-bit group
					case 3:
						raw[i*stride+k] = byte((i*37 + k*13) & 0xff) // wide delta -> 8-bit group
					}
				}
			}

			var baseline []byte
			if count > 0 {
				baseline = make([]byte, stride)
				copy(baseline, raw[:stride])
			}

			encoded := encodeTestMeshoptVertexBuffer(raw, count, stride, 0, baseline, nil)
			decoded, err := DecodeMeshoptBufferView(encoded, count, stride, "ATTRIBUTES", "NONE")
			if err != nil {
				t.Fatalf("v0 stride=%d count=%d decode failed: %v", stride, count, err)
			}
			if !bytes.Equal(decoded, raw) {
				t.Fatalf("v0 stride=%d count=%d mismatch", stride, count)
			}
		}
	}
}

func TestMeshoptVertexBufferV1(t *testing.T) {
	const (
		stride = 16 // 4 channels: mode 0 (byte delta), mode 1 (16-bit delta), mode 2 (32-bit XOR rot 0), mode 2 (32-bit XOR rot 5)
		count  = 310
	)
	raw := make([]byte, count*stride)
	for i := 0; i < count; i++ {
		off := i * stride
		// Channel 0: byte deltas with occasional outliers (exercises v1 2-bit/4-bit sentinels).
		raw[off+0] = byte(i)
		if i == 5 || i == 20 {
			raw[off+1] = 200
		} else {
			raw[off+1] = 10
		}
		raw[off+2] = byte((i * 5) & 0xff)
		raw[off+3] = 7

		// Channel 1: two uint16 values with smooth deltas.
		binary.LittleEndian.PutUint16(raw[off+4:off+6], uint16(1000+i*17))
		binary.LittleEndian.PutUint16(raw[off+6:off+8], uint16(50000-i*23))

		// Channel 2: float32 positions (XOR mode 2, rot 0).
		binary.LittleEndian.PutUint32(raw[off+8:off+12], math.Float32bits(float32(i)*0.125-1.5))

		// Channel 3: float32 values (XOR mode 2, rot 5).
		binary.LittleEndian.PutUint32(raw[off+12:off+16], math.Float32bits(float32(math.Sin(float64(i)*0.05))))
	}

	channelModes := []byte{
		0x00,         // mode 0, param 0
		0x01,         // mode 1, param 0
		0x02,         // mode 2, rot 0
		(5 << 4) | 2, // mode 2, rot 5
	}
	baseline := make([]byte, stride)
	copy(baseline, raw[:stride])

	encoded := encodeTestMeshoptVertexBuffer(raw, count, stride, 1, baseline, channelModes)
	decoded, err := DecodeMeshoptBufferView(encoded, count, stride, "ATTRIBUTES", "")
	if err != nil {
		t.Fatalf("v1 decode failed: %v", err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Fatalf("v1 decoded payload mismatch")
	}
}

func TestMeshoptIndexBuffer(t *testing.T) {
	// Build a 4x4 quad grid (32 triangles = 96 indices) plus disconnected triangles
	// exercising edge FIFO, vertex FIFO, codeaux table, and v1 fec=13/14 relative offsets.
	var indices []uint32
	for y := uint32(0); y < 4; y++ {
		for x := uint32(0); x < 4; x++ {
			v0 := y*5 + x
			v1 := v0 + 1
			v2 := v0 + 5
			v3 := v2 + 1
			indices = append(indices, v0, v1, v2, v2, v1, v3)
		}
	}
	// Add triangles with backward/forward jumps and reuse to hit fec=13/14/15 and 0xff.
	indices = append(indices, 100, 101, 102, 102, 101, 100, 102, 101, 103, 103, 101, 102, 50, 49, 48)

	for _, version := range []int{0, 1} {
		encoded := encodeTestMeshoptIndexBuffer(indices, version)

		for _, elemSize := range []int{2, 4} {
			decoded, err := DecodeMeshoptBufferView(encoded, len(indices), elemSize, "TRIANGLES", "NONE")
			if err != nil {
				t.Fatalf("TRIANGLES v%d elemSize=%d failed: %v", version, elemSize, err)
			}
			for i, want := range indices {
				var got uint32
				if elemSize == 2 {
					got = uint32(binary.LittleEndian.Uint16(decoded[i*2 : i*2+2]))
				} else {
					got = binary.LittleEndian.Uint32(decoded[i*4 : i*4+4])
				}
				if got != want {
					t.Fatalf("TRIANGLES v%d elemSize=%d idx %d: got %d, want %d", version, elemSize, i, got, want)
				}
			}
		}
	}

	// Explicitly test 0xfe + codeaux=0x00 high-watermark reset.
	var resetStream []byte
	resetStream = append(resetStream, meshoptIndexHeader|0)
	resetStream = append(resetStream, 0xfe, 0xfe) // two triangles with explicit codeaux
	resetStream = append(resetStream, 0x00, 0x00) // both reset next=0 -> (0,1,2), (0,1,2)
	resetStream = append(resetStream, make([]byte, 16)...)
	dst := make([]byte, 6*4)
	if err := DecodeMeshoptIndexBuffer(dst, 6, 4, resetStream); err != nil {
		t.Fatalf("TRIANGLES reset failed: %v", err)
	}
	wantReset := []uint32{0, 1, 2, 0, 1, 2}
	for i, want := range wantReset {
		got := binary.LittleEndian.Uint32(dst[i*4 : i*4+4])
		if got != want {
			t.Fatalf("TRIANGLES reset idx %d: got %d, want %d", i, got, want)
		}
	}
}

func TestMeshoptIndexSequence(t *testing.T) {
	indices := []uint32{0, 10, 1, 11, 2, 12, 3, 13, 100, 5, 99, 4, 250, 1000, 249, 999}
	for _, version := range []int{0, 1} {
		encoded := encodeTestMeshoptIndexSequence(indices, version)
		for _, elemSize := range []int{2, 4} {
			decoded, err := DecodeMeshoptBufferView(encoded, len(indices), elemSize, "INDICES", "NONE")
			if err != nil {
				t.Fatalf("INDICES v%d elemSize=%d failed: %v", version, elemSize, err)
			}
			for i, want := range indices {
				var got uint32
				if elemSize == 2 {
					got = uint32(binary.LittleEndian.Uint16(decoded[i*2 : i*2+2]))
				} else {
					got = binary.LittleEndian.Uint32(decoded[i*4 : i*4+4])
				}
				if got != want {
					t.Fatalf("INDICES v%d elemSize=%d idx %d: got %d, want %d", version, elemSize, i, got, want)
				}
			}
		}
	}
}

func TestMeshoptFilters(t *testing.T) {
	// 1. OCTAHEDRAL stride 4: (0,0,127,1) -> (0,0,127,1); (-127,-127,127,-1) -> folded (0,0,-127,-1).
	neg127 := int8(-127)
	neg1 := int8(-1)
	oct4 := []byte{
		0, 0, 127, 1,
		byte(neg127), byte(neg127), 127, byte(neg1),
		127, 0, 127, 1,
	}
	ApplyMeshoptFilterOctahedral(oct4, 3, 4)
	if int8(oct4[0]) != 0 || int8(oct4[1]) != 0 || int8(oct4[2]) != 127 || int8(oct4[3]) != 1 {
		t.Fatalf("oct4[0] unexpected: %v", []int8{int8(oct4[0]), int8(oct4[1]), int8(oct4[2]), int8(oct4[3])})
	}
	if int8(oct4[4]) != 0 || int8(oct4[5]) != 0 || int8(oct4[6]) != -127 || int8(oct4[7]) != -1 {
		t.Fatalf("oct4[1] folded normal unexpected: %v", []int8{int8(oct4[4]), int8(oct4[5]), int8(oct4[6]), int8(oct4[7])})
	}
	if int8(oct4[8]) != 127 || int8(oct4[9]) != 0 || int8(oct4[10]) != 0 || int8(oct4[11]) != 1 {
		t.Fatalf("oct4[2] +X normal unexpected: %v", []int8{int8(oct4[8]), int8(oct4[9]), int8(oct4[10]), int8(oct4[11])})
	}

	// 2. OCTAHEDRAL stride 8: test 16-bit normal with custom quantization `one = 1023`.
	oct8 := make([]byte, 8)
	binary.LittleEndian.PutUint16(oct8[0:2], 0)
	binary.LittleEndian.PutUint16(oct8[2:4], 1023)
	binary.LittleEndian.PutUint16(oct8[4:6], 1023)
	neg32767 := int16(-32767)
	binary.LittleEndian.PutUint16(oct8[6:8], uint16(neg32767))
	ApplyMeshoptFilterOctahedral(oct8, 1, 8)
	ox := int16(binary.LittleEndian.Uint16(oct8[0:2]))
	oy := int16(binary.LittleEndian.Uint16(oct8[2:4]))
	oz := int16(binary.LittleEndian.Uint16(oct8[4:6]))
	ow := int16(binary.LittleEndian.Uint16(oct8[6:8]))
	if ox != 0 || oy != 32767 || oz != 0 || ow != -32767 {
		t.Fatalf("oct8 unexpected: (%d,%d,%d,%d)", ox, oy, oz, ow)
	}

	// 3. QUATERNION stride 8: test all 4 dropped component slots c = 0,1,2,3.
	const maxQ = 32767
	quatBuf := make([]byte, 4*8)
	// Encode unit quaternion with largest component at slot c and small components elsewhere.
	for c := 0; c < 4; c++ {
		off := c * 8
		binary.LittleEndian.PutUint16(quatBuf[off+0:off+2], uint16(int16(0)))
		binary.LittleEndian.PutUint16(quatBuf[off+2:off+4], uint16(int16(0)))
		binary.LittleEndian.PutUint16(quatBuf[off+4:off+6], uint16(int16(0)))
		w := int16((maxQ &^ 3) | c)
		binary.LittleEndian.PutUint16(quatBuf[off+6:off+8], uint16(w))
	}
	ApplyMeshoptFilterQuaternion(quatBuf, 4, 8)
	for c := 0; c < 4; c++ {
		off := c * 8
		for j := 0; j < 4; j++ {
			got := int16(binary.LittleEndian.Uint16(quatBuf[off+j*2 : off+j*2+2]))
			want := int16(0)
			if j == c {
				want = 32767
			}
			if got != want {
				t.Fatalf("quat c=%d slot=%d: got %d, want %d", c, j, got, want)
			}
		}
	}

	// 4. EXPONENTIAL filter: test m * 2^e including exponents beyond ±100 (e.g. -120).
	expBuf := make([]byte, 16)
	packExp := func(e int8, m int32) uint32 {
		return (uint32(uint8(e)) << 24) | (uint32(m) & 0x00ffffff)
	}
	binary.LittleEndian.PutUint32(expBuf[0:4], packExp(-2, 6))     // 6 * 2^-2 = 1.5
	binary.LittleEndian.PutUint32(expBuf[4:8], packExp(3, -5))     // -5 * 2^3 = -40.0
	binary.LittleEndian.PutUint32(expBuf[8:12], packExp(0, 0))     // 0.0
	binary.LittleEndian.PutUint32(expBuf[12:16], packExp(-120, 1)) // 1 * 2^-120 (must not clamp to -100!)
	ApplyMeshoptFilterExponential(expBuf, 1, 16)
	f0 := math.Float32frombits(binary.LittleEndian.Uint32(expBuf[0:4]))
	f1 := math.Float32frombits(binary.LittleEndian.Uint32(expBuf[4:8]))
	f2 := math.Float32frombits(binary.LittleEndian.Uint32(expBuf[8:12]))
	f3 := math.Float32frombits(binary.LittleEndian.Uint32(expBuf[12:16]))
	wantF3 := float32(math.Ldexp(1, -120))
	if f0 != 1.5 || f1 != -40.0 || f2 != 0.0 || f3 != wantF3 {
		t.Fatalf("exp filter got (%v, %v, %v, %v), want (1.5, -40, 0, %v)", f0, f1, f2, f3, wantF3)
	}

	// 5. COLOR filter: YCoCg-R 4-byte (8-bit) and 8-byte (16-bit) round-trip.
	encodeColor := func(r, g, b, a float64, qbits int) (int, int, int, int) {
		q := func(v float64) int { return int(math.Floor(v*float64((int(1)<<qbits)-1) + 0.5)) }
		fr, fg, fb := q(r), q(g), q(b)
		fco := (fr - fb) / 2
		tmp := fb + fco
		fcg := (fg - tmp) / 2
		fy := tmp + fcg
		fa := (q(a) >> 1) | (1 << (qbits - 1))
		return fy, fco, fcg, fa
	}
	fy, fco, fcg, fa := encodeColor(1.0, 0.5, 0.25, 0.75, 8)
	col4 := []byte{byte(fy), byte(int8(fco)), byte(int8(fcg)), byte(fa)}
	ApplyMeshoptFilterColor(col4, 1, 4)
	if math.Abs(float64(col4[0])-255) > 2 || math.Abs(float64(col4[1])-128) > 2 ||
		math.Abs(float64(col4[2])-64) > 2 || math.Abs(float64(col4[3])-191) > 2 {
		t.Fatalf("color filter stride=4 unexpected: %v", col4)
	}
	fy16, fco16, fcg16, fa16 := encodeColor(0.8, 0.4, 0.2, 1.0, 12)
	col8 := make([]byte, 8)
	binary.LittleEndian.PutUint16(col8[0:2], uint16(fy16))
	binary.LittleEndian.PutUint16(col8[2:4], uint16(int16(fco16)))
	binary.LittleEndian.PutUint16(col8[4:6], uint16(int16(fcg16)))
	binary.LittleEndian.PutUint16(col8[6:8], uint16(fa16))
	ApplyMeshoptFilterColor(col8, 1, 8)
	r16 := binary.LittleEndian.Uint16(col8[0:2])
	g16 := binary.LittleEndian.Uint16(col8[2:4])
	b16 := binary.LittleEndian.Uint16(col8[4:6])
	a16 := binary.LittleEndian.Uint16(col8[6:8])
	if math.Abs(float64(r16)/65535.0-0.8) > 0.01 || math.Abs(float64(g16)/65535.0-0.4) > 0.01 ||
		math.Abs(float64(b16)/65535.0-0.2) > 0.01 || a16 != 65535 {
		t.Fatalf("color filter stride=8 unexpected: (%d,%d,%d,%d)", r16, g16, b16, a16)
	}
}

func TestMeshoptMalformedAndExtension(t *testing.T) {
	ext, err := ParseMeshoptBufferViewExt(json.RawMessage(`{"buffer":0,"byteOffset":4,"byteLength":64,"byteStride":12,"count":10,"mode":"ATTRIBUTES","filter":"NONE"}`))
	if err != nil || ext.Mode != "ATTRIBUTES" || ext.Count != 10 {
		t.Fatalf("ParseMeshoptBufferViewExt failed: %+v, %v", ext, err)
	}
	if _, err := ParseMeshoptBufferViewExt(json.RawMessage(`{"buffer":-1,"byteStride":4,"count":1}`)); err == nil {
		t.Fatal("expected error for negative buffer index")
	}

	cases := []struct {
		name   string
		src    []byte
		count  int
		stride int
		mode   string
		filter string
	}{
		{"empty vertex", nil, 4, 4, "ATTRIBUTES", ""},
		{"bad vertex header", []byte{0x90, 0, 0, 0}, 1, 4, "ATTRIBUTES", ""},
		{"unsupported vertex version", append([]byte{0xa2}, make([]byte, 40)...), 1, 4, "ATTRIBUTES", ""},
		{"bad index header", append([]byte{0xc0}, make([]byte, 20)...), 3, 2, "TRIANGLES", ""},
		{"non-multiple-of-3 triangles", append([]byte{0xe0}, make([]byte, 20)...), 4, 2, "TRIANGLES", ""},
		{"bad sequence header", append([]byte{0xb0}, make([]byte, 10)...), 2, 2, "INDICES", ""},
		{"unknown mode", []byte{0xa0}, 1, 4, "UNKNOWN", ""},
		{"unknown filter", encodeTestMeshoptVertexBuffer(make([]byte, 4), 1, 4, 0, nil, nil), 1, 4, "ATTRIBUTES", "BOGUS"},
		{"filter on TRIANGLES rejected", encodeTestMeshoptIndexBuffer([]uint32{0, 1, 2}, 1), 3, 4, "TRIANGLES", "OCTAHEDRAL"},
		{"filter on INDICES rejected", encodeTestMeshoptIndexSequence([]uint32{0, 1, 2}, 1), 3, 4, "INDICES", "EXPONENTIAL"},
		{"COLOR bad stride", encodeTestMeshoptVertexBuffer(make([]byte, 12), 1, 12, 0, nil, nil), 1, 12, "ATTRIBUTES", "COLOR"},
	}
	for _, tc := range cases {
		if _, err := DecodeMeshoptBufferView(tc.src, tc.count, tc.stride, tc.mode, tc.filter); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

// --- KTX2 test builder & tests ---

func buildTestKTX2(vkFormat, width, height, supercomp uint32, colorModel uint8, level0Payload []byte, sgd []byte) []byte {
	var compressed []byte
	uncompressedLen := uint64(len(level0Payload))
	if supercomp == KTX2SupercompressionZlib {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write(level0Payload)
		_ = zw.Close()
		compressed = buf.Bytes()
	} else {
		compressed = level0Payload
	}

	// Build a minimal valid 28-byte DFD block (4 byte totalSize + 24 byte basic descriptor).
	dfd := make([]byte, 28)
	binary.LittleEndian.PutUint32(dfd[0:4], 28)
	dfd[12] = colorModel
	dfd[13] = 1 // BT.709 primaries
	dfd[14] = 2 // sRGB transfer

	headerSize := ktx2HeaderSize
	levelIndexSize := ktx2LevelEntrySize
	dfdOffset := uint32(headerSize + levelIndexSize)
	sgdOffset := uint64(dfdOffset) + uint64(len(dfd))
	level0Offset := sgdOffset + uint64(len(sgd))

	out := make([]byte, level0Offset+uint64(len(compressed)))
	copy(out[0:12], ktx2Magic[:])
	binary.LittleEndian.PutUint32(out[12:16], vkFormat)
	binary.LittleEndian.PutUint32(out[16:20], 1) // typeSize
	binary.LittleEndian.PutUint32(out[20:24], width)
	binary.LittleEndian.PutUint32(out[24:28], height)
	binary.LittleEndian.PutUint32(out[28:32], 0) // pixelDepth
	binary.LittleEndian.PutUint32(out[32:36], 0) // layerCount
	binary.LittleEndian.PutUint32(out[36:40], 1) // faceCount
	binary.LittleEndian.PutUint32(out[40:44], 1) // levelCount
	binary.LittleEndian.PutUint32(out[44:48], supercomp)
	binary.LittleEndian.PutUint32(out[48:52], dfdOffset)
	binary.LittleEndian.PutUint32(out[52:56], uint32(len(dfd)))
	if len(sgd) > 0 {
		binary.LittleEndian.PutUint64(out[64:72], sgdOffset)
		binary.LittleEndian.PutUint64(out[72:80], uint64(len(sgd)))
	}

	// Level 0 index entry at offset 80.
	binary.LittleEndian.PutUint64(out[80:88], level0Offset)
	binary.LittleEndian.PutUint64(out[88:96], uint64(len(compressed)))
	binary.LittleEndian.PutUint64(out[96:104], uncompressedLen)

	copy(out[dfdOffset:], dfd)
	if len(sgd) > 0 {
		copy(out[sgdOffset:], sgd)
	}
	copy(out[level0Offset:], compressed)
	return out
}

func TestKTX2UncompressedAndZlib(t *testing.T) {
	tests := []struct {
		name   string
		format uint32
		raw    []byte
		want   []color.NRGBA
	}{
		{
			name:   "RGBA8_UNORM_straight_alpha",
			format: VKFormatR8G8B8A8UNorm,
			raw:    []byte{10, 20, 30, 0, 200, 150, 100, 128}, // A=0 must preserve RGB!
			want:   []color.NRGBA{{10, 20, 30, 0}, {200, 150, 100, 128}},
		},
		{
			name:   "RGBA8_SRGB",
			format: VKFormatR8G8B8A8SRGB,
			raw:    []byte{1, 2, 3, 4, 5, 6, 7, 8},
			want:   []color.NRGBA{{1, 2, 3, 4}, {5, 6, 7, 8}},
		},
		{
			name:   "RGB8_UNORM",
			format: VKFormatR8G8B8UNorm,
			raw:    []byte{11, 22, 33, 44, 55, 66},
			want:   []color.NRGBA{{11, 22, 33, 255}, {44, 55, 66, 255}},
		},
		{
			name:   "RGB8_SRGB",
			format: VKFormatR8G8B8SRGB,
			raw:    []byte{77, 88, 99, 100, 110, 120},
			want:   []color.NRGBA{{77, 88, 99, 255}, {100, 110, 120, 255}},
		},
		{
			name:   "BGRA8_UNORM",
			format: VKFormatB8G8R8A8UNorm,
			raw:    []byte{30, 20, 10, 40, 100, 150, 200, 250},
			want:   []color.NRGBA{{10, 20, 30, 40}, {200, 150, 100, 250}},
		},
		{
			name:   "BGRA8_SRGB",
			format: VKFormatB8G8R8A8SRGB,
			raw:    []byte{3, 2, 1, 4, 7, 6, 5, 8},
			want:   []color.NRGBA{{1, 2, 3, 4}, {5, 6, 7, 8}},
		},
		{
			name:   "R8_UNORM_Vulkan_default",
			format: VKFormatR8UNorm,
			raw:    []byte{128, 255},
			want:   []color.NRGBA{{128, 0, 0, 255}, {255, 0, 0, 255}},
		},
		{
			name:   "R8G8_UNORM_Vulkan_default",
			format: VKFormatR8G8UNorm,
			raw:    []byte{12, 34, 56, 78},
			want:   []color.NRGBA{{12, 34, 0, 255}, {56, 78, 0, 255}},
		},
	}

	for _, tc := range tests {
		for _, supercomp := range []uint32{KTX2SupercompressionNone, KTX2SupercompressionZlib} {
			ktx := buildTestKTX2(tc.format, 2, 1, supercomp, KTX2ColorModelRGBSDA, tc.raw, nil)
			if !IsKTX2(ktx) {
				t.Fatalf("%s: IsKTX2 returned false", tc.name)
			}
			img, err := DecodeKTX2(ktx)
			if err != nil {
				t.Fatalf("%s (supercomp=%d) DecodeKTX2 failed: %v", tc.name, supercomp, err)
			}
			if img.Bounds().Dx() != 2 || img.Bounds().Dy() != 1 {
				t.Fatalf("%s: unexpected bounds %v", tc.name, img.Bounds())
			}
			for x, want := range tc.want {
				got := img.NRGBAAt(x, 0)
				if got != want {
					t.Fatalf("%s (supercomp=%d) pixel %d: got %+v, want %+v", tc.name, supercomp, x, got, want)
				}
			}
		}
	}

	// Verify KHR_DF_FLAG_ALPHA_PREMULTIPLIED (DFDFlags & 1) unpremultiplies to straight alpha.
	premul := buildTestKTX2(VKFormatR8G8B8A8UNorm, 1, 1, KTX2SupercompressionNone, KTX2ColorModelRGBSDA, []byte{64, 32, 0, 128}, nil)
	dfdOff := binary.LittleEndian.Uint32(premul[48:52])
	premul[dfdOff+15] = 1 // KHR_DF_FLAG_ALPHA_PREMULTIPLIED
	img, err := DecodeKTX2(premul)
	if err != nil {
		t.Fatalf("premultiplied KTX2 decode failed: %v", err)
	}
	got := img.NRGBAAt(0, 0)
	if math.Abs(float64(got.R)-128) > 1 || math.Abs(float64(got.G)-64) > 1 || got.B != 0 || got.A != 128 {
		t.Fatalf("premultiplied KTX2 unpremultiply got %+v, want ~(128,64,0,128)", got)
	}
}

func TestKTX2BasisLZAndUASTCAndCustomTranscoder(t *testing.T) {
	defer RegisterKTX2Transcoder(nil)
	RegisterKTX2Transcoder(nil)

	basisLZ := buildTestKTX2(VKFormatUndefined, 4, 4, KTX2SupercompressionBasisLZ, KTX2ColorModelETC1S, []byte{1, 2, 3, 4}, []byte{9, 8, 7})
	uastc := buildTestKTX2(VKFormatUndefined, 4, 4, KTX2SupercompressionNone, KTX2ColorModelUASTC, []byte{5, 6, 7, 8}, nil)
	zstd := buildTestKTX2(VKFormatUndefined, 4, 4, KTX2SupercompressionZstd, KTX2ColorModelUASTC, []byte{9, 10, 11}, nil)

	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"BasisLZ", basisLZ, "BasisLZ"},
		{"UASTC", uastc, "UASTC"},
		{"Zstd", zstd, "Zstd"},
	} {
		_, err := DecodeKTX2(tc.data)
		if !errors.Is(err, ErrUnsupportedCompression) {
			t.Fatalf("%s: expected ErrUnsupportedCompression, got %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: expected error mentioning %q, got %v", tc.name, tc.want, err)
		}
	}

	// Register custom transcoder and verify header/DFD/SGD/level0 delivery.
	called := 0
	RegisterKTX2Transcoder(func(hdr KTX2Header, level0 []byte) (*image.NRGBA, error) {
		called++
		if hdr.PixelWidth != 4 || hdr.PixelHeight != 4 {
			t.Errorf("unexpected dimensions %dx%d", hdr.PixelWidth, hdr.PixelHeight)
		}
		if hdr.SupercompressionScheme == KTX2SupercompressionBasisLZ {
			if !bytes.Equal(hdr.SGD, []byte{9, 8, 7}) || !bytes.Equal(level0, []byte{1, 2, 3, 4}) {
				t.Errorf("unexpected BasisLZ SGD=%v level0=%v", hdr.SGD, level0)
			}
		}
		img := image.NewNRGBA(image.Rect(0, 0, int(hdr.PixelWidth), int(hdr.PixelHeight)))
		img.SetNRGBA(0, 0, color.NRGBA{R: 0xAA, G: 0xBB, B: 0xCC, A: 0xFF})
		return img, nil
	})

	for _, payload := range [][]byte{basisLZ, uastc, zstd} {
		img, err := DecodeKTX2(payload)
		if err != nil {
			t.Fatalf("custom transcoder failed: %v", err)
		}
		if img.NRGBAAt(0, 0) != (color.NRGBA{0xAA, 0xBB, 0xCC, 0xFF}) {
			t.Fatalf("unexpected custom transcoder pixel: %+v", img.NRGBAAt(0, 0))
		}
	}
	if called != 3 {
		t.Fatalf("expected custom transcoder to be called 3 times, got %d", called)
	}

	// Custom transcoder returning nil or wrong dimensions must be rejected.
	RegisterKTX2Transcoder(func(hdr KTX2Header, level0 []byte) (*image.NRGBA, error) {
		return nil, nil
	})
	if _, err := DecodeKTX2(uastc); err == nil {
		t.Fatal("expected error when KTX2 transcoder returns nil image")
	}
	RegisterKTX2Transcoder(func(hdr KTX2Header, level0 []byte) (*image.NRGBA, error) {
		return image.NewNRGBA(image.Rect(0, 0, 2, 2)), nil
	})
	if _, err := DecodeKTX2(uastc); err == nil {
		t.Fatal("expected error when KTX2 transcoder returns mismatched dimensions")
	}
}

func TestKTX2MalformedAndExtension(t *testing.T) {
	ext, err := ParseTextureBasisUExt(json.RawMessage(`{"source":3}`))
	if err != nil || ext.Source == nil || *ext.Source != 3 {
		t.Fatalf("ParseTextureBasisUExt failed: %+v, %v", ext, err)
	}

	// Image bomb guard (> maxImageDim).
	bomb := buildTestKTX2(VKFormatR8G8B8A8UNorm, maxImageDim+1, 1, KTX2SupercompressionNone, KTX2ColorModelRGBSDA, make([]byte, 4), nil)
	if _, err := DecodeKTX2(bomb); err == nil {
		t.Fatal("expected image bomb error for width > maxImageDim")
	}

	// Reject unsupported LayerCount > 1, FaceCount > 1, PixelDepth > 1.
	for _, tc := range []struct {
		name string
		off  int
		val  uint32
	}{
		{"PixelDepth=2", 28, 2},
		{"LayerCount=2", 32, 2},
		{"FaceCount=6", 36, 6},
	} {
		k := buildTestKTX2(VKFormatR8G8B8A8UNorm, 1, 1, KTX2SupercompressionNone, KTX2ColorModelRGBSDA, make([]byte, 4), nil)
		binary.LittleEndian.PutUint32(k[tc.off:tc.off+4], tc.val)
		if _, err := DecodeKTX2(k); err == nil {
			t.Fatalf("expected error for KTX2 %s", tc.name)
		}
	}

	// Reject native 2D payload with mismatched exact byte length (trailing garbage).
	extra := buildTestKTX2(VKFormatR8G8B8A8UNorm, 1, 1, KTX2SupercompressionNone, KTX2ColorModelRGBSDA, make([]byte, 8), nil)
	if _, err := DecodeKTX2(extra); err == nil {
		t.Fatal("expected error for KTX2 level 0 length mismatch")
	}

	// Bound Zlib when UncompressedByteLength == 0 by w*h*16 (not 256 MiB for a 1x1 texture!).
	zBomb := buildTestKTX2(VKFormatR8G8B8A8UNorm, 1, 1, KTX2SupercompressionZlib, KTX2ColorModelRGBSDA, make([]byte, 64), nil)
	binary.LittleEndian.PutUint64(zBomb[96:104], 0) // UncompressedByteLength = 0
	if _, err := DecodeKTX2(zBomb); err == nil {
		t.Fatal("expected error for 1x1 KTX2 zlib stream inflating > 16 bytes with UncompressedByteLength=0")
	}

	// Bad magic / truncated.
	if IsKTX2([]byte("NOT_KTX2")) {
		t.Fatal("IsKTX2 returned true for invalid data")
	}
	if _, err := DecodeKTX2([]byte("short")); err == nil {
		t.Fatal("expected error for truncated KTX2")
	}
}

// --- Draco tests ---

func buildTestDracoHeader(major, minor, encType, encMethod uint8, flags uint16) []byte {
	hdr := make([]byte, dracoHeaderSize)
	copy(hdr[0:5], dracoMagic[:])
	hdr[5] = major
	hdr[6] = minor
	hdr[7] = encType
	hdr[8] = encMethod
	binary.LittleEndian.PutUint16(hdr[9:11], flags)
	return hdr
}

func TestDracoHeaderAndEdgebreakerUnsupported(t *testing.T) {
	defer RegisterDracoDecoder(nil)
	RegisterDracoDecoder(nil)

	ext, err := ParseDracoPrimitiveExt(json.RawMessage(`{"bufferView":2,"attributes":{"POSITION":0,"NORMAL":1}}`))
	if err != nil || ext.BufferView != 2 || ext.Attributes["POSITION"] != 0 || ext.Attributes["NORMAL"] != 1 {
		t.Fatalf("ParseDracoPrimitiveExt failed: %+v, %v", ext, err)
	}

	eb := buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodEdgebreaker, 0)
	if !IsDraco(eb) {
		t.Fatal("IsDraco returned false for valid header")
	}
	hdr, err := ParseDracoHeader(eb)
	if err != nil || hdr.MajorVersion != 2 || hdr.MinorVersion != 2 || hdr.EncoderMethod != DracoMethodEdgebreaker {
		t.Fatalf("ParseDracoHeader unexpected: %+v, %v", hdr, err)
	}

	_, err = DecodeDraco(eb, ext.Attributes)
	if !errors.Is(err, ErrUnsupportedCompression) {
		t.Fatalf("expected ErrUnsupportedCompression on unregistered edgebreaker, got %v", err)
	}
	if !strings.Contains(err.Error(), "edgebreaker v2.2") {
		t.Fatalf("expected descriptive edgebreaker error, got %v", err)
	}

	// Malformed headers.
	if _, err := ParseDracoHeader([]byte("DRAC")); err == nil {
		t.Fatal("expected error for short Draco header")
	}
	if _, err := ParseDracoHeader([]byte("NOPE1234567")); err == nil {
		t.Fatal("expected error for invalid Draco magic")
	}
}

func TestDracoCustomDecoderHook(t *testing.T) {
	defer RegisterDracoDecoder(nil)

	eb := append(buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodEdgebreaker, 0), 0xDE, 0xAD)
	attrs := map[string]int{"POSITION": 0, "TEXCOORD_0": 1}

	RegisterDracoDecoder(func(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error) {
		if !bytes.Equal(bitstream, eb) {
			t.Errorf("unexpected bitstream passed to DracoDecoder")
		}
		if attrIDs["POSITION"] != 0 || attrIDs["TEXCOORD_0"] != 1 {
			t.Errorf("unexpected attrIDs: %v", attrIDs)
		}
		return &DracoMesh{
			Positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}},
			UVs:       [][2]float32{{0, 0}, {1, 0}, {0, 1}},
			Indices:   []uint32{0, 1, 2},
		}, nil
	})

	mesh, err := DecodeDraco(eb, attrs)
	if err != nil {
		t.Fatalf("DecodeDraco with custom hook failed: %v", err)
	}
	if len(mesh.Positions) != 3 || len(mesh.Indices) != 3 || mesh.Positions[1] != [3]float32{1, 0, 0} {
		t.Fatalf("unexpected decoded DracoMesh: %+v", mesh)
	}

	// Custom hook returning (nil, nil) must be rejected.
	RegisterDracoDecoder(func(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error) {
		return nil, nil
	})
	if _, err := DecodeDraco(eb, attrs); err == nil {
		t.Fatal("expected error for (nil, nil) custom Draco hook return")
	}

	// Custom hook returning out-of-bounds index must be rejected.
	RegisterDracoDecoder(func(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error) {
		return &DracoMesh{
			Positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}},
			Indices:   []uint32{0, 1, 3},
		}, nil
	})
	if _, err := DecodeDraco(eb, attrs); err == nil {
		t.Fatal("expected error for out-of-bounds index from custom Draco hook")
	}

	// Custom hook returning len(Indices)%3 != 0 must be rejected.
	RegisterDracoDecoder(func(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error) {
		return &DracoMesh{
			Positions: [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}},
			Indices:   []uint32{0, 1},
		}, nil
	})
	if _, err := DecodeDraco(eb, attrs); err == nil {
		t.Fatal("expected error for non-multiple-of-3 indices from custom Draco hook")
	}
}

func TestDracoSequentialPureGo(t *testing.T) {
	defer RegisterDracoDecoder(nil)
	RegisterDracoDecoder(nil)

	// Build a valid Draco v2.2 Sequential uncompressed mesh with 1 triangle (3 vertices)
	// carrying POSITION (float32x3), NORMAL (float32x3), TEXCOORD_0 (float32x2),
	// JOINTS_0 (uint16x4), WEIGHTS_0 (float32x4).
	// Note: Per Draco spec, sequential bitstreams do NOT include Edgebreaker's 3-byte
	// (dataID, decType, traversalMethod) header per attribute decoder.
	buf := buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodSequential, 0)
	buf = encodeTestVByte(buf, 1) // numFaces = 1
	buf = encodeTestVByte(buf, 3) // numPoints = 3
	buf = append(buf, dracoSeqConnUncompressed)
	buf = append(buf, 0, 1, 2)    // 3 uint8 indices (since numPoints < 256)
	buf = append(buf, 1)          // numAttrDecoders = 1
	buf = encodeTestVByte(buf, 5) // numAttrs = 5

	// Attribute descriptors: (attType, dataType, numComp, normalized, uniqueID)
	addAttr := func(attType, dataType, numComp, norm uint8, uid uint32) {
		buf = append(buf, attType, dataType, numComp, norm)
		buf = encodeTestVByte(buf, uid)
	}
	addAttr(0, dracoDTFloat32, 3, 0, 10) // POSITION
	addAttr(1, dracoDTFloat32, 3, 0, 11) // NORMAL
	addAttr(3, dracoDTFloat32, 2, 0, 12) // TEXCOORD_0
	addAttr(4, dracoDTUInt16, 4, 0, 13)  // JOINTS_0
	addAttr(4, dracoDTFloat32, 4, 0, 14) // WEIGHTS_0

	// Sequential attribute decoder types: all 0 (generic/direct).
	buf = append(buf, 0, 0, 0, 0, 0)

	appendF32 := func(vals ...float32) {
		var tmp [4]byte
		for _, v := range vals {
			binary.LittleEndian.PutUint32(tmp[:], math.Float32bits(v))
			buf = append(buf, tmp[:]...)
		}
	}
	appendU16 := func(vals ...uint16) {
		var tmp [2]byte
		for _, v := range vals {
			binary.LittleEndian.PutUint16(tmp[:], v)
			buf = append(buf, tmp[:]...)
		}
	}

	// Payloads for 3 vertices.
	appendF32(0, 0, 0, 1, 0, 0, 0, 1, 0)                    // POSITION
	appendF32(0, 0, 1, 0, 0, 1, 0, 0, 1)                    // NORMAL
	appendF32(0, 0, 1, 0, 0, 1)                             // TEXCOORD_0
	appendU16(0, 1, 2, 3, 1, 2, 3, 4, 2, 3, 4, 5)           // JOINTS_0
	appendF32(1, 0, 0, 0, 0.5, 0.5, 0, 0, 0, 0, 0.25, 0.75) // WEIGHTS_0

	attrIDs := map[string]int{
		"POSITION":   10,
		"NORMAL":     11,
		"TEXCOORD_0": 12,
		"JOINTS_0":   13,
		"WEIGHTS_0":  14,
	}

	mesh, err := DecodeDraco(buf, attrIDs)
	if err != nil {
		t.Fatalf("DecodeDraco sequential failed: %v", err)
	}
	if len(mesh.Indices) != 3 || mesh.Indices[0] != 0 || mesh.Indices[1] != 1 || mesh.Indices[2] != 2 {
		t.Fatalf("unexpected indices: %v", mesh.Indices)
	}
	if len(mesh.Positions) != 3 || mesh.Positions[2] != [3]float32{0, 1, 0} {
		t.Fatalf("unexpected positions: %v", mesh.Positions)
	}
	if len(mesh.Normals) != 3 || mesh.Normals[0] != [3]float32{0, 0, 1} {
		t.Fatalf("unexpected normals: %v", mesh.Normals)
	}
	if len(mesh.UVs) != 3 || mesh.UVs[1] != [2]float32{1, 0} {
		t.Fatalf("unexpected UVs: %v", mesh.UVs)
	}
	if len(mesh.Joints) != 3 || mesh.Joints[1] != [4]uint16{1, 2, 3, 4} {
		t.Fatalf("unexpected joints: %v", mesh.Joints)
	}
	if len(mesh.Weights) != 3 || mesh.Weights[2] != [4]float32{0, 0, 0.25, 0.75} {
		t.Fatalf("unexpected weights: %v", mesh.Weights)
	}

	// Sequential point cloud uses fixed little-endian int32 point count.
	pc := buildTestDracoHeader(2, 3, DracoEncoderPointCloud, DracoMethodSequential, 0)
	pc = binary.LittleEndian.AppendUint32(pc, 2) // 2 points (fixed int32)
	pc = append(pc, 1)                           // numAttrDecoders = 1
	pc = encodeTestVByte(pc, 1)                  // numAttrs = 1
	pc = append(pc, 0, dracoDTFloat32, 3, 0)     // POSITION
	pc = encodeTestVByte(pc, 0)                  // uid = 0
	pc = append(pc, 0)                           // seqType = generic
	for _, f := range []float32{1, 2, 3, 4, 5, 6} {
		pc = binary.LittleEndian.AppendUint32(pc, math.Float32bits(f))
	}
	pcMesh, err := DecodeDraco(pc, map[string]int{"POSITION": 0})
	if err != nil {
		t.Fatalf("DecodeDraco sequential point cloud failed: %v", err)
	}
	if len(pcMesh.Positions) != 2 || pcMesh.Positions[1] != [3]float32{4, 5, 6} {
		t.Fatalf("unexpected point cloud positions: %v", pcMesh.Positions)
	}

	// Out-of-bounds index in sequential mesh must be rejected.
	oob := buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodSequential, 0)
	oob = encodeTestVByte(oob, 1)                        // numFaces = 1
	oob = encodeTestVByte(oob, 3)                        // numPoints = 3
	oob = append(oob, dracoSeqConnUncompressed, 0, 1, 9) // index 9 >= 3
	oob = append(oob, 0)                                 // numAttrDecoders = 0
	if _, err := DecodeDraco(oob, nil); err == nil {
		t.Fatal("expected error for out-of-bounds index in Draco sequential mesh")
	}

	// Unsupported Draco sequential version must return wrapped ErrUnsupportedCompression.
	badVer := buildTestDracoHeader(2, 1, DracoEncoderTriangularMesh, DracoMethodSequential, 0)
	if _, err := DecodeDraco(badVer, attrIDs); !errors.Is(err, ErrUnsupportedCompression) {
		t.Fatalf("expected ErrUnsupportedCompression for Draco v2.1 sequential, got %v", err)
	}

	// Sequential compressed connectivity must return wrapped ErrUnsupportedCompression.
	comp := buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodSequential, 0)
	comp = encodeTestVByte(comp, 1)
	comp = encodeTestVByte(comp, 3)
	comp = append(comp, dracoSeqConnCompressed)
	if _, err := DecodeDraco(comp, attrIDs); !errors.Is(err, ErrUnsupportedCompression) {
		t.Fatalf("expected ErrUnsupportedCompression for sequential compressed connectivity, got %v", err)
	}
}

// --- Fuzz tests ---

func FuzzDecodeMeshopt(f *testing.F) {
	v0 := encodeTestMeshoptVertexBuffer(make([]byte, 16*12), 16, 12, 0, nil, nil)
	v1 := encodeTestMeshoptVertexBuffer(make([]byte, 16*8), 16, 8, 1, nil, []byte{0x01, 0x22})
	tri := encodeTestMeshoptIndexBuffer([]uint32{0, 1, 2, 2, 1, 3}, 1)
	seq := encodeTestMeshoptIndexSequence([]uint32{0, 5, 1, 6, 2, 7}, 0)

	f.Add(v0, uint8(0), uint8(16), uint8(12), uint8(0))
	f.Add(v1, uint8(0), uint8(16), uint8(8), uint8(2))
	f.Add(tri, uint8(1), uint8(6), uint8(4), uint8(0))
	f.Add(seq, uint8(2), uint8(6), uint8(2), uint8(0))

	modes := []string{"ATTRIBUTES", "TRIANGLES", "INDICES"}
	filters := []string{"NONE", "OCTAHEDRAL", "QUATERNION", "EXPONENTIAL", "COLOR"}

	f.Fuzz(func(t *testing.T, data []byte, modeSel, countRaw, strideRaw, filterSel uint8) {
		mode := modes[int(modeSel)%len(modes)]
		filter := filters[int(filterSel)%len(filters)]
		count := int(countRaw)
		var stride int
		if mode == "ATTRIBUTES" {
			stride = (int(strideRaw%16) + 1) * 4
		} else {
			if strideRaw&1 == 0 {
				stride = 2
			} else {
				stride = 4
			}
			if mode == "TRIANGLES" {
				count = (count / 3) * 3
			}
		}
		_, _ = DecodeMeshoptBufferView(data, count, stride, mode, filter)
	})
}

func FuzzDecodeKTX2(f *testing.F) {
	f.Add(buildTestKTX2(VKFormatR8G8B8A8UNorm, 2, 2, KTX2SupercompressionNone, KTX2ColorModelRGBSDA, make([]byte, 16), nil))
	f.Add(buildTestKTX2(VKFormatR8G8B8UNorm, 2, 2, KTX2SupercompressionZlib, KTX2ColorModelRGBSDA, make([]byte, 12), nil))
	f.Add(buildTestKTX2(VKFormatUndefined, 4, 4, KTX2SupercompressionBasisLZ, KTX2ColorModelETC1S, []byte{1, 2, 3}, []byte{4, 5}))

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodeKTX2(data)
	})
}

func FuzzDecodeDraco(f *testing.F) {
	// Seed 1: valid sequential triangular mesh.
	mesh := buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodSequential, 0)
	mesh = encodeTestVByte(mesh, 1)
	mesh = encodeTestVByte(mesh, 3)
	mesh = append(mesh, dracoSeqConnUncompressed, 0, 1, 2, 1)
	mesh = encodeTestVByte(mesh, 1)
	mesh = append(mesh, 0, dracoDTFloat32, 3, 0)
	mesh = encodeTestVByte(mesh, 0)
	mesh = append(mesh, 0)
	mesh = append(mesh, make([]byte, 3*3*4)...)
	f.Add(mesh)

	// Seed 2: valid sequential point cloud.
	pc := buildTestDracoHeader(2, 3, DracoEncoderPointCloud, DracoMethodSequential, 0)
	pc = binary.LittleEndian.AppendUint32(pc, 1)
	pc = append(pc, 1)
	pc = encodeTestVByte(pc, 1)
	pc = append(pc, 0, dracoDTFloat32, 3, 0)
	pc = encodeTestVByte(pc, 0)
	pc = append(pc, 0)
	pc = append(pc, make([]byte, 12)...)
	f.Add(pc)

	// Seed 3: edgebreaker header.
	f.Add(buildTestDracoHeader(2, 2, DracoEncoderTriangularMesh, DracoMethodEdgebreaker, 0))

	attrIDs := map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := DecodeDraco(data, attrIDs)
		if err != nil {
			return
		}
		if m == nil {
			t.Fatal("DecodeDraco returned nil mesh with nil error")
		}
		if len(m.Indices)%3 != 0 {
			t.Fatalf("DecodeDraco returned %d indices (not multiple of 3)", len(m.Indices))
		}
	})
}

// --- GLB parser, security, memory-budget, sparse & texture tests ---

func buildRawGLB(chunks []struct {
	typ  uint32
	data []byte
}) []byte {
	total := 12
	for _, c := range chunks {
		total += 8 + len(c.data)
	}
	out := make([]byte, 0, total)
	out = binary.LittleEndian.AppendUint32(out, glbMagic)
	out = binary.LittleEndian.AppendUint32(out, glbVersion2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	for _, c := range chunks {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(c.data)))
		out = binary.LittleEndian.AppendUint32(out, c.typ)
		out = append(out, c.data...)
	}
	return out
}

func padGLBJSON(raw []byte) []byte {
	out := append([]byte(nil), raw...)
	for len(out)%4 != 0 {
		out = append(out, 0x20)
	}
	return out
}

func padGLBBIN(raw []byte) []byte {
	out := append([]byte(nil), raw...)
	for len(out)%4 != 0 {
		out = append(out, 0)
	}
	return out
}

func TestGLBContainerChunkAndHeaderValidation(t *testing.T) {
	validJSON := padGLBJSON([]byte(`{"asset":{"version":"2.0"}}`))
	validBIN := padGLBBIN([]byte{1, 2, 3, 4})
	unknownChunk := padGLBBIN([]byte{0xDE, 0xAD, 0xBE, 0xEF})

	// Valid: JSON + BIN + unknown trailing chunk.
	glb := buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{
		{glbChunkJSON, validJSON},
		{glbChunkBIN, validBIN},
		{0x58545241, unknownChunk}, // "XTRA"
	})
	if _, err := parseGLB(glb); err != nil {
		t.Fatalf("expected valid GLB with trailing unknown chunk to succeed, got: %v", err)
	}

	// Reject BIN before JSON.
	binFirst := buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{
		{glbChunkBIN, validBIN},
		{glbChunkJSON, validJSON},
	})
	if _, err := parseGLB(binFirst); err == nil {
		t.Fatal("expected error for BIN chunk before JSON chunk")
	}

	// Reject duplicate BIN chunks.
	dupBIN := buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{
		{glbChunkJSON, validJSON},
		{glbChunkBIN, validBIN},
		{glbChunkBIN, validBIN},
	})
	if _, err := parseGLB(dupBIN); err == nil {
		t.Fatal("expected error for duplicate BIN chunk")
	}

	// Reject unaligned chunk length.
	unaligned := buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{
		{glbChunkJSON, []byte(`{"asset":{"version":"2.0"}}`)}, // 27 bytes, not multiple of 4
	})
	if _, err := parseGLB(unaligned); err == nil {
		t.Fatal("expected error for non-4-byte-aligned GLB chunk")
	}

	// Asset version validation.
	for _, badVer := range []string{"1.0", "3.0", "2.x", "2."} {
		j := padGLBJSON([]byte(`{"asset":{"version":"` + badVer + `"}}`))
		g := buildRawGLB([]struct {
			typ  uint32
			data []byte
		}{{glbChunkJSON, j}})
		if _, err := parseGLB(g); err == nil {
			t.Fatalf("expected error for asset.version=%q", badVer)
		}
	}
	for _, goodVer := range []string{"2.0", "2.1"} {
		j := padGLBJSON([]byte(`{"asset":{"version":"` + goodVer + `"}}`))
		g := buildRawGLB([]struct {
			typ  uint32
			data []byte
		}{{glbChunkJSON, j}})
		if _, err := parseGLB(g); err != nil {
			t.Fatalf("expected asset.version=%q to succeed, got: %v", goodVer, err)
		}
	}

	// extensionsRequired validation.
	reqBad := padGLBJSON([]byte(`{"asset":{"version":"2.0"},"extensionsRequired":["EXT_unsupported_mystery"]}`))
	if _, err := parseGLB(buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{{glbChunkJSON, reqBad}})); err == nil {
		t.Fatal("expected error for unsupported extensionsRequired")
	}

	reqGood := padGLBJSON([]byte(`{"asset":{"version":"2.0"},"extensionsRequired":["VRMC_vrm","EXT_meshopt_compression","EXT_texture_webp","KHR_materials_unlit"]}`))
	if _, err := parseGLB(buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{{glbChunkJSON, reqGood}})); err != nil {
		t.Fatalf("expected supported extensionsRequired to succeed, got: %v", err)
	}
}

func TestGLBMeshoptFallbackBuffer(t *testing.T) {
	// Buffer 0 holds real meshopt-compressed bytes; Buffer 1 is a URI-less meshopt fallback buffer.
	rawVerts := make([]byte, 16*4)
	for i := range rawVerts {
		rawVerts[i] = byte(i * 3)
	}
	enc := encodeTestMeshoptVertexBuffer(rawVerts, 16, 4, 1, rawVerts[:4], []byte{0})
	bin := padGLBBIN(enc)

	root := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsRequired": []string{"EXT_meshopt_compression"},
		"buffers": []map[string]any{
			{"byteLength": len(enc)},
			{
				"byteLength": len(rawVerts),
				"extensions": map[string]any{
					"EXT_meshopt_compression": map[string]any{"fallback": true},
				},
			},
		},
		"bufferViews": []map[string]any{
			{
				"buffer":     1,
				"byteOffset": 0,
				"byteLength": len(rawVerts),
				"byteStride": 4,
				"extensions": map[string]any{
					"EXT_meshopt_compression": map[string]any{
						"buffer":     0,
						"byteOffset": 0,
						"byteLength": len(enc),
						"byteStride": 4,
						"count":      16,
						"mode":       "ATTRIBUTES",
					},
				},
			},
			{
				// Ordinary non-meshopt view pointing to fallback buffer 1 MUST fail on read.
				"buffer":     1,
				"byteOffset": 0,
				"byteLength": 4,
			},
		},
	}
	jBytes, _ := json.Marshal(root)
	glb := buildRawGLB([]struct {
		typ  uint32
		data []byte
	}{
		{glbChunkJSON, padGLBJSON(jBytes)},
		{glbChunkBIN, bin},
	})

	doc, err := parseGLB(glb)
	if err != nil {
		t.Fatalf("parseGLB with meshopt fallback buffer failed: %v", err)
	}
	got, _, err := doc.bufferViewSlice(0)
	if err != nil {
		t.Fatalf("bufferViewSlice(0) failed: %v", err)
	}
	if !bytes.Equal(got, rawVerts) {
		t.Fatal("meshopt view backed by fallback buffer decoded wrong bytes")
	}
	if _, _, err := doc.bufferViewSlice(1); err == nil {
		t.Fatal("expected error reading non-meshopt bufferView backed by fallback buffer")
	}
}

func TestGLBAccessorBudgetCacheStrideAndSparse(t *testing.T) {
	// Build a small GLB document directly for accessor validation tests.
	var bin []byte
	// Base buffer: 4 uint32 values [10, 20, 30, 40]
	for _, v := range []uint32{10, 20, 30, 40} {
		bin = binary.LittleEndian.AppendUint32(bin, v)
	}
	// Sparse indices (uint8): [1, 3] at offset 16
	bin = append(bin, 1, 3, 0, 0)
	// Sparse uint32 values: [111, 333] at offset 20
	bin = binary.LittleEndian.AppendUint32(bin, 111)
	bin = binary.LittleEndian.AppendUint32(bin, 333)
	// Non-monotonic sparse indices: [2, 2] at offset 28
	bin = append(bin, 2, 2, 0, 0)
	// Out-of-range sparse indices: [0, 9] at offset 32
	bin = append(bin, 0, 9, 0, 0)

	bv0 := 0
	doc := &glbDocument{
		buffers:         [][]byte{bin},
		maxDecodedBytes: 1024, // small budget for testing
		root: gltfRoot{
			BufferViews: []gltfBufferView{
				{Buffer: 0, ByteOffset: 0, ByteLength: 16},
				{Buffer: 0, ByteOffset: 16, ByteLength: 2},
				{Buffer: 0, ByteOffset: 20, ByteLength: 8},
				{Buffer: 0, ByteOffset: 28, ByteLength: 2},
				{Buffer: 0, ByteOffset: 32, ByteLength: 2},
				{Buffer: 0, ByteOffset: 0, ByteLength: 16, ByteStride: 256}, // > 252
			},
			Accessors: []gltfAccessor{
				// 0: valid sparse uint32 accessor
				{
					BufferView:    &bv0,
					ComponentType: gltfComponentUnsignedInt,
					Count:         4,
					Type:          "SCALAR",
					Sparse: &gltfAccessorSparse{
						Count:   2,
						Indices: gltfAccessorSparseIndices{BufferView: 1, ComponentType: gltfComponentUnsignedByte},
						Values:  gltfAccessorSparseValues{BufferView: 2},
					},
				},
				// 1: negative sparse.Count
				{
					BufferView:    &bv0,
					ComponentType: gltfComponentUnsignedInt,
					Count:         4,
					Type:          "SCALAR",
					Sparse:        &gltfAccessorSparse{Count: -1, Indices: gltfAccessorSparseIndices{BufferView: 1, ComponentType: gltfComponentUnsignedByte}, Values: gltfAccessorSparseValues{BufferView: 2}},
				},
				// 2: signed sparse index componentType (5120 BYTE, illegal)
				{
					BufferView:    &bv0,
					ComponentType: gltfComponentUnsignedInt,
					Count:         4,
					Type:          "SCALAR",
					Sparse:        &gltfAccessorSparse{Count: 2, Indices: gltfAccessorSparseIndices{BufferView: 1, ComponentType: gltfComponentByte}, Values: gltfAccessorSparseValues{BufferView: 2}},
				},
				// 3: non-monotonic sparse indices [2, 2]
				{
					BufferView:    &bv0,
					ComponentType: gltfComponentUnsignedInt,
					Count:         4,
					Type:          "SCALAR",
					Sparse:        &gltfAccessorSparse{Count: 2, Indices: gltfAccessorSparseIndices{BufferView: 3, ComponentType: gltfComponentUnsignedByte}, Values: gltfAccessorSparseValues{BufferView: 2}},
				},
				// 4: out-of-range sparse index [0, 9]
				{
					BufferView:    &bv0,
					ComponentType: gltfComponentUnsignedInt,
					Count:         4,
					Type:          "SCALAR",
					Sparse:        &gltfAccessorSparse{Count: 2, Indices: gltfAccessorSparseIndices{BufferView: 4, ComponentType: gltfComponentUnsignedByte}, Values: gltfAccessorSparseValues{BufferView: 2}},
				},
				// 5: bufferView-less zero-fill exceeding budget (300 * 4 = 1200 > 1024)
				{
					BufferView:    nil,
					ComponentType: gltfComponentFloat,
					Count:         300,
					Type:          "SCALAR",
				},
				// 6: bufferView with ByteStride > 252
				{
					BufferView:    intPtr(5),
					ComponentType: gltfComponentFloat,
					Count:         1,
					Type:          "SCALAR",
				},
			},
		},
	}

	// Sparse uint32 succeeds and caches result (second read does not re-charge budget).
	u1, nc, err := doc.readAccessorUint32(0)
	if err != nil || nc != 1 {
		t.Fatalf("sparse uint32 accessor failed: %v, nc=%d", err, nc)
	}
	wantU := []uint32{10, 111, 30, 333}
	for i, w := range wantU {
		if u1[i] != w {
			t.Fatalf("sparse uint32[%d] = %d, want %d", i, u1[i], w)
		}
	}
	budgetAfterFirst := doc.decodedBytes
	u2, _, err := doc.readAccessorUint32(0)
	if err != nil || &u1[0] != &u2[0] || doc.decodedBytes != budgetAfterFirst {
		t.Fatalf("expected cached uint32 accessor without extra budget charge")
	}

	// Reject negative sparse count, signed sparse index type, non-monotonic, out-of-range.
	for _, idx := range []int{1, 2, 3, 4} {
		if _, _, err := doc.readAccessorUint32(idx); err == nil {
			t.Fatalf("expected uint32 error for malformed sparse accessor %d", idx)
		}
		if _, _, err := doc.readAccessorFloats(idx); err == nil {
			t.Fatalf("expected float error for malformed sparse accessor %d", idx)
		}
	}

	// Reject bufferView-less zero-fill exceeding cumulative budget.
	if _, _, err := doc.readAccessorFloats(5); err == nil {
		t.Fatal("expected cumulative memory budget error on large bufferView-less accessor")
	}

	// Reject ByteStride > 252.
	if _, _, err := doc.readAccessorFloats(6); err == nil {
		t.Fatal("expected error for bufferView byteStride > 252")
	}
}

func intPtr(v int) *int { return &v }

func TestGLBStraightAlphaPNGAndTextureExtensions(t *testing.T) {
	// 1. Encode a straight-alpha PNG with non-zero RGB under A=0 and verify decodeImage preserves RGB!
	srcImg := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	srcImg.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 0})
	srcImg.SetNRGBA(1, 0, color.NRGBA{R: 120, G: 80, B: 40, A: 128})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, srcImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	pngBytes := pngBuf.Bytes()

	// Also create an unsupported BasisLZ KTX2 payload.
	basisKTX2 := buildTestKTX2(VKFormatUndefined, 2, 2, KTX2SupercompressionBasisLZ, KTX2ColorModelETC1S, []byte{1, 2, 3, 4}, []byte{9, 8})

	bin := append([]byte(nil), pngBytes...)
	ktxOff := len(bin)
	bin = append(bin, basisKTX2...)

	bvPNG := 0
	bvKTX := 1
	doc := &glbDocument{
		buffers:         [][]byte{bin},
		maxDecodedBytes: maxTotalDecodedBytes,
		root: gltfRoot{
			BufferViews: []gltfBufferView{
				{Buffer: 0, ByteOffset: 0, ByteLength: len(pngBytes)},
				{Buffer: 0, ByteOffset: ktxOff, ByteLength: len(basisKTX2)},
			},
			Images: []gltfImage{
				{Name: "png_img", BufferView: &bvPNG, MimeType: "image/png"},
				{Name: "ktx_img", BufferView: &bvKTX, MimeType: "image/ktx2"},
			},
			Textures: []gltfTexture{
				// 0: plain PNG straight alpha
				{Source: intPtr(0)},
				// 1: optional KHR_texture_basisu without transcoder and without fallback -> nil image (no error)
				{Extensions: map[string]json.RawMessage{"KHR_texture_basisu": json.RawMessage(`{"source":1}`)}},
				// 2: EXT_texture_webp extension source resolution (using image 0 as test payload)
				{Extensions: map[string]json.RawMessage{"EXT_texture_webp": json.RawMessage(`{"source":0}`)}},
			},
		},
	}

	RegisterKTX2Transcoder(nil)
	textures, err := doc.decodeTextures()
	if err != nil {
		t.Fatalf("decodeTextures failed: %v", err)
	}
	if len(textures) != 3 {
		t.Fatalf("expected 3 textures, got %d", len(textures))
	}
	p0 := textures[0].Image.NRGBAAt(0, 0)
	p1 := textures[0].Image.NRGBAAt(1, 0)
	if p0 != (color.NRGBA{200, 100, 50, 0}) || p1 != (color.NRGBA{120, 80, 40, 128}) {
		t.Fatalf("straight-alpha PNG not preserved: p0=%+v p1=%+v", p0, p1)
	}
	if textures[1].Image != nil {
		t.Fatalf("expected nil image for optional unsupported KHR_texture_basisu without fallback")
	}
	if textures[2].Image == nil || textures[2].Image.NRGBAAt(0, 0) != p0 {
		t.Fatalf("EXT_texture_webp source did not resolve")
	}

	// When KHR_texture_basisu IS in extensionsRequired, unsupported KTX2 must fail.
	doc.root.ExtensionsRequired = []string{"KHR_texture_basisu"}
	if _, err := doc.decodeTextures(); !errors.Is(err, ErrUnsupportedCompression) {
		t.Fatalf("expected ErrUnsupportedCompression when KHR_texture_basisu is required, got %v", err)
	}
}

// --- Real C++ zeux/meshoptimizer golden reference vectors (300 verts stride 16; 10x10 quad grid 600 indices) ---
func TestMeshoptGoldenReferenceVectors(t *testing.T) {
	mustHex := func(name, s string) []byte {
		b, err := hex.DecodeString(s)
		if err != nil {
			t.Fatalf("bad hex for %s: %v", name, err)
		}
		return b
	}

	vecRAW := mustHex("RAW", "00000000000000000000c03f000000003edc8a3ff4fd543ceed6be3f2500010399760140f4fdd43c505fbb3f4a00020662f92b4077be1f3de0a3b53f6f00030989353f40f4fd543d5bb6ad3f9400040c99903840b81e853d49afa33fb900000fc9f0184077be9f3db3ad973fde000112a83bc93f365eba3dbfd6893f03010215acb20a3ff4fdd43d82aa743f28010318a1d70fbfb29def3d68b2523f4d01041b0375cbbfb81e053e502e2e3f7201001e60ba19c0986e123e388f073f97010121d0eb38c077be1f3e4799be3ebc01022407163fc0560e2d3ea28c573ee10103276b632bc0365e3a3ec72e3d3d0602042a7a7e00c015ae473e330ff3bd2b02002dd96a88bff4fd543e697190be50020130027aa73cd34d623e0c60e2be75020233fd4b8d3fb29d6f3e16c918bf9a0203362f6d024092ed7c3e5b893ebfbf0204394d8d2c40b81e853e04fc61bfe402003cc5523f40a8c68b3eaf5981bf0903013f31333840986e923e172590bf2e030242612518408716993e71329dbf53030345e8ffc63f77be9f3e5a59a8bf78030448108c053f6766a63e4f77b1bf9d03004be1fa14bf560ead3e1a70b8bfc203014ef3abcdbf46b6b33e282ebdbfe703025122821ac0365eba3ecca2bfbf0c000354d34439c02506c13e6cc6bfbf3100045740f43ec015aec73e9b98bdbf5600005a6bcb2ac00456ce3e1620b9bf7b00015da809ffbff4fdd43eb46ab2bfa0000260d4f785bfe4a5db3e368da9bfc50003630379273dd34de23e0ca39ebfea0004660fba8f3fc3f5e83efccd91bf0f01006937620340b29def3ebb3583bf3401016c2b1f2d40a245f63ee70e66bf5901026fbb6d3f4092edfc3e6fea42bf7e01037298d33740c1ca013fce6a1dbfa30104752a581740b81e053f1a08ecbec8010078cac1c43fb072083f33609abeed01017bdf63003fa8c60b3f2ab50dbe1202027e5b1c1abfa01a0f3f9d64d83c3702038171e0cfbf986e123f9e7a433e5c0204840f481bc090c2153fe0c5b43e81020087a39b39c08716193f86cf023fa602018a33d03ec07f6a1c3f51a7293fcb02028d63312ac077be1f3f1f724e3ff00203905313fdbf6f12233f15be703f15030493378383bf6766263f8910883f3a03009608337b3d5eba293ffc1c963f5f0301996a26923f560e2d3fe858a23f8403029caf5504404e62303f749eac3fa903039ffaae2d4046b6333fd5cdb43fce0304a26a863f403e0a373fb7cdba3ff30300a5d0713740365e3a3f8a8bbe3f180001a8278916402db23d3fbafbbf3f3d0002ab5681c23f2506413fd419bf3f620003ae4c74f63e1d5a443f92e8bb3f870004b1003c1fbf15ae473fd571b63fac0000b47712d2bf0d024b3f86c6ae3fd10001b7220c1cc004564e3f61fea43ff60002ba3ef039c0fca9513faa37993f1b0103bde2a93ec0f4fd543fd2968b3f400104c0559529c0ec51583f0a8c783f650100c3fc19fbbfe4a55b3f52e9563f8a0101c60a0d81bfdbf95e3f8fad323faf0102c90875a73dd34d623fe2480c3fd40103cc0991943fcba1653f3364c83ef90104cf95470540c3f5683f0e956b3e1e0200d2b83c2e40bb496c3f6a11873d430201d5d29c3f40b29d6f3f40a9cabd680202d8d90d3740aaf1723f327c86be8d0203db59b81540a245763febadd8beb20204de923ec03f9a99793f912014bfd70200e1ec1dec3e92ed7c3fcc1f3abffc0201e4c05924bfc520803f11df5dbf210302e7fd41d4bfc1ca813fc4ef7ebf460303ea5bce1cc0bd74833fc8758ebf6b0304eda3423ac0b81e853fd8ba9bbf900300f04c813ec0b4c8863f011ea7bfb50301f343f728c0b072883f057cb0bfda0302f6a91df9bfac1c8a3fe9b7b7bfff0303f9a92a7dbfa8c68b3f4abbbcbf240004fc8e4ed13da4708d3fa476bfbf490000ffe4f9963fa01a8f3f84e1bfbf6e000102e53706409cc4903f9efabdbf9300020565c82e40986e923fd5c7b9bfb8000308f3b03f409418943f2856b3bfdd00040bb6a7364090c2953f86b9aabf0201000ec4e514408b6c973f970ca0bf2701011184f9bd3f8716993f637093bf4c010214bfc4e13e83c09a3ff00b85bf710103178c7529bf7f6a9c3f8d176abf9601041afd6ed6bf7b149e3fd74247bfbb01001db78e1dc077be9f3f850522bfe0010120d1923ac07368a13fa6a5f5be0502022373563ec06f12a33f1d48a4be2a0203262f5728c06bbca43f6ddc21be4f0204295f1ef7bf6766a63f2b88d93b7402002c3b3878bf6310a83fe65f2f3e9902012f9725fb3d5ebaa93f6deaaa3ebe020232f360993f5a64ab3f0114fc3ee30203359c260740560ead3fc518253f08030438fd512f4052b8ae3fa5284a3f2d03003bccc23f404e62b03ff2c66c3f5203013e663f36404a0cb23f4644863f770302416911144046b6b33f9685943f9c03034435b2bb3f4260b53f4efba03fc1030447e168d73e3e0ab73fde7eab3fe603004a558f2ebf3ab4b83fbeefb33f0b00014d7199d8bf365eba3fce33ba3f30000250334d1ec03108bc3fab37be3f55000353c7e03ac02db2bd3fe9eebf3f7a00045656293ec0295cbf3f3854bf3f9f0000591ab527c02506c13f7769bc3fc400015c261cf5bf21b0c23fac37b73fe900025fda4273bf1d5ac43febceaf3f0e010362d27c123e1904c63f2146a63f330104652fc69b3f15aec73fcfba9a3f58010068b91308401158c93fae508d3f7d01016b80d92f400d02cb3f83627c3fa201026e5ed23f4008accc3faa165b3fc7010371ecd435400456ce3fda24373fec0104744c3b13400000d03f4efc103f11020077aa68b93ffca9d13f3426d23e3602017a750acd3ef853d33fff927f3e5b02027d0aa733bff4fdd43f6e85af3d8002038051c1dabff0a7d63f483aa2bda5020483cd091fc0ec51d83ffe0179beca020086852c3bc0e8fbd93f25f2cebeef020189f6f93dc0e4a5db3f74710fbf1403028c071127c0e04fdd3ff4ad35bf3903038f0217f3bfdbf9de3f3fb859bf5e030492944a6ebfd7a3e03fd0207bbf830300951b65273ed34de23f23c08cbfa803019892299e3fcff7e33f503c9abfcd03029b37ff0840cba1e53f37dba5bff203039eeb5e3040c74be73fe078afbf170004a1a8df3f40c3f5e83f8bf7b6bf3c0000a448683540bf9fea3f0540bcbf610001a76f631240bb49ec3ff741bfbf860002aaeb1cb73fb7f3ed3f11f4bfbfab0003ad98a9c23eb29def3f2c54bebfd00004b09dbc38bfae47f13f4f67babff50000b398e6dcbfaaf1f23fa039b4bf1a0101b683c41fc0a69bf43f3ddeabbf3f0102b909763bc0a245f63f026fa1bf640103bc55c83dc09eeff73f3a0c95bf890104bff76a26c09a99f93f38dc86bfae0100c2fb0ef1bf9643fb3fc8156ebfd30101c5794f69bf92edfc3f60924bbff80102c8664b3c3e8e97fe3f059926bf1d0203cb138ba03fc52000404438ffbe420204ce14e90940c3f50040b828aebe670200d13ee23040c1ca01407bfc35be8c0201d4abea3f40bf9f0240e64557bcb10202d77cf93440bd740340603d1b3ed60203dad4891140bb4904405e07a13efb0204ddfeceb43fb81e0540c07df23e200300e06b46b83eb6f30540df82203f450301e3fdcf3dbfb4c806402cd6453f6a0302e63e09dfbfb29d074045c5683f8f0303e9537d20c0b07208400872843fb40304ec52bd3bc0ae47094095e7923fd90300ef72943dc0ac1c0a4089969f3ffe0301f2edc225c0aaf10a40a657aa3f230002f51604efbfa8c60b40a409b33f480003f8985164bfa69b0c409b91b93f6d0004fb742f513ea4700d4055dbbd3f920000feabeaa23fa2450e408dd9bf3fb70001014dd10a40a01a0f401886bf3fdc000204766331409eef0f40f9e1bc3f0101030765f33f409cc410405bf5b73f2601040a8a8834409a9911407ccfb03f4b01000d7eae1040986e12407a86a73f70010110ec7eb23f9643134011379c3f950102130de1ad3e9418144041048f3fba0103161be142bf92ed1440e016803fdf0104193e29e1bf90c21540423a5f3f0402001c3b3421c08e971640fe933b3f2902011f60023cc08b6c174046a9153f4e0202224d5e3dc089411840dbdedb3e73020325eb1825c087161940c8c2893e980204285af6ecbf85eb1940a1f1d73dbd02002b00515fbf83c01a402f8873bde202012e0611663e81951b40820065be070302315348a53f7f6a1c402a2dc5be2c030334e0b70b407d3f1d40f5bb0abf5103043793e231407b141e40063431bf7603003ad7f93f4079e91e40bd8755bf9b03013d7215344077be1f40b04677bfc003024070d10f407593204039048bbfe5030343ba2cb03f73682140ebb698bf0a0004469e79a33e713d22400b91a4bf2f000049e9ef47bf6f122340ec6daebf5400014c9046e3bf6de72340082fb6bf7900024f37e921c06bbc244060bcbbbf9e00035232453cc069912540c704bfbfc3000455e9253dc06766264013febfbfe8000058f26c24c0653b274042a5bebf0d01015bcce5eabf631028407dfebabf3201025ec04d5abf60e528401315b5bf57010361dbef7a3e5eba29404dfbacbf7c01046405a4a73f5c8f2a403ecaa2bfa1010067ca9c0c405a642b406fa196bfc601016a925f324058392c4081a688bfeb01026d00fe3f40560e2d406b0972bf1002037036a0334054e32d40dad84fbf35020473acf20e4052b82e401c252bbf5a02007670d8ad3f508d2f40c35f04bf7f0201793d10993e4e6230409301b8bea402027c56fc4cbf4c3731406f144abec902037f2e61e5bf4a0c324093d106bdee020482489c22c048e13240f213073e13030085c7853cc046b63340251d973e3803018844eb3cc0448b3440b3dce83e5d03028b04bf23c042603540d5e51b3f8203038e73d2e8bf40353640e57a413fa7030491e94755bf3e0a37403cb9643fcc030094dae5873e3cdf3740e699823ff1030197b8fda93f3ab438400943913f1600029a07800d4038893940aa2a9e3f3b00039d72da3240365e3a40da28a93f600004a0e1ff3f4033333b40931bb23f850000a3d728334031083c4027e7b83faa0001a635120e402fdd3c408c76bd3fcf0002a91482ab3f2db23d40a8bbbf3ff40003ac0ba58e3e2b873e4073afbf3f190104af530652bf295c3f401352bd3f3e0100b21379e7bf27314040dbaab83f630101b5694d23c0250641402fc8b13f880102b81ec43cc023db41405fbfa83fad0103bb61ae3cc021b0424060ac9d3fd20104be250f23c01f85434076b1903ff70100c156bce6bf1d5a4440ccf6813f1c0201c4873f50bf1b2f4540eb53633f410202c72952923e19044640cafa3f3f660203ca6655ac3f17d94640944f1a3f8b0204cd96610e4015ae4740b88de53eb00200d03253334013834840eeb5933ed50201d37aff3f40115849401c2a003efa0202d657af32400f2d4a40f89022bd1f0303d90e300d400d024b40d5f450be440304dcaf29a93f0bd74b40685fbbbe690300df2638843e08ac4c40490006bf8e0301e2d00d57bf06814d4035b22cbfb30302e5378ee9bf04564e40b94d51bfd80303e899fc23c0022b4f408e6173bffd0304eb36003dc000005040204289bf220000ee406f3cc0fed45040ba2a97bf470001f1555d22c0fca951408d3fa3bf6c0002f47ba3e4bffa7e5240345badbf910003f7ad344bbff8535340695eb5bfb60004fabbbc9c3ef62854406030bbbfdb0000fd07abae3ff4fd544016bfbebf0001010074410f40f2d255408affbfbf25010203d0c93340f0a75640dbedbebf4a010306cbfc3f40ee7c5740598dbbbf6f010409b7333240ec51584077e8b5bf9401000c394c0c40ea265940ab10aebfb901010f47cfa63fe8fb59403c1ea4bfde0102125e93733ee6d05a40f02f98bf03020315c0125cbfe4a55b40b46a8abf2802041894a0ebbfe27a5c4048f275bf4d02001bd6a924c0e04f5d40141654bf7202011e0f3a3dc0dd245e4095a92fbf97020221e12d3cc0dbf95e40801d09bfbc02032496a921c0d9ce5f403dd2c1bee1020427e887e2bfd7a3604066235ebe0603002a672746bfd5786140adcb57bd2b03012d7025a73ed34d624002c9e53d5003023095feb03fd1226340322c8d3e750303339e1f1040cff763404931df3e9a0304364b3e3440cdcc6440db41173fbf030039d3f73f40cba1654001173d3fe403013cf9b53140c976664005a3603f0900023fb9660b40c74b6740f4bb803f2e000342e372a43fc520684007988f3f530004458ab35e3ec3f56840c2b79c3f78000048111561bfc1ca694086f2a73f9d00014b24b0edbfbf9f6a409525b13fc200024e1e5525c0bd746b407734b83fe7000351a9713dc0bb496c405409bd3f0c01045445ea3bc0b91e6d403995bf3f31010057ecf320c0b7f36d4045d0bf3f5601015aa369e0bfb5c86e40c1b9bd3f7b01025dc71741bfb29d6f402258b93fa0010360288cb13eb0727040f9b8b23fc50104630850b33fae477140c2f0a93fea01006611fc1040ac1c7240aa1a9f3f0f020169a1b03440aaf172403a58923f3402026c93f03f40a8c67340eed0833f5902036f1e363140a69b74407663673f7e020472917f0a40a47075400a59443fa30200758b14a23fa245764005ef1e3fc802017811d1493ea01a77405e32ef3eed02027bb61466bf9eef774082a29d3e1203037ee0bcefbf9cc47840b455143e37030481")
	vecV0 := mustHex("V0", "a0ffffffff007cb66d4e2060410815c4bae06ec81ebe5209643cf0d860f1505d245e9dda567a585e185017df45dbbf2af82cc3d7df601f375dc48a96e0ccae5e1397eea938b7e6b11c0302e746340eff72b4577abc90ad11cc0035ac02ffe3791c7f7665e28b34bb876047b8b8adc261cb0667a7e8387bd7e17718970fbaeb7143e3c0bc69d58ef88fe22209dbf1eeb59785bf4ef8a50a0929f398bb08fc25a50254da5db054dadb822a0140f652fb476ebb52214a17dc421c46054a25c3deb30c9ae59988c903943796b1b10991124b173654756fdc6cec7765324f34fefa7fdeec1d439ed6de13bc4111907fac9586776262bb7a60c7904591bdeeabcec4c5142a4c641cffffffff0047cbf978b6c096ee4ac38a62569a3627205d4440753d1b4be5dc9d517b9f517c23fb82af859cccf5d2bb8d77d0a66ac23be09f195eb24f29300f196f530b378d27f717d0389315c0e2a9f341782fe5e87eec4c1a48a97cdd2f117c28699d0d40087702713425767356e2fa5bbd934e1497d992e7ce4c74949a730d04ce5abbc534904665300c66367753befded098de52654439ba4bbb7820780bc0d101edf8af0ed74e880515c849a438931dbdfd54c5fc600901663b88b43b67f6ede562e3887b69aecaeb9b83f8ef2d0bb950f79c1bba4337027ca762dcc5726eac330f9b44a522be046c2e657ee2bc2a5f92606181ba79ffd0d1e55fddc08de238cddefffffffff00ebee54280d3f9d820a879c3e0e2755ef3e33ea54260d3fa37e1e8d9a3e0a2755f3bbd0e854240f3fa5783495983c0a2759f30f2ee452240f41a7685299943a0a295bf34c25e252220f43a958709f903c082b5df7a875e050221143ad4890a58e3a082b61fdf9c3dc50201143b138aeab8c38082d63fcc1edda4e201343b328ccb18a38042b67f68deed4501e1345b516ecb78638042d69f059c8d24e1e1545b908f5bb8236042f6bea25a2d04e1c1547bb09d5c18036022f71e60e7ecc4c1c1549bd19b7c77c36023173e0405aca4c1a1749c12799cd7a34003175da6444c84a1a1749c53977d57832003179d48434c44a181949c74959db743401337bcea255555555380132007eff7e004c80fa06ff4f801320fc04ff13e005c8fc04fd04f80172fc04fd013e005cfc04fd804f8017fc04fd2013a005fec804e801fdfe72013a00fdfe5c804e80fdfe172013a0fdfe05c804e8fdfe0172013afdfe005c804efdfe80172013fdfeffabaaaa001700f9fa77818183830c3f41413f414141413f4c1f1f211f1f211f1f211f211f1f211f211f1f5e110f0f0f0f0f110f0f0f0f110f0f0f0f0f110f0f0f0f110f0f0f0f110f0f0f0f110f0f0f0f66070797777777777977777777779777777777797777777779777777777797777777779777777777f333336e533333333333333333333353333333333333333333353333333333333333333335333333333333333333335333333333ffffffff0005007d7e42bfbfc1bffda0a0a0a0a09ea0a0a062afafafafafafafafafafafb1afafafafafaf45a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a8a6a8a8a8a8a8a8a8a8a8a8a8a8a866ababababababababababababababababababababababababababababababababababababababababababababababababadabababababababababababababababababababababababababababed5555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555555755555555abaa5a5500a8ff966a62343634362c1a1a1c1a1afffffceeceeceece1a1c1a1a12ceeceeca8668668668668668668668666866866866866824424424424424424424424424424424424424424424424424244244244244244244244244244022228aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa1100040032000800780002000000000800ffffffff0023c4dff623d41879332f2f1eb64ad86cb9148aada9d0b42d15691cb7bf5ef6c3fb531f8158efbe983211e60284b3696313e8e627e7c23b59603483869d49925070907aa6a249b8531b8db3768a990820520837c2b43f346ea6bc2267e5c594a342eea08389f1d7773f9aa8a08fdf3f20457c9e7e6a7e6ca341554e60e83369de4b934e9eff96dda65a31ada9f41b343646a2c5757003dfcfb57ee879d6f403c43e9a3279e5173a03118b70e93dc44203d160c1c48790d5254de3a6af69229119ed9b403d38b0ce985e76d3741d62242bde84b15f4748be66e34420aeab46bd608dd7ca3869bf6fa860022cac3e416b486c5c4745d93d27f755dbcb59b16a11ffffffff0053ed88260d03525710f8c21419bb3dc421d27fe6ba671a4e3c0d83e8485bef94462c54d04d47ffc3b0aaa12c96144f6998a418788c5e0083e03c61edaa7072be13ba77c93862f8cf5962e6017f20f38ac8bc760889d63265e1c6a6c8c9185679bfb9d7a751e9540820c3fc82ecf9e2880891cc2a63d1f0e8d324971c4f54d81995711dfe7816d0bff8c1c5fe920299c0265bb5ddc55f72fa0ec11f57920f6bec0aa821a5eaa17d9bef9403a5b6284b919d652448b22c6a375ed1f05ae3f2a681839b49477be5900bb1b22e3361510ac6619a74bb268584148112d57e3fab31031967e18a17b9b03c11250a8abab1aa7c50eaccc8d6bd9bc9283d2f2a38065bffffffff0003050b0f13171b2943474d91cd3393c5a46c4c46401e1a16120e0a040003070d1115191b39474961a3e669d6e29c4e4a44301c1814100c08020007090f13151b2543474b87b9388687a4784c4642201a18120e0a060003070b1113191b35454959a1fa8facf6a4524a44341c1816100e08020005090f1117192141474d7ba5601951aa824c4844221c16140e0c060001070b1113171d2f45494da1f14477f3a25c4a46381c1a16120c08040005090d1115191d41474b73a39cc71bc08a4e4844281a1814100a08000107091113171b2b45474d97db8702dfa2664c463c1e1a16120c0a040003090d1115191d3b474969a3da445cd6964c4a442c1c1814100c1551554400000047ff88000000000043c8fc040011e200ff10f08000fa060000000478800000ff0000043c03fb2000000000011e20ff00470800fd43880000feffffffff004a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a5555555500020008002000c005020008002000c002050008002000c00800052000800305000800200080030005080020008003002005008002000c002000058002000c050020008002000c0005555555552abaaeab070707aaeabaae070707abaaeaba070707aeabaaea070707baaeabaa070707eabaaeab07070707aaeabaae070707abaaeaba070707aeabaaea070707baaeabaa070707eabaaeab07070707aaeabaae070707abaaeaba070707aeabaaea070707baaeabaa070707eabaaeab07070707aaaaaaaa06666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666666663f98dab80927fb1c2ec45784725b95a4fe124a12a5ef4c7f54b1f1260be9c7b19148c23f12df1be9e60bf3b554000000003f21d3ef666e32f977fee312dd19f843bf034d423e8d839d1882c4c9b538f212eca3ea77a797808c92d58586af000000003f24c24818194bcb652de1723201357dc8c212c048161b4bcd8b06e7703003357fc2e004ba48161b4dcfb13aed0000000015a005c804fde8017201fefd3a005c00fefd2a3333333333353333333333333333333353333333333300003f555555555555555555555555555555555555555555555555555555555555555555555555555555555555555500000000152aa2aa2aa2aa2aa2aa2aa200003f93e8a2fc3c68dd9777d767fd2985528eaa602edb4c08212689771e3b453518f8c2516d2fdf97efd709b24864000000003fe18023bfb6501c2276ef48d9e895a2af03c60a2053e730453e76661e55e7762dc1c070547cf0d913d386e099000000003f060201050b0d13171b2941494b8fc50de3afa4704c46401e1a16140e0a040003070d1113191d37454b5da3ee000000001500000011e2000000ff000010003f4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a00000000158002000800300080050200080015aaeabaae070707abaaeaba070707aeabaa0007072a6666666666666666666666666666666666666666666600000000000000000000000000000000000000000000000000000000c03f00000000")
	vecV1 := mustHex("V1", "a17f1d3f53007cb66d4e2060410815c4bae06ec81ebe5209643cf0d860f1505d245e9dda567a585e185017df45dbbf2af82cc3d7df601f375dc48a96e0ccae5e1397eea938b7e6b11c0302e746340eff72b4577abc90ad11cc0035ac02ffe3791c7f7665e28b34bb876047b8b8adc261cb0667a7e8387bd7e17718970fbaeb7143e3c0bc69d58ef88fe22209dbf1eeb59785bf4ef8a50a0929f398bb08fc25a50254da5db054dadb822a0140f652fb476ebb52214a17dc421c46054a25c3deb30c9ae59988c903943796b1b10991124b173654756fdc6cec7765324f34fefa7fdeec1d439ed6de13bc4111907fac9586776262bb7a60c7904591bdeeabcec4c5142a4c641c0047cbf978b6c096ee4ac38a62569a3627205d4440753d1b4be5dc9d517b9f517c23fb82af859cccf5d2bb8d77d0a66ac23be09f195eb24f29300f196f530b378d27f717d0389315c0e2a9f341782fe5e87eec4c1a48a97cdd2f117c28699d0d40087702713425767356e2fa5bbd934e1497d992e7ce4c74949a730d04ce5abbc534904665300c66367753befded098de52654439ba4bbb7820780bc0d101edf8af0ed74e880515c849a438931dbdfd54c5fc600901663b88b43b67f6ede562e3887b69aecaeb9b83f8ef2d0bb950f79c1bba4337027ca762dcc5726eac330f9b44a522be046c2e657ee2bc2a5f92606181ba79ffd0d1e55fddc08de238cddef00ebee54280d3f9d820a879c3e0e2755ef3e33ea54260d3fa37e1e8d9a3e0a2755f3bbd0e854240f3fa5783495983c0a2759f30f2ee452240f41a7685299943a0a295bf34c25e252220f43a958709f903c082b5df7a875e050221143ad4890a58e3a082b61fdf9c3dc50201143b138aeab8c38082d63fcc1edda4e201343b328ccb18a38042b67f68deed4501e1345b516ecb78638042d69f059c8d24e1e1545b908f5bb8236042f6bea25a2d04e1c1547bb09d5c18036022f71e60e7ecc4c1c1549bd19b7c77c36023173e0405aca4c1a1749c12799cd7a34003175da6444c84a1a1749c53977d57832003179d48434c44a181949c74959db743401337bcea255555555380132007eff7e004c80fa06ff4f801320fc04ff13e005c8fc04fd04f80172fc04fd013e005cfc04fd804f8017fc04fd2013a005fec804e801fdfe72013a00fdfe5c804e80fdfe172013a0fdfe05c804e8fdfe0172013afdfe005c804efdfe80172013fdfeffabaaaa001700f9fa8881818383f3c0bebec0bebebebec04c1f1f211f1f211f1f211f211f1f211f211f1fa1eef0f0f0f0f0eef0f0f0f0eef0f0f0f0f0eef0f0f0f0eef0f0f0f0eef0f0f0f0eef0f0f0f066070797777777777977777777779777777777797777777779777777777797777777779777777777f33333915333333333333333333333533333333333333333333533333333333333333333353333333333333333333353333333330004007e7e41c0c0c0c0fd9f9f9f9f9f9f9f9f9f62b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b045a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a766acacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacacaced5656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656565656abaa5a5500a800966a62343634362c1a1a1c1a1afffffceeceeceece1a1c1a1a12ceeceeca8668668668668668668668666866866866866824424424424424424424424424424424424424424424424424244244244244244244244244244022228aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa8aa010000000600780100233b20f6232b1879ccd0d01e49b5276cb9147552562fb4d2ea69e34840a1093c04ace07ea7ef416732ee1902844c6963ece8e6d818c23b596034837962b692508f908559a2b6b8531b724c897566f7205208c8c24bc0349159bc2298e53a94a3bd115f8389f12888c065a8a070dfc020ba839e7e95816c5c41aab16017cc96214b93b19e009622595a31ad56f4e4cb36465dc5758f0320304a811779d60b03c43e9acd791a17c50311748fe9c2c4bd03d19f3ec478902a25b2e3a65069226e19ed9bbf3dc74fce67a1762c8b1d9d24d421844e5fb8b7be66e344dfaeabb9bd9f8dd7353869bf90a89ffd2cac3e4194486c5cb8ba263d27f7aadbcba64e6a110052ef89240e0352580ff7c11419bb3fc422d27fe5bb691a4d3b0e83e9475bf195452b55cf4d48ffc5b0a9a12c9613506a97a418778b5e0084e03c62eda96f72be15ba77c93661f8d05a63e5018121f38ac6bc770689d53265e3c6a6c7c817567abfbbd7a850ea53091fc3fa82ebf8e1880791ca2a63d1eee9d423971c5153d91b96701ffe7914d1c1f8c2c4fd90039bc0265bb6dec56073f90dc11f5892116cec0aa621a6eba27d9cf09303a6b7264b929e652546b32a6b385dd2f059e2f0a782849a4b467de5900db1b22d3362510ac5619875bc258584128012d57c3ead30031a68e18a18bab13a11250a8abab2a97c50e8cdc7d5be9cc8273e2e2937065c0003050b0f13171b2943474d91cd33933aa46c4c46401e1a16120e0a040003070d1115191b39474961a31996d6e29c4e4a44301c1814100c08020007090f13151b2543474b87b9c77978a4784c4642201a18120e0a060003070b1113191b35454959a10570acf6a4524a44341c1816100e08020005090f1117192141474d7ba59fe6aeaa824c4844221c16140e0c060001070b1113171d2f45494da1f1bb770ca25c4a46381c1a16120c08040005090d1115191d41474b73a36338e4c08a4e4844281a1814100a08000107091113171b2b45474d97db87fd20a2664c463c1e1a16120c0a040003090d1115191d3b474969a325445cd6964c4a442c1c1814100c1511454400c002fe010001001c01fd02800301ff01380001fb04070001ff0100e003fc01000e01ff01c00102fd011c0001fe02004a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a44141145001007000107100007008007000807800007040007004007000407555555552abaaeabf8f8f8aaeabaaef8f8f8abaaeabaf8f8f8aeabaaeaf8f8f8baaeabaaf8f8f8eabaaeabf8f8f8f8aaeabaaef8f8f8abaaeabaf8f8f8aeabaaeaf8f8f8baaeabaaf8f8f8eabaaeabf8f8f8f8aaeabaaef8f8f8abaaeabaf8f8f8aeabaaeaf8f8f8baaeabaaf8f8f8eabaaeabf8f8f8f8aaaaaaaa06666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666656666566665666657f9d7f5398dab80927fb1c2ec45784725b95a4fe124a12a5ef4c7f54b1f1260be9c7b19148c23f12df1be9e60bf3b55421d3ef666e32f977fee312dd19f843bf034d423e8d839d1882c4c9b538f212eca3ea77a797808c92d58586af24c24818194bcb652de1723201357dc8c212c048161b4bcd8b06e7703003357fc2e004ba48161b4dcfb13aed15a005c804fde8017201fefd3a005c00fefd2a3333333333353333333333333333333353333333333300005656565656565656565656565656565656565656565656565656565656565656565656565656565656565656152aa2aa2aa2aa2aa2aa2aa20093e85d033c68226888d798fdd685527155602e24b3f7ded976881ec4453518073dae92d02068efd709b2489be28023c1b6501b2375f047d8e796a2af05c60a2155e731473f75661d56e8762dc3c16f537bf1da14d486e099060201050b0d13171b2941494b8fc50de350a4704c46401e1a16140e0a040003070d1113191d37454b5da311000080020300fe010008014a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4ab54a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a4a0420000715aaeabaaef8f8f8abaaeabaf8f8f8aeabaa00f8f82a6666566665666656666566665666656666566665666600000000000000000000000000000000c03f0000000000010101")
	vecIDXRAW := mustHex("IDXRAW", "00000000010000000b000000010000000c0000000b00000001000000020000000c000000020000000d0000000c00000002000000030000000d000000030000000e0000000d00000003000000040000000e000000040000000f0000000e00000004000000050000000f00000005000000100000000f000000050000000600000010000000060000001100000010000000060000000700000011000000070000001200000011000000070000000800000012000000080000001300000012000000080000000900000013000000090000001400000013000000090000000a000000140000000a00000015000000140000000b0000000c000000160000000c00000017000000160000000c0000000d000000170000000d00000018000000170000000d0000000e000000180000000e00000019000000180000000e0000000f000000190000000f0000001a000000190000000f000000100000001a000000100000001b0000001a00000010000000110000001b000000110000001c0000001b00000011000000120000001c000000120000001d0000001c00000012000000130000001d000000130000001e0000001d00000013000000140000001e000000140000001f0000001e00000014000000150000001f00000015000000200000001f000000160000001700000021000000170000002200000021000000170000001800000022000000180000002300000022000000180000001900000023000000190000002400000023000000190000001a000000240000001a00000025000000240000001a0000001b000000250000001b00000026000000250000001b0000001c000000260000001c00000027000000260000001c0000001d000000270000001d00000028000000270000001d0000001e000000280000001e00000029000000280000001e0000001f000000290000001f0000002a000000290000001f000000200000002a000000200000002b0000002a00000021000000220000002c000000220000002d0000002c00000022000000230000002d000000230000002e0000002d00000023000000240000002e000000240000002f0000002e00000024000000250000002f00000025000000300000002f000000250000002600000030000000260000003100000030000000260000002700000031000000270000003200000031000000270000002800000032000000280000003300000032000000280000002900000033000000290000003400000033000000290000002a000000340000002a00000035000000340000002a0000002b000000350000002b00000036000000350000002c0000002d000000370000002d00000038000000370000002d0000002e000000380000002e00000039000000380000002e0000002f000000390000002f0000003a000000390000002f000000300000003a000000300000003b0000003a00000030000000310000003b000000310000003c0000003b00000031000000320000003c000000320000003d0000003c00000032000000330000003d000000330000003e0000003d00000033000000340000003e000000340000003f0000003e00000034000000350000003f00000035000000400000003f000000350000003600000040000000360000004100000040000000370000003800000042000000380000004300000042000000380000003900000043000000390000004400000043000000390000003a000000440000003a00000045000000440000003a0000003b000000450000003b00000046000000450000003b0000003c000000460000003c00000047000000460000003c0000003d000000470000003d00000048000000470000003d0000003e000000480000003e00000049000000480000003e0000003f000000490000003f0000004a000000490000003f000000400000004a000000400000004b0000004a00000040000000410000004b000000410000004c0000004b00000042000000430000004d000000430000004e0000004d00000043000000440000004e000000440000004f0000004e00000044000000450000004f00000045000000500000004f000000450000004600000050000000460000005100000050000000460000004700000051000000470000005200000051000000470000004800000052000000480000005300000052000000480000004900000053000000490000005400000053000000490000004a000000540000004a00000055000000540000004a0000004b000000550000004b00000056000000550000004b0000004c000000560000004c00000057000000560000004d0000004e000000580000004e00000059000000580000004e0000004f000000590000004f0000005a000000590000004f000000500000005a000000500000005b0000005a00000050000000510000005b000000510000005c0000005b00000051000000520000005c000000520000005d0000005c00000052000000530000005d000000530000005e0000005d00000053000000540000005e000000540000005f0000005e00000054000000550000005f00000055000000600000005f000000550000005600000060000000560000006100000060000000560000005700000061000000570000006200000061000000580000005900000063000000590000006400000063000000590000005a000000640000005a00000065000000640000005a0000005b000000650000005b00000066000000650000005b0000005c000000660000005c00000067000000660000005c0000005d000000670000005d00000068000000670000005d0000005e000000680000005e00000069000000680000005e0000005f000000690000005f0000006a000000690000005f000000600000006a000000600000006b0000006a00000060000000610000006b000000610000006c0000006b00000061000000620000006c000000620000006d0000006c00000063000000640000006e000000640000006f0000006e00000064000000650000006f00000065000000700000006f000000650000006600000070000000660000007100000070000000660000006700000071000000670000007200000071000000670000006800000072000000680000007300000072000000680000006900000073000000690000007400000073000000690000006a000000740000006a00000075000000740000006a0000006b000000750000006b00000076000000750000006b0000006c000000760000006c00000077000000760000006c0000006d000000770000006d0000007800000077000000")
	vecI0 := mustHex("I0", "e0fe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100ffe1f100f100f100f100f100f100f100f100f100f0f16020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f02020202020202020202020f0202020202020202020202007687566778a9866589689801690000")
	vecI1 := mustHex("I1", "e1fe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100efe1e100e100e100e100e100e100e100e100e100e0f160f020f020f020f020f020f020f020f020f02007687566778a9866589689801690000")
	vecS0 := mustHex("S0", "d0000428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c0200000000")
	vecS1 := mustHex("S1", "d1000428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02220428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c02260428262c0200000000")

	// Verify V0 and V1 vertex buffers (300 vertices, stride 16) decode BYTE-FOR-BYTE identically to RAW.
	for _, tc := range []struct {
		name string
		src  []byte
	}{
		{"V0", vecV0},
		{"V1", vecV1},
	} {
		got, err := DecodeMeshoptBufferView(tc.src, 300, 16, "ATTRIBUTES", "NONE")
		if err != nil {
			t.Fatalf("golden %s decode failed: %v", tc.name, err)
		}
		if !bytes.Equal(got, vecRAW) {
			for i := 0; i < len(vecRAW); i++ {
				if got[i] != vecRAW[i] {
					t.Fatalf("golden %s mismatch at byte %d (vertex %d lane %d): got 0x%02x want 0x%02x",
						tc.name, i, i/16, i%16, got[i], vecRAW[i])
				}
			}
			t.Fatalf("golden %s length mismatch: got %d want %d", tc.name, len(got), len(vecRAW))
		}
	}

	// Verify I0 and I1 triangle index buffers (600 uint32 indices):
	// meshopt_encodeIndexBuffer cyclically rotates triangles (preserving winding order)
	// to match edge FIFO entries, so verify every triangle is an exact cyclic rotation
	// of IDXRAW AND that I0 and I1 decode byte-for-byte identically to each other.
	var decodedI0 []byte
	for _, tc := range []struct {
		name string
		src  []byte
	}{
		{"I0", vecI0},
		{"I1", vecI1},
	} {
		got, err := DecodeMeshoptBufferView(tc.src, 600, 4, "TRIANGLES", "NONE")
		if err != nil {
			t.Fatalf("golden %s decode failed: %v", tc.name, err)
		}
		if len(got) != len(vecIDXRAW) {
			t.Fatalf("golden %s length mismatch: got %d want %d", tc.name, len(got), len(vecIDXRAW))
		}
		for tri := 0; tri < 200; tri++ {
			off := tri * 12
			ga := binary.LittleEndian.Uint32(got[off+0 : off+4])
			gb := binary.LittleEndian.Uint32(got[off+4 : off+8])
			gc := binary.LittleEndian.Uint32(got[off+8 : off+12])
			wa := binary.LittleEndian.Uint32(vecIDXRAW[off+0 : off+4])
			wb := binary.LittleEndian.Uint32(vecIDXRAW[off+4 : off+8])
			wc := binary.LittleEndian.Uint32(vecIDXRAW[off+8 : off+12])
			match := (ga == wa && gb == wb && gc == wc) ||
				(ga == wb && gb == wc && gc == wa) ||
				(ga == wc && gb == wa && gc == wb)
			if !match {
				t.Fatalf("golden %s tri %d mismatch: got (%d,%d,%d), want cyclic rotation of (%d,%d,%d)",
					tc.name, tri, ga, gb, gc, wa, wb, wc)
			}
		}
		if decodedI0 == nil {
			decodedI0 = got
		} else if !bytes.Equal(got, decodedI0) {
			t.Fatalf("golden %s decoded output differs from I0", tc.name)
		}
	}

	// Verify S0 and S1 index sequence buffers (600 uint32 indices) decode BYTE-FOR-BYTE identically to IDXRAW.
	for _, tc := range []struct {
		name string
		src  []byte
	}{
		{"S0", vecS0},
		{"S1", vecS1},
	} {
		got, err := DecodeMeshoptBufferView(tc.src, 600, 4, "INDICES", "NONE")
		if err != nil {
			t.Fatalf("golden %s decode failed: %v", tc.name, err)
		}
		if !bytes.Equal(got, vecIDXRAW) {
			t.Fatalf("golden %s decoded bytes mismatch IDXRAW", tc.name)
		}
	}
}
