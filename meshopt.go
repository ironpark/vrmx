package vrmx

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
)

const (
	meshoptVertexHeader         = 0xa0
	meshoptIndexHeader          = 0xe0
	meshoptSequenceHeader       = 0xd0
	meshoptVertexBlockSizeBytes = 8192
	meshoptVertexBlockMaxSize   = 256
	meshoptByteGroupSize        = 16
	meshoptTailMinSizeV0        = 32
	meshoptTailMinSizeV1        = 24
	meshoptMaxDecodedBytes      = 256 * 1024 * 1024
)

// MeshoptBufferViewExt describes the glTF EXT_meshopt_compression bufferView extension.
type MeshoptBufferViewExt struct {
	Buffer     int    `json:"buffer"`
	ByteOffset int    `json:"byteOffset"`
	ByteLength int    `json:"byteLength"`
	ByteStride int    `json:"byteStride"`
	Count      int    `json:"count"`
	Mode       string `json:"mode"`
	Filter     string `json:"filter"`
}

// ParseMeshoptBufferViewExt unmarshals an EXT_meshopt_compression bufferView extension JSON payload.
func ParseMeshoptBufferViewExt(raw json.RawMessage) (*MeshoptBufferViewExt, error) {
	if len(raw) == 0 {
		return nil, errors.New("vrmx: empty EXT_meshopt_compression extension")
	}
	var ext MeshoptBufferViewExt
	if err := json.Unmarshal(raw, &ext); err != nil {
		return nil, fmt.Errorf("vrmx: invalid EXT_meshopt_compression extension: %w", err)
	}
	if ext.Buffer < 0 || ext.ByteOffset < 0 || ext.ByteLength < 0 || ext.ByteStride <= 0 || ext.Count < 0 {
		return nil, errors.New("vrmx: invalid EXT_meshopt_compression parameters")
	}
	return &ext, nil
}

