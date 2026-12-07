package vrmx

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"math/bits"
	"strings"

	_ "golang.org/x/image/webp"
)

const (
	glbMagic     uint32 = 0x46546C67 // "glTF"
	glbVersion2  uint32 = 2
	glbChunkJSON uint32 = 0x4E4F534A // "JSON"
	glbChunkBIN  uint32 = 0x004E4942 // "BIN\0"

	// glTF 2.0 component types
	gltfComponentByte          = 5120
	gltfComponentUnsignedByte  = 5121
	gltfComponentShort         = 5122
	gltfComponentUnsignedShort = 5123
	gltfComponentUnsignedInt   = 5125
	gltfComponentFloat         = 5126

	// glTF 2.0 primitive modes
	gltfModePoints        = 0
	gltfModeLines         = 1
	gltfModeLineLoop      = 2
	gltfModeLineStrip     = 3
	gltfModeTriangles     = 4
	gltfModeTriangleStrip = 5
	gltfModeTriangleFan   = 6

	// Safety limits to guard against OOM on malformed/adversarial files.
	maxAccessorCount     = 8_000_000
	maxBufferViewStride  = 252 // glTF 2.0 §3.6.2.2
	maxImageDim          = 16384
	maxImagePixels       = 64 * 1024 * 1024
	maxTotalDecodedBytes = 512 << 20 // 512 MiB cumulative decode budget per document
)

var supportedRequiredExtensions = map[string]bool{
	"VRMC_vrm":                          true,
	"VRM":                               true,
	"VRMC_springBone":                   true,
	"VRMC_springBone_extended_collider": true,
	"VRMC_materials_mtoon":              true,
	"VRMC_node_constraint":              true,
	"VRMC_vrm_animation":                true,
	"EXT_meshopt_compression":           true,
	"KHR_meshopt_compression":           true,
	"KHR_texture_basisu":                true,
	"KHR_materials_unlit":               true,
	"KHR_texture_transform":             true,
	"EXT_texture_webp":                  true,
	"KHR_draco_mesh_compression":        true,
}

// Sampler wrap and filter constants matching glTF 2.0 / OpenGL / WebGPU semantics.
const (
	FilterNearest              = 9728
	FilterLinear               = 9729
	FilterNearestMipmapNearest = 9984
	FilterLinearMipmapNearest  = 9985
	FilterNearestMipmapLinear  = 9986
	FilterLinearMipmapLinear   = 9987

	WrapClampToEdge    = 33071
	WrapMirroredRepeat = 33648
	WrapRepeat         = 10497
)

// Sampler describes texture filtering and wrapping modes.
type Sampler struct {
	MagFilter int
	MinFilter int
	WrapS     int
	WrapT     int
}

// Texture holds a decoded straight-alpha NRGBA image and its sampler settings.
type Texture struct {
	Name    string
	Image   *image.NRGBA
	Sampler Sampler
}

// glTF 2.0 JSON structures.
type gltfRoot struct {
	Asset              gltfAsset                  `json:"asset"`
	Scene              *int                       `json:"scene"`
	Scenes             []gltfScene                `json:"scenes"`
	Nodes              []gltfNode                 `json:"nodes"`
	Meshes             []gltfMesh                 `json:"meshes"`
	Skins              []gltfSkin                 `json:"skins"`
	Materials          []gltfMaterial             `json:"materials"`
	Textures           []gltfTexture              `json:"textures"`
	Samplers           []gltfSampler              `json:"samplers"`
	Images             []gltfImage                `json:"images"`
	Buffers            []gltfBuffer               `json:"buffers"`
	BufferViews        []gltfBufferView           `json:"bufferViews"`
	Accessors          []gltfAccessor             `json:"accessors"`
	Animations         []gltfAnimation            `json:"animations"`
	ExtensionsUsed     []string                   `json:"extensionsUsed"`
	ExtensionsRequired []string                   `json:"extensionsRequired"`
	Extensions         map[string]json.RawMessage `json:"extensions"`
}

type gltfAsset struct {
	Version   string `json:"version"`
	Generator string `json:"generator"`
}

type gltfScene struct {
	Name  string `json:"name"`
	Nodes []int  `json:"nodes"`
}

type gltfNode struct {
	Name        string                     `json:"name"`
	Children    []int                      `json:"children"`
	Mesh        *int                       `json:"mesh"`
	Skin        *int                       `json:"skin"`
	Matrix      []float32                  `json:"matrix"`
	Translation []float32                  `json:"translation"`
	Rotation    []float32                  `json:"rotation"`
	Scale       []float32                  `json:"scale"`
	Weights     []float32                  `json:"weights"`
	Extensions  map[string]json.RawMessage `json:"extensions"`
}

type gltfMesh struct {
	Name       string          `json:"name"`
	Primitives []gltfPrimitive `json:"primitives"`
	Weights    []float32       `json:"weights"`
}

