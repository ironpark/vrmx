package ggvrm

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"
	"time"

	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/inspect"
	"github.com/ironpark/vrmx"
)

func readImagePixels(img *ggfx.Image) []byte {
	b := img.Bounds()
	pix := make([]byte, b.Dx()*b.Dy()*4)
	img.ReadPixels(pix)
	return pix
}

func TestGPURenderAvatarOnTransparentBackground(t *testing.T) {
	const w, h = 128, 128
	m := buildTestVRMModel(t)

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	view := View(m).Size(w, h).FullBody().Playing(false)
	p := ggui.NewProbe(view, ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	// Corners outside the avatar must remain fully transparent.
	for _, pt := range [][2]int{{2, 2}, {w - 3, 2}, {2, h - 3}, {w - 3, h - 3}} {
		got := target.At(pt[0], pt[1]).(color.RGBA)
		if got.A != 0 {
			t.Fatalf("corner (%d,%d) alpha = %d, want 0 (transparent background)", pt[0], pt[1], got.A)
		}
	}

	// Center region must contain opaque lit avatar pixels.
	pix := readImagePixels(target)
	litCount := 0
	for y := h / 4; y < 3*h/4; y++ {
		for x := w / 4; x < 3*w/4; x++ {
			off := (y*w + x) * 4
			r, g, b, a := pix[off], pix[off+1], pix[off+2], pix[off+3]
			if a > 200 && (int(r)+int(g)+int(b) > 60) {
				litCount++
			}
		}
	}
	if litCount < 100 {
		t.Fatalf("expected >= 100 lit avatar pixels in center region, got %d", litCount)
	}
}

func TestGPUOrbitChangesRenderedPixels(t *testing.T) {
	const w, h = 128, 128
	m := buildTestVRMModel(t)

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()

	view := View(m).Size(w, h).BustShot().Playing(false)
	p := ggui.NewProbe(view, ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)

	target.Clear()
	p.Frame()
	before := readImagePixels(target)

	// Orbit camera noticeably via Probe pointer drag.
	p.Press(ggui.Pt(64, 64))
	p.Move(ggui.Pt(114, 34))
	p.Release(ggui.Pt(114, 34))

	target.Clear()
	p.Frame()
	after := readImagePixels(target)

	diffPixels := 0
	for i := 0; i < len(before); i += 4 {
		dr := int(before[i]) - int(after[i])
		dg := int(before[i+1]) - int(after[i+1])
		db := int(before[i+2]) - int(after[i+2])
		da := int(before[i+3]) - int(after[i+3])
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if da < 0 {
			da = -da
		}
		if dr+dg+db+da > 16 {
			diffPixels++
		}
	}
	if diffPixels < 50 {
		t.Fatalf("orbit drag changed only %d pixels, expected >= 50", diffPixels)
	}
}

func TestGPUDepthOcclusionAndOutlinePass(t *testing.T) {
	const w, h = 128, 128
	m := buildDepthAndOutlineTestModel(t)

	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{X: 0, Y: 0, Z: 0}
	cam.Distance = 2.6
	cam.Yaw = 0
	cam.Pitch = 0

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	view := View(m).
		Size(w, h).
		Camera(cam).
		Light(Light{
			Direction: vrmx.Vec3{X: 0, Y: 0, Z: 1},
			Color:     [3]float32{1, 1, 1},
			Ambient:   [3]float32{0.1, 0.1, 0.1},
		}).
		Playing(false)

	p := ggui.NewProbe(view, ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	// 1. Center must be RED (near box at Z=+0.25 won depth test over far blue quad drawn second).
	center := target.At(w/2, h/2).(color.RGBA)
	if !(center.A > 240 && center.R > 180 && int(center.R) > int(center.B)+100 && int(center.R) > int(center.G)+100) {
		t.Fatalf("center pixel (depth occlusion) = %v, want bright red", center)
	}

	// 2. Scan horizontally from center to right edge: we must see RED -> GREEN (CullFront outline) -> BLUE (far quad) -> TRANSPARENT!
	var sawRed, sawGreenOutline, sawBlueFar bool
	for x := w / 2; x < w; x++ {
		c := target.At(x, h/2).(color.RGBA)
		if c.A < 200 {
			continue
		}
		switch {
		case c.R > 150 && int(c.R) > int(c.G)+80 && int(c.R) > int(c.B)+80:
			sawRed = true
		case c.G > 150 && int(c.G) > int(c.R)+80 && int(c.G) > int(c.B)+80:
			sawGreenOutline = true
		case c.B > 150 && int(c.B) > int(c.R)+80 && int(c.B) > int(c.G)+80:
			sawBlueFar = true
		}
	}
	if !sawRed || !sawGreenOutline || !sawBlueFar {
		t.Fatalf("horizontal scan from center failed: sawRed=%v sawGreenOutline=%v sawBlueFar=%v",
			sawRed, sawGreenOutline, sawBlueFar)
	}

	// 3. Far corner must remain transparent.
	if corner := target.At(2, 2).(color.RGBA); corner.A != 0 {
		t.Fatalf("far corner alpha = %d, want 0", corner.A)
	}
}

func TestGPUTextureAccountingCleanup(t *testing.T) {
	// Ensure any prior GC cleanups settle before recording baseline.
	for range 3 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	base := inspect.ReadTextureBytes().Images

	target := ggfx.NewImage(64, 64)
	defer target.Deallocate()

	var peakDelta int64
	func() {
		m := buildTestVRMModel(t)
		view := View(m).Size(64, 64).Playing(false)
		p := ggui.NewProbe(view, ggui.Sz(64, 64))
		p.RenderTo(target)
		p.Frame()
		peakDelta = inspect.ReadTextureBytes().Images - base
		p.Close()
	}()

	// Offscreen 64x64 RGBA+D32F target (64*64*8 = 32768 bytes) + two 8x8 RGBA model textures (512 bytes) = 33280 bytes.
	const wantPeak = int64(64*64*8 + 2*8*8*4)
	if peakDelta != wantPeak {
		t.Fatalf("active TextureImages delta = %d, want %d", peakDelta, wantPeak)
	}

	// Wait for runtime.AddCleanup on *surface to run after GC.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if inspect.ReadTextureBytes().Images == base {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("TextureImages did not return to baseline after Close+GC: got %d, want %d (delta %+d)",
		inspect.ReadTextureBytes().Images, base, inspect.ReadTextureBytes().Images-base)
}

func TestGPUMToonAlphaMaskAndScreenOutline(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}

	// 8x8 texture: left half opaque green, right half fully transparent (for AlphaMask cutoff test).
	maskImg := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			if x < 4 {
				maskImg.SetRGBA(x, y, color.RGBA{R: 40, G: 240, B: 60, A: 255})
			} else {
				maskImg.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 0})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, maskImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	bv := b.addBufferView(buf.Bytes())
	b.images = append(b.images, map[string]any{"bufferView": bv, "mimeType": "image/png"})
	b.samplers = append(b.samplers, map[string]any{
		"magFilter": vrmx.FilterNearest,
		"minFilter": vrmx.FilterNearest,
		"wrapS":     vrmx.WrapClampToEdge,
		"wrapT":     vrmx.WrapClampToEdge,
	})
	b.textures = append(b.textures, map[string]any{"source": 0, "sampler": 0})
	_, matcapTex := b.addPNGTexture(t, 4, 4, color.RGBA{R: 20, G: 20, B: 30, A: 255})

	// Front-facing quad covering viewport center with UV [0..1] in X.
	posAcc := b.addFloat32([]float32{
		-0.5, -0.5, 0,
		0.5, -0.5, 0,
		0.5, 0.5, 0,
		-0.5, 0.5, 0,
	}, "VEC3")
	normAcc := b.addFloat32([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	uvAcc := b.addFloat32([]float32{
		0, 1,
		1, 1,
		1, 0,
		0, 0,
	}, "VEC2")
	idxAcc := b.addUint16([]uint16{0, 1, 2, 0, 2, 3}, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "MaskQuad", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc, "TEXCOORD_0": uvAcc},
						"indices":    idxAcc,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor":  []float32{1, 1, 1, 1},
					"baseColorTexture": map[string]any{"index": 0},
				},
				"emissiveFactor": []float32{0.05, 0.05, 0.05},
				"alphaMode":      "MASK",
				"alphaCutoff":    0.5,
				"doubleSided":    true,
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":                     "1.0",
						"shadeColorFactor":                []float32{0.5, 0.8, 0.5},
						"shadeMultiplyTexture":            map[string]any{"index": 0},
						"matcapFactor":                    []float32{0.5, 0.5, 0.5},
						"matcapTexture":                   map[string]any{"index": matcapTex},
						"parametricRimColorFactor":        []float32{0.1, 0.2, 0.3},
						"parametricRimFresnelPowerFactor": 3.0,
						"parametricRimLiftFactor":         0.05,
						"rimLightingMixFactor":            0.5,
						"outlineWidthMode":                "screenCoordinates",
						"outlineWidthFactor":              0.04,
						"outlineColorFactor":              []float32{0.1, 0.1, 0.1},
						"outlineLightingMixFactor":        0.5,
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(alphaMask): %v", err)
	}

	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{}
	cam.Distance = 2.2
	cam.Yaw = 0
	cam.Pitch = 0

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	p := ggui.NewProbe(View(m).Size(w, h).Camera(cam).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	// Left side of quad (opaque half) must be solid greenish; right side (alpha=0 half) must be discarded!
	leftPix := target.At(w/2-10, h/2).(color.RGBA)
	rightPix := target.At(w/2+10, h/2).(color.RGBA)
	if !(leftPix.A > 240 && leftPix.G > 140) {
		t.Fatalf("MASK opaque half pixel = %v, want opaque green", leftPix)
	}
	if rightPix.A != 0 {
		t.Fatalf("MASK transparent half pixel = %v, want discarded (A=0)", rightPix)
	}
}