// DecodeMeshoptBufferView decodes a meshopt-compressed bufferView payload according to
// the EXT_meshopt_compression / KHR_meshopt_compression mode and optional filter.
func DecodeMeshoptBufferView(src []byte, count, byteStride int, mode, filter string) ([]byte, error) {
	if count < 0 || count > maxAccessorCount {
		return nil, fmt.Errorf("vrmx: meshopt count %d out of range", count)
	}
	if byteStride <= 0 || byteStride > 256 {
		return nil, fmt.Errorf("vrmx: meshopt byteStride %d out of range", byteStride)
	}
	hi, totalBytes := bits.Mul64(uint64(count), uint64(byteStride))
	if hi != 0 || totalBytes > meshoptMaxDecodedBytes {
		return nil, fmt.Errorf("vrmx: meshopt decoded size exceeds limit")
	}

	// Validate mode, filter, and minimum source stream length BEFORE allocating dst.
	if filter != "" && filter != "NONE" {
		if mode != "ATTRIBUTES" {
			return nil, fmt.Errorf("vrmx: meshopt filter %q is only valid for ATTRIBUTES mode, got %q", filter, mode)
		}
		switch filter {
		case "OCTAHEDRAL":
			if byteStride != 4 && byteStride != 8 {
				return nil, fmt.Errorf("vrmx: meshopt OCTAHEDRAL filter requires stride 4 or 8, got %d", byteStride)
			}
		case "QUATERNION":
			if byteStride != 8 {
				return nil, fmt.Errorf("vrmx: meshopt QUATERNION filter requires stride 8, got %d", byteStride)
			}
		case "EXPONENTIAL":
			if byteStride%4 != 0 {
				return nil, fmt.Errorf("vrmx: meshopt EXPONENTIAL filter requires stride multiple of 4, got %d", byteStride)
			}
		case "COLOR":
			if byteStride != 4 && byteStride != 8 {
				return nil, fmt.Errorf("vrmx: meshopt COLOR filter requires stride 4 or 8, got %d", byteStride)
			}
		default:
			return nil, fmt.Errorf("vrmx: unsupported meshopt filter %q", filter)
		}
	}

	switch mode {
	case "ATTRIBUTES":
		if byteStride%4 != 0 {
			return nil, fmt.Errorf("vrmx: meshopt vertex invalid count=%d stride=%d", count, byteStride)
		}
		if len(src) < 1 {
			return nil, errors.New("vrmx: meshopt vertex stream empty")
		}
		if (src[0] & 0xf0) != meshoptVertexHeader {
			return nil, fmt.Errorf("vrmx: meshopt vertex invalid header 0x%02x", src[0])
		}
		ver := int(src[0] & 0x0f)
		if ver > 1 {
			return nil, fmt.Errorf("vrmx: meshopt vertex unsupported version %d", ver)
		}
		minTail := meshoptVertexTailSizePad(byteStride, ver)
		if len(src) < 1+minTail {
			return nil, errors.New("vrmx: meshopt vertex stream truncated in tail")
		}
	case "TRIANGLES":
		if count%3 != 0 {
			return nil, fmt.Errorf("vrmx: meshopt index count %d must be non-negative multiple of 3", count)
		}
		if byteStride != 2 && byteStride != 4 {
			return nil, fmt.Errorf("vrmx: meshopt index elemSize %d must be 2 or 4", byteStride)
		}
		if uint64(len(src)) < 1+uint64(count/3)+16 {
			return nil, errors.New("vrmx: meshopt index stream truncated")
		}
		if (src[0] & 0xf0) != meshoptIndexHeader {
			return nil, fmt.Errorf("vrmx: meshopt index invalid header 0x%02x", src[0])
		}
		if int(src[0]&0x0f) > 1 {
			return nil, fmt.Errorf("vrmx: meshopt index unsupported version %d", int(src[0]&0x0f))
		}
	case "INDICES":
		if byteStride != 2 && byteStride != 4 {
			return nil, fmt.Errorf("vrmx: meshopt index sequence elemSize %d must be 2 or 4", byteStride)
		}
		if uint64(len(src)) < 1+uint64(count)+4 {
			return nil, errors.New("vrmx: meshopt index sequence stream too short")
		}
		if (src[0] & 0xf0) != meshoptSequenceHeader {
			return nil, fmt.Errorf("vrmx: meshopt index sequence invalid header 0x%02x", src[0])
		}
		if int(src[0]&0x0f) > 1 {
			return nil, fmt.Errorf("vrmx: meshopt index sequence unsupported version %d", int(src[0]&0x0f))
		}
	default:
		return nil, fmt.Errorf("vrmx: unsupported meshopt mode %q", mode)
	}

	dst := make([]byte, totalBytes)
	switch mode {
	case "ATTRIBUTES":
		if err := DecodeMeshoptVertexBuffer(dst, count, byteStride, src); err != nil {
			return nil, err
		}
	case "TRIANGLES":
		if err := DecodeMeshoptIndexBuffer(dst, count, byteStride, src); err != nil {
			return nil, err
		}
	case "INDICES":
		if err := DecodeMeshoptIndexSequence(dst, count, byteStride, src); err != nil {
			return nil, err
		}
	}

	switch filter {
	case "", "NONE":
		// No post-decode filter.
	case "OCTAHEDRAL":
		ApplyMeshoptFilterOctahedral(dst, count, byteStride)
	case "QUATERNION":
		ApplyMeshoptFilterQuaternion(dst, count, byteStride)
	case "EXPONENTIAL":
		ApplyMeshoptFilterExponential(dst, count, byteStride)
	case "COLOR":
		ApplyMeshoptFilterColor(dst, count, byteStride)
	}

	return dst, nil
}

func meshoptVertexTailSizePad(stride, version int) int {
	if version == 0 {
		if stride < meshoptTailMinSizeV0 {
			return meshoptTailMinSizeV0
		}
		return stride
	}
	tailSize := stride + stride/4
	if tailSize < meshoptTailMinSizeV1 {
		return meshoptTailMinSizeV1
	}
	return tailSize
}

func meshoptVertexBlockSize(stride int) int {
	result := (meshoptVertexBlockSizeBytes / stride) &^ (meshoptByteGroupSize - 1)
	if result > meshoptVertexBlockMaxSize {
		result = meshoptVertexBlockMaxSize
	}
	if result < meshoptByteGroupSize {
		result = meshoptByteGroupSize
	}
	return result
}

func unzigzag8(v byte) byte {
	return byte(-int8(v&1)) ^ (v >> 1)
}

func unzigzag16(v uint16) uint16 {
	return uint16(-int16(v&1)) ^ (v >> 1)
}

func unzigzag32(v uint32) uint32 {
	return uint32(-int32(v&1)) ^ (v >> 1)
}

var (
	meshoptBitsV0   = [4]int{0, 2, 4, 8}
	meshoptBitsV1C0 = [4]int{0, 1, 2, 4}
	meshoptBitsV1C1 = [4]int{1, 2, 4, 8}
)

