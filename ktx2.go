package vrmx

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"sync"
)

var ktx2Magic = [12]byte{0xAB, 0x4B, 0x54, 0x58, 0x20, 0x32, 0x30, 0xBB, 0x0D, 0x0A, 0x1A, 0x0A}

const (
	ktx2HeaderSize     = 80
	ktx2LevelEntrySize = 24
	ktx2MaxLevelCount  = 32

	// KTX2 supercompression schemes (Khronos KTX2 specification).
	KTX2SupercompressionNone    uint32 = 0
	KTX2SupercompressionBasisLZ uint32 = 1
	KTX2SupercompressionZstd    uint32 = 2
	KTX2SupercompressionZlib    uint32 = 3

	// Khronos Data Format Descriptor color models.
	KTX2ColorModelRGBSDA uint8 = 1
	KTX2ColorModelETC1S  uint8 = 163
	KTX2ColorModelUASTC  uint8 = 166

	// Supported uncompressed Vulkan pixel formats.
	VKFormatUndefined     uint32 = 0
	VKFormatR8UNorm       uint32 = 9
	VKFormatR8G8UNorm     uint32 = 16
	VKFormatR8G8B8UNorm   uint32 = 23
	VKFormatR8G8B8SRGB    uint32 = 29
	VKFormatR8G8B8A8UNorm uint32 = 37
	VKFormatR8G8B8A8SRGB  uint32 = 43
	VKFormatB8G8R8A8UNorm uint32 = 44
	VKFormatB8G8R8A8SRGB  uint32 = 50
)

// KTX2Header holds the parsed 80-byte KTX2 header along with parsed DFD metadata
// and raw DFD/SGD slices for external BasisLZ/UASTC/Zstd transcoders.
type KTX2Header struct {
	VkFormat               uint32
	TypeSize               uint32
	PixelWidth             uint32
	PixelHeight            uint32
	PixelDepth             uint32
	LayerCount             uint32
	FaceCount              uint32
	LevelCount             uint32
	SupercompressionScheme uint32
	DfdByteOffset          uint32
	DfdByteLength          uint32
	KvdByteOffset          uint32
	KvdByteLength          uint32
	SgdByteOffset          uint64
	SgdByteLength          uint64

	// Parsed from the Khronos basic Data Format Descriptor block (if present).
	ColorModel       uint8
	ColorPrimaries   uint8
	TransferFunction uint8
	DFDFlags         uint8

	// Raw slices referencing the input KTX2 payload (nil if absent).
	DFD []byte
	SGD []byte
}

// KTX2LevelIndex describes one mipmap level entry in a KTX2 container.
type KTX2LevelIndex struct {
	ByteOffset             uint64
	ByteLength             uint64
	UncompressedByteLength uint64
}

// TextureBasisUExt describes the glTF KHR_texture_basisu texture extension.
type TextureBasisUExt struct {
	Source *int `json:"source"`
}

// ParseTextureBasisUExt unmarshals a KHR_texture_basisu texture extension JSON payload.
func ParseTextureBasisUExt(raw json.RawMessage) (*TextureBasisUExt, error) {
	if len(raw) == 0 {
		return nil, errors.New("vrmx: empty KHR_texture_basisu extension")
	}
	var ext TextureBasisUExt
	if err := json.Unmarshal(raw, &ext); err != nil {
		return nil, fmt.Errorf("vrmx: invalid KHR_texture_basisu extension: %w", err)
	}
	return &ext, nil
}

// KTX2Transcoder transcodes a compressed KTX2 mip level 0 payload (such as BasisLZ/ETC1S,
// UASTC, or Zstd-supercompressed textures) into a straight-alpha NRGBA image.
type KTX2Transcoder func(hdr KTX2Header, level0 []byte) (*image.NRGBA, error)

var (
	ktx2TranscoderMu sync.RWMutex
	ktx2Transcoder   KTX2Transcoder
)