func buildQuadModelWithMaterial(t testing.TB, b *testGLBBuilder, material map[string]any) *vrmx.Model {
	t.Helper()
	posAcc := b.addFloat32([]float32{
		-0.6, -0.6, 0,
		0.6, -0.6, 0,
		0.6, 0.6, 0,
		-0.6, 0.6, 0,
	}, "VEC3")
	normAcc := b.addFloat32([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	uvAcc := b.addFloat32([]float32{
		0, 1,
		1, 1,
		1, 0,
		0, 0,
	}, "VEC2")
	idxAcc := b.addUint16([]uint16{0, 1, 2, 0, 2, 3}, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "Quad", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc, "TEXCOORD_0": uvAcc},
						"indices":    idxAcc,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{material},
	}
	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(quad): %v", err)
	}
	return m
}

func splitHorizontalRGBA(w, h int, left, right color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetRGBA(x, y, left)
			} else {
				img.SetRGBA(x, y, right)
			}
		}
	}
	return img
}

func splitVerticalRGBA(w, h int, top, bottom color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if y < h/2 {
				img.SetRGBA(x, y, top)
			} else {
				img.SetRGBA(x, y, bottom)
			}
		}
	}
	return img
}

func quadTestCamera() Camera {
	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{}
	cam.Distance = 2.2
	cam.Yaw = 0
	cam.Pitch = 0
	return cam
}

