package ggvrm

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"

	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggui"
	"github.com/ironpark/vrmx"
	xdraw "golang.org/x/image/draw"
)

const (
	maxSurfaceSide  = 4096
	minAuxTileSize  = 64
	maxAuxTileSize  = 512
	unmanagedSide   = 512
	outlineMaskZero = float32(1e-3)
)

type auxAtlasKey struct {
	emissive     int
	normal       int
	shadingShift int
	rimMultiply  int
	uvAnimMask   int
}

type auxAtlasEntry struct {
	img      *ggfx.Image
	tileSize int
	bytes    int64
}

type outlineMaskCacheKey struct {
	img      *image.NRGBA
	uvPtr    *[2]float32
	uvLen    int
	vcount   int
	uvScale  [2]float32
	uvOffset [2]float32
	wrapS    int
	wrapT    int
}

// surfaceHandle holds all GPU images owned by one VRM surface so explicit
// release calls and runtime.AddCleanup on surface can free them idempotently
// without keeping surface alive.
type surfaceHandle struct {
	mu       sync.Mutex
	released bool

	target      *ggfx.Image
	targetW     int
	targetH     int
	targetBytes int64

	model        *vrmx.Model
	textures     []*ggfx.Image // indexed by vrmx texture index (may alias uniqueTex)
	uniqueTex    []*ggfx.Image // deduplicated uploaded GPU textures to deallocate once
	texBytes     int64
	auxAtlases   map[auxAtlasKey]auxAtlasEntry
	auxBytes     int64
	outlineMasks map[outlineMaskCacheKey][]float32
}

func (h *surfaceHandle) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return
	}
	h.released = true
	h.freeTargetLocked()
	h.freeTexturesLocked()
}

func (h *surfaceHandle) freeTextures() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return
	}
	h.freeTexturesLocked()
}

func (h *surfaceHandle) freeTargetLocked() {
	if h.target != nil {
		h.target.Deallocate()
		h.target = nil
	}
	if h.targetBytes != 0 {
		ggui.AccountTexture(ggui.TextureImages, -h.targetBytes)
		h.targetBytes = 0
	}
	h.targetW, h.targetH = 0, 0
}

func (h *surfaceHandle) freeTexturesLocked() {
	for _, img := range h.uniqueTex {
		if img != nil {
			img.Deallocate()
		}
	}
	h.uniqueTex = nil
	h.textures = nil
	h.model = nil
	if h.texBytes != 0 {
		ggui.AccountTexture(ggui.TextureImages, -h.texBytes)
		h.texBytes = 0
	}
	for _, entry := range h.auxAtlases {
		if entry.img != nil {
			entry.img.Deallocate()
		}
	}
	h.auxAtlases = nil
	if h.auxBytes != 0 {
		ggui.AccountTexture(ggui.TextureImages, -h.auxBytes)
		h.auxBytes = 0
	}
	h.outlineMasks = nil
}

func (h *surfaceHandle) ensureTarget(pw, ph int) *ggfx.Image {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	if h.target != nil && h.targetW == pw && h.targetH == ph {
		return h.target
	}
	h.freeTargetLocked()
	img := ggfx.NewImageWithOptions(image.Rect(0, 0, pw, ph), &ggfx.NewImageOptions{
		Unmanaged: true,
		Format:    ggfx.PixelFormatRGBA,
		Depth:     true,
	})
	// Account for both the RGBA8 color buffer and the D32F depth attachment (+4 bytes/pixel).
	bytes := ggui.ImageBytes(pw, ph, ggfx.PixelFormatRGBA) + int64(pw)*int64(ph)*4
	ggui.AccountTexture(ggui.TextureImages, bytes)
	h.target = img
	h.targetW = pw
	h.targetH = ph
	h.targetBytes = bytes
	return img
}

func needsAuxAtlas(srcTex []*vrmx.Texture, mat *vrmx.MToonMaterial) bool {
	if mat == nil {
		return false
	}
	return validImageIndex(srcTex, mat.NormalTexture) >= 0 ||
		validImageIndex(srcTex, mat.ShadingShiftTexture) >= 0 ||
		validImageIndex(srcTex, mat.RimMultiplyTexture) >= 0 ||
		validImageIndex(srcTex, mat.UVAnimationMaskTexture) >= 0
}

