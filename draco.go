package vrmx

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"sync"
)

// ErrUnsupportedCompression is returned when a compressed glTF/VRM payload (such as
// Draco Edgebreaker, BasisLZ/ETC1S, UASTC, or Zstd KTX2) requires an external decoder
// registered via RegisterDracoDecoder or RegisterKTX2Transcoder.
var ErrUnsupportedCompression = errors.New("vrmx: unsupported compression")

var dracoMagic = [5]byte{'D', 'R', 'A', 'C', 'O'}

const (
	dracoHeaderSize = 11

	// Draco encoder types.
	DracoEncoderPointCloud     uint8 = 0
	DracoEncoderTriangularMesh uint8 = 1

	// Draco encoder methods.
	DracoMethodSequential  uint8 = 0
	DracoMethodEdgebreaker uint8 = 1

	// Draco header flag bits.
	DracoFlagMetadata uint16 = 0x8000

	// Draco sequential connectivity methods.
	dracoSeqConnCompressed   uint8 = 0
	dracoSeqConnUncompressed uint8 = 1

	// Draco sequential attribute decoder types.
	dracoSeqAttrGeneric      uint8 = 0
	dracoSeqAttrInteger      uint8 = 1
	dracoSeqAttrQuantization uint8 = 2
	dracoSeqAttrNormals      uint8 = 3

	// Draco data types (from Draco geometry specification).
	dracoDTInt8    uint8 = 1
	dracoDTUInt8   uint8 = 2
	dracoDTInt16   uint8 = 3
	dracoDTUInt16  uint8 = 4
	dracoDTInt32   uint8 = 5
	dracoDTUInt32  uint8 = 6
	dracoDTFloat32 uint8 = 9
)

// DracoPrimitiveExt describes the glTF KHR_draco_mesh_compression primitive extension.
type DracoPrimitiveExt struct {
	BufferView int            `json:"bufferView"`
	Attributes map[string]int `json:"attributes"`
}

// ParseDracoPrimitiveExt unmarshals a KHR_draco_mesh_compression primitive extension JSON payload.
func ParseDracoPrimitiveExt(raw json.RawMessage) (*DracoPrimitiveExt, error) {
	if len(raw) == 0 {
		return nil, errors.New("vrmx: empty KHR_draco_mesh_compression extension")
	}
	var ext DracoPrimitiveExt
	if err := json.Unmarshal(raw, &ext); err != nil {
		return nil, fmt.Errorf("vrmx: invalid KHR_draco_mesh_compression extension: %w", err)
	}
	if ext.BufferView < 0 {
		return nil, fmt.Errorf("vrmx: KHR_draco_mesh_compression negative bufferView %d", ext.BufferView)
	}
	return &ext, nil
}

// DracoHeader holds the parsed 11-byte Draco bitstream header.
type DracoHeader struct {
	MajorVersion  uint8
	MinorVersion  uint8
	EncoderType   uint8
	EncoderMethod uint8
	Flags         uint16
}

// DracoMesh holds decoded geometry attributes and triangle indices from a Draco bitstream.
type DracoMesh struct {
	Positions [][3]float32
	Normals   [][3]float32
	UVs       [][2]float32
	Colors    [][4]float32
	Joints    [][4]uint16
	Weights   [][4]float32
	Indices   []uint32
}

// DracoDecoder decodes a Draco bitstream given the glTF attribute-name-to-unique-ID map.
type DracoDecoder func(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error)

var (
	dracoDecoderMu sync.RWMutex
	dracoDecoder   DracoDecoder
)

// RegisterDracoDecoder registers an external decoder for KHR_draco_mesh_compression
// bitstreams (such as Edgebreaker meshes). Passing nil clears the registered decoder.
func RegisterDracoDecoder(fn DracoDecoder) {
	dracoDecoderMu.Lock()
	dracoDecoder = fn
	dracoDecoderMu.Unlock()
}