func TestGPUMToonUnlit(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}
	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{0.9, 0.15, 0.15, 1.0},
		},
		"alphaMode": "OPAQUE",
		"extensions": map[string]any{
			"KHR_materials_unlit": map[string]any{},
		},
	})

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	// Zero light & zero ambient: a lit material would be black, while Unlit outputs full base color.
	darkLight := Light{
		Direction: vrmx.Vec3{X: 0, Y: 0, Z: -1},
		Color:     [3]float32{0, 0, 0},
		Ambient:   [3]float32{0, 0, 0},
	}
	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Light(darkLight).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	c := target.At(w/2, h/2).(color.RGBA)
	if !(c.A > 240 && c.R > 210 && int(c.R) > int(c.G)+100 && int(c.R) > int(c.B)+100) {
		t.Fatalf("Unlit center pixel under zero light = %v, want bright red", c)
	}
}

func TestGPUMToonNormalTexture(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}
	// Left half tangent normal = (+1, 0, 0) -> faces +X (toward right light);
	// Right half tangent normal = (-1, 0, 0) -> faces -X (away from right light).
	_, normTex := b.addImagePNGTexture(t, splitHorizontalRGBA(8, 8,
		color.RGBA{R: 255, G: 128, B: 128, A: 255},
		color.RGBA{R: 0, G: 128, B: 128, A: 255},
	))
	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{1.0, 1.0, 1.0, 1.0},
		},
		"normalTexture": map[string]any{"index": normTex, "scale": 1.0},
		"alphaMode":     "OPAQUE",
		"extensions": map[string]any{
			"VRMC_materials_mtoon": map[string]any{
				"specVersion":          "1.0",
				"shadeColorFactor":     []float32{0.05, 0.05, 0.85},
				"shadingShiftFactor":   0.0,
				"shadingToonyFactor":   0.95,
				"giEqualizationFactor": 0.0,
			},
		},
	})

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	rightLight := Light{
		Direction: vrmx.Vec3{X: 1, Y: 0, Z: 0},
		Color:     [3]float32{1, 1, 1},
		Ambient:   [3]float32{0, 0, 0},
	}
	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Light(rightLight).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	leftPix := target.At(w/2-14, h/2).(color.RGBA)
	rightPix := target.At(w/2+14, h/2).(color.RGBA)
	if !(leftPix.A > 240 && leftPix.R > 210 && leftPix.G > 210 && leftPix.B > 210) {
		t.Fatalf("NormalTexture +X half pixel = %v, want bright lit white", leftPix)
	}
	if !(rightPix.A > 240 && rightPix.R < 110 && rightPix.G < 110 && rightPix.B > 180) {
		t.Fatalf("NormalTexture -X half pixel = %v, want shaded blue", rightPix)
	}
}

