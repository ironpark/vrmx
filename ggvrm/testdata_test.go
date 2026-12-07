package ggvrm

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"github.com/ironpark/ggui/dev/uitest"
	"github.com/ironpark/vrmx"
)

func TestMain(m *testing.M) {
	uitest.Main(m)
}

const (
	testGLBMagic     uint32 = 0x46546C67
	testGLBVersion2  uint32 = 2
	testGLBChunkJSON uint32 = 0x4E4F534A
	testGLBChunkBIN  uint32 = 0x004E4942

	testCompUByte  = 5121
	testCompUShort = 5123
	testCompFloat  = 5126
)

type testGLBBuilder struct {
	bin         []byte
	bufferViews []map[string]any
	accessors   []map[string]any
	images      []map[string]any
	textures    []map[string]any
	samplers    []map[string]any
}

func (b *testGLBBuilder) pad4() {
	for len(b.bin)%4 != 0 {
		b.bin = append(b.bin, 0)
	}
}

func (b *testGLBBuilder) addBufferView(raw []byte) int {
	b.pad4()
	off := len(b.bin)
	b.bin = append(b.bin, raw...)
	idx := len(b.bufferViews)
	b.bufferViews = append(b.bufferViews, map[string]any{
		"buffer":     0,
		"byteOffset": off,
		"byteLength": len(raw),
	})
	return idx
}

func testCompCount(typ string) int {
	switch typ {
	case "SCALAR":
		return 1
	case "VEC2":
		return 2
	case "VEC3":
		return 3
	case "VEC4":
		return 4
	case "MAT4":
		return 16
	default:
		return 1
	}
}

func (b *testGLBBuilder) addFloat32(vals []float32, typ string) int {
	raw := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(v))
	}
	bv := b.addBufferView(raw)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": testCompFloat,
		"count":         len(vals) / testCompCount(typ),
		"type":          typ,
	})
	return idx
}

func (b *testGLBBuilder) addUint16(vals []uint16, typ string) int {
	raw := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	bv := b.addBufferView(raw)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": testCompUShort,
		"count":         len(vals) / testCompCount(typ),
		"type":          typ,
	})
	return idx
}

func (b *testGLBBuilder) addUint8(vals []uint8, typ string) int {
	bv := b.addBufferView(vals)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": testCompUByte,
		"count":         len(vals) / testCompCount(typ),
		"type":          typ,
	})
	return idx
}

func (b *testGLBBuilder) addPNGTexture(t testing.TB, w, h int, col color.RGBA) (imgIdx, texIdx int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, col)
		}
	}
	return b.addImagePNGTexture(t, img)
}

func (b *testGLBBuilder) addImagePNGTexture(t testing.TB, img *image.RGBA) (imgIdx, texIdx int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	bv := b.addBufferView(buf.Bytes())
	imgIdx = len(b.images)
	b.images = append(b.images, map[string]any{
		"bufferView": bv,
		"mimeType":   "image/png",
	})
	if len(b.samplers) == 0 {
		b.samplers = append(b.samplers, map[string]any{
			"magFilter": vrmx.FilterLinear,
			"minFilter": vrmx.FilterLinear,
			"wrapS":     vrmx.WrapRepeat,
			"wrapT":     vrmx.WrapRepeat,
		})
	}
	texIdx = len(b.textures)
	b.textures = append(b.textures, map[string]any{
		"source":  imgIdx,
		"sampler": 0,
	})
	return imgIdx, texIdx
}

func (b *testGLBBuilder) build(t testing.TB, root map[string]any) []byte {
	t.Helper()
	b.pad4()
	if len(b.bin) > 0 {
		root["buffers"] = []map[string]any{{"byteLength": len(b.bin)}}
	}
	if len(b.bufferViews) > 0 {
		root["bufferViews"] = b.bufferViews
	}
	if len(b.accessors) > 0 {
		root["accessors"] = b.accessors
	}
	if len(b.images) > 0 {
		root["images"] = b.images
	}
	if len(b.textures) > 0 {
		root["textures"] = b.textures
	}
	if len(b.samplers) > 0 {
		root["samplers"] = b.samplers
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, 0x20)
	}

	totalLen := 12 + 8 + len(jsonBytes)
	if len(b.bin) > 0 {
		totalLen += 8 + len(b.bin)
	}
	out := make([]byte, 0, totalLen)
	out = binary.LittleEndian.AppendUint32(out, testGLBMagic)
	out = binary.LittleEndian.AppendUint32(out, testGLBVersion2)
	out = binary.LittleEndian.AppendUint32(out, uint32(totalLen))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(jsonBytes)))
	out = binary.LittleEndian.AppendUint32(out, testGLBChunkJSON)
	out = append(out, jsonBytes...)
	if len(b.bin) > 0 {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(b.bin)))
		out = binary.LittleEndian.AppendUint32(out, testGLBChunkBIN)
		out = append(out, b.bin...)
	}
	return out
}