func (h *surfaceHandle) syncTextures(model *vrmx.Model) []*ggfx.Image {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	if h.model == model {
		return h.textures
	}
	h.freeTexturesLocked()
	h.model = model
	if model == nil {
		return nil
	}
	srcTex := model.Textures()
	if len(srcTex) == 0 {
		return nil
	}

	// Only upload standalone GPU images for textures sampled directly in slots 0..3.
	// Textures used exclusively in the 2x2 aux atlas or CPU outline mask are skipped
	// here to avoid duplicate VRAM allocations.
	needed := make([]bool, len(srcTex))
	mark := func(idx int) {
		if idx >= 0 && idx < len(needed) {
			needed[idx] = true
		}
	}
	for _, mat := range model.Materials() {
		if mat == nil {
			continue
		}
		mark(mat.BaseColorTexture)
		mark(mat.ShadeMultiplyTexture)
		mark(mat.MatCapTexture)
		if !needsAuxAtlas(srcTex, mat) {
			mark(mat.EmissiveTexture)
		}
	}

	byNRGBA := make(map[*image.NRGBA]*ggfx.Image, len(srcTex))
	h.textures = make([]*ggfx.Image, len(srcTex))
	for i, t := range srcTex {
		if !needed[i] || t == nil || t.Image == nil || t.Image.Bounds().Empty() {
			continue
		}
		if existing, ok := byNRGBA[t.Image]; ok {
			h.textures[i] = existing
			continue
		}
		gpuImg, w, ht := uploadStraightNRGBA(t.Image)
		bytes := ggui.ImageBytes(w, ht, ggfx.PixelFormatRGBA)
		ggui.AccountTexture(ggui.TextureImages, bytes)
		h.texBytes += bytes
		byNRGBA[t.Image] = gpuImg
		h.uniqueTex = append(h.uniqueTex, gpuImg)
		h.textures[i] = gpuImg
	}
	return h.textures
}

// ensureAuxAtlas lazily builds and caches a 2x2 packed opaque RGBA aux atlas
// whenever mat uses any of NormalTexture, ShadingShiftTexture, RimMultiplyTexture,
// or UVAnimationMaskTexture. Returns (nil, 0) when no aux atlas is needed.
func (h *surfaceHandle) ensureAuxAtlas(srcTex []*vrmx.Texture, mat *vrmx.MToonMaterial) (*ggfx.Image, int) {
	normIdx := validImageIndex(srcTex, mat.NormalTexture)
	shiftIdx := validImageIndex(srcTex, mat.ShadingShiftTexture)
	rimIdx := validImageIndex(srcTex, mat.RimMultiplyTexture)
	uvMaskIdx := validImageIndex(srcTex, mat.UVAnimationMaskTexture)
	if normIdx < 0 && shiftIdx < 0 && rimIdx < 0 && uvMaskIdx < 0 {
		return nil, 0
	}

	key := auxAtlasKey{
		emissive:     validImageIndex(srcTex, mat.EmissiveTexture),
		normal:       normIdx,
		shadingShift: shiftIdx,
		rimMultiply:  rimIdx,
		uvAnimMask:   uvMaskIdx,
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil, 0
	}
	if entry, ok := h.auxAtlases[key]; ok {
		return entry.img, entry.tileSize
	}

	emImg := nrgbaAt(srcTex, key.emissive)
	normImg := nrgbaAt(srcTex, key.normal)
	shiftImg := nrgbaAt(srcTex, key.shadingShift)
	rimImg := nrgbaAt(srcTex, key.rimMultiply)
	uvMaskImg := nrgbaAt(srcTex, key.uvAnimMask)

	tileSize := computeAuxTileSize(emImg, normImg, shiftImg, rimImg, uvMaskImg)
	atlas := buildAuxAtlasNRGBA(tileSize, emImg, normImg, shiftImg, rimImg, uvMaskImg)

	gpuImg, w, ht := uploadStraightNRGBA(atlas)
	bytes := ggui.ImageBytes(w, ht, ggfx.PixelFormatRGBA)
	ggui.AccountTexture(ggui.TextureImages, bytes)
	h.auxBytes += bytes

	if h.auxAtlases == nil {
		h.auxAtlases = make(map[auxAtlasKey]auxAtlasEntry)
	}
	h.auxAtlases[key] = auxAtlasEntry{
		img:      gpuImg,
		tileSize: tileSize,
		bytes:    bytes,
	}
	return gpuImg, tileSize
}