func TestGPUMToonShadingShiftTexture(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}
	// Left half R=255 (+shift -> lit), right half R=0 (no shift -> shaded at ndotl=0 with shiftFactor=-0.25).
	_, shiftTex := b.addImagePNGTexture(t, splitHorizontalRGBA(8, 8,
		color.RGBA{R: 255, G: 0, B: 0, A: 255},
		color.RGBA{R: 0, G: 0, B: 0, A: 255},
	))
	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{1.0, 0.95, 0.95, 1.0},
		},
		"alphaMode": "OPAQUE",
		"extensions": map[string]any{
			"VRMC_materials_mtoon": map[string]any{
				"specVersion":          "1.0",
				"shadeColorFactor":     []float32{0.05, 0.05, 0.65},
				"shadingShiftFactor":   -0.25,
				"shadingShiftTexture":  map[string]any{"index": shiftTex, "scale": 0.8},
				"shadingToonyFactor":   0.95,
				"giEqualizationFactor": 0.0,
			},
		},
	})

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	// Grazing light perpendicular to +Z normal -> ndotl = 0.
	grazingLight := Light{
		Direction: vrmx.Vec3{X: 0, Y: 1, Z: 0},
		Color:     [3]float32{1, 1, 1},
		Ambient:   [3]float32{0, 0, 0},
	}
	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Light(grazingLight).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	leftPix := target.At(w/2-14, h/2).(color.RGBA)
	rightPix := target.At(w/2+14, h/2).(color.RGBA)
	if !(leftPix.A > 240 && leftPix.R > 210 && leftPix.G > 200) {
		t.Fatalf("ShadingShiftTexture R=1 half = %v, want lit bright", leftPix)
	}
	if !(rightPix.A > 240 && rightPix.R < 100 && rightPix.B > 150) {
		t.Fatalf("ShadingShiftTexture R=0 half = %v, want shaded blue", rightPix)
	}
}

func TestGPUMToonRimMultiplyTexture(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}
	// Left half white (full rim), right half black (rim masked out).
	_, rimTex := b.addImagePNGTexture(t, splitHorizontalRGBA(8, 8,
		color.RGBA{R: 255, G: 255, B: 255, A: 255},
		color.RGBA{R: 0, G: 0, B: 0, A: 255},
	))
	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{0.01, 0.01, 0.01, 1.0},
		},
		"alphaMode": "OPAQUE",
		"extensions": map[string]any{
			"VRMC_materials_mtoon": map[string]any{
				"specVersion":                     "1.0",
				"shadeColorFactor":                []float32{0.01, 0.01, 0.01},
				"parametricRimColorFactor":        []float32{1.0, 0.0, 0.0},
				"parametricRimFresnelPowerFactor": 1.0,
				"parametricRimLiftFactor":         0.85,
				"rimLightingMixFactor":            0.0,
				"rimMultiplyTexture":              map[string]any{"index": rimTex},
			},
		},
	})

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	leftPix := target.At(w/2-14, h/2).(color.RGBA)
	rightPix := target.At(w/2+14, h/2).(color.RGBA)
	if !(leftPix.A > 240 && leftPix.R > 160 && leftPix.G < 80) {
		t.Fatalf("RimMultiplyTexture white half = %v, want strong red rim", leftPix)
	}
	if !(rightPix.A > 240 && rightPix.R < 60 && rightPix.G < 60 && rightPix.B < 60) {
		t.Fatalf("RimMultiplyTexture black half = %v, want dark/unrimmed", rightPix)
	}
}

func TestGPUMToonOutlineWidthMultiplyTexture(t *testing.T) {
	const w, h = 128, 128
	b := &testGLBBuilder{}

	// Left half G=255 (full outline), right half G=0 (suppressed outline).
	_, maskTex := b.addImagePNGTexture(t, splitHorizontalRGBA(8, 8,
		color.RGBA{R: 0, G: 255, B: 0, A: 255},
		color.RGBA{R: 0, G: 0, B: 0, A: 255},
	))

	// Box where left-side vertices (-X) have U=0.1 and right-side vertices (+X) have U=0.9.
	pos, norm, uv, idx := testBoxMesh(0, 0, 0, 0.28, 0.28, 0.12)
	for i := 0; i < len(pos)/3; i++ {
		if pos[i*3] < 0 {
			uv[i*2] = 0.1
		} else {
			uv[i*2] = 0.9
		}
		uv[i*2+1] = 0.5
	}
	posAcc := b.addFloat32(pos, "VEC3")
	normAcc := b.addFloat32(norm, "VEC3")
	uvAcc := b.addFloat32(uv, "VEC2")
	idxAcc := b.addUint16(idx, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "MaskedBox", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc, "TEXCOORD_0": uvAcc},
						"indices":    idxAcc,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1.0, 0.1, 0.1, 1.0},
				},
				"alphaMode": "OPAQUE",
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":                 "1.0",
						"shadeColorFactor":            []float32{0.8, 0.05, 0.05},
						"shadingShiftFactor":          0.5,
						"outlineWidthMode":            "worldCoordinates",
						"outlineWidthFactor":          0.14,
						"outlineWidthMultiplyTexture": map[string]any{"index": maskTex},
						"outlineColorFactor":          []float32{0.02, 0.95, 0.05},
						"outlineLightingMixFactor":    0.0,
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(outlineMask): %v", err)
	}

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{}
	cam.Distance = 2.4
	cam.Yaw = 0
	cam.Pitch = 0

	p := ggui.NewProbe(View(m).Size(w, h).Camera(cam).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	isGreenOutline := func(c color.RGBA) bool {
		return c.A > 200 && c.G > 150 && int(c.G) > int(c.R)+80 && int(c.G) > int(c.B)+80
	}

	var leftGreen, rightGreen int
	for x := 0; x < w/2; x++ {
		if isGreenOutline(target.At(x, h/2).(color.RGBA)) {
			leftGreen++
		}
	}
	for x := w / 2; x < w; x++ {
		if isGreenOutline(target.At(x, h/2).(color.RGBA)) {
			rightGreen++
		}
	}
	if leftGreen < 3 {
		t.Fatalf("expected >= 3 green outline pixels on unmasked left side, got %d", leftGreen)
	}
	if rightGreen != 0 {
		t.Fatalf("expected 0 green outline pixels on masked right side (G=0), got %d", rightGreen)
	}
}