type gltfPrimitive struct {
	Attributes map[string]int             `json:"attributes"`
	Indices    *int                       `json:"indices"`
	Material   *int                       `json:"material"`
	Mode       *int                       `json:"mode"`
	Targets    []map[string]int           `json:"targets"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfSkin struct {
	Name                string `json:"name"`
	InverseBindMatrices *int   `json:"inverseBindMatrices"`
	Skeleton            *int   `json:"skeleton"`
	Joints              []int  `json:"joints"`
}

type gltfMaterial struct {
	Name                 string                     `json:"name"`
	PBRMetallicRoughness *gltfPBRMetallicRoughness  `json:"pbrMetallicRoughness"`
	NormalTexture        *gltfTextureInfo           `json:"normalTexture"`
	OcclusionTexture     *gltfTextureInfo           `json:"occlusionTexture"`
	EmissiveTexture      *gltfTextureInfo           `json:"emissiveTexture"`
	EmissiveFactor       []float32                  `json:"emissiveFactor"`
	AlphaMode            string                     `json:"alphaMode"`
	AlphaCutoff          *float32                   `json:"alphaCutoff"`
	DoubleSided          bool                       `json:"doubleSided"`
	Extensions           map[string]json.RawMessage `json:"extensions"`
}

type gltfPBRMetallicRoughness struct {
	BaseColorFactor          []float32        `json:"baseColorFactor"`
	BaseColorTexture         *gltfTextureInfo `json:"baseColorTexture"`
	MetallicFactor           *float32         `json:"metallicFactor"`
	RoughnessFactor          *float32         `json:"roughnessFactor"`
	MetallicRoughnessTexture *gltfTextureInfo `json:"metallicRoughnessTexture"`
}

type gltfTextureInfo struct {
	Index      int                        `json:"index"`
	TexCoord   int                        `json:"texCoord"`
	Scale      *float32                   `json:"scale"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfTexture struct {
	Name       string                     `json:"name"`
	Sampler    *int                       `json:"sampler"`
	Source     *int                       `json:"source"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfSampler struct {
	MagFilter *int `json:"magFilter"`
	MinFilter *int `json:"minFilter"`
	WrapS     *int `json:"wrapS"`
	WrapT     *int `json:"wrapT"`
}

type gltfImage struct {
	Name       string `json:"name"`
	URI        string `json:"uri"`
	MimeType   string `json:"mimeType"`
	BufferView *int   `json:"bufferView"`
}

type gltfBuffer struct {
	URI        string                     `json:"uri"`
	ByteLength int                        `json:"byteLength"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfBufferView struct {
	Buffer     int                        `json:"buffer"`
	ByteOffset int                        `json:"byteOffset"`
	ByteLength int                        `json:"byteLength"`
	ByteStride int                        `json:"byteStride"`
	Target     int                        `json:"target"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type gltfAccessor struct {
	BufferView    *int                `json:"bufferView"`
	ByteOffset    int                 `json:"byteOffset"`
	ComponentType int                 `json:"componentType"`
	Normalized    bool                `json:"normalized"`
	Count         int                 `json:"count"`
	Type          string              `json:"type"`
	Sparse        *gltfAccessorSparse `json:"sparse"`
}

type gltfAccessorSparse struct {
	Count   int                       `json:"count"`
	Indices gltfAccessorSparseIndices `json:"indices"`
	Values  gltfAccessorSparseValues  `json:"values"`
}

type gltfAccessorSparseIndices struct {
	BufferView    int `json:"bufferView"`
	ByteOffset    int `json:"byteOffset"`
	ComponentType int `json:"componentType"`
}

type gltfAccessorSparseValues struct {
	BufferView int `json:"bufferView"`
	ByteOffset int `json:"byteOffset"`
}

type gltfAnimation struct {
	Name     string                 `json:"name"`
	Channels []gltfAnimationChannel `json:"channels"`
	Samplers []gltfAnimationSampler `json:"samplers"`
}

type gltfAnimationChannel struct {
	Sampler int                        `json:"sampler"`
	Target  gltfAnimationChannelTarget `json:"target"`
}

type gltfAnimationChannelTarget struct {
	Node *int   `json:"node"`
	Path string `json:"path"`
}

type gltfAnimationSampler struct {
	Input         int    `json:"input"`
	Interpolation string `json:"interpolation"`
	Output        int    `json:"output"`
}

// glbDocument holds the parsed JSON root and decoded binary buffer payloads.
type glbDocument struct {
	root            gltfRoot
	buffers         [][]byte
	fallbackBuffers []bool
	meshoptCache    map[int][]byte
	floatAccCache   map[int][]float32
	uintAccCache    map[int][]uint32
	decodedBytes    uint64
	maxDecodedBytes uint64
}

func (d *glbDocument) reserveDecodedBytes(n uint64) error {
	limit := d.maxDecodedBytes
	if limit == 0 {
		limit = maxTotalDecodedBytes
	}
	next, carry := bits.Add64(d.decodedBytes, n, 0)
	if carry != 0 || next > limit {
		return fmt.Errorf("vrmx: cumulative decoded memory exceeds limit (%d bytes)", limit)
	}
	d.decodedBytes = next
	return nil
}

func (d *glbDocument) hasRequiredExtension(name string) bool {
	for _, ext := range d.root.ExtensionsRequired {
		if ext == name {
			return true
		}
	}
	return false
}

func isValidGLTFVersion(v string) bool {
	if v == "" {
		return true
	}
	if !strings.HasPrefix(v, "2.") || len(v) < 3 {
		return false
	}
	for i := 2; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

func isMeshoptFallbackBuffer(buf gltfBuffer) (bool, error) {
	type meshoptBufExt struct {
		Fallback bool `json:"fallback"`
	}
	for _, key := range []string{"EXT_meshopt_compression", "KHR_meshopt_compression"} {
		raw, ok := buf.Extensions[key]
		if !ok || len(raw) == 0 {
			continue
		}
		var ext meshoptBufExt
		if err := json.Unmarshal(raw, &ext); err != nil {
			return false, fmt.Errorf("invalid %s buffer extension: %w", key, err)
		}
		if ext.Fallback {
			return true, nil
		}
	}
	return false, nil
}

// parseGLB parses a binary GLB v2 payload with strict bounds validation.
func parseGLB(data []byte) (*glbDocument, error) {
	if len(data) < 12 {
		return nil, errors.New("vrmx: data too short for GLB header")
	}
	magic := binary.LittleEndian.Uint32(data[0:4])
	if magic != glbMagic {
		return nil, fmt.Errorf("vrmx: invalid GLB magic 0x%08x", magic)
	}
	version := binary.LittleEndian.Uint32(data[4:8])
	if version != glbVersion2 {
		return nil, fmt.Errorf("vrmx: unsupported GLB version %d (expected 2)", version)
	}
	totalLen := binary.LittleEndian.Uint32(data[8:12])
	if totalLen < 12 || uint64(totalLen) > uint64(len(data)) {
		return nil, fmt.Errorf("vrmx: invalid GLB total length %d (available %d)", totalLen, len(data))
	}
	if totalLen%4 != 0 {
		return nil, fmt.Errorf("vrmx: GLB total length %d is not 4-byte aligned", totalLen)
	}

	var jsonChunk []byte
	var binChunk []byte
	offset := uint64(12)
	limit := uint64(totalLen)
	chunkIdx := 0

	for offset < limit {
		if limit-offset < 8 {
			return nil, errors.New("vrmx: truncated GLB chunk header")
		}
		chunkLen := uint64(binary.LittleEndian.Uint32(data[offset : offset+4]))
		chunkType := binary.LittleEndian.Uint32(data[offset+4 : offset+8])
		offset += 8
		if chunkLen%4 != 0 {
			return nil, fmt.Errorf("vrmx: GLB chunk %d length %d is not 4-byte aligned", chunkIdx, chunkLen)
		}
		if chunkLen > limit-offset {
			return nil, fmt.Errorf("vrmx: GLB chunk overflows container (len %d, remaining %d)", chunkLen, limit-offset)
		}
		payload := data[offset : offset+chunkLen]
		offset += chunkLen

		if chunkIdx == 0 {
			if chunkType != glbChunkJSON {
				return nil, fmt.Errorf("vrmx: first GLB chunk must be JSON (got 0x%08x)", chunkType)
			}
			jsonChunk = payload
		} else {
			switch chunkType {
			case glbChunkJSON:
				return nil, errors.New("vrmx: duplicate JSON chunk in GLB")
			case glbChunkBIN:
				if chunkIdx != 1 || binChunk != nil {
					return nil, errors.New("vrmx: duplicate or misplaced BIN chunk in GLB")
				}
				binChunk = payload
			default:
				// Per glTF 2.0 §4.4, skip unknown chunks following the standard chunks.
			}
		}
		chunkIdx++
	}

	if jsonChunk == nil {
		return nil, errors.New("vrmx: missing JSON chunk in GLB")
	}

	var root gltfRoot
	if err := json.Unmarshal(jsonChunk, &root); err != nil {
		return nil, fmt.Errorf("vrmx: invalid glTF JSON: %w", err)
	}
	if !isValidGLTFVersion(root.Asset.Version) {
		return nil, fmt.Errorf("vrmx: unsupported glTF asset version %q (expected 2.x)", root.Asset.Version)
	}
	for _, reqExt := range root.ExtensionsRequired {
		if !supportedRequiredExtensions[reqExt] {
			return nil, fmt.Errorf("vrmx: unsupported required glTF extension %q", reqExt)
		}
	}

	doc := &glbDocument{
		root:            root,
		buffers:         make([][]byte, len(root.Buffers)),
		fallbackBuffers: make([]bool, len(root.Buffers)),
		maxDecodedBytes: maxTotalDecodedBytes,
	}

	for i, buf := range root.Buffers {
		if buf.ByteLength < 0 {
			return nil, fmt.Errorf("vrmx: buffer %d has negative byteLength", i)
		}
		fallback, err := isMeshoptFallbackBuffer(buf)
		if err != nil {
			return nil, fmt.Errorf("vrmx: buffer %d: %w", i, err)
		}
		if fallback {
			doc.fallbackBuffers[i] = true
			doc.buffers[i] = nil
			continue
		}
		switch {
		case buf.URI == "":
			if i == 0 && binChunk != nil {
				if buf.ByteLength > len(binChunk) {
					return nil, fmt.Errorf("vrmx: buffer 0 byteLength %d exceeds BIN chunk %d", buf.ByteLength, len(binChunk))
				}
				doc.buffers[i] = binChunk[:buf.ByteLength]
			} else if buf.ByteLength == 0 {
				doc.buffers[i] = nil
			} else {
				return nil, fmt.Errorf("vrmx: buffer %d missing BIN chunk data", i)
			}
		case strings.HasPrefix(buf.URI, "data:"):
			decoded, err := decodeDataURI(buf.URI)
			if err != nil {
				return nil, fmt.Errorf("vrmx: buffer %d data URI: %w", i, err)
			}
			if buf.ByteLength > len(decoded) {
				return nil, fmt.Errorf("vrmx: buffer %d byteLength %d exceeds data URI size %d", i, buf.ByteLength, len(decoded))
			}
			doc.buffers[i] = decoded[:buf.ByteLength]
		default:
			return nil, fmt.Errorf("vrmx: external buffer URI %q is not supported in GLB", buf.URI)
		}
	}

	return doc, nil
}

func decodeDataURI(uri string) ([]byte, error) {
	comma := strings.IndexByte(uri, ',')
	if comma < 0 {
		return nil, errors.New("malformed data URI")
	}
	header := uri[:comma]
	payload := uri[comma+1:]
	if strings.Contains(header, ";base64") {
		return base64.StdEncoding.DecodeString(payload)
	}
	return []byte(payload), nil
}

func componentByteSize(componentType int) (int, error) {
	switch componentType {
	case gltfComponentByte, gltfComponentUnsignedByte:
		return 1, nil
	case gltfComponentShort, gltfComponentUnsignedShort:
		return 2, nil
	case gltfComponentUnsignedInt, gltfComponentFloat:
		return 4, nil
	default:
		return 0, fmt.Errorf("vrmx: unsupported componentType %d", componentType)
	}
}

func accessorNumComponents(typ string) (int, error) {
	switch typ {
	case "SCALAR":
		return 1, nil
	case "VEC2":
		return 2, nil
	case "VEC3":
		return 3, nil
	case "VEC4", "MAT2":
		return 4, nil
	case "MAT3":
		return 9, nil
	case "MAT4":
		return 16, nil
	default:
		return 0, fmt.Errorf("vrmx: unsupported accessor type %q", typ)
	}
}

func (d *glbDocument) bufferViewSlice(bvIdx int) ([]byte, *gltfBufferView, error) {
	if bvIdx < 0 || bvIdx >= len(d.root.BufferViews) {
		return nil, nil, fmt.Errorf("vrmx: bufferView index %d out of range", bvIdx)
	}
	bv := &d.root.BufferViews[bvIdx]
	if bv.ByteStride < 0 || bv.ByteStride > maxBufferViewStride {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d invalid byteStride %d", bvIdx, bv.ByteStride)
	}

	// Handle EXT_meshopt_compression / KHR_meshopt_compression transparently.
	if rawExt, ok := bv.Extensions["EXT_meshopt_compression"]; ok && len(rawExt) > 0 {
		return d.decodeMeshoptView(bvIdx, bv, rawExt)
	}
	if rawExt, ok := bv.Extensions["KHR_meshopt_compression"]; ok && len(rawExt) > 0 {
		return d.decodeMeshoptView(bvIdx, bv, rawExt)
	}

	if bv.Buffer < 0 || bv.Buffer >= len(d.buffers) {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d references invalid buffer %d", bvIdx, bv.Buffer)
	}
	if bv.Buffer < len(d.fallbackBuffers) && d.fallbackBuffers[bv.Buffer] {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d references meshopt fallback buffer %d without meshopt extension", bvIdx, bv.Buffer)
	}
	buf := d.buffers[bv.Buffer]
	if bv.ByteOffset < 0 || bv.ByteLength < 0 {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d has negative offset/length", bvIdx)
	}
	end, carry := bits.Add64(uint64(bv.ByteOffset), uint64(bv.ByteLength), 0)
	if carry != 0 || end > uint64(len(buf)) {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d out of buffer bounds", bvIdx)
	}
	return buf[bv.ByteOffset : bv.ByteOffset+bv.ByteLength], bv, nil
}

func (d *glbDocument) decodeMeshoptView(bvIdx int, bv *gltfBufferView, rawExt json.RawMessage) ([]byte, *gltfBufferView, error) {
	if cached, ok := d.meshoptCache[bvIdx]; ok {
		return cached, bv, nil
	}
	ext, err := ParseMeshoptBufferViewExt(rawExt)
	if err != nil {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt ext: %w", bvIdx, err)
	}
	if ext.Buffer < 0 || ext.Buffer >= len(d.buffers) {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt invalid buffer %d", bvIdx, ext.Buffer)
	}
	if ext.Buffer < len(d.fallbackBuffers) && d.fallbackBuffers[ext.Buffer] {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt extension cannot reference fallback buffer %d", bvIdx, ext.Buffer)
	}
	buf := d.buffers[ext.Buffer]
	end, carry := bits.Add64(uint64(ext.ByteOffset), uint64(ext.ByteLength), 0)
	if ext.ByteOffset < 0 || ext.ByteLength < 0 || carry != 0 || end > uint64(len(buf)) {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt slice out of bounds", bvIdx)
	}
	hi, totalBytes := bits.Mul64(uint64(ext.Count), uint64(ext.ByteStride))
	if hi != 0 || totalBytes > meshoptMaxDecodedBytes {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt decoded size exceeds limit", bvIdx)
	}
	if err := d.reserveDecodedBytes(totalBytes); err != nil {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt: %w", bvIdx, err)
	}
	decoded, err := DecodeMeshoptBufferView(buf[ext.ByteOffset:ext.ByteOffset+ext.ByteLength], ext.Count, ext.ByteStride, ext.Mode, ext.Filter)
	if err != nil {
		return nil, nil, fmt.Errorf("vrmx: bufferView %d meshopt decode: %w", bvIdx, err)
	}
	if d.meshoptCache == nil {
		d.meshoptCache = make(map[int][]byte)
	}
	d.meshoptCache[bvIdx] = decoded
	return decoded, bv, nil
}

func readComponentAsFloat32(b []byte, componentType int, normalized bool) float32 {
	switch componentType {
	case gltfComponentByte:
		v := int8(b[0])
		if normalized {
			f := float32(v) / 127.0
			if f < -1.0 {
				return -1.0
			}
			return f
		}
		return float32(v)
	case gltfComponentUnsignedByte:
		v := b[0]
		if normalized {
			return float32(v) / 255.0
		}
		return float32(v)
	case gltfComponentShort:
		v := int16(binary.LittleEndian.Uint16(b))
		if normalized {
			f := float32(v) / 32767.0
			if f < -1.0 {
				return -1.0
			}
			return f
		}
		return float32(v)
	case gltfComponentUnsignedShort:
		v := binary.LittleEndian.Uint16(b)
		if normalized {
			return float32(v) / 65535.0
		}
		return float32(v)
	case gltfComponentUnsignedInt:
		v := binary.LittleEndian.Uint32(b)
		if normalized {
			return float32(float64(v) / 4294967295.0)
		}
		return float32(v)
	case gltfComponentFloat:
		f := math.Float32frombits(binary.LittleEndian.Uint32(b))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			return 0
		}
		return f
	default:
		return 0
	}
}

func readComponentAsUint32(b []byte, componentType int) uint32 {
	switch componentType {
	case gltfComponentUnsignedByte:
		return uint32(b[0])
	case gltfComponentUnsignedShort:
		return uint32(binary.LittleEndian.Uint16(b))
	case gltfComponentUnsignedInt:
		return binary.LittleEndian.Uint32(b)
	case gltfComponentByte:
		if v := int8(b[0]); v > 0 {
			return uint32(v)
		}
		return 0
	case gltfComponentShort:
		if v := int16(binary.LittleEndian.Uint16(b)); v > 0 {
			return uint32(v)
		}
		return 0
	default:
		return 0
	}
}

func (d *glbDocument) prepareAccessorBase(accIdx int, acc *gltfAccessor, elemSize int) (raw []byte, stride int, err error) {
	if acc.BufferView == nil {
		return nil, 0, nil
	}
	var bv *gltfBufferView
	raw, bv, err = d.bufferViewSlice(*acc.BufferView)
	if err != nil {
		return nil, 0, err
	}
	stride = bv.ByteStride
	if stride == 0 {
		stride = elemSize
	} else if stride < elemSize {
		return nil, 0, fmt.Errorf("vrmx: accessor %d byteStride %d smaller than element size %d", accIdx, stride, elemSize)
	}
	if acc.Count > 0 {
		hi, span := bits.Mul64(uint64(acc.Count-1), uint64(stride))
		if hi != 0 {
			return nil, 0, fmt.Errorf("vrmx: accessor %d byte span overflow", accIdx)
		}
		end1, c1 := bits.Add64(uint64(acc.ByteOffset), span, 0)
		needed, c2 := bits.Add64(end1, uint64(elemSize), 0)
		if c1 != 0 || c2 != 0 || needed > uint64(len(raw)) {
			return nil, 0, fmt.Errorf("vrmx: accessor %d exceeds bufferView bounds", accIdx)
		}
	}
	return raw, stride, nil
}

func (d *glbDocument) prepareAccessorSparse(accIdx int, acc *gltfAccessor, elemSize int) (idxRaw, valRaw []byte, idxSize int, err error) {
	if acc.Sparse == nil {
		return nil, nil, 0, nil
	}
	sp := acc.Sparse
	if sp.Count < 0 || sp.Count > acc.Count {
		return nil, nil, 0, fmt.Errorf("vrmx: accessor %d sparse count %d invalid", accIdx, sp.Count)
	}
	if sp.Indices.ByteOffset < 0 || sp.Values.ByteOffset < 0 {
		return nil, nil, 0, fmt.Errorf("vrmx: accessor %d sparse negative byteOffset", accIdx)
	}
	switch sp.Indices.ComponentType {
	case gltfComponentUnsignedByte:
		idxSize = 1
	case gltfComponentUnsignedShort:
		idxSize = 2
	case gltfComponentUnsignedInt:
		idxSize = 4
	default:
		return nil, nil, 0, fmt.Errorf("vrmx: accessor %d sparse indices unsupported componentType %d", accIdx, sp.Indices.ComponentType)
	}
	if sp.Count == 0 {
		return nil, nil, idxSize, nil
	}
	idxRaw, _, err = d.bufferViewSlice(sp.Indices.BufferView)
	if err != nil {
		return nil, nil, 0, err
	}
	valRaw, _, err = d.bufferViewSlice(sp.Values.BufferView)
	if err != nil {
		return nil, nil, 0, err
	}
	hi1, idxBytes := bits.Mul64(uint64(sp.Count), uint64(idxSize))
	idxEnd, c1 := bits.Add64(uint64(sp.Indices.ByteOffset), idxBytes, 0)
	if hi1 != 0 || c1 != 0 || idxEnd > uint64(len(idxRaw)) {
		return nil, nil, 0, fmt.Errorf("vrmx: accessor %d sparse indices out of bounds", accIdx)
	}
	hi2, valBytes := bits.Mul64(uint64(sp.Count), uint64(elemSize))
	valEnd, c2 := bits.Add64(uint64(sp.Values.ByteOffset), valBytes, 0)
	if hi2 != 0 || c2 != 0 || valEnd > uint64(len(valRaw)) {
		return nil, nil, 0, fmt.Errorf("vrmx: accessor %d sparse values out of bounds", accIdx)
	}
	return idxRaw, valRaw, idxSize, nil
}

// readAccessorFloats reads all elements of an accessor as a flat []float32 slice
// of length acc.Count * numComponents, applying normalization and sparse overrides.
func (d *glbDocument) readAccessorFloats(accIdx int) ([]float32, int, error) {
	if accIdx < 0 || accIdx >= len(d.root.Accessors) {
		return nil, 0, fmt.Errorf("vrmx: accessor %d out of range", accIdx)
	}
	acc := &d.root.Accessors[accIdx]
	numComp, err := accessorNumComponents(acc.Type)
	if err != nil {
		return nil, 0, err
	}
	if cached, ok := d.floatAccCache[accIdx]; ok {
		return cached, numComp, nil
	}
	if acc.Count < 0 || acc.Count > maxAccessorCount {
		return nil, 0, fmt.Errorf("vrmx: accessor %d has invalid count %d", accIdx, acc.Count)
	}
	if acc.ByteOffset < 0 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d has negative byteOffset", accIdx)
	}
	compSize, err := componentByteSize(acc.ComponentType)
	if err != nil {
		return nil, 0, err
	}
	hi, totalFloats := bits.Mul64(uint64(acc.Count), uint64(numComp))
	if hi != 0 || totalFloats > maxAccessorCount*16 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d too large (%d floats)", accIdx, totalFloats)
	}
	hiB, byteBudget := bits.Mul64(totalFloats, 4)
	if hiB != 0 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d byte size overflow", accIdx)
	}

	elemSize := numComp * compSize
	raw, stride, err := d.prepareAccessorBase(accIdx, acc, elemSize)
	if err != nil {
		return nil, 0, err
	}
	idxRaw, valRaw, idxSize, err := d.prepareAccessorSparse(accIdx, acc, elemSize)
	if err != nil {
		return nil, 0, err
	}
	if err := d.reserveDecodedBytes(byteBudget); err != nil {
		return nil, 0, fmt.Errorf("vrmx: accessor %d: %w", accIdx, err)
	}

	out := make([]float32, totalFloats)

	if acc.BufferView != nil && acc.Count > 0 {
		for i := 0; i < acc.Count; i++ {
			base := acc.ByteOffset + i*stride
			dst := i * numComp
			for c := 0; c < numComp; c++ {
				off := base + c*compSize
				out[dst+c] = readComponentAsFloat32(raw[off:off+compSize], acc.ComponentType, acc.Normalized)
			}
		}
	}

	if acc.Sparse != nil && acc.Sparse.Count > 0 {
		sp := acc.Sparse
		var prevIdx uint64
		for i := 0; i < sp.Count; i++ {
			ioff := sp.Indices.ByteOffset + i*idxSize
			rawTarget := uint64(readComponentAsUint32(idxRaw[ioff:ioff+idxSize], sp.Indices.ComponentType))
			if rawTarget >= uint64(acc.Count) {
				return nil, 0, fmt.Errorf("vrmx: accessor %d sparse index %d out of range", accIdx, rawTarget)
			}
			if i > 0 && rawTarget <= prevIdx {
				return nil, 0, fmt.Errorf("vrmx: accessor %d sparse indices not strictly monotonic (%d <= %d)", accIdx, rawTarget, prevIdx)
			}
			prevIdx = rawTarget
			vbase := sp.Values.ByteOffset + i*elemSize
			dst := int(rawTarget) * numComp
			for c := 0; c < numComp; c++ {
				off := vbase + c*compSize
				out[dst+c] = readComponentAsFloat32(valRaw[off:off+compSize], acc.ComponentType, acc.Normalized)
			}
		}
	}

	if d.floatAccCache == nil {
		d.floatAccCache = make(map[int][]float32)
	}
	d.floatAccCache[accIdx] = out
	return out, numComp, nil
}

// readAccessorUint32 reads an integer accessor (indices or JOINTS_0) as flat []uint32.
func (d *glbDocument) readAccessorUint32(accIdx int) ([]uint32, int, error) {
	if accIdx < 0 || accIdx >= len(d.root.Accessors) {
		return nil, 0, fmt.Errorf("vrmx: accessor %d out of range", accIdx)
	}
	acc := &d.root.Accessors[accIdx]
	numComp, err := accessorNumComponents(acc.Type)
	if err != nil {
		return nil, 0, err
	}
	if cached, ok := d.uintAccCache[accIdx]; ok {
		return cached, numComp, nil
	}
	if acc.Count < 0 || acc.Count > maxAccessorCount {
		return nil, 0, fmt.Errorf("vrmx: accessor %d has invalid count %d", accIdx, acc.Count)
	}
	if acc.ByteOffset < 0 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d has negative byteOffset", accIdx)
	}
	compSize, err := componentByteSize(acc.ComponentType)
	if err != nil {
		return nil, 0, err
	}
	hi, total := bits.Mul64(uint64(acc.Count), uint64(numComp))
	if hi != 0 || total > maxAccessorCount*4 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d too large", accIdx)
	}
	hiB, byteBudget := bits.Mul64(total, 4)
	if hiB != 0 {
		return nil, 0, fmt.Errorf("vrmx: accessor %d byte size overflow", accIdx)
	}

	elemSize := numComp * compSize
	raw, stride, err := d.prepareAccessorBase(accIdx, acc, elemSize)
	if err != nil {
		return nil, 0, err
	}
	idxRaw, valRaw, idxSize, err := d.prepareAccessorSparse(accIdx, acc, elemSize)
	if err != nil {
		return nil, 0, err
	}
	if err := d.reserveDecodedBytes(byteBudget); err != nil {
		return nil, 0, fmt.Errorf("vrmx: accessor %d: %w", accIdx, err)
	}

	out := make([]uint32, total)

	if acc.BufferView != nil && acc.Count > 0 {
		for i := 0; i < acc.Count; i++ {
			base := acc.ByteOffset + i*stride
			dst := i * numComp
			for c := 0; c < numComp; c++ {
				off := base + c*compSize
				out[dst+c] = readComponentAsUint32(raw[off:off+compSize], acc.ComponentType)
			}
		}
	}

	if acc.Sparse != nil && acc.Sparse.Count > 0 {
		sp := acc.Sparse
		var prevIdx uint64
		for i := 0; i < sp.Count; i++ {
			ioff := sp.Indices.ByteOffset + i*idxSize
			rawTarget := uint64(readComponentAsUint32(idxRaw[ioff:ioff+idxSize], sp.Indices.ComponentType))
			if rawTarget >= uint64(acc.Count) {
				return nil, 0, fmt.Errorf("vrmx: accessor %d sparse index %d out of range", accIdx, rawTarget)
			}
			if i > 0 && rawTarget <= prevIdx {
				return nil, 0, fmt.Errorf("vrmx: accessor %d sparse indices not strictly monotonic (%d <= %d)", accIdx, rawTarget, prevIdx)
			}
			prevIdx = rawTarget
			vbase := sp.Values.ByteOffset + i*elemSize
			dst := int(rawTarget) * numComp
			for c := 0; c < numComp; c++ {
				off := vbase + c*compSize
				out[dst+c] = readComponentAsUint32(valRaw[off:off+compSize], acc.ComponentType)
			}
		}
	}

	if d.uintAccCache == nil {
		d.uintAccCache = make(map[int][]uint32)
	}
	d.uintAccCache[accIdx] = out
	return out, numComp, nil
}

func unpremultiplyPixel(r, g, b, a uint8) (uint8, uint8, uint8, uint8) {
	if a == 0 {
		return 0, 0, 0, 0
	}
	if a == 255 {
		return r, g, b, 255
	}
	half := uint32(a) / 2
	ur := (uint32(r)*255 + half) / uint32(a)
	ug := (uint32(g)*255 + half) / uint32(a)
	ub := (uint32(b)*255 + half) / uint32(a)
	if ur > 255 {
		ur = 255
	}
	if ug > 255 {
		ug = 255
	}
	if ub > 255 {
		ub = 255
	}
	return uint8(ur), uint8(ug), uint8(ub), a
}

func toNRGBA(src image.Image) *image.NRGBA {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()

	switch s := src.(type) {
	case *image.NRGBA:
		if bounds.Min.X == 0 && bounds.Min.Y == 0 && s.Stride == w*4 {
			return s
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			srcRow := (bounds.Min.Y + y - s.Rect.Min.Y) * s.Stride
			srcOff := srcRow + (bounds.Min.X-s.Rect.Min.X)*4
			copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], s.Pix[srcOff:srcOff+w*4])
		}
		return dst
	case *image.RGBA:
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			srcOff := s.PixOffset(bounds.Min.X, bounds.Min.Y+y)
			dstOff := y * dst.Stride
			for x := 0; x < w; x++ {
				so := srcOff + x*4
				do := dstOff + x*4
				dst.Pix[do+0], dst.Pix[do+1], dst.Pix[do+2], dst.Pix[do+3] = unpremultiplyPixel(
					s.Pix[so+0], s.Pix[so+1], s.Pix[so+2], s.Pix[so+3],
				)
			}
		}
		return dst
	case *image.NYCbCrA:
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			dstOff := y * dst.Stride
			for x := 0; x < w; x++ {
				c := s.NYCbCrAAt(bounds.Min.X+x, bounds.Min.Y+y)
				r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
				do := dstOff + x*4
				dst.Pix[do+0] = r
				dst.Pix[do+1] = g
				dst.Pix[do+2] = b
				dst.Pix[do+3] = c.A
			}
		}
		return dst
	default:
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			dstOff := y * dst.Stride
			for x := 0; x < w; x++ {
				c := color.NRGBAModel.Convert(src.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
				do := dstOff + x*4
				dst.Pix[do+0] = c.R
				dst.Pix[do+1] = c.G
				dst.Pix[do+2] = c.B
				dst.Pix[do+3] = c.A
			}
		}
		return dst
	}
}

func (d *glbDocument) decodeImage(imgIdx int) (*image.NRGBA, error) {
	if imgIdx < 0 || imgIdx >= len(d.root.Images) {
		return nil, fmt.Errorf("vrmx: image index %d out of range", imgIdx)
	}
	imgDef := &d.root.Images[imgIdx]
	var raw []byte
	if imgDef.BufferView != nil {
		b, _, err := d.bufferViewSlice(*imgDef.BufferView)
		if err != nil {
			return nil, err
		}
		raw = b
	} else if strings.HasPrefix(imgDef.URI, "data:") {
		b, err := decodeDataURI(imgDef.URI)
		if err != nil {
			return nil, fmt.Errorf("vrmx: image %d data URI: %w", imgIdx, err)
		}
		raw = b
	} else {
		return nil, nil
	}
	if len(raw) == 0 {
		return nil, nil
	}

	if IsKTX2(raw) || strings.EqualFold(imgDef.MimeType, "image/ktx2") {
		hdr, _, err := ParseKTX2Header(raw)
		if err != nil {
			return nil, fmt.Errorf("vrmx: image %d ktx2: %w", imgIdx, err)
		}
		w := uint64(hdr.PixelWidth)
		h := uint64(hdr.PixelHeight)
		if h == 0 {
			h = 1
		}
		imgBytes := w * h * 4
		if err := d.reserveDecodedBytes(imgBytes); err != nil {
			return nil, fmt.Errorf("vrmx: image %d ktx2: %w", imgIdx, err)
		}
		nrgba, err := DecodeKTX2(raw)
		if err != nil {
			// Reclaim budget if KTX2 failed before allocating output (e.g. unsupported compression fallback).
			if d.decodedBytes >= imgBytes {
				d.decodedBytes -= imgBytes
			}
			return nil, fmt.Errorf("vrmx: image %d ktx2: %w", imgIdx, err)
		}
		return nrgba, nil
	}

	// Guard against image bombs before full decode.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("vrmx: image %d decode config: %w", imgIdx, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageDim || cfg.Height > maxImageDim ||
		uint64(cfg.Width)*uint64(cfg.Height) > maxImagePixels {
		return nil, fmt.Errorf("vrmx: image %d dimensions %dx%d exceed safety limits", imgIdx, cfg.Width, cfg.Height)
	}
	imgBytes := uint64(cfg.Width) * uint64(cfg.Height) * 4
	if err := d.reserveDecodedBytes(imgBytes); err != nil {
		return nil, fmt.Errorf("vrmx: image %d: %w", imgIdx, err)
	}

	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("vrmx: image %d decode: %w", imgIdx, err)
	}
	return toNRGBA(src), nil
}

type textureSourceExt struct {
	Source *int `json:"source"`
}

func (d *glbDocument) decodeTextures() ([]*Texture, error) {
	if len(d.root.Textures) == 0 {
		return nil, nil
	}
	decodedImages := make([]*image.NRGBA, len(d.root.Images))
	decodedFlag := make([]bool, len(d.root.Images))
	basisRequired := d.hasRequiredExtension("KHR_texture_basisu")

	textures := make([]*Texture, len(d.root.Textures))
	for i, texDef := range d.root.Textures {
		sampler := Sampler{
			MagFilter: FilterLinear,
			MinFilter: FilterLinearMipmapLinear,
			WrapS:     WrapRepeat,
			WrapT:     WrapRepeat,
		}
		if texDef.Sampler != nil && *texDef.Sampler >= 0 && *texDef.Sampler < len(d.root.Samplers) {
			s := d.root.Samplers[*texDef.Sampler]
			if s.MagFilter != nil {
				sampler.MagFilter = *s.MagFilter
			}
			if s.MinFilter != nil {
				sampler.MinFilter = *s.MinFilter
			}
			if s.WrapS != nil {
				sampler.WrapS = *s.WrapS
			}
			if s.WrapT != nil {
				sampler.WrapT = *s.WrapT
			}
		}

		var img *image.NRGBA
		nameSrcIdx := -1
		decodeSrc := func(srcIdx int) (*image.NRGBA, error) {
			if srcIdx < 0 || srcIdx >= len(d.root.Images) {
				return nil, fmt.Errorf("vrmx: texture %d references invalid image %d", i, srcIdx)
			}
			if !decodedFlag[srcIdx] {
				decoded, err := d.decodeImage(srcIdx)
				if err != nil {
					return nil, err
				}
				decodedImages[srcIdx] = decoded
				decodedFlag[srcIdx] = true
			}
			return decodedImages[srcIdx], nil
		}

		// Prefer KHR_texture_basisu KTX2 source when present; if unsupported and not required,
		// fall back to EXT_texture_webp, texDef.Source, or nil.
		if rawBasis, ok := texDef.Extensions["KHR_texture_basisu"]; ok && len(rawBasis) > 0 {
			ext, err := ParseTextureBasisUExt(rawBasis)
			if err != nil {
				return nil, fmt.Errorf("vrmx: texture %d KHR_texture_basisu: %w", i, err)
			}
			if ext.Source != nil {
				decoded, err := decodeSrc(*ext.Source)
				if err == nil {
					img = decoded
					nameSrcIdx = *ext.Source
				} else if !errors.Is(err, ErrUnsupportedCompression) || basisRequired {
					return nil, err
				}
			}
		}
		if img == nil {
			if rawWebP, ok := texDef.Extensions["EXT_texture_webp"]; ok && len(rawWebP) > 0 {
				var ext textureSourceExt
				if err := json.Unmarshal(rawWebP, &ext); err != nil {
					return nil, fmt.Errorf("vrmx: texture %d EXT_texture_webp: %w", i, err)
				}
				if ext.Source != nil {
					decoded, err := decodeSrc(*ext.Source)
					if err != nil {
						return nil, err
					}
					img = decoded
					nameSrcIdx = *ext.Source
				}
			}
		}
		if img == nil && texDef.Source != nil {
			decoded, err := decodeSrc(*texDef.Source)
			if err != nil {
				return nil, err
			}
			img = decoded
			nameSrcIdx = *texDef.Source
		}

		name := texDef.Name
		if name == "" && nameSrcIdx >= 0 && nameSrcIdx < len(d.root.Images) {
			name = d.root.Images[nameSrcIdx].Name
		} else if name == "" && texDef.Source != nil && *texDef.Source >= 0 && *texDef.Source < len(d.root.Images) {
			name = d.root.Images[*texDef.Source].Name
		}

		textures[i] = &Texture{
			Name:    name,
			Image:   img,
			Sampler: sampler,
		}
	}
	return textures, nil
}