// DecodeMeshoptVertexBuffer decodes an EXT_meshopt_compression / meshoptimizer
// ATTRIBUTES stream (version 0 and version 1) into dst.
func DecodeMeshoptVertexBuffer(dst []byte, count, stride int, src []byte) error {
	if count < 0 || stride <= 0 || stride > 256 || stride%4 != 0 {
		return fmt.Errorf("vrmx: meshopt vertex invalid count=%d stride=%d", count, stride)
	}
	hi, needed := bits.Mul64(uint64(count), uint64(stride))
	if hi != 0 || needed > uint64(len(dst)) {
		return errors.New("vrmx: meshopt vertex destination buffer too small")
	}
	if len(src) < 1 {
		return errors.New("vrmx: meshopt vertex stream empty")
	}

	header := src[0]
	if (header & 0xf0) != meshoptVertexHeader {
		return fmt.Errorf("vrmx: meshopt vertex invalid header 0x%02x", header)
	}
	version := int(header & 0x0f)
	if version > 1 {
		return fmt.Errorf("vrmx: meshopt vertex unsupported version %d", version)
	}

	var tailSizePad int
	var lastVertex [256]byte
	var channels [64]byte
	numChannels := stride / 4

	if version == 0 {
		tailSizePad = meshoptVertexTailSizePad(stride, 0)
		if len(src) < 1+tailSizePad {
			return errors.New("vrmx: meshopt vertex v0 stream truncated in tail")
		}
		copy(lastVertex[:stride], src[len(src)-stride:])
	} else {
		tailSize := stride + numChannels
		tailSizePad = meshoptVertexTailSizePad(stride, 1)
		if len(src) < 1+tailSizePad {
			return errors.New("vrmx: meshopt vertex v1 stream truncated in tail")
		}
		tail := src[len(src)-tailSize:]
		copy(lastVertex[:stride], tail[:stride])
		copy(channels[:numChannels], tail[stride:])

		// Validate v1 channel modes up front (low 2 bits select mode; 3 is invalid).
		for c := 0; c < numChannels; c++ {
			if (channels[c] & 3) == 3 {
				return fmt.Errorf("vrmx: meshopt vertex v1 invalid channel %d mode 3", c)
			}
		}
	}

	data := src[1 : len(src)-tailSizePad]
	pos := 0
	blockSize := meshoptVertexBlockSize(stride)

	// Reusable per-block lane buffers (at most 256 vertices * 4 lanes for a channel).
	var laneBuf [4][meshoptVertexBlockMaxSize]byte

	for offset := 0; offset < count; {
		blockCount := count - offset
		if blockCount > blockSize {
			blockCount = blockSize
		}
		alignedCount := (blockCount + meshoptByteGroupSize - 1) &^ (meshoptByteGroupSize - 1)
		blockDst := dst[offset*stride : (offset+blockCount)*stride]

		if version == 0 {
			for k := 0; k < stride; k++ {
				n, err := decodeMeshoptBytes(data[pos:], laneBuf[0][:alignedCount], meshoptBitsV0)
				if err != nil {
					return err
				}
				pos += n

				p := lastVertex[k]
				for i := 0; i < blockCount; i++ {
					v := p + unzigzag8(laneBuf[0][i])
					blockDst[i*stride+k] = v
					p = v
				}
				lastVertex[k] = p
			}
		} else {
			if len(data)-pos < numChannels {
				return errors.New("vrmx: meshopt vertex v1 block truncated in control bytes")
			}
			control := data[pos : pos+numChannels]
			pos += numChannels

			for c := 0; c < numChannels; c++ {
				base := c * 4
				ctrlByte := control[c]

				for j := 0; j < 4; j++ {
					ctrl := (ctrlByte >> (j * 2)) & 3
					switch ctrl {
					case 0:
						n, err := decodeMeshoptBytes(data[pos:], laneBuf[j][:alignedCount], meshoptBitsV1C0)
						if err != nil {
							return err
						}
						pos += n
					case 1:
						n, err := decodeMeshoptBytes(data[pos:], laneBuf[j][:alignedCount], meshoptBitsV1C1)
						if err != nil {
							return err
						}
						pos += n
					case 2:
						clear(laneBuf[j][:blockCount])
					case 3:
						if len(data)-pos < blockCount {
							return errors.New("vrmx: meshopt vertex v1 literal lane truncated")
						}
						copy(laneBuf[j][:blockCount], data[pos:pos+blockCount])
						pos += blockCount
					}
				}

				mode := channels[c] & 3
				param := int(channels[c] >> 4)

				switch mode {
				case 0:
					for j := 0; j < 4; j++ {
						k := base + j
						p := lastVertex[k]
						for i := 0; i < blockCount; i++ {
							v := p + unzigzag8(laneBuf[j][i])
							blockDst[i*stride+k] = v
							p = v
						}
						lastVertex[k] = p
					}
				case 1:
					for half := 0; half < 2; half++ {
						k := base + half*2
						p := binary.LittleEndian.Uint16(lastVertex[k : k+2])
						loLane := &laneBuf[half*2]
						hiLane := &laneBuf[half*2+1]
						for i := 0; i < blockCount; i++ {
							d := uint16(loLane[i]) | uint16(hiLane[i])<<8
							v := p + unzigzag16(d)
							binary.LittleEndian.PutUint16(blockDst[i*stride+k:i*stride+k+2], v)
							p = v
						}
						binary.LittleEndian.PutUint16(lastVertex[k:k+2], p)
					}
				case 2:
					p := binary.LittleEndian.Uint32(lastVertex[base : base+4])
					for i := 0; i < blockCount; i++ {
						d := uint32(laneBuf[0][i]) |
							uint32(laneBuf[1][i])<<8 |
							uint32(laneBuf[2][i])<<16 |
							uint32(laneBuf[3][i])<<24
						v := p ^ bits.RotateLeft32(d, -param)
						binary.LittleEndian.PutUint32(blockDst[i*stride+base:i*stride+base+4], v)
						p = v
					}
					binary.LittleEndian.PutUint32(lastVertex[base:base+4], p)
				}
			}
		}

		offset += blockCount
	}

	if pos != len(data) {
		return fmt.Errorf("vrmx: meshopt vertex trailing data (consumed %d of %d bytes)", pos, len(data))
	}
	return nil
}