func TestGPUMToonUVAnimationAndMask(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}

	// Left half RED, right half GREEN.
	_, baseTex := b.addImagePNGTexture(t, splitHorizontalRGBA(8, 8,
		color.RGBA{R: 255, G: 20, B: 20, A: 255},
		color.RGBA{R: 20, G: 255, B: 20, A: 255},
	))
	// Top half B=255 (scrolls), bottom half B=0 (frozen).
	_, maskTex := b.addImagePNGTexture(t, splitVerticalRGBA(8, 8,
		color.RGBA{R: 0, G: 0, B: 255, A: 255},
		color.RGBA{R: 0, G: 0, B: 0, A: 255},
	))

	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor":  []float32{1, 1, 1, 1},
			"baseColorTexture": map[string]any{"index": baseTex},
		},
		"alphaMode": "OPAQUE",
		"extensions": map[string]any{
			"KHR_materials_unlit": map[string]any{},
			"VRMC_materials_mtoon": map[string]any{
				"specVersion":                   "1.0",
				"uvAnimationMaskTexture":        map[string]any{"index": maskTex},
				"uvAnimationScrollXSpeedFactor": 1.0,
			},
		},
	})

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()

	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)

	// t = 0: both top-left and bottom-left sample U≈0.25 -> RED.
	target.Clear()
	p.Frame()
	topLeft0 := target.At(w/2-14, h/2-14).(color.RGBA)
	botLeft0 := target.At(w/2-14, h/2+14).(color.RGBA)
	if !(topLeft0.R > 200 && topLeft0.G < 80) {
		t.Fatalf("t=0 top-left = %v, want red", topLeft0)
	}
	if !(botLeft0.R > 200 && botLeft0.G < 80) {
		t.Fatalf("t=0 bottom-left = %v, want red", botLeft0)
	}

	// Advance model time by 0.5s: scrollX=1.0 shifts top half U by +0.5 (RED -> GREEN),
	// while bottom half (mask B=0) stays RED!
	m.Update(0.5)
	target.Clear()
	p.Frame()
	topLeft1 := target.At(w/2-14, h/2-14).(color.RGBA)
	botLeft1 := target.At(w/2-14, h/2+14).(color.RGBA)
	if !(topLeft1.G > 200 && topLeft1.R < 80) {
		t.Fatalf("t=0.5 top-left (unmasked scroll) = %v, want green", topLeft1)
	}
	if !(botLeft1.R > 200 && botLeft1.G < 80) {
		t.Fatalf("t=0.5 bottom-left (masked B=0) = %v, want red", botLeft1)
	}
}