func (h *surfaceHandle) outlineMaskScales(srcTex []*vrmx.Texture, texIdx int, dc *vrmx.DrawCall, uvScale, uvOffset [2]float32) []float32 {
	maskImg := nrgbaAt(srcTex, texIdx)
	if maskImg == nil {
		return nil
	}
	wrapS, wrapT := samplerWrapInts(srcTex, texIdx)
	var uvPtr *[2]float32
	if len(dc.UVs) > 0 {
		uvPtr = &dc.UVs[0]
	}
	vcount := len(dc.Positions)
	key := outlineMaskCacheKey{
		img:      maskImg,
		uvPtr:    uvPtr,
		uvLen:    len(dc.UVs),
		vcount:   vcount,
		uvScale:  uvScale,
		uvOffset: uvOffset,
		wrapS:    wrapS,
		wrapT:    wrapT,
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return nil
	}
	if cached, ok := h.outlineMasks[key]; ok {
		return cached
	}

	scales := make([]float32, vcount)
	hasUV := len(dc.UVs) == vcount
	for i := range vcount {
		var uv [2]float32
		if hasUV {
			uv = dc.UVs[i]
		} else if i < len(dc.UVs) {
			uv = dc.UVs[i]
		}
		u := float64(uv[0]*uvScale[0] + uvOffset[0])
		v := float64(uv[1]*uvScale[1] + uvOffset[1])
		g := sampleOutlineMaskG(maskImg, u, v, wrapS, wrapT)
		// Floor at tiny positive epsilon so vertex normal direction survives
		// normalization in the shader when mask == 0.
		if g < outlineMaskZero {
			g = outlineMaskZero
		}
		scales[i] = g
	}

	if h.outlineMasks == nil {
		h.outlineMasks = make(map[outlineMaskCacheKey][]float32)
	}
	h.outlineMasks[key] = scales
	return scales
}