// testBoxMesh generates a closed CCW box centered at (cx, cy, cz) with smooth
// radial outward normals so inverted-hull outlines extrude seamlessly without cracks.
func testBoxMesh(cx, cy, cz, hx, hy, hz float32) (pos, norm, uv []float32, idx []uint16) {
	corners := [8][3]float32{
		{cx - hx, cy - hy, cz + hz}, // 0: front-bottom-left
		{cx + hx, cy - hy, cz + hz}, // 1: front-bottom-right
		{cx + hx, cy + hy, cz + hz}, // 2: front-top-right
		{cx - hx, cy + hy, cz + hz}, // 3: front-top-left
		{cx - hx, cy - hy, cz - hz}, // 4: back-bottom-left
		{cx + hx, cy - hy, cz - hz}, // 5: back-bottom-right
		{cx + hx, cy + hy, cz - hz}, // 6: back-top-right
		{cx - hx, cy + hy, cz - hz}, // 7: back-top-left
	}
	uvCoords := [8][2]float32{
		{0, 1}, {1, 1}, {1, 0}, {0, 0},
		{1, 1}, {0, 1}, {0, 0}, {1, 0},
	}
	for i, p := range corners {
		pos = append(pos, p[0], p[1], p[2])
		dx, dy, dz := p[0]-cx, p[1]-cy, p[2]-cz
		l := float32(math.Sqrt(float64(dx*dx + dy*dy + dz*dz)))
		if l < 1e-6 {
			l = 1
		}
		norm = append(norm, dx/l, dy/l, dz/l)
		uv = append(uv, uvCoords[i][0], uvCoords[i][1])
	}
	idx = []uint16{
		0, 1, 2, 0, 2, 3, // front (+Z)
		5, 4, 7, 5, 7, 6, // back (-Z)
		4, 0, 3, 4, 3, 7, // left (-X)
		1, 5, 6, 1, 6, 2, // right (+X)
		3, 2, 6, 3, 6, 7, // top (+Y)
		4, 5, 1, 4, 1, 0, // bottom (-Y)
	}
	return pos, norm, uv, idx
}