func TestGPUAuxAtlasAccountingCleanup(t *testing.T) {
	for range 3 {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}
	base := inspect.ReadTextureBytes().Images

	target := ggfx.NewImage(64, 64)
	defer target.Deallocate()

	var peakDelta int64
	func() {
		b := &testGLBBuilder{}
		_, normTex := b.addPNGTexture(t, 8, 8, color.RGBA{R: 128, G: 128, B: 255, A: 255})
		m := buildQuadModelWithMaterial(t, b, map[string]any{
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{1, 1, 1, 1},
			},
			"normalTexture": map[string]any{"index": normTex, "scale": 1.0},
			"alphaMode":     "OPAQUE",
		})
		p := ggui.NewProbe(View(m).Size(64, 64).Camera(quadTestCamera()).Playing(false), ggui.Sz(64, 64))
		p.RenderTo(target)
		p.Frame()
		peakDelta = inspect.ReadTextureBytes().Images - base
		p.Close()
	}()

	// Target RGBA+D32F (64x64*8) + 0 standalone model textures (normalTexture is aux-only) + 2x2 aux atlas (128x128*4).
	const wantPeak = int64(64*64*8 + 128*128*4)
	if peakDelta != wantPeak {
		t.Fatalf("aux atlas TextureImages delta = %d, want %d", peakDelta, wantPeak)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if inspect.ReadTextureBytes().Images == base {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("aux atlas TextureImages did not return to baseline after Close+GC: got %d, want %d",
		inspect.ReadTextureBytes().Images, base)
}

func TestGPUFirstPersonHidesHeadMesh(t *testing.T) {
	const w, h = 128, 128
	m := buildTestVRMModel(t)

	// Camera aimed straight at the head box (centered at Y=1.60) and upper torso (Y=1.05).
	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{X: 0, Y: 1.35, Z: 0}
	cam.Distance = 2.0
	cam.Yaw = 0
	cam.Pitch = 0

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()

	fpMode := ggui.State(vrmx.FirstPersonModeThirdPerson)
	view := View(m).Size(w, h).Camera(cam).BindFirstPerson(fpMode).Playing(false)
	p := ggui.NewProbe(view, ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)

	// Third-person: head (upper center, y ≈ h/3) and torso (lower center, y ≈ 3*h/4) are both opaque.
	target.Clear()
	p.Frame()
	headThird := target.At(w/2, h/3).(color.RGBA)
	bodyThird := target.At(w/2, 3*h/4).(color.RGBA)
	if headThird.A < 240 {
		t.Fatalf("ThirdPerson head pixel = %v, want opaque", headThird)
	}
	if bodyThird.A < 240 {
		t.Fatalf("ThirdPerson body pixel = %v, want opaque", bodyThird)
	}

	// First-person: head mesh (skinned to Head joint, FirstPersonAuto) is hidden, torso stays opaque!
	fpMode.Set(vrmx.FirstPersonModeFirstPerson)
	target.Clear()
	p.Frame()
	headFirst := target.At(w/2, h/3).(color.RGBA)
	bodyFirst := target.At(w/2, 3*h/4).(color.RGBA)
	if headFirst.A != 0 {
		t.Fatalf("FirstPerson head pixel = %v, want transparent (head hidden)", headFirst)
	}
	if bodyFirst.A < 240 {
		t.Fatalf("FirstPerson body pixel = %v, want opaque (body visible)", bodyFirst)
	}
}

func TestGPUSupersampleRender(t *testing.T) {
	const w, h = 96, 96
	m := buildTestVRMModel(t)

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	view := View(m).Size(w, h).FullBody().Supersample(2.0).Playing(false)
	p := ggui.NewProbe(view, ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	// Verify offscreen render target used 2x physical dimensions.
	if view.state == nil || view.state.surf == nil {
		t.Fatal("expected allocated surface for supersampled view")
	}
	if gotW, gotH := view.state.surf.h.targetW, view.state.surf.h.targetH; gotW != w*2 || gotH != h*2 {
		t.Fatalf("Supersample(2) offscreen target = %dx%d, want %dx%d", gotW, gotH, w*2, h*2)
	}

	// Corners stay transparent and center has opaque lit avatar pixels.
	if corner := target.At(2, 2).(color.RGBA); corner.A != 0 {
		t.Fatalf("Supersample(2) corner alpha = %d, want 0", corner.A)
	}
	pix := readImagePixels(target)
	litCount := 0
	for y := h / 4; y < 3*h/4; y++ {
		for x := w / 4; x < 3*w/4; x++ {
			off := (y*w + x) * 4
			if pix[off+3] > 200 && int(pix[off])+int(pix[off+1])+int(pix[off+2]) > 60 {
				litCount++
			}
		}
	}
	if litCount < 80 {
		t.Fatalf("Supersample(2) expected >= 80 lit center pixels, got %d", litCount)
	}
}

func TestGPUOutlineLightingNormalNotFlipped(t *testing.T) {
	const w, h = 128, 128
	b := &testGLBBuilder{}

	pos, norm, uv, idx := testBoxMesh(0, 0, 0, 0.25, 0.25, 0.12)
	posAcc := b.addFloat32(pos, "VEC3")
	normAcc := b.addFloat32(norm, "VEC3")
	uvAcc := b.addFloat32(uv, "VEC2")
	idxAcc := b.addUint16(idx, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "LitOutlineBox", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc, "TEXCOORD_0": uvAcc},
						"indices":    idxAcc,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1.0, 1.0, 1.0, 1.0},
				},
				"alphaMode": "OPAQUE",
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":              "1.0",
						"shadeColorFactor":         []float32{0.05, 0.05, 0.85},
						"shadingShiftFactor":       0.0,
						"shadingToonyFactor":       0.95,
						"giEqualizationFactor":     0.0,
						"outlineWidthMode":         "worldCoordinates",
						"outlineWidthFactor":       0.14,
						"outlineColorFactor":       []float32{1.0, 1.0, 1.0},
						"outlineLightingMixFactor": 1.0,
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(litOutline): %v", err)
	}

	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{}
	cam.Distance = 2.4
	cam.Yaw = 0
	cam.Pitch = 0

	// Light coming strictly from +X (right side of screen):
	// right silhouette outline has outward normal +X (lit white), left silhouette has -X (shaded blue).
	// If outline backfaces wrongly flipped n = -n, the right outline would be shaded blue instead!
	rightLight := Light{
		Direction: vrmx.Vec3{X: 1, Y: 0, Z: 0},
		Color:     [3]float32{1, 1, 1},
		Ambient:   [3]float32{0, 0, 0},
	}

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	p := ggui.NewProbe(View(m).Size(w, h).Camera(cam).Light(rightLight).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	// Find outermost opaque pixels on the right (+X) and left (-X) silhouette (guaranteed outline pixels).
	var rightEdge, leftEdge color.RGBA
	for x := w - 1; x >= w/2; x-- {
		c := target.At(x, h/2).(color.RGBA)
		if c.A > 200 {
			rightEdge = c
			break
		}
	}
	for x := 0; x < w/2; x++ {
		c := target.At(x, h/2).(color.RGBA)
		if c.A > 200 {
			leftEdge = c
			break
		}
	}
	if !(rightEdge.A > 200 && rightEdge.R > 180 && rightEdge.G > 180 && rightEdge.B > 180) {
		t.Fatalf("right (+X) outline pixel = %v, want lit white (normal must not flip on outline)", rightEdge)
	}
	if !(leftEdge.A > 200 && leftEdge.R < 110 && leftEdge.G < 110 && leftEdge.B > 160) {
		t.Fatalf("left (-X) outline pixel = %v, want shaded blue", leftEdge)
	}
}