// RegisterKTX2Transcoder registers a custom transcoder for KTX2 formats not natively
// decoded in pure Go (BasisLZ/ETC1S, UASTC, Zstd, or GPU block-compressed VkFormats).
// Passing nil clears the registered transcoder.
func RegisterKTX2Transcoder(fn KTX2Transcoder) {
	ktx2TranscoderMu.Lock()
	ktx2Transcoder = fn
	ktx2TranscoderMu.Unlock()
}

func getKTX2Transcoder() KTX2Transcoder {
	ktx2TranscoderMu.RLock()
	fn := ktx2Transcoder
	ktx2TranscoderMu.RUnlock()
	return fn
}

// IsKTX2 reports whether data begins with the 12-byte KTX2 file identifier.
func IsKTX2(data []byte) bool {
	return len(data) >= len(ktx2Magic) && bytes.Equal(data[:12], ktx2Magic[:])
}

// ParseKTX2Header parses and validates the KTX2 header, level index, DFD, and SGD slices.
func ParseKTX2Header(data []byte) (KTX2Header, []KTX2LevelIndex, error) {
	if len(data) < ktx2HeaderSize {
		return KTX2Header{}, nil, errors.New("vrmx: KTX2 data too short for header")
	}
	if !IsKTX2(data) {
		return KTX2Header{}, nil, errors.New("vrmx: invalid KTX2 magic")
	}

	hdr := KTX2Header{
		VkFormat:               binary.LittleEndian.Uint32(data[12:16]),
		TypeSize:               binary.LittleEndian.Uint32(data[16:20]),
		PixelWidth:             binary.LittleEndian.Uint32(data[20:24]),
		PixelHeight:            binary.LittleEndian.Uint32(data[24:28]),
		PixelDepth:             binary.LittleEndian.Uint32(data[28:32]),
		LayerCount:             binary.LittleEndian.Uint32(data[32:36]),
		FaceCount:              binary.LittleEndian.Uint32(data[36:40]),
		LevelCount:             binary.LittleEndian.Uint32(data[40:44]),
		SupercompressionScheme: binary.LittleEndian.Uint32(data[44:48]),
		DfdByteOffset:          binary.LittleEndian.Uint32(data[48:52]),
		DfdByteLength:          binary.LittleEndian.Uint32(data[52:56]),
		KvdByteOffset:          binary.LittleEndian.Uint32(data[56:60]),
		KvdByteLength:          binary.LittleEndian.Uint32(data[60:64]),
		SgdByteOffset:          binary.LittleEndian.Uint64(data[64:72]),
		SgdByteLength:          binary.LittleEndian.Uint64(data[72:80]),
	}

	// Guard dimensions against image bombs (same limits as glb.go).
	// KTX2 allows PixelHeight == 0 for 1D textures; treat 0 height as 1.
	w := hdr.PixelWidth
	h := hdr.PixelHeight
	if h == 0 {
		h = 1
	}
	if w == 0 || w > maxImageDim || h > maxImageDim || uint64(w)*uint64(h) > maxImagePixels {
		return KTX2Header{}, nil, fmt.Errorf("vrmx: KTX2 dimensions %dx%d exceed safety limits", hdr.PixelWidth, hdr.PixelHeight)
	}

	numLevels := hdr.LevelCount
	if numLevels == 0 {
		numLevels = 1
	}
	if numLevels > ktx2MaxLevelCount {
		return KTX2Header{}, nil, fmt.Errorf("vrmx: KTX2 levelCount %d exceeds limit %d", numLevels, ktx2MaxLevelCount)
	}

	indexEnd := uint64(ktx2HeaderSize) + uint64(numLevels)*ktx2LevelEntrySize
	if indexEnd > uint64(len(data)) {
		return KTX2Header{}, nil, errors.New("vrmx: KTX2 level index truncated")
	}

	levels := make([]KTX2LevelIndex, numLevels)
	for i := uint32(0); i < numLevels; i++ {
		off := ktx2HeaderSize + int(i)*ktx2LevelEntrySize
		lvl := KTX2LevelIndex{
			ByteOffset:             binary.LittleEndian.Uint64(data[off : off+8]),
			ByteLength:             binary.LittleEndian.Uint64(data[off+8 : off+16]),
			UncompressedByteLength: binary.LittleEndian.Uint64(data[off+16 : off+24]),
		}
		if lvl.ByteOffset > uint64(len(data)) || lvl.ByteLength > uint64(len(data))-lvl.ByteOffset {
			return KTX2Header{}, nil, fmt.Errorf("vrmx: KTX2 level %d out of bounds", i)
		}
		levels[i] = lvl
	}

	// Parse DFD if present.
	if hdr.DfdByteLength > 0 {
		dfdOff := uint64(hdr.DfdByteOffset)
		dfdLen := uint64(hdr.DfdByteLength)
		if dfdOff > uint64(len(data)) || dfdLen > uint64(len(data))-dfdOff {
			return KTX2Header{}, nil, errors.New("vrmx: KTX2 DFD out of bounds")
		}
		hdr.DFD = data[dfdOff : dfdOff+dfdLen]
		// Basic DFD block starts at offset 4 (after totalSize uint32) and is at least 24 bytes.
		// colorModel/colorPrimaries/transferFunction/flags reside at bytes 12..15 of the DFD section.
		if len(hdr.DFD) >= 28 {
			hdr.ColorModel = hdr.DFD[12]
			hdr.ColorPrimaries = hdr.DFD[13]
			hdr.TransferFunction = hdr.DFD[14]
			hdr.DFDFlags = hdr.DFD[15]
		}
	}

	// Validate KVD bounds if present.
	if hdr.KvdByteLength > 0 {
		kvdOff := uint64(hdr.KvdByteOffset)
		kvdLen := uint64(hdr.KvdByteLength)
		if kvdOff > uint64(len(data)) || kvdLen > uint64(len(data))-kvdOff {
			return KTX2Header{}, nil, errors.New("vrmx: KTX2 KVD out of bounds")
		}
	}

	// Attach SGD slice if present.
	if hdr.SgdByteLength > 0 {
		if hdr.SgdByteOffset > uint64(len(data)) || hdr.SgdByteLength > uint64(len(data))-hdr.SgdByteOffset {
			return KTX2Header{}, nil, errors.New("vrmx: KTX2 SGD out of bounds")
		}
		hdr.SGD = data[hdr.SgdByteOffset : hdr.SgdByteOffset+hdr.SgdByteLength]
	}

	return hdr, levels, nil
}