func getDracoDecoder() DracoDecoder {
	dracoDecoderMu.RLock()
	fn := dracoDecoder
	dracoDecoderMu.RUnlock()
	return fn
}

// IsDraco reports whether data begins with the 5-byte "DRACO" magic signature.
func IsDraco(data []byte) bool {
	return len(data) >= len(dracoMagic) && bytes.Equal(data[:5], dracoMagic[:])
}

// ParseDracoHeader parses and validates the 11-byte Draco bitstream header.
func ParseDracoHeader(bitstream []byte) (DracoHeader, error) {
	if len(bitstream) < dracoHeaderSize {
		return DracoHeader{}, errors.New("vrmx: Draco bitstream too short for header")
	}
	if !IsDraco(bitstream) {
		return DracoHeader{}, errors.New("vrmx: invalid Draco magic")
	}
	hdr := DracoHeader{
		MajorVersion:  bitstream[5],
		MinorVersion:  bitstream[6],
		EncoderType:   bitstream[7],
		EncoderMethod: bitstream[8],
		Flags:         binary.LittleEndian.Uint16(bitstream[9:11]),
	}
	if hdr.EncoderType != DracoEncoderPointCloud && hdr.EncoderType != DracoEncoderTriangularMesh {
		return DracoHeader{}, fmt.Errorf("vrmx: unknown Draco encoderType %d", hdr.EncoderType)
	}
	return hdr, nil
}

func validateDracoMesh(mesh *DracoMesh) error {
	if mesh == nil {
		return errors.New("vrmx: Draco decoder returned nil mesh")
	}
	if len(mesh.Indices)%3 != 0 {
		return fmt.Errorf("vrmx: Draco decoded index count %d is not a multiple of 3", len(mesh.Indices))
	}
	if len(mesh.Indices) == 0 {
		return nil
	}
	numPoints := uint64(len(mesh.Positions))
	if numPoints == 0 {
		// Fall back to another present attribute if Positions was omitted.
		for _, n := range []int{len(mesh.Normals), len(mesh.UVs), len(mesh.Colors), len(mesh.Joints), len(mesh.Weights)} {
			if n > 0 {
				numPoints = uint64(n)
				break
			}
		}
	}
	for i, idx := range mesh.Indices {
		if uint64(idx) >= numPoints {
			return fmt.Errorf("vrmx: Draco index[%d]=%d out of bounds (numPoints=%d)", i, idx, numPoints)
		}
	}
	return nil
}

// DecodeDraco validates and decodes a Draco bitstream.
// If a custom decoder is registered via RegisterDracoDecoder, it is invoked first.
// Otherwise, direct/uncompressed Sequential (encoderMethod == 0) point clouds and meshes
// are decoded in pure Go, while Edgebreaker (encoderMethod == 1) and entropy-coded streams
// return an error wrapping ErrUnsupportedCompression.
func DecodeDraco(bitstream []byte, attrIDs map[string]int) (*DracoMesh, error) {
	hdr, err := ParseDracoHeader(bitstream)
	if err != nil {
		return nil, err
	}

	var mesh *DracoMesh
	if fn := getDracoDecoder(); fn != nil {
		mesh, err = fn(bitstream, attrIDs)
		if err != nil {
			return nil, err
		}
		if err := validateDracoMesh(mesh); err != nil {
			return nil, err
		}
		return mesh, nil
	}

	switch hdr.EncoderMethod {
	case DracoMethodSequential:
		mesh, err = decodeDracoSequential(hdr, bitstream[dracoHeaderSize:], attrIDs)
		if err != nil {
			return nil, err
		}
		if err := validateDracoMesh(mesh); err != nil {
			return nil, err
		}
		return mesh, nil
	case DracoMethodEdgebreaker:
		return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (edgebreaker v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
			ErrUnsupportedCompression, hdr.MajorVersion, hdr.MinorVersion)
	default:
		return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (encoderMethod=%d v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
			ErrUnsupportedCompression, hdr.EncoderMethod, hdr.MajorVersion, hdr.MinorVersion)
	}
}