func TestGPUMirroredRigidMeshVisibleAndLit(t *testing.T) {
	const w, h = 96, 96
	b := &testGLBBuilder{}

	posAcc := b.addFloat32([]float32{
		-0.5, -0.5, 0,
		0.5, -0.5, 0,
		0.5, 0.5, 0,
		-0.5, 0.5, 0,
	}, "VEC3")
	normAcc := b.addFloat32([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	uvAcc := b.addFloat32([]float32{0, 1, 1, 1, 1, 0, 0, 0}, "VEC2")
	idxAcc := b.addUint16([]uint16{0, 1, 2, 0, 2, 3}, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes": []map[string]any{
			{
				"name":  "MirroredQuad",
				"mesh":  0,
				"scale": []float32{-1, 1, 1},
			},
		},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc, "TEXCOORD_0": uvAcc},
						"indices":    idxAcc,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1.0, 0.1, 0.1, 1.0},
				},
				"alphaMode":   "OPAQUE",
				"doubleSided": false,
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":          "1.0",
						"shadeColorFactor":     []float32{0.05, 0.05, 0.85},
						"shadingShiftFactor":   0.0,
						"shadingToonyFactor":   0.95,
						"giEqualizationFactor": 0.0,
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(mirrored): %v", err)
	}
	dcs := m.DrawCalls()
	if len(dcs) == 0 || !dcs[0].Mirrored {
		t.Fatalf("expected DrawCall.Mirrored == true, got %+v", dcs)
	}

	frontLight := Light{
		Direction: vrmx.Vec3{X: 0, Y: 0, Z: 1},
		Color:     [3]float32{1, 1, 1},
		Ambient:   [3]float32{0, 0, 0},
	}

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()

	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Light(frontLight).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()

	c := target.At(w/2, h/2).(color.RGBA)
	if !(c.A > 240 && c.R > 200 && int(c.R) > int(c.B)+100) {
		t.Fatalf("mirrored single-sided quad center pixel = %v, want opaque lit red", c)
	}
}