func buildTestVRMModel(t testing.TB) *vrmx.Model {
	t.Helper()
	b := &testGLBBuilder{}

	imgIdx, skinTexIdx := b.addPNGTexture(t, 8, 8, color.RGBA{R: 255, G: 196, B: 150, A: 255})
	_, clothTexIdx := b.addPNGTexture(t, 8, 8, color.RGBA{R: 90, G: 150, B: 240, A: 255})

	// Head box bound to Head joint (joint index 3), with morph targets.
	hPos, hNorm, hUV, hIdx := testBoxMesh(0, 1.60, 0, 0.22, 0.22, 0.22)
	hVerts := len(hPos) / 3
	hJoints := make([]uint8, hVerts*4)
	hWeights := make([]float32, hVerts*4)
	hHappyDelta := make([]float32, len(hPos))
	hBlinkDelta := make([]float32, len(hPos))
	for i := range hVerts {
		hJoints[i*4] = 3
		hWeights[i*4] = 1
		hHappyDelta[i*3+1] = 0.08
		hBlinkDelta[i*3+1] = -0.04
	}
	hPosAcc := b.addFloat32(hPos, "VEC3")
	hNormAcc := b.addFloat32(hNorm, "VEC3")
	hUVAcc := b.addFloat32(hUV, "VEC2")
	hJointsAcc := b.addUint8(hJoints, "VEC4")
	hWeightsAcc := b.addFloat32(hWeights, "VEC4")
	hIdxAcc := b.addUint16(hIdx, "SCALAR")
	mtHappyAcc := b.addFloat32(hHappyDelta, "VEC3")
	mtBlinkAcc := b.addFloat32(hBlinkDelta, "VEC3")

	// Torso box (unskinned).
	tPos, tNorm, tUV, tIdx := testBoxMesh(0, 1.05, 0, 0.28, 0.32, 0.16)
	tPosAcc := b.addFloat32(tPos, "VEC3")
	tNormAcc := b.addFloat32(tNorm, "VEC3")
	tUVAcc := b.addFloat32(tUV, "VEC2")
	tIdxAcc := b.addUint16(tIdx, "SCALAR")

	// Semi-transparent visor quad in front of torso (BLEND).
	vPosAcc := b.addFloat32([]float32{
		-0.20, 0.90, 0.20,
		0.20, 0.90, 0.20,
		0.20, 1.20, 0.20,
		-0.20, 1.20, 0.20,
	}, "VEC3")
	vNormAcc := b.addFloat32([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	vUVAcc := b.addFloat32([]float32{0, 1, 1, 1, 1, 0, 0, 0}, "VEC2")
	vIdxAcc := b.addUint16([]uint16{0, 1, 2, 0, 2, 3}, "SCALAR")

	ibm := func(tx, ty, tz float32) vrmx.Mat4 {
		return vrmx.Mat4{
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
			-tx, -ty, -tz, 1,
		}
	}
	var ibms []float32
	for _, m := range []vrmx.Mat4{ibm(0, 0.9, 0), ibm(0, 1.1, 0), ibm(0, 1.3, 0), ibm(0, 1.6, 0)} {
		ibms = append(ibms, m[:]...)
	}
	ibmAcc := b.addFloat32(ibms, "MAT4")

	nodes := []map[string]any{
		{"name": "Hips", "translation": []float32{0, 0.9, 0}, "children": []int{1}},
		{"name": "Spine", "translation": []float32{0, 0.2, 0}, "children": []int{2}},
		{"name": "Chest", "translation": []float32{0, 0.2, 0}, "children": []int{3}},
		{"name": "Head", "translation": []float32{0, 0.3, 0}, "children": []int{4, 5}},
		{"name": "LeftEye", "translation": []float32{0.04, 0.04, 0.08}},
		{"name": "RightEye", "translation": []float32{-0.04, 0.04, 0.08}},
		{"name": "HeadMesh", "mesh": 0, "skin": 0},
		{"name": "BodyMesh", "mesh": 1},
	}

	materials := []map[string]any{
		// 0: Head MToon OPAQUE + world outline
		{
			"name": "HeadMToon",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor":  []float32{1, 1, 1, 1},
				"baseColorTexture": map[string]any{"index": skinTexIdx},
			},
			"alphaMode": "OPAQUE",
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":              "1.0",
					"shadeColorFactor":         []float32{0.75, 0.65, 0.6},
					"shadeMultiplyTexture":     map[string]any{"index": skinTexIdx},
					"shadingShiftFactor":       -0.05,
					"shadingToonyFactor":       0.9,
					"outlineWidthMode":         "worldCoordinates",
					"outlineWidthFactor":       0.03,
					"outlineColorFactor":       []float32{0.08, 0.06, 0.1},
					"outlineLightingMixFactor": 0.2,
				},
			},
		},
		// 1: Torso MToon OPAQUE + world outline
		{
			"name": "TorsoMToon",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor":  []float32{1, 1, 1, 1},
				"baseColorTexture": map[string]any{"index": clothTexIdx},
			},
			"alphaMode": "OPAQUE",
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":              "1.0",
					"shadeColorFactor":         []float32{0.55, 0.65, 0.85},
					"shadeMultiplyTexture":     map[string]any{"index": clothTexIdx},
					"shadingShiftFactor":       0.0,
					"shadingToonyFactor":       0.85,
					"outlineWidthMode":         "worldCoordinates",
					"outlineWidthFactor":       0.025,
					"outlineColorFactor":       []float32{0.05, 0.08, 0.15},
					"outlineLightingMixFactor": 0.2,
				},
			},
		},
		// 2: Semi-transparent BLEND material
		{
			"name": "VisorBlend",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{0.4, 0.9, 1.0, 0.35},
			},
			"alphaMode":   "BLEND",
			"doubleSided": true,
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":           "1.0",
					"shadeColorFactor":      []float32{0.3, 0.7, 0.9},
					"transparentWithZWrite": false,
				},
			},
		},
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "ggui-vrm-test"},
		"scene":  0,
		"scenes": []map[string]any{{"name": "TestVRM", "nodes": []int{0, 6, 7}}},
		"nodes":  nodes,
		"meshes": []map[string]any{
			{
				"name": "Head",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   hPosAcc,
							"NORMAL":     hNormAcc,
							"TEXCOORD_0": hUVAcc,
							"JOINTS_0":   hJointsAcc,
							"WEIGHTS_0":  hWeightsAcc,
						},
						"indices":  hIdxAcc,
						"material": 0,
						"targets": []map[string]int{
							{"POSITION": mtHappyAcc},
							{"POSITION": mtBlinkAcc},
						},
					},
				},
			},
			{
				"name": "Body",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   tPosAcc,
							"NORMAL":     tNormAcc,
							"TEXCOORD_0": tUVAcc,
						},
						"indices":  tIdxAcc,
						"material": 1,
					},
					{
						"attributes": map[string]int{
							"POSITION":   vPosAcc,
							"NORMAL":     vNormAcc,
							"TEXCOORD_0": vUVAcc,
						},
						"indices":  vIdxAcc,
						"material": 2,
					},
				},
			},
		},
		"skins": []map[string]any{
			{
				"name":                "Skin",
				"joints":              []int{0, 1, 2, 3},
				"inverseBindMatrices": ibmAcc,
			},
		},
		"materials": materials,
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":           "TestAvatar",
					"version":        "1.0",
					"authors":        []string{"ggui"},
					"thumbnailImage": imgIdx,
				},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":     map[string]int{"node": 0},
						"spine":    map[string]int{"node": 1},
						"chest":    map[string]int{"node": 2},
						"head":     map[string]int{"node": 3},
						"leftEye":  map[string]int{"node": 4},
						"rightEye": map[string]int{"node": 5},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 6, "index": 0, "weight": 1.0},
							},
						},
						"blink": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 6, "index": 1, "weight": 1.0},
							},
						},
					},
				},
				"lookAt": map[string]any{
					"offsetFromHeadBone":      []float32{0, 0.04, 0},
					"type":                    "bone",
					"rangeMapHorizontalInner": map[string]float32{"inputMaxValue": 90, "outputScale": 15},
					"rangeMapHorizontalOuter": map[string]float32{"inputMaxValue": 90, "outputScale": 15},
					"rangeMapVerticalDown":    map[string]float32{"inputMaxValue": 90, "outputScale": 12},
					"rangeMapVerticalUp":      map[string]float32{"inputMaxValue": 90, "outputScale": 12},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(testVRM): %v", err)
	}
	return m
}