// decodeMeshoptBytes decodes one transposed byte lane of length len(out) (a multiple of 16)
// using the given 4-entry bit-width table and returns the number of bytes consumed from src.
func decodeMeshoptBytes(src []byte, out []byte, bitTable [4]int) (int, error) {
	numGroups := len(out) / meshoptByteGroupSize
	headerSize := (numGroups + 3) / 4
	if len(src) < headerSize {
		return 0, errors.New("vrmx: meshopt vertex block truncated in group header")
	}

	header := src[:headerSize]
	pos := headerSize

	for g := 0; g < numGroups; g++ {
		bitsK := (header[g/4] >> ((g & 3) * 2)) & 3
		bitWidth := bitTable[bitsK]
		dst := out[g*meshoptByteGroupSize : (g+1)*meshoptByteGroupSize]

		switch bitWidth {
		case 0:
			clear(dst)
		case 1:
			if len(src)-pos < 2 {
				return 0, errors.New("vrmx: meshopt vertex 1-bit group truncated")
			}
			// 1-bit groups are bit-reversed per byte in the bitstream (LSB first).
			b0, b1 := src[pos], src[pos+1]
			pos += 2
			for i := 0; i < 8; i++ {
				if (b0>>uint(i))&1 != 0 {
					if pos >= len(src) {
						return 0, errors.New("vrmx: meshopt vertex 1-bit sentinel truncated")
					}
					dst[i] = src[pos]
					pos++
				} else {
					dst[i] = 0
				}
			}
			for i := 0; i < 8; i++ {
				if (b1>>uint(i))&1 != 0 {
					if pos >= len(src) {
						return 0, errors.New("vrmx: meshopt vertex 1-bit sentinel truncated")
					}
					dst[8+i] = src[pos]
					pos++
				} else {
					dst[8+i] = 0
				}
			}
		case 2:
			if len(src)-pos < 4 {
				return 0, errors.New("vrmx: meshopt vertex 2-bit group truncated")
			}
			for i := 0; i < 4; i++ {
				b := src[pos+i]
				dst[i*4+0] = (b >> 6) & 3
				dst[i*4+1] = (b >> 4) & 3
				dst[i*4+2] = (b >> 2) & 3
				dst[i*4+3] = b & 3
			}
			pos += 4
			for i := 0; i < meshoptByteGroupSize; i++ {
				if dst[i] == 3 {
					if pos >= len(src) {
						return 0, errors.New("vrmx: meshopt vertex 2-bit sentinel truncated")
					}
					dst[i] = src[pos]
					pos++
				}
			}
		case 4:
			if len(src)-pos < 8 {
				return 0, errors.New("vrmx: meshopt vertex 4-bit group truncated")
			}
			for i := 0; i < 8; i++ {
				b := src[pos+i]
				dst[i*2+0] = (b >> 4) & 15
				dst[i*2+1] = b & 15
			}
			pos += 8
			for i := 0; i < meshoptByteGroupSize; i++ {
				if dst[i] == 15 {
					if pos >= len(src) {
						return 0, errors.New("vrmx: meshopt vertex 4-bit sentinel truncated")
					}
					dst[i] = src[pos]
					pos++
				}
			}
		case 8:
			if len(src)-pos < 16 {
				return 0, errors.New("vrmx: meshopt vertex 8-bit group truncated")
			}
			copy(dst, src[pos:pos+16])
			pos += 16
		}
	}

	return pos, nil
}