func invokeKTX2Transcoder(fn KTX2Transcoder, hdr KTX2Header, level0 []byte) (*image.NRGBA, error) {
	img, err := fn(hdr, level0)
	if err != nil {
		return nil, err
	}
	if img == nil {
		return nil, errors.New("vrmx: KTX2 transcoder returned nil image")
	}
	wantW := int(hdr.PixelWidth)
	wantH := int(hdr.PixelHeight)
	if wantH == 0 {
		wantH = 1
	}
	b := img.Bounds()
	if b.Dx() != wantW || b.Dy() != wantH {
		return nil, fmt.Errorf("vrmx: KTX2 transcoder returned %dx%d image, expected %dx%d", b.Dx(), b.Dy(), wantW, wantH)
	}
	return img, nil
}

// DecodeKTX2 decodes a KTX2 image container into a straight-alpha *image.NRGBA.
// Uncompressed Vulkan formats (RGBA8, RGB8, BGRA8, R8, RG8) with SupercompressionNone or
// SupercompressionZlib are decoded natively in pure Go. BasisLZ/ETC1S, UASTC, Zstd, or
// other compressed formats delegate to the transcoder registered via RegisterKTX2Transcoder,
// or return an error wrapping ErrUnsupportedCompression when none is registered.
func DecodeKTX2(data []byte) (*image.NRGBA, error) {
	hdr, levels, err := ParseKTX2Header(data)
	if err != nil {
		return nil, err
	}
	if len(levels) == 0 {
		return nil, errors.New("vrmx: KTX2 contains no mip levels")
	}
	if hdr.LayerCount > 1 || hdr.FaceCount > 1 || hdr.PixelDepth > 1 {
		return nil, fmt.Errorf("vrmx: KTX2 unsupported texture layout (layers=%d, faces=%d, depth=%d)", hdr.LayerCount, hdr.FaceCount, hdr.PixelDepth)
	}

	lvl0 := levels[0]
	level0Raw := data[lvl0.ByteOffset : lvl0.ByteOffset+lvl0.ByteLength]

	w := uint64(hdr.PixelWidth)
	h := uint64(hdr.PixelHeight)
	if h == 0 {
		h = 1
	}

	// Handle supercompression.
	switch hdr.SupercompressionScheme {
	case KTX2SupercompressionNone:
		// level0Raw is already uncompressed (or directly GPU-compressed e.g. UASTC).
	case KTX2SupercompressionZlib:
		// Guard against zlib bombs using pixel dimensions (max 16 bytes/pixel) and hard pixel cap.
		dimCap := w * h * 16
		if hardCap := uint64(maxImagePixels) * 4; dimCap > hardCap {
			dimCap = hardCap
		}
		maxOut := dimCap
		if lvl0.UncompressedByteLength > 0 {
			if lvl0.UncompressedByteLength > dimCap {
				return nil, fmt.Errorf("vrmx: KTX2 zlib uncompressed size %d exceeds limit %d", lvl0.UncompressedByteLength, dimCap)
			}
			maxOut = lvl0.UncompressedByteLength
		}
		zr, err := zlib.NewReader(bytes.NewReader(level0Raw))
		if err != nil {
			return nil, fmt.Errorf("vrmx: KTX2 zlib reader: %w", err)
		}
		decompressed, readErr := io.ReadAll(io.LimitReader(zr, int64(maxOut)+1))
		closeErr := zr.Close()
		if readErr != nil {
			return nil, fmt.Errorf("vrmx: KTX2 zlib decompress: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("vrmx: KTX2 zlib close: %w", closeErr)
		}
		if uint64(len(decompressed)) > maxOut {
			return nil, errors.New("vrmx: KTX2 zlib stream exceeds declared/maximum uncompressed size")
		}
		if lvl0.UncompressedByteLength > 0 && uint64(len(decompressed)) != lvl0.UncompressedByteLength {
			return nil, fmt.Errorf("vrmx: KTX2 zlib decoded %d bytes, expected %d", len(decompressed), lvl0.UncompressedByteLength)
		}
		level0Raw = decompressed
	case KTX2SupercompressionBasisLZ:
		if fn := getKTX2Transcoder(); fn != nil {
			return invokeKTX2Transcoder(fn, hdr, level0Raw)
		}
		return nil, fmt.Errorf("%w: KTX2 BasisLZ/ETC1S supercompression (scheme=1): register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression)
	case KTX2SupercompressionZstd:
		if fn := getKTX2Transcoder(); fn != nil {
			return invokeKTX2Transcoder(fn, hdr, level0Raw)
		}
		return nil, fmt.Errorf("%w: KTX2 Zstd supercompression (scheme=2, colorModel=%d): register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression, hdr.ColorModel)
	default:
		if fn := getKTX2Transcoder(); fn != nil {
			return invokeKTX2Transcoder(fn, hdr, level0Raw)
		}
		return nil, fmt.Errorf("%w: KTX2 supercompression scheme=%d: register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression, hdr.SupercompressionScheme)
	}

	// Handle Basis Universal UASTC or ETC1S (vkFormat == 0).
	if hdr.VkFormat == VKFormatUndefined {
		if fn := getKTX2Transcoder(); fn != nil {
			return invokeKTX2Transcoder(fn, hdr, level0Raw)
		}
		switch hdr.ColorModel {
		case KTX2ColorModelUASTC:
			return nil, fmt.Errorf("%w: KTX2 UASTC texture (vkFormat=0, colorModel=166): register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression)
		case KTX2ColorModelETC1S:
			return nil, fmt.Errorf("%w: KTX2 BasisLZ/ETC1S texture (vkFormat=0, colorModel=163): register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression)
		default:
			return nil, fmt.Errorf("%w: KTX2 custom format (vkFormat=0, colorModel=%d): register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression, hdr.ColorModel)
		}
	}

	// Native pure-Go decoding for uncompressed Vulkan pixel formats.
	img, supported, err := decodeKTX2UncompressedPixels(hdr, level0Raw)
	if supported {
		return img, err
	}

	// Fallback to registered transcoder for GPU block-compressed VkFormats (BC7, ASTC, ETC2, etc.).
	if fn := getKTX2Transcoder(); fn != nil {
		return invokeKTX2Transcoder(fn, hdr, level0Raw)
	}
	return nil, fmt.Errorf("%w: KTX2 VkFormat=%d: register a transcoder via vrmx.RegisterKTX2Transcoder", ErrUnsupportedCompression, hdr.VkFormat)
}

func decodeKTX2UncompressedPixels(hdr KTX2Header, pixels []byte) (*image.NRGBA, bool, error) {
	var bpp uint64
	switch hdr.VkFormat {
	case VKFormatR8UNorm:
		bpp = 1
	case VKFormatR8G8UNorm:
		bpp = 2
	case VKFormatR8G8B8UNorm, VKFormatR8G8B8SRGB:
		bpp = 3
	case VKFormatR8G8B8A8UNorm, VKFormatR8G8B8A8SRGB, VKFormatB8G8R8A8UNorm, VKFormatB8G8R8A8SRGB:
		bpp = 4
	default:
		return nil, false, nil
	}

	w := int(hdr.PixelWidth)
	h := int(hdr.PixelHeight)
	if h == 0 {
		h = 1
	}

	pixelCount := uint64(w) * uint64(h)
	needed := pixelCount * bpp
	if uint64(len(pixels)) != needed {
		return nil, true, fmt.Errorf("vrmx: KTX2 level 0 data length %d does not match expected %d", len(pixels), needed)
	}

	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	pix := dst.Pix

	switch hdr.VkFormat {
	case VKFormatR8G8B8A8UNorm, VKFormatR8G8B8A8SRGB:
		copy(pix, pixels[:needed])
	case VKFormatB8G8R8A8UNorm, VKFormatB8G8R8A8SRGB:
		for i := uint64(0); i < pixelCount; i++ {
			off := i * 4
			pix[off+0] = pixels[off+2]
			pix[off+1] = pixels[off+1]
			pix[off+2] = pixels[off+0]
			pix[off+3] = pixels[off+3]
		}
	case VKFormatR8G8B8UNorm, VKFormatR8G8B8SRGB:
		for i := uint64(0); i < pixelCount; i++ {
			srcOff := i * 3
			dstOff := i * 4
			pix[dstOff+0] = pixels[srcOff+0]
			pix[dstOff+1] = pixels[srcOff+1]
			pix[dstOff+2] = pixels[srcOff+2]
			pix[dstOff+3] = 255
		}
	case VKFormatR8UNorm:
		// Vulkan R8 default expansion: (R, 0, 0, 1).
		for i := uint64(0); i < pixelCount; i++ {
			dstOff := i * 4
			pix[dstOff+0] = pixels[i]
			pix[dstOff+1] = 0
			pix[dstOff+2] = 0
			pix[dstOff+3] = 255
		}
	case VKFormatR8G8UNorm:
		// Vulkan R8G8 default expansion: (R, G, 0, 1).
		for i := uint64(0); i < pixelCount; i++ {
			srcOff := i * 2
			dstOff := i * 4
			pix[dstOff+0] = pixels[srcOff+0]
			pix[dstOff+1] = pixels[srcOff+1]
			pix[dstOff+2] = 0
			pix[dstOff+3] = 255
		}
	}

	// Unpremultiply only when KHR_DF_FLAG_ALPHA_PREMULTIPLIED (bit 0) is set.
	if hdr.DFDFlags&1 != 0 {
		for i := uint64(0); i < pixelCount; i++ {
			off := i * 4
			pix[off+0], pix[off+1], pix[off+2], pix[off+3] = unpremultiplyPixel(
				pix[off+0], pix[off+1], pix[off+2], pix[off+3],
			)
		}
	}

	return dst, true, nil
}