func TestGPUSingleSkinFirstPersonAutoHidesHeadKeepsBody(t *testing.T) {
	const w, h = 128, 128
	b := &testGLBBuilder{}

	// Combine head box (Y≈1.60, joint 1=Head) and body box (Y≈1.05, joint 0=Hips)
	// into ONE single mesh primitive sharing ONE single skin!
	hPos, hNorm, hUV, hIdx := testBoxMesh(0, 1.60, 0, 0.22, 0.22, 0.22)
	bPos, bNorm, bUV, bIdx := testBoxMesh(0, 1.05, 0, 0.28, 0.30, 0.16)
	hVerts := len(hPos) / 3
	bVerts := len(bPos) / 3

	pos := append(append([]float32(nil), hPos...), bPos...)
	norm := append(append([]float32(nil), hNorm...), bNorm...)
	uv := append(append([]float32(nil), hUV...), bUV...)
	idx := append([]uint16(nil), hIdx...)
	for _, bi := range bIdx {
		idx = append(idx, bi+uint16(hVerts))
	}

	joints := make([]uint8, (hVerts+bVerts)*4)
	weights := make([]float32, (hVerts+bVerts)*4)
	for i := range hVerts {
		joints[i*4] = 1 // Head joint
		weights[i*4] = 1
	}
	for i := range bVerts {
		joints[(hVerts+i)*4] = 0 // Hips joint
		weights[(hVerts+i)*4] = 1
	}

	ibm := func(tx, ty, tz float32) vrmx.Mat4 {
		return vrmx.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -tx, -ty, -tz, 1}
	}
	var ibms []float32
	for _, mat := range []vrmx.Mat4{ibm(0, 0.9, 0), ibm(0, 1.6, 0)} {
		ibms = append(ibms, mat[:]...)
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 2}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 0.9, 0}, "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 0.7, 0}},
			{"name": "AvatarSingleMesh", "mesh": 0, "skin": 0},
		},
		"meshes": []map[string]any{
			{
				"name": "Avatar",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   b.addFloat32(pos, "VEC3"),
							"NORMAL":     b.addFloat32(norm, "VEC3"),
							"TEXCOORD_0": b.addFloat32(uv, "VEC2"),
							"JOINTS_0":   b.addUint8(joints, "VEC4"),
							"WEIGHTS_0":  b.addFloat32(weights, "VEC4"),
						},
						"indices": b.addUint16(idx, "SCALAR"),
					},
				},
			},
		},
		"skins": []map[string]any{
			{"joints": []int{0, 1}, "inverseBindMatrices": b.addFloat32(ibms, "MAT4")},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips": map[string]int{"node": 0},
						"head": map[string]int{"node": 1},
					},
				},
				"firstPerson": map[string]any{
					"meshAnnotations": []map[string]any{
						{"node": 2, "type": "auto"},
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(singleSkinFP): %v", err)
	}

	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{X: 0, Y: 1.35, Z: 0}
	cam.Distance = 2.0
	cam.Yaw = 0
	cam.Pitch = 0

	target := ggfx.NewImage(w, h)
	defer target.Deallocate()

	fpMode := ggui.State(vrmx.FirstPersonModeThirdPerson)
	p := ggui.NewProbe(View(m).Size(w, h).Camera(cam).BindFirstPerson(fpMode).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)

	target.Clear()
	p.Frame()
	if head := target.At(w/2, h/3).(color.RGBA); head.A < 240 {
		t.Fatalf("ThirdPerson single-skin head pixel = %v, want opaque", head)
	}
	if body := target.At(w/2, 3*h/4).(color.RGBA); body.A < 240 {
		t.Fatalf("ThirdPerson single-skin body pixel = %v, want opaque", body)
	}

	fpMode.Set(vrmx.FirstPersonModeFirstPerson)
	target.Clear()
	p.Frame()
	if head := target.At(w/2, h/3).(color.RGBA); head.A != 0 {
		t.Fatalf("FirstPerson single-skin head pixel = %v, want transparent", head)
	}
	if body := target.At(w/2, 3*h/4).(color.RGBA); body.A < 240 {
		t.Fatalf("FirstPerson single-skin body pixel = %v, want opaque", body)
	}
}

func TestOversizedTextureDownsamplingGuardAndStraightAlpha(t *testing.T) {
	// 1. Oversized image scales proportionally to fit within maxSize.
	big := image.NewNRGBA(image.Rect(0, 0, 512, 256))
	for y := range 256 {
		for x := range 512 {
			big.SetNRGBA(x, y, color.NRGBA{R: 220, G: 80, B: 40, A: 255})
		}
	}
	fitted := fitImageToMaxSize(big, 128)
	if sz := fitted.Bounds().Size(); sz.X != 128 || sz.Y != 64 {
		t.Fatalf("fitImageToMaxSize(512x256, 128) = %dx%d, want 128x64", sz.X, sz.Y)
	}
	got := fitted.NRGBAAt(64, 32)
	if got.R < 200 || got.G < 60 || got.G > 100 || got.B < 20 || got.B > 60 || got.A != 255 {
		t.Fatalf("downsampled pixel = %v, want ~(220,80,40,255)", got)
	}

	// Within limit: returned unchanged without extra copy.
	small := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	if fitImageToMaxSize(small, 128) != small {
		t.Fatal("fitImageToMaxSize copied image already within maxSize")
	}

	// 2. Straight-alpha texture with A=0 on an OPAQUE material preserves RGB on GPU upload.
	const w, h = 64, 64
	b := &testGLBBuilder{}
	zeroAlphaRed := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			zeroAlphaRed.SetNRGBA(x, y, color.NRGBA{R: 240, G: 30, B: 30, A: 0})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, zeroAlphaRed); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	bv := b.addBufferView(buf.Bytes())
	b.images = append(b.images, map[string]any{"bufferView": bv, "mimeType": "image/png"})
	b.textures = append(b.textures, map[string]any{"source": 0})
	m := buildQuadModelWithMaterial(t, b, map[string]any{
		"pbrMetallicRoughness": map[string]any{
			"baseColorFactor":  []float32{1, 1, 1, 1},
			"baseColorTexture": map[string]any{"index": 0},
		},
		"alphaMode": "OPAQUE",
		"extensions": map[string]any{
			"KHR_materials_unlit": map[string]any{},
		},
	})
	target := ggfx.NewImage(w, h)
	defer target.Deallocate()
	target.Clear()
	p := ggui.NewProbe(View(m).Size(w, h).Camera(quadTestCamera()).Playing(false), ggui.Sz(w, h))
	defer p.Close()
	p.RenderTo(target)
	p.Frame()
	c := target.At(w/2, h/2).(color.RGBA)
	if !(c.A > 240 && c.R > 210 && int(c.R) > int(c.G)+120) {
		t.Fatalf("OPAQUE straight-alpha A=0 texture center pixel = %v, want bright red (RGB preserved)", c)
	}
}