func decodeMeshoptVByte(data []byte, pos *int) (uint32, error) {
	if *pos >= len(data) {
		return 0, errors.New("vrmx: meshopt vbyte truncated")
	}
	lead := data[*pos]
	*pos++
	if lead < 128 {
		return uint32(lead), nil
	}

	result := uint32(lead & 127)
	shift := uint(7)
	for {
		if *pos >= len(data) {
			return 0, errors.New("vrmx: meshopt vbyte truncated")
		}
		if shift >= 35 {
			return 0, errors.New("vrmx: meshopt vbyte overflow")
		}
		b := data[*pos]
		*pos++
		result |= uint32(b&127) << shift
		if b < 128 {
			return result, nil
		}
		shift += 7
	}
}

func writeMeshoptIndex(dst []byte, idx int, elemSize int, val uint32) {
	if elemSize == 2 {
		binary.LittleEndian.PutUint16(dst[idx*2:idx*2+2], uint16(val))
	} else {
		binary.LittleEndian.PutUint32(dst[idx*4:idx*4+4], val)
	}
}

// DecodeMeshoptIndexBuffer decodes an EXT_meshopt_compression / meshoptimizer
// TRIANGLES stream (version 0 and version 1) into dst with 2-byte or 4-byte indices.
func DecodeMeshoptIndexBuffer(dst []byte, count, elemSize int, src []byte) error {
	if count < 0 || count%3 != 0 {
		return fmt.Errorf("vrmx: meshopt index count %d must be non-negative multiple of 3", count)
	}
	if elemSize != 2 && elemSize != 4 {
		return fmt.Errorf("vrmx: meshopt index elemSize %d must be 2 or 4", elemSize)
	}
	hi, needed := bits.Mul64(uint64(count), uint64(elemSize))
	if hi != 0 || needed > uint64(len(dst)) {
		return errors.New("vrmx: meshopt index destination buffer too small")
	}
	if len(src) < 1+16 {
		return errors.New("vrmx: meshopt index stream too short")
	}

	header := src[0]
	if (header & 0xf0) != meshoptIndexHeader {
		return fmt.Errorf("vrmx: meshopt index invalid header 0x%02x", header)
	}
	version := int(header & 0x0f)
	if version > 1 {
		return fmt.Errorf("vrmx: meshopt index unsupported version %d", version)
	}

	triCount := count / 3
	if len(src) < 1+triCount+16 {
		return errors.New("vrmx: meshopt index stream truncated")
	}

	code := src[1 : 1+triCount]
	data := src[1+triCount : len(src)-16]
	codeauxTable := src[len(src)-16:]
	dataPos := 0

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
		edgefifo[edgefifoOffset][0] = a
		edgefifo[edgefifoOffset][1] = b
		edgefifoOffset = (edgefifoOffset + 1) & 15
	}
	pushVertex := func(v uint32) {
		vertexfifo[vertexfifoOffset] = v
		vertexfifoOffset = (vertexfifoOffset + 1) & 15
	}

	var next, last uint32
	decodeIdx := func() (uint32, error) {
		v, err := decodeMeshoptVByte(data, &dataPos)
		if err != nil {
			return 0, err
		}
		last += unzigzag32(v)
		return last, nil
	}

	fecmax := 15
	if version >= 1 {
		fecmax = 13
	}

	for i := 0; i < count; i += 3 {
		codetri := code[i/3]
		var a, b, c uint32
		var err error

		if codetri < 0xf0 {
			fe := int(codetri >> 4)
			edge := edgefifo[(edgefifoOffset-1-fe)&15]
			a, b = edge[0], edge[1]

			fec := int(codetri & 15)
			if fec < fecmax {
				if fec == 0 {
					c = next
					next++
					pushVertex(c)
				} else {
					c = vertexfifo[(vertexfifoOffset-1-fec)&15]
				}
			} else if fec == 15 {
				c, err = decodeIdx()
				if err != nil {
					return err
				}
				pushVertex(c)
			} else {
				// Version 1 relative offsets: 13 => last - 1, 14 => last + 1.
				if fec == 13 {
					last--
				} else {
					last++
				}
				c = last
				pushVertex(c)
			}

			pushEdge(c, b)
			pushEdge(a, c)
		} else if codetri < 0xfe {
			codeaux := codeauxTable[codetri&15]
			feb := int(codeaux >> 4)
			fec := int(codeaux & 15)
			if feb == 15 || fec == 15 {
				return errors.New("vrmx: meshopt index codeaux table contains invalid 0xf nibble")
			}

			a = next
			next++
			if feb == 0 {
				b = next
				next++
			} else {
				b = vertexfifo[(vertexfifoOffset-feb)&15]
			}
			if fec == 0 {
				c = next
				next++
			} else {
				c = vertexfifo[(vertexfifoOffset-fec)&15]
			}

			pushVertex(a)
			if feb == 0 {
				pushVertex(b)
			}
			if fec == 0 {
				pushVertex(c)
			}

			pushEdge(b, a)
			pushEdge(c, b)
			pushEdge(a, c)
		} else {
			if dataPos >= len(data) {
				return errors.New("vrmx: meshopt index truncated reading codeaux")
			}
			codeaux := data[dataPos]
			dataPos++
			if codeaux == 0 {
				next = 0
			}
			fea := 15
			if codetri == 0xfe {
				fea = 0
			}
			feb := int(codeaux >> 4)
			fec := int(codeaux & 15)

			// Increment next for all three vertices before decoding free indices (matches meshoptimizer).
			if fea == 0 {
				a = next
				next++
			}
			if feb == 0 {
				b = next
				next++
			} else if feb < 15 {
				b = vertexfifo[(vertexfifoOffset-feb)&15]
			}
			if fec == 0 {
				c = next
				next++
			} else if fec < 15 {
				c = vertexfifo[(vertexfifoOffset-fec)&15]
			}

			if fea == 15 {
				a, err = decodeIdx()
				if err != nil {
					return err
				}
			}
			if feb == 15 {
				b, err = decodeIdx()
				if err != nil {
					return err
				}
			}
			if fec == 15 {
				c, err = decodeIdx()
				if err != nil {
					return err
				}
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

		writeMeshoptIndex(dst, i+0, elemSize, a)
		writeMeshoptIndex(dst, i+1, elemSize, b)
		writeMeshoptIndex(dst, i+2, elemSize, c)
	}

	if dataPos != len(data) {
		return fmt.Errorf("vrmx: meshopt index trailing data (consumed %d of %d bytes)", dataPos, len(data))
	}
	return nil
}

// DecodeMeshoptIndexSequence decodes an EXT_meshopt_compression / meshoptimizer
// INDICES stream (version 0 and version 1) into dst with 2-byte or 4-byte indices.
func DecodeMeshoptIndexSequence(dst []byte, count, elemSize int, src []byte) error {
	if count < 0 {
		return fmt.Errorf("vrmx: meshopt index sequence count %d negative", count)
	}
	if elemSize != 2 && elemSize != 4 {
		return fmt.Errorf("vrmx: meshopt index sequence elemSize %d must be 2 or 4", elemSize)
	}
	hi, needed := bits.Mul64(uint64(count), uint64(elemSize))
	if hi != 0 || needed > uint64(len(dst)) {
		return errors.New("vrmx: meshopt index sequence destination buffer too small")
	}
	if uint64(len(src)) < 1+uint64(count)+4 {
		return errors.New("vrmx: meshopt index sequence stream too short")
	}

	header := src[0]
	if (header & 0xf0) != meshoptSequenceHeader {
		return fmt.Errorf("vrmx: meshopt index sequence invalid header 0x%02x", header)
	}
	version := int(header & 0x0f)
	if version > 1 {
		return fmt.Errorf("vrmx: meshopt index sequence unsupported version %d", version)
	}

	data := src[1 : len(src)-4]
	pos := 0
	var last [2]uint32

	for i := 0; i < count; i++ {
		v, err := decodeMeshoptVByte(data, &pos)
		if err != nil {
			return err
		}
		baseline := v & 1
		v >>= 1
		last[baseline] += unzigzag32(v)
		writeMeshoptIndex(dst, i, elemSize, last[baseline])
	}

	if pos != len(data) {
		return fmt.Errorf("vrmx: meshopt index sequence trailing data (consumed %d of %d bytes)", pos, len(data))
	}
	return nil
}

// ApplyMeshoptFilterOctahedral applies the meshopt OCTAHEDRAL post-decode filter in place
// for 4-byte (4 x int8) or 8-byte (4 x int16) vertex strides.
func ApplyMeshoptFilterOctahedral(data []byte, count, stride int) {
	if count <= 0 || (stride != 4 && stride != 8) || uint64(count)*uint64(stride) > uint64(len(data)) {
		return
	}

	if stride == 4 {
		for i := 0; i < count; i++ {
			off := i * 4
			x := float64(int8(data[off+0]))
			y := float64(int8(data[off+1]))
			one := float64(int8(data[off+2]))

			z := one - math.Abs(x) - math.Abs(y)
			t := math.Min(z, 0)
			if x >= 0 {
				x += t
			} else {
				x -= t
			}
			if y >= 0 {
				y += t
			} else {
				y -= t
			}

			h := math.Sqrt(x*x + y*y + z*z)
			var scale float64
			if h > 0 {
				scale = 127.0 / h
			}

			data[off+0] = byte(int8(clampInt(int(math.Round(x*scale)), -127, 127)))
			data[off+1] = byte(int8(clampInt(int(math.Round(y*scale)), -127, 127)))
			data[off+2] = byte(int8(clampInt(int(math.Round(z*scale)), -127, 127)))
			// data[off+3] (W) is preserved verbatim.
		}
		return
	}

	// stride == 8 (4 x int16 little-endian).
	for i := 0; i < count; i++ {
		off := i * 8
		x := float64(int16(binary.LittleEndian.Uint16(data[off+0 : off+2])))
		y := float64(int16(binary.LittleEndian.Uint16(data[off+2 : off+4])))
		one := float64(int16(binary.LittleEndian.Uint16(data[off+4 : off+6])))

		z := one - math.Abs(x) - math.Abs(y)
		t := math.Min(z, 0)
		if x >= 0 {
			x += t
		} else {
			x -= t
		}
		if y >= 0 {
			y += t
		} else {
			y -= t
		}

		h := math.Sqrt(x*x + y*y + z*z)
		var scale float64
		if h > 0 {
			scale = 32767.0 / h
		}

		binary.LittleEndian.PutUint16(data[off+0:off+2], uint16(int16(clampInt(int(math.Round(x*scale)), -32767, 32767))))
		binary.LittleEndian.PutUint16(data[off+2:off+4], uint16(int16(clampInt(int(math.Round(y*scale)), -32767, 32767))))
		binary.LittleEndian.PutUint16(data[off+4:off+6], uint16(int16(clampInt(int(math.Round(z*scale)), -32767, 32767))))
		// data[off+6:off+8] (W) is preserved verbatim.
	}
}

// ApplyMeshoptFilterQuaternion applies the meshopt QUATERNION post-decode filter in place
// for 8-byte (4 x int16 SNORM) quaternion strides.
func ApplyMeshoptFilterQuaternion(data []byte, count, stride int) {
	if count <= 0 || stride != 8 || uint64(count)*8 > uint64(len(data)) {
		return
	}

	const invSqrt2 = 1.0 / math.Sqrt2

	for i := 0; i < count; i++ {
		off := i * 8
		x := int16(binary.LittleEndian.Uint16(data[off+0 : off+2]))
		y := int16(binary.LittleEndian.Uint16(data[off+2 : off+4]))
		z := int16(binary.LittleEndian.Uint16(data[off+4 : off+6]))
		w := int16(binary.LittleEndian.Uint16(data[off+6 : off+8]))

		sf := int(w | 3)
		c := int(w & 3)
		var scale float64
		if sf != 0 {
			scale = invSqrt2 / float64(sf)
		}

		fx := float64(x) * scale
		fy := float64(y) * scale
		fz := float64(z) * scale
		fw := math.Sqrt(math.Max(0, 1.0-fx*fx-fy*fy-fz*fz))

		var out [4]uint16
		out[(c+1)&3] = uint16(int16(clampInt(int(math.Round(fx*32767.0)), -32767, 32767)))
		out[(c+2)&3] = uint16(int16(clampInt(int(math.Round(fy*32767.0)), -32767, 32767)))
		out[(c+3)&3] = uint16(int16(clampInt(int(math.Round(fz*32767.0)), -32767, 32767)))
		out[c] = uint16(int16(clampInt(int(math.Round(fw*32767.0)), -32767, 32767)))

		binary.LittleEndian.PutUint16(data[off+0:off+2], out[0])
		binary.LittleEndian.PutUint16(data[off+2:off+4], out[1])
		binary.LittleEndian.PutUint16(data[off+4:off+6], out[2])
		binary.LittleEndian.PutUint16(data[off+6:off+8], out[3])
	}
}

// ApplyMeshoptFilterExponential applies the meshopt EXPONENTIAL post-decode filter in place
// for float32 vector attributes (stride must be a positive multiple of 4).
func ApplyMeshoptFilterExponential(data []byte, count, stride int) {
	if count <= 0 || stride <= 0 || stride%4 != 0 {
		return
	}
	hi, needed := bits.Mul64(uint64(count), uint64(stride))
	if hi != 0 || needed > uint64(len(data)) {
		return
	}

	words := (count * stride) / 4
	for i := 0; i < words; i++ {
		off := i * 4
		v := binary.LittleEndian.Uint32(data[off : off+4])
		// Signed 8-bit exponent in MSB, signed 24-bit mantissa in low 24 bits.
		e := int(int32(v) >> 24)
		m := int32(v<<8) >> 8
		f := float32(math.Ldexp(float64(m), e))
		binary.LittleEndian.PutUint32(data[off:off+4], math.Float32bits(f))
	}
}

// ApplyMeshoptFilterColor applies the KHR_meshopt_compression COLOR (YCoCg-R) post-decode
// filter in place for 4-byte (4 x uint8) or 8-byte (4 x uint16) vertex color strides.
func ApplyMeshoptFilterColor(data []byte, count, stride int) {
	if count <= 0 || (stride != 4 && stride != 8) {
		return
	}
	hi, needed := bits.Mul64(uint64(count), uint64(stride))
	if hi != 0 || needed > uint64(len(data)) {
		return
	}

	if stride == 4 {
		for i := 0; i < count; i++ {
			off := i * 4
			y := int(data[off+0])
			co := int(int8(data[off+1]))
			cg := int(int8(data[off+2]))
			a := int(data[off+3])

			as := a
			as |= as >> 1
			as |= as >> 2
			as |= as >> 4

			r := y + co - cg
			g := y + cg
			b := y - co - cg

			a = ((a << 1) & as) | (a & 1)

			var ss float64
			if as > 0 {
				ss = 255.0 / float64(as)
			}

			data[off+0] = byte(clampInt(int(math.Floor(float64(r)*ss+0.5)), 0, 255))
			data[off+1] = byte(clampInt(int(math.Floor(float64(g)*ss+0.5)), 0, 255))
			data[off+2] = byte(clampInt(int(math.Floor(float64(b)*ss+0.5)), 0, 255))
			data[off+3] = byte(clampInt(int(math.Floor(float64(a)*ss+0.5)), 0, 255))
		}
		return
	}

	// stride == 8 (4 x uint16 little-endian).
	for i := 0; i < count; i++ {
		off := i * 8
		y := int(binary.LittleEndian.Uint16(data[off+0 : off+2]))
		co := int(int16(binary.LittleEndian.Uint16(data[off+2 : off+4])))
		cg := int(int16(binary.LittleEndian.Uint16(data[off+4 : off+6])))
		a := int(binary.LittleEndian.Uint16(data[off+6 : off+8]))

		as := a
		as |= as >> 1
		as |= as >> 2
		as |= as >> 4
		as |= as >> 8

		r := y + co - cg
		g := y + cg
		b := y - co - cg

		a = ((a << 1) & as) | (a & 1)

		var ss float64
		if as > 0 {
			ss = 65535.0 / float64(as)
		}

		binary.LittleEndian.PutUint16(data[off+0:off+2], uint16(clampInt(int(math.Floor(float64(r)*ss+0.5)), 0, 65535)))
		binary.LittleEndian.PutUint16(data[off+2:off+4], uint16(clampInt(int(math.Floor(float64(g)*ss+0.5)), 0, 65535)))
		binary.LittleEndian.PutUint16(data[off+4:off+6], uint16(clampInt(int(math.Floor(float64(b)*ss+0.5)), 0, 65535)))
		binary.LittleEndian.PutUint16(data[off+6:off+8], uint16(clampInt(int(math.Floor(float64(a)*ss+0.5)), 0, 65535)))
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