// fitImageToMaxSize proportionally downsamples src using bilinear filtering
// whenever either dimension exceeds maxSize so GPU texture upload never panics.
func fitImageToMaxSize(src *image.NRGBA, maxSize int) *image.NRGBA {
	if src == nil || maxSize <= 0 {
		return src
	}
	sz := src.Bounds().Size()
	if sz.X <= maxSize && sz.Y <= maxSize {
		return src
	}
	scale := float64(maxSize) / float64(max(sz.X, sz.Y))
	dw := max(1, int(math.Round(float64(sz.X)*scale)))
	dh := max(1, int(math.Round(float64(sz.Y)*scale)))
	if dw > maxSize {
		dw = maxSize
	}
	if dh > maxSize {
		dh = maxSize
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

// uploadStraightNRGBA uploads straight-alpha RGBA8 bytes directly via WritePixels
// without premultiplying, preserving RGB channels even where A == 0, while
// guarding against ggfx.MaxImageSize().
func uploadStraightNRGBA(src *image.NRGBA) (*ggfx.Image, int, int) {
	img := fitImageToMaxSize(src, ggfx.MaxImageSize())
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	gpuImg := ggfx.NewImageWithOptions(image.Rect(0, 0, w, h), &ggfx.NewImageOptions{
		Unmanaged: w > unmanagedSide || h > unmanagedSide,
		Format:    ggfx.PixelFormatRGBA,
	})
	var pix []byte
	rowBytes := w * 4
	if img.Stride == rowBytes && b.Min.X == 0 && b.Min.Y == 0 && len(img.Pix) == h*rowBytes {
		pix = img.Pix
	} else {
		pix = make([]byte, h*rowBytes)
		for y := range h {
			srcOff := img.PixOffset(b.Min.X, b.Min.Y+y)
			copy(pix[y*rowBytes:(y+1)*rowBytes], img.Pix[srcOff:srcOff+rowBytes])
		}
	}
	gpuImg.WritePixels(pix)
	return gpuImg, w, h
}

func computeAuxTileSize(imgs ...*image.NRGBA) int {
	maxDim := 0
	for _, img := range imgs {
		if img == nil {
			continue
		}
		sz := img.Bounds().Size()
		if sz.X > maxDim {
			maxDim = sz.X
		}
		if sz.Y > maxDim {
			maxDim = sz.Y
		}
	}
	tile := maxDim
	if tile < minAuxTileSize {
		tile = minAuxTileSize
	}
	if tile > maxAuxTileSize {
		tile = maxAuxTileSize
	}
	if devMax := ggfx.MaxImageSize(); devMax > 0 && tile*2 > devMax {
		tile = max(2, devMax/2)
	}
	return tile
}

// buildAuxAtlasNRGBA packs auxiliary MToon textures into a 2x2 opaque straight-alpha atlas:
//   - Quadrant (0, 0): EmissiveTexture (RGB, default white)
//   - Quadrant (1, 0): NormalTexture (RGB tangent normal, default (128, 128, 255))
//   - Quadrant (0, 1): Packed scalars (R=ShadingShift, G=unused(255), B=UVAnimationMask)
//   - Quadrant (1, 1): RimMultiplyTexture (RGB, default white)
//
// Sampling directly from straight-alpha *image.NRGBA with A=255 preserves RGB
// channels even when source pixels have A == 0.
func buildAuxAtlasNRGBA(tileSize int, emImg, normImg, shiftImg, rimImg, uvMaskImg *image.NRGBA) *image.NRGBA {
	side := tileSize * 2
	atlas := image.NewNRGBA(image.Rect(0, 0, side, side))
	invTile := 1.0 / float64(tileSize)

	for dy := range tileSize {
		v := (float64(dy) + 0.5) * invTile
		rowTop := dy * atlas.Stride
		rowBot := (dy + tileSize) * atlas.Stride

		for dx := range tileSize {
			u := (float64(dx) + 0.5) * invTile
			off00 := rowTop + dx*4
			off10 := rowTop + (dx+tileSize)*4
			off01 := rowBot + dx*4
			off11 := rowBot + (dx+tileSize)*4

			// Quadrant (0, 0): EmissiveTexture
			er, eg, eb := uint8(255), uint8(255), uint8(255)
			if emImg != nil {
				er, eg, eb = sampleNRGBABilinear(emImg, u, v)
			}
			atlas.Pix[off00] = er
			atlas.Pix[off00+1] = eg
			atlas.Pix[off00+2] = eb
			atlas.Pix[off00+3] = 255

			// Quadrant (1, 0): NormalTexture
			nr, ng, nb := uint8(128), uint8(128), uint8(255)
			if normImg != nil {
				nr, ng, nb = sampleNRGBABilinear(normImg, u, v)
			}
			atlas.Pix[off10] = nr
			atlas.Pix[off10+1] = ng
			atlas.Pix[off10+2] = nb
			atlas.Pix[off10+3] = 255

			// Quadrant (0, 1): Packed scalar channels (R=shift, G=unused, B=uvMask)
			sr := uint8(0)
			if shiftImg != nil {
				sr, _, _ = sampleNRGBABilinear(shiftImg, u, v)
			}
			mb := uint8(255)
			if uvMaskImg != nil {
				_, _, mb = sampleNRGBABilinear(uvMaskImg, u, v)
			}
			atlas.Pix[off01] = sr
			atlas.Pix[off01+1] = 255
			atlas.Pix[off01+2] = mb
			atlas.Pix[off01+3] = 255

			// Quadrant (1, 1): RimMultiplyTexture
			rr, rg, rb := uint8(255), uint8(255), uint8(255)
			if rimImg != nil {
				rr, rg, rb = sampleNRGBABilinear(rimImg, u, v)
			}
			atlas.Pix[off11] = rr
			atlas.Pix[off11+1] = rg
			atlas.Pix[off11+2] = rb
			atlas.Pix[off11+3] = 255
		}
	}
	return atlas
}

// surface manages the offscreen depth render target, cached model textures,
// and per-frame scratch buffers for rendering a vrmx.Model with MToon.
type surface struct {
	h        *surfaceHandle
	verts    []ggfx.Vertex
	chunkIdx []uint32
	uniforms *ggfx.Uniforms
}

func newSurface() *surface {
	h := &surfaceHandle{}
	s := &surface{h: h}
	runtime.AddCleanup(s, func(handle *surfaceHandle) {
		handle.release()
	}, h)
	return s
}

func (s *surface) release() {
	if s != nil && s.h != nil {
		s.h.release()
	}
}

func (s *surface) freeTextures() {
	if s != nil && s.h != nil {
		s.h.freeTextures()
	}
}

func (s *surface) render(model *vrmx.Model, cam Camera, light Light, pw, ph int, bg color.Color) *ggfx.Image {
	if model == nil || pw <= 0 || ph <= 0 {
		return nil
	}
	sh, err := mtoonShader()
	if err != nil || sh == nil {
		return nil
	}
	if s.uniforms == nil {
		s.uniforms = sh.NewUniforms()
	}

	target := s.h.ensureTarget(pw, ph)
	if target == nil {
		return nil
	}
	textures := s.h.syncTextures(model)
	srcTex := model.Textures()
	elapsed := model.Time()

	if bg != nil {
		target.Fill(bg)
	} else {
		target.Clear()
	}
	target.ClearDepth(1.0)

	aspect := float32(pw) / float32(ph)
	view := cam.ViewMatrix()
	mvp := cam.ViewProjection(aspect)
	eye := cam.EyePosition()

	model.SortTransparentWithForward(eye, cam.Target.Sub(eye))

	lightDir := light.Direction.Normalize()
	if lightDir.LenSq() < 1e-6 {
		lightDir = DefaultLight().Direction
	}

	u := s.uniforms
	u.SetSlice("u_mvp", mvp[:])
	u.SetSlice("u_view", view[:])
	u.SetSlice("u_camera_pos", []float32{eye.X, eye.Y, eye.Z, aspect})
	u.SetSlice("u_light_dir", []float32{lightDir.X, lightDir.Y, lightDir.Z, 0})
	u.SetSlice("u_light_color", []float32{light.Color[0], light.Color[1], light.Color[2], 1})
	u.SetSlice("u_ambient_color", []float32{light.Ambient[0], light.Ambient[1], light.Ambient[2], 1})

	dcs := model.DrawCalls()
	for i := range dcs {
		s.drawPrimitive(target, sh, &dcs[i], textures, srcTex, elapsed)
	}

	runtime.KeepAlive(s)
	return target
}

func (s *surface) drawPrimitive(target *ggfx.Image, sh *ggfx.Shader, dc *vrmx.DrawCall, textures []*ggfx.Image, srcTex []*vrmx.Texture, elapsed float32) {
	vcount := len(dc.Positions)
	icount := len(dc.Indices)
	if vcount == 0 || icount < 3 {
		return
	}
	// Trim trailing incomplete triangle if any.
	icount = (icount / 3) * 3
	indices := dc.Indices[:icount]

	mat := dc.Material
	if mat == nil {
		mat = &fallbackMaterial
	}

	var outlineMode float32
	if dc.IsOutline {
		outlineMode = float32(mat.OutlineWidthMode)
	}
	uvScale := mat.UVScale

	auxImg, auxTileSize := s.h.ensureAuxAtlas(srcTex, mat)
	img3 := auxImg
	var auxAtlasActive float32
	if auxImg != nil {
		auxAtlasActive = 1.0
	} else {
		img3 = textureAt(textures, mat.EmissiveTexture)
	}

	hasNormal := boolToF32(validImageIndex(srcTex, mat.NormalTexture) >= 0)
	hasShift := boolToF32(validImageIndex(srcTex, mat.ShadingShiftTexture) >= 0)
	hasRimMul := boolToF32(validImageIndex(srcTex, mat.RimMultiplyTexture) >= 0)
	hasUVMask := boolToF32(validImageIndex(srcTex, mat.UVAnimationMaskTexture) >= 0)
	hasEmissive := boolToF32(validImageIndex(srcTex, mat.EmissiveTexture) >= 0)

	baseWrapS, baseWrapT := samplerWrapModes(srcTex, mat.BaseColorTexture)
	shadeWrapS, shadeWrapT := samplerWrapModes(srcTex, mat.ShadeMultiplyTexture)
	emWrapS, emWrapT := samplerWrapModes(srcTex, mat.EmissiveTexture)
	normWrapS, normWrapT := samplerWrapModes(srcTex, mat.NormalTexture)
	shiftWrapS, shiftWrapT := samplerWrapModes(srcTex, mat.ShadingShiftTexture)
	rimWrapS, rimWrapT := samplerWrapModes(srcTex, mat.RimMultiplyTexture)
	uvMaskWrapS, uvMaskWrapT := samplerWrapModes(srcTex, mat.UVAnimationMaskTexture)

	// Precompute UV animation phases in float64 with clean periodic wrapping so
	// angles and repeat scrolls never lose float32 precision over long sessions.
	var scrollPhaseX, scrollPhaseY, rotPhase, uvAnimActive float32
	if mat.UVAnimationScrollXSpeed != 0 || mat.UVAnimationScrollYSpeed != 0 || mat.UVAnimationRotationSpeed != 0 {
		uvAnimActive = 1.0
		el := float64(elapsed)
		rotPeriod := 2.0 * math.Pi
		scrollPeriod := 2.0 // exact period for both REPEAT (1) and MIRRORED_REPEAT (2)
		if hasUVMask > 0.5 {
			// Mask values are quantized to k/255; multiplying period by 255 keeps
			// every masked fraction continuous across wrap boundaries.
			rotPeriod *= 255.0
			scrollPeriod *= 255.0
		}
		rotPhase = float32(math.Mod(float64(mat.UVAnimationRotationSpeed)*el, rotPeriod))
		sx := float64(mat.UVAnimationScrollXSpeed) * el
		sy := float64(mat.UVAnimationScrollYSpeed) * el
		if baseWrapS != 1.0 {
			sx = math.Mod(sx, scrollPeriod)
		}
		if baseWrapT != 1.0 {
			sy = math.Mod(sy, scrollPeriod)
		}
		scrollPhaseX = float32(sx)
		scrollPhaseY = float32(sy)
	}

	u := s.uniforms
	u.SetSlice("u_base_color", mat.BaseColorFactor[:])
	u.SetSlice("u_shade_color", []float32{mat.ShadeColorFactor[0], mat.ShadeColorFactor[1], mat.ShadeColorFactor[2], 1})
	u.SetSlice("u_shading_params", []float32{mat.ShadingShiftFactor, mat.ShadingToonyFactor, uvMaskWrapS, uvMaskWrapT})
	u.SetSlice("u_matcap_color", []float32{mat.MatCapFactor[0], mat.MatCapFactor[1], mat.MatCapFactor[2], 1})
	u.SetSlice("u_rim_color", []float32{mat.ParametricRimColor[0], mat.ParametricRimColor[1], mat.ParametricRimColor[2], mat.RimLightingMixFactor})
	u.SetSlice("u_rim_params", []float32{mat.ParametricRimFresnelPower, mat.ParametricRimLiftFactor, 0, 0})
	u.SetSlice("u_emissive_color", []float32{mat.EmissiveFactor[0], mat.EmissiveFactor[1], mat.EmissiveFactor[2], 1})
	u.SetSlice("u_outline_color", []float32{mat.OutlineColorFactor[0], mat.OutlineColorFactor[1], mat.OutlineColorFactor[2], 1})
	u.SetSlice("u_outline_params", []float32{outlineMode, mat.OutlineWidthFactor, mat.OutlineLightingMix, 0})
	u.SetSlice("u_alpha_params", []float32{float32(mat.AlphaMode), mat.AlphaCutoff, 0, 0})
	u.SetSlice("u_uv_transform", []float32{uvScale[0], uvScale[1], mat.UVOffset[0], mat.UVOffset[1]})
	u.SetSlice("u_aux_flags", []float32{hasNormal, hasShift, hasRimMul, hasUVMask})
	u.SetSlice("u_aux_atlas", []float32{auxAtlasActive, hasEmissive, float32(auxTileSize), boolToF32(dc.Mirrored)})
	u.SetSlice("u_aux_params", []float32{mat.NormalScale, mat.ShadingShiftTextureScale, mat.GIEqualizationFactor, boolToF32(mat.Unlit)})
	u.SetSlice("u_uv_anim", []float32{scrollPhaseX, scrollPhaseY, rotPhase, uvAnimActive})
	u.SetSlice("u_wrap_color", []float32{baseWrapS, baseWrapT, shadeWrapS, shadeWrapT})
	u.SetSlice("u_wrap_detail", []float32{emWrapS, emWrapT, normWrapS, normWrapT})
	u.SetSlice("u_wrap_aux", []float32{shiftWrapS, shiftWrapT, rimWrapS, rimWrapT})

	var cull ggfx.CullMode
	switch {
	case dc.IsOutline:
		cull = ggfx.CullFront
	case mat.DoubleSided:
		cull = ggfx.CullNone
	default:
		cull = ggfx.CullBack
	}
	if dc.Mirrored {
		switch cull {
		case ggfx.CullBack:
			cull = ggfx.CullFront
		case ggfx.CullFront:
			cull = ggfx.CullBack
		}
	}

	opts := ggfx.DrawTrianglesShaderOptions{
		Blend:        ggfx.BlendSourceOver,
		UniformBlock: u,
		Images: [4]*ggfx.Image{
			textureAt(textures, mat.BaseColorTexture),
			textureAt(textures, mat.ShadeMultiplyTexture),
			textureAt(textures, mat.MatCapTexture),
			img3,
		},
		DepthTest:  ggfx.DepthLessEqual,
		DepthWrite: mat.AlphaMode != vrmx.AlphaBlend || mat.TransparentWithZWrite,
		CullMode:   cull,
	}

	var outlineScales []float32
	if dc.IsOutline {
		outlineScales = s.h.outlineMaskScales(srcTex, mat.OutlineWidthMultiplyTexture, dc, uvScale, mat.UVOffset)
	}

	if vcount <= ggfx.MaxVertexCount {
		verts := s.packVertices(dc, outlineScales)
		target.DrawTrianglesShader(verts, indices, sh, &opts)
		return
	}

	// Chunk very large primitives (> ggfx.MaxVertexCount vertices) by triangle batches.
	const maxTrisVerts = (ggfx.MaxVertexCount / 3) * 3
	for start := 0; start < len(indices); start += maxTrisVerts {
		end := min(start+maxTrisVerts, len(indices))
		batch := indices[start:end]
		s.verts = s.verts[:0]
		s.chunkIdx = s.chunkIdx[:0]
		for j, idx := range batch {
			vi := int(idx)
			if vi >= vcount {
				vi = 0
			}
			s.verts = append(s.verts, packVertex(dc, vi, outlineScales))
			s.chunkIdx = append(s.chunkIdx, uint32(j))
		}
		target.DrawTrianglesShader(s.verts, s.chunkIdx, sh, &opts)
	}
}

func (s *surface) packVertices(dc *vrmx.DrawCall, outlineScales []float32) []ggfx.Vertex {
	n := len(dc.Positions)
	if cap(s.verts) < n {
		s.verts = make([]ggfx.Vertex, n)
	} else {
		s.verts = s.verts[:n]
	}
	positions := dc.Positions
	normals := dc.Normals
	uvs := dc.UVs
	colors := dc.Colors
	hasNorm := len(normals) == n
	hasUV := len(uvs) == n
	hasCol := len(colors) == n
	hasMask := len(outlineScales) == n
	defNorm := [3]float32{0, 1, 0}
	defUV := [2]float32{0, 0}
	defCol := [4]float32{1, 1, 1, 1}
	for i := range n {
		norm := defNorm
		if hasNorm {
			norm = normals[i]
		}
		if hasMask {
			norm = scaleOutlineNormal(norm, outlineScales[i])
		}
		uv := defUV
		if hasUV {
			uv = uvs[i]
		}
		col := defCol
		if hasCol {
			col = colors[i]
		}
		s.verts[i] = ggfx.Vertex3D(positions[i], norm, uv, col)
	}
	return s.verts
}

func packVertex(dc *vrmx.DrawCall, i int, outlineScales []float32) ggfx.Vertex {
	norm := [3]float32{0, 1, 0}
	if i < len(dc.Normals) {
		norm = dc.Normals[i]
	}
	if i < len(outlineScales) {
		norm = scaleOutlineNormal(norm, outlineScales[i])
	}
	uv := [2]float32{0, 0}
	if i < len(dc.UVs) {
		uv = dc.UVs[i]
	}
	col := [4]float32{1, 1, 1, 1}
	if i < len(dc.Colors) {
		col = dc.Colors[i]
	}
	return ggfx.Vertex3D(dc.Positions[i], norm, uv, col)
}

func scaleOutlineNormal(norm [3]float32, scale float32) [3]float32 {
	lSq := norm[0]*norm[0] + norm[1]*norm[1] + norm[2]*norm[2]
	if lSq > 1e-12 {
		inv := scale / float32(math.Sqrt(float64(lSq)))
		return [3]float32{norm[0] * inv, norm[1] * inv, norm[2] * inv}
	}
	return [3]float32{0, scale, 0}
}

func wrapCoord(x float64, wrapMode int) float64 {
	switch wrapMode {
	case vrmx.WrapClampToEdge:
		if x < 0 {
			return 0
		}
		if x > 1 {
			return 1
		}
		return x
	case vrmx.WrapMirroredRepeat:
		t := x - 2.0*math.Floor(x*0.5)
		return 1.0 - math.Abs(t-1.0)
	default: // WrapRepeat
		return x - math.Floor(x)
	}
}

func sampleOutlineMaskG(img *image.NRGBA, u, v float64, wrapS, wrapT int) float32 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 1.0
	}
	u = wrapCoord(u, wrapS)
	v = wrapCoord(v, wrapT)
	fx := u*float64(w) - 0.5
	fy := v*float64(h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1
	x0 = clampInt(x0, 0, w-1)
	x1 = clampInt(x1, 0, w-1)
	y0 = clampInt(y0, 0, h-1)
	y1 = clampInt(y1, 0, h-1)

	pix := img.Pix
	g00 := float64(pix[img.PixOffset(b.Min.X+x0, b.Min.Y+y0)+1])
	g10 := float64(pix[img.PixOffset(b.Min.X+x1, b.Min.Y+y0)+1])
	g01 := float64(pix[img.PixOffset(b.Min.X+x0, b.Min.Y+y1)+1])
	g11 := float64(pix[img.PixOffset(b.Min.X+x1, b.Min.Y+y1)+1])

	gf := g00*(1-tx)*(1-ty) + g10*tx*(1-ty) + g01*(1-tx)*ty + g11*tx*ty
	return float32(gf / 255.0)
}

func sampleNRGBABilinear(img *image.NRGBA, u, v float64) (uint8, uint8, uint8) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, 0, 0
	}
	fx := u*float64(w) - 0.5
	fy := v*float64(h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1
	x0 = clampInt(x0, 0, w-1)
	x1 = clampInt(x1, 0, w-1)
	y0 = clampInt(y0, 0, h-1)
	y1 = clampInt(y1, 0, h-1)

	pix := img.Pix
	off00 := img.PixOffset(b.Min.X+x0, b.Min.Y+y0)
	off10 := img.PixOffset(b.Min.X+x1, b.Min.Y+y0)
	off01 := img.PixOffset(b.Min.X+x0, b.Min.Y+y1)
	off11 := img.PixOffset(b.Min.X+x1, b.Min.Y+y1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	rf := float64(pix[off00])*w00 + float64(pix[off10])*w10 + float64(pix[off01])*w01 + float64(pix[off11])*w11
	gf := float64(pix[off00+1])*w00 + float64(pix[off10+1])*w10 + float64(pix[off01+1])*w01 + float64(pix[off11+1])*w11
	bf := float64(pix[off00+2])*w00 + float64(pix[off10+2])*w10 + float64(pix[off01+2])*w01 + float64(pix[off11+2])*w11
	return clampU8(rf), clampU8(gf), clampU8(bf)
}

func encodeWrapMode(mode int) float32 {
	switch mode {
	case vrmx.WrapClampToEdge:
		return 1.0
	case vrmx.WrapMirroredRepeat:
		return 2.0
	default:
		return 0.0
	}
}

func samplerWrapInts(srcTex []*vrmx.Texture, idx int) (int, int) {
	if idx >= 0 && idx < len(srcTex) && srcTex[idx] != nil {
		return srcTex[idx].Sampler.WrapS, srcTex[idx].Sampler.WrapT
	}
	return vrmx.WrapRepeat, vrmx.WrapRepeat
}

func samplerWrapModes(srcTex []*vrmx.Texture, idx int) (float32, float32) {
	ws, wt := samplerWrapInts(srcTex, idx)
	return encodeWrapMode(ws), encodeWrapMode(wt)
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

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func boolToF32(v bool) float32 {
	if v {
		return 1.0
	}
	return 0.0
}

func validImageIndex(srcTex []*vrmx.Texture, idx int) int {
	if idx >= 0 && idx < len(srcTex) && srcTex[idx] != nil && srcTex[idx].Image != nil && !srcTex[idx].Image.Bounds().Empty() {
		return idx
	}
	return -1
}

func nrgbaAt(srcTex []*vrmx.Texture, idx int) *image.NRGBA {
	if validImageIndex(srcTex, idx) >= 0 {
		return srcTex[idx].Image
	}
	return nil
}

func textureAt(textures []*ggfx.Image, idx int) *ggfx.Image {
	if idx >= 0 && idx < len(textures) {
		return textures[idx]
	}
	return nil
}

func surfacePixelSize(sz ggui.Size, scale float64) (int, int) {
	if sz.W <= 0 || sz.H <= 0 || math.IsNaN(sz.W+sz.H) || math.IsInf(sz.W+sz.H, 0) {
		return 0, 0
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	pwF := max(1, math.Ceil(sz.W*scale-1e-9))
	phF := max(1, math.Ceil(sz.H*scale-1e-9))
	if math.IsNaN(pwF+phF) || math.IsInf(pwF+phF, 0) {
		return 0, 0
	}
	maxSide := float64(maxSurfaceSide)
	if devMax := ggfx.MaxImageSize(); devMax > 0 && float64(devMax) < maxSide {
		maxSide = float64(devMax)
	}
	if pwF > maxSide || phF > maxSide {
		k := maxSide / max(pwF, phF)
		pwF = math.Round(pwF * k)
		phF = math.Round(phF * k)
	}
	return max(1, int(pwF)), max(1, int(phF))
}

var fallbackMaterial = vrmx.MToonMaterial{
	BaseColorFactor:             [4]float32{1, 1, 1, 1},
	BaseColorTexture:            -1,
	NormalTexture:               -1,
	NormalScale:                 1.0,
	ShadeColorFactor:            [3]float32{0.8, 0.8, 0.8},
	ShadeMultiplyTexture:        -1,
	ShadingShiftTexture:         -1,
	ShadingShiftTextureScale:    1.0,
	ShadingToonyFactor:          0.9,
	MatCapFactor:                [3]float32{1, 1, 1},
	MatCapTexture:               -1,
	ParametricRimFresnelPower:   5.0,
	RimLightingMixFactor:        1.0,
	RimMultiplyTexture:          -1,
	EmissiveTexture:             -1,
	AlphaCutoff:                 0.5,
	OutlineWidthMultiplyTexture: -1,
	OutlineLightingMix:          1.0,
	UVScale:                     [2]float32{1, 1},
	UVAnimationMaskTexture:      -1,
	GIEqualizationFactor:        0.9,
}