type dracoReader struct {
	buf []byte
	pos int
}

func (r *dracoReader) readU8() (uint8, error) {
	if r.pos >= len(r.buf) {
		return 0, errors.New("vrmx: Draco bitstream truncated")
	}
	v := r.buf[r.pos]
	r.pos++
	return v, nil
}

func (r *dracoReader) readU16() (uint16, error) {
	if len(r.buf)-r.pos < 2 {
		return 0, errors.New("vrmx: Draco bitstream truncated")
	}
	v := binary.LittleEndian.Uint16(r.buf[r.pos : r.pos+2])
	r.pos += 2
	return v, nil
}

func (r *dracoReader) readU32() (uint32, error) {
	if len(r.buf)-r.pos < 4 {
		return 0, errors.New("vrmx: Draco bitstream truncated")
	}
	v := binary.LittleEndian.Uint32(r.buf[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}

func (r *dracoReader) readVarUint32() (uint32, error) {
	var result uint32
	var shift uint
	for {
		b, err := r.readU8()
		if err != nil {
			return 0, err
		}
		if shift >= 35 {
			return 0, errors.New("vrmx: Draco varuint32 overflow")
		}
		result |= uint32(b&0x7f) << shift
		if (b & 0x80) == 0 {
			return result, nil
		}
		shift += 7
	}
}

func (r *dracoReader) readBytes(n uint64) ([]byte, error) {
	if n > uint64(len(r.buf)-r.pos) {
		return nil, errors.New("vrmx: Draco bitstream truncated")
	}
	out := r.buf[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return out, nil
}

type dracoAttrDesc struct {
	attType       uint8
	dataType      uint8
	numComponents uint8
	normalized    uint8
	uniqueID      uint32
	seqType       uint8
}

func dracoDataTypeSize(dt uint8) (int, bool) {
	switch dt {
	case dracoDTInt8, dracoDTUInt8:
		return 1, true
	case dracoDTInt16, dracoDTUInt16:
		return 2, true
	case dracoDTInt32, dracoDTUInt32, dracoDTFloat32:
		return 4, true
	default:
		return 0, false
	}
}

func decodeDracoSequential(hdr DracoHeader, payload []byte, attrIDs map[string]int) (*DracoMesh, error) {
	// Built-in sequential decoder supports Draco v2.2 meshes and v2.2/v2.3 point clouds.
	if hdr.EncoderType == DracoEncoderTriangularMesh {
		if hdr.MajorVersion != 2 || hdr.MinorVersion != 2 {
			return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (sequential mesh v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
				ErrUnsupportedCompression, hdr.MajorVersion, hdr.MinorVersion)
		}
	} else {
		if hdr.MajorVersion != 2 || (hdr.MinorVersion != 2 && hdr.MinorVersion != 3) {
			return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (sequential point cloud v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
				ErrUnsupportedCompression, hdr.MajorVersion, hdr.MinorVersion)
		}
	}

	if (hdr.Flags & DracoFlagMetadata) != 0 {
		return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (sequential v%d.%d with metadata): register a decoder via vrmx.RegisterDracoDecoder",
			ErrUnsupportedCompression, hdr.MajorVersion, hdr.MinorVersion)
	}

	r := &dracoReader{buf: payload}
	mesh := &DracoMesh{}

	var numPoints uint32
	if hdr.EncoderType == DracoEncoderTriangularMesh {
		numFaces, err := r.readVarUint32()
		if err != nil {
			return nil, err
		}
		numPoints, err = r.readVarUint32()
		if err != nil {
			return nil, err
		}
		hi, indexCount64 := bits.Mul64(uint64(numFaces), 3)
		if hi != 0 || indexCount64 > maxAccessorCount || uint64(numPoints) > maxAccessorCount {
			return nil, fmt.Errorf("vrmx: Draco sequential geometry counts (%d faces, %d points) exceed limit", numFaces, numPoints)
		}

		connMethod, err := r.readU8()
		if err != nil {
			return nil, err
		}
		if connMethod != dracoSeqConnUncompressed {
			return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (sequential compressed connectivity method=%d v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
				ErrUnsupportedCompression, connMethod, hdr.MajorVersion, hdr.MinorVersion)
		}

		if indexCount64 > 0 && numPoints == 0 {
			return nil, errors.New("vrmx: Draco sequential mesh has faces but zero points")
		}

		var minBytesPerIndex uint64 = 1
		switch {
		case numPoints < 256:
			minBytesPerIndex = 1
		case numPoints < (1 << 16):
			minBytesPerIndex = 2
		case numPoints < (1 << 21):
			minBytesPerIndex = 1 // varuint32 is at least 1 byte per index
		default:
			minBytesPerIndex = 4
		}
		hiM, minIndexBytes := bits.Mul64(indexCount64, minBytesPerIndex)
		if hiM != 0 || minIndexBytes > uint64(len(r.buf)-r.pos) {
			return nil, errors.New("vrmx: Draco sequential index payload truncated")
		}

		indexCount := int(indexCount64)
		mesh.Indices = make([]uint32, indexCount)
		switch {
		case numPoints < 256:
			for i := 0; i < indexCount; i++ {
				v, err := r.readU8()
				if err != nil {
					return nil, err
				}
				if uint32(v) >= numPoints {
					return nil, fmt.Errorf("vrmx: Draco sequential index[%d]=%d out of bounds (numPoints=%d)", i, v, numPoints)
				}
				mesh.Indices[i] = uint32(v)
			}
		case numPoints < (1 << 16):
			for i := 0; i < indexCount; i++ {
				v, err := r.readU16()
				if err != nil {
					return nil, err
				}
				if uint32(v) >= numPoints {
					return nil, fmt.Errorf("vrmx: Draco sequential index[%d]=%d out of bounds (numPoints=%d)", i, v, numPoints)
				}
				mesh.Indices[i] = uint32(v)
			}
		case numPoints < (1 << 21):
			for i := 0; i < indexCount; i++ {
				v, err := r.readVarUint32()
				if err != nil {
					return nil, err
				}
				if v >= numPoints {
					return nil, fmt.Errorf("vrmx: Draco sequential index[%d]=%d out of bounds (numPoints=%d)", i, v, numPoints)
				}
				mesh.Indices[i] = v
			}
		default:
			for i := 0; i < indexCount; i++ {
				v, err := r.readU32()
				if err != nil {
					return nil, err
				}
				if v >= numPoints {
					return nil, fmt.Errorf("vrmx: Draco sequential index[%d]=%d out of bounds (numPoints=%d)", i, v, numPoints)
				}
				mesh.Indices[i] = v
			}
		}
	} else {
		// Draco PointCloudSequentialDecoder stores num_points as a fixed little-endian int32.
		rawNumPoints, err := r.readU32()
		if err != nil {
			return nil, err
		}
		if int32(rawNumPoints) < 0 || uint64(rawNumPoints) > maxAccessorCount {
			return nil, fmt.Errorf("vrmx: Draco sequential point count %d invalid", int32(rawNumPoints))
		}
		numPoints = rawNumPoints
	}

	// Build reverse lookup: uniqueID -> glTF attribute semantic name.
	idToName := make(map[uint32]string, len(attrIDs))
	for name, id := range attrIDs {
		if id >= 0 {
			idToName[uint32(id)] = name
		}
	}

	numAttrDecoders, err := r.readU8()
	if err != nil {
		return nil, err
	}
	if numAttrDecoders > 64 {
		return nil, fmt.Errorf("vrmx: Draco sequential attribute decoder count %d exceeds limit", numAttrDecoders)
	}

	// Per Draco spec (ParseAttributeDecodersData), per-decoder (dataID, decoderType,
	// traversalMethod) headers are ONLY present for MESH_EDGEBREAKER_ENCODING, never Sequential.
	// Attribute metadata per decoder.
	decoders := make([][]dracoAttrDesc, numAttrDecoders)
	for i := 0; i < int(numAttrDecoders); i++ {
		numAttrs, err := r.readVarUint32()
		if err != nil {
			return nil, err
		}
		if numAttrs > 64 {
			return nil, fmt.Errorf("vrmx: Draco sequential attribute count %d exceeds limit", numAttrs)
		}
		attrs := make([]dracoAttrDesc, numAttrs)
		for j := 0; j < int(numAttrs); j++ {
			attType, err := r.readU8()
			if err != nil {
				return nil, err
			}
			dataType, err := r.readU8()
			if err != nil {
				return nil, err
			}
			numComp, err := r.readU8()
			if err != nil {
				return nil, err
			}
			norm, err := r.readU8()
			if err != nil {
				return nil, err
			}
			uid, err := r.readVarUint32()
			if err != nil {
				return nil, err
			}
			attrs[j] = dracoAttrDesc{
				attType:       attType,
				dataType:      dataType,
				numComponents: numComp,
				normalized:    norm,
				uniqueID:      uid,
			}
		}
		for j := 0; j < int(numAttrs); j++ {
			seqType, err := r.readU8()
			if err != nil {
				return nil, err
			}
			attrs[j].seqType = seqType
		}
		decoders[i] = attrs
	}

	// Decode attribute payloads.
	for _, attrs := range decoders {
		for _, attr := range attrs {
			if attr.seqType != dracoSeqAttrGeneric {
				return nil, fmt.Errorf("%w: KHR_draco_mesh_compression (sequential encoded attribute type=%d v%d.%d): register a decoder via vrmx.RegisterDracoDecoder",
					ErrUnsupportedCompression, attr.seqType, hdr.MajorVersion, hdr.MinorVersion)
			}
			compSize, ok := dracoDataTypeSize(attr.dataType)
			if !ok {
				return nil, fmt.Errorf("vrmx: Draco unsupported attribute dataType %d", attr.dataType)
			}
			if attr.numComponents == 0 || attr.numComponents > 16 {
				return nil, fmt.Errorf("vrmx: Draco invalid attribute numComponents %d", attr.numComponents)
			}
			elemBytes := uint64(attr.numComponents) * uint64(compSize)
			hi, byteLen := bits.Mul64(uint64(numPoints), elemBytes)
			if hi != 0 {
				return nil, errors.New("vrmx: Draco attribute payload size overflow")
			}
			raw, err := r.readBytes(byteLen)
			if err != nil {
				return nil, err
			}

			semantic := idToName[attr.uniqueID]
			if semantic == "" {
				// Fallback to Draco built-in attribute type when attrIDs map is omitted.
				switch attr.attType {
				case 0:
					semantic = "POSITION"
				case 1:
					semantic = "NORMAL"
				case 2:
					semantic = "COLOR_0"
				case 3:
					semantic = "TEXCOORD_0"
				}
			}
			assignDracoAttribute(mesh, semantic, attr, int(numPoints), raw)
		}
	}

	return mesh, nil
}

func readDracoFloat(raw []byte, dt uint8, normalized bool) float32 {
	switch dt {
	case dracoDTFloat32:
		f := math.Float32frombits(binary.LittleEndian.Uint32(raw))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return 0
		}
		return f
	case dracoDTUInt8:
		v := raw[0]
		if normalized {
			return float32(v) / 255.0
		}
		return float32(v)
	case dracoDTInt8:
		v := int8(raw[0])
		if normalized {
			f := float32(v) / 127.0
			if f < -1 {
				return -1
			}
			return f
		}
		return float32(v)
	case dracoDTUInt16:
		v := binary.LittleEndian.Uint16(raw)
		if normalized {
			return float32(v) / 65535.0
		}
		return float32(v)
	case dracoDTInt16:
		v := int16(binary.LittleEndian.Uint16(raw))
		if normalized {
			f := float32(v) / 32767.0
			if f < -1 {
				return -1
			}
			return f
		}
		return float32(v)
	case dracoDTUInt32:
		return float32(binary.LittleEndian.Uint32(raw))
	case dracoDTInt32:
		return float32(int32(binary.LittleEndian.Uint32(raw)))
	default:
		return 0
	}
}

func readDracoUInt16(raw []byte, dt uint8) uint16 {
	switch dt {
	case dracoDTUInt8:
		return uint16(raw[0])
	case dracoDTUInt16:
		return binary.LittleEndian.Uint16(raw)
	case dracoDTUInt32:
		return uint16(binary.LittleEndian.Uint32(raw))
	default:
		return 0
	}
}

func assignDracoAttribute(mesh *DracoMesh, semantic string, attr dracoAttrDesc, count int, raw []byte) {
	compSize, ok := dracoDataTypeSize(attr.dataType)
	if !ok {
		return
	}
	nc := int(attr.numComponents)
	stride := nc * compSize
	norm := attr.normalized != 0

	switch semantic {
	case "POSITION":
		if nc < 3 {
			return
		}
		mesh.Positions = make([][3]float32, count)
		for i := 0; i < count; i++ {
			base := i * stride
			mesh.Positions[i] = [3]float32{
				readDracoFloat(raw[base+0*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+1*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+2*compSize:], attr.dataType, norm),
			}
		}
	case "NORMAL":
		if nc < 3 {
			return
		}
		mesh.Normals = make([][3]float32, count)
		for i := 0; i < count; i++ {
			base := i * stride
			mesh.Normals[i] = [3]float32{
				readDracoFloat(raw[base+0*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+1*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+2*compSize:], attr.dataType, norm),
			}
		}
	case "TEXCOORD_0":
		if nc < 2 {
			return
		}
		mesh.UVs = make([][2]float32, count)
		for i := 0; i < count; i++ {
			base := i * stride
			mesh.UVs[i] = [2]float32{
				readDracoFloat(raw[base+0*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+1*compSize:], attr.dataType, norm),
			}
		}
	case "COLOR_0":
		if nc < 3 {
			return
		}
		mesh.Colors = make([][4]float32, count)
		for i := 0; i < count; i++ {
			base := i * stride
			a := float32(1)
			if nc >= 4 {
				a = readDracoFloat(raw[base+3*compSize:], attr.dataType, norm)
			}
			mesh.Colors[i] = [4]float32{
				readDracoFloat(raw[base+0*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+1*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+2*compSize:], attr.dataType, norm),
				a,
			}
		}
	case "JOINTS_0":
		if nc < 4 {
			return
		}
		mesh.Joints = make([][4]uint16, count)
		for i := 0; i < count; i++ {
			base := i * stride
			mesh.Joints[i] = [4]uint16{
				readDracoUInt16(raw[base+0*compSize:], attr.dataType),
				readDracoUInt16(raw[base+1*compSize:], attr.dataType),
				readDracoUInt16(raw[base+2*compSize:], attr.dataType),
				readDracoUInt16(raw[base+3*compSize:], attr.dataType),
			}
		}
	case "WEIGHTS_0":
		if nc < 4 {
			return
		}
		mesh.Weights = make([][4]float32, count)
		for i := 0; i < count; i++ {
			base := i * stride
			mesh.Weights[i] = [4]float32{
				readDracoFloat(raw[base+0*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+1*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+2*compSize:], attr.dataType, norm),
				readDracoFloat(raw[base+3*compSize:], attr.dataType, norm),
			}
		}
	}
}