// buildDepthAndOutlineTestModel constructs a model with:
//   - Primitive 0 (NEAR, Z = +0.25): centered bright red box with thick dark world outline
//   - Primitive 1 (FAR,  Z = -0.35): wider bright blue quad drawn AFTER primitive 0
//
// Depth testing keeps the red box in front of the blue quad even though blue is drawn second,
// and the CullFront outline pass draws a dark border around the red box over the blue quad.
func buildDepthAndOutlineTestModel(t testing.TB) *vrmx.Model {
	t.Helper()
	b := &testGLBBuilder{}

	// Near red box centered at (0, 0, 0.25), half-extents (0.28, 0.28, 0.10)
	nearPos, nearNorm, nearUV, nearIdx := testBoxMesh(0, 0, 0.25, 0.28, 0.28, 0.10)
	nearPosAcc := b.addFloat32(nearPos, "VEC3")
	nearNormAcc := b.addFloat32(nearNorm, "VEC3")
	nearUVAcc := b.addFloat32(nearUV, "VEC2")
	nearIdxAcc := b.addUint16(nearIdx, "SCALAR")

	// Far blue quad at Z = -0.35, half-extents (0.70, 0.70)
	farPosAcc := b.addFloat32([]float32{
		-0.70, -0.70, -0.35,
		0.70, -0.70, -0.35,
		0.70, 0.70, -0.35,
		-0.70, 0.70, -0.35,
	}, "VEC3")
	farNormAcc := b.addFloat32([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	farUVAcc := b.addFloat32([]float32{0, 1, 1, 1, 1, 0, 0, 0}, "VEC2")
	farIdxAcc := b.addUint16([]uint16{0, 1, 2, 0, 2, 3}, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "Root", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"name": "DepthOutlineTest",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": nearPosAcc, "NORMAL": nearNormAcc, "TEXCOORD_0": nearUVAcc},
						"indices":    nearIdxAcc,
						"material":   0,
					},
					{
						"attributes": map[string]int{"POSITION": farPosAcc, "NORMAL": farNormAcc, "TEXCOORD_0": farUVAcc},
						"indices":    farIdxAcc,
						"material":   1,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"name": "NearRedOutline",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1.0, 0.1, 0.1, 1.0},
				},
				"alphaMode": "OPAQUE",
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":              "1.0",
						"shadeColorFactor":         []float32{0.8, 0.05, 0.05},
						"shadingShiftFactor":       0.2,
						"shadingToonyFactor":       0.9,
						"outlineWidthMode":         "worldCoordinates",
						"outlineWidthFactor":       0.14,
						"outlineColorFactor":       []float32{0.02, 0.95, 0.05}, // vivid green outline for unambiguous pixel assertion
						"outlineLightingMixFactor": 0.0,
					},
				},
			},
			{
				"name": "FarBlue",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{0.1, 0.2, 1.0, 1.0},
				},
				"alphaMode": "OPAQUE",
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":        "1.0",
						"shadeColorFactor":   []float32{0.05, 0.1, 0.8},
						"shadingShiftFactor": 0.5,
						"shadingToonyFactor": 0.9,
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(depthOutline): %v", err)
	}
	return m
}
