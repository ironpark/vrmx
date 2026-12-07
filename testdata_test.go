package vrmx

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

type glbBuilder struct {
	bin         []byte
	bufferViews []map[string]any
	accessors   []map[string]any
	images      []map[string]any
	textures    []map[string]any
	samplers    []map[string]any
}

func (b *glbBuilder) pad4() {
	for len(b.bin)%4 != 0 {
		b.bin = append(b.bin, 0)
	}
}

func (b *glbBuilder) addBufferView(raw []byte) int {
	b.pad4()
	offset := len(b.bin)
	b.bin = append(b.bin, raw...)
	idx := len(b.bufferViews)
	b.bufferViews = append(b.bufferViews, map[string]any{
		"buffer":     0,
		"byteOffset": offset,
		"byteLength": len(raw),
	})
	return idx
}

func (b *glbBuilder) addFloat32Accessor(vals []float32, accType string) int {
	raw := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(v))
	}
	bv := b.addBufferView(raw)
	nComp, _ := accessorNumComponents(accType)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": gltfComponentFloat,
		"count":         len(vals) / nComp,
		"type":          accType,
	})
	return idx
}

func (b *glbBuilder) addUint16Accessor(vals []uint16, accType string, normalized bool) int {
	raw := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	bv := b.addBufferView(raw)
	nComp, _ := accessorNumComponents(accType)
	idx := len(b.accessors)
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": gltfComponentUnsignedShort,
		"count":         len(vals) / nComp,
		"type":          accType,
	}
	if normalized {
		acc["normalized"] = true
	}
	b.accessors = append(b.accessors, acc)
	return idx
}

func (b *glbBuilder) addUint8Accessor(vals []uint8, accType string, normalized bool) int {
	bv := b.addBufferView(vals)
	nComp, _ := accessorNumComponents(accType)
	idx := len(b.accessors)
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": gltfComponentUnsignedByte,
		"count":         len(vals) / nComp,
		"type":          accType,
	}
	if normalized {
		acc["normalized"] = true
	}
	b.accessors = append(b.accessors, acc)
	return idx
}

func (b *glbBuilder) addPNGTexture(t testing.TB, w, h int, col color.RGBA) (imgIdx, texIdx int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	bv := b.addBufferView(buf.Bytes())
	imgIdx = len(b.images)
	b.images = append(b.images, map[string]any{
		"bufferView": bv,
		"mimeType":   "image/png",
		"name":       "test_png",
	})
	if len(b.samplers) == 0 {
		b.samplers = append(b.samplers, map[string]any{
			"magFilter": FilterLinear,
			"minFilter": FilterLinear,
			"wrapS":     WrapRepeat,
			"wrapT":     WrapRepeat,
		})
	}
	texIdx = len(b.textures)
	b.textures = append(b.textures, map[string]any{
		"source":  imgIdx,
		"sampler": 0,
		"name":    "test_tex",
	})
	return imgIdx, texIdx
}

func (b *glbBuilder) build(t testing.TB, root map[string]any) []byte {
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
		jsonBytes = append(jsonBytes, 0x20) // GLB JSON padding uses space
	}

	totalLen := 12 + 8 + len(jsonBytes)
	if len(b.bin) > 0 {
		totalLen += 8 + len(b.bin)
	}

	out := make([]byte, 0, totalLen)
	out = binary.LittleEndian.AppendUint32(out, glbMagic)
	out = binary.LittleEndian.AppendUint32(out, glbVersion2)
	out = binary.LittleEndian.AppendUint32(out, uint32(totalLen))

	out = binary.LittleEndian.AppendUint32(out, uint32(len(jsonBytes)))
	out = binary.LittleEndian.AppendUint32(out, glbChunkJSON)
	out = append(out, jsonBytes...)

	if len(b.bin) > 0 {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(b.bin)))
		out = binary.LittleEndian.AppendUint32(out, glbChunkBIN)
		out = append(out, b.bin...)
	}

	return out
}

func buildTestVRM1GLB(t testing.TB) []byte {
	t.Helper()
	b := &glbBuilder{}
	imgIdx, texIdx := b.addPNGTexture(t, 4, 4, color.RGBA{R: 255, G: 128, B: 64, A: 255})

	// Skinned triangle mesh with morph targets (3 vertices bound to Head joint index 3 in skin)
	posAcc := b.addFloat32Accessor([]float32{
		-0.1, 1.65, 0.1,
		0.1, 1.65, 0.1,
		0.0, 1.85, 0.1,
	}, "VEC3")
	normAcc := b.addFloat32Accessor([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	uvAcc := b.addFloat32Accessor([]float32{
		0, 0,
		1, 0,
		0.5, 1,
	}, "VEC2")
	jointsAcc := b.addUint8Accessor([]uint8{
		3, 0, 0, 0,
		3, 0, 0, 0,
		3, 0, 0, 0,
	}, "VEC4", false)
	weightsAcc := b.addFloat32Accessor([]float32{
		1, 0, 0, 0,
		1, 0, 0, 0,
		1, 0, 0, 0,
	}, "VEC4")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	// Morph target 0 (happy): +0.1 in Y
	mtHappyPos := b.addFloat32Accessor([]float32{
		0, 0.1, 0,
		0, 0.1, 0,
		0, 0.1, 0,
	}, "VEC3")
	// Morph target 1 (blink): -0.05 in Y
	mtBlinkPos := b.addFloat32Accessor([]float32{
		0, -0.05, 0,
		0, -0.05, 0,
		0, -0.05, 0,
	}, "VEC3")
	// Morph target 2 (aa): +0.02 in Z
	mtAaPos := b.addFloat32Accessor([]float32{
		0, 0, 0.02,
		0, 0, 0.02,
		0, 0, 0.02,
	}, "VEC3")

	// Additional unskinned triangles for sorting test (MASK, BLEND near, BLEND far)
	maskPos := b.addFloat32Accessor([]float32{
		-0.1, 0.5, 0.0,
		0.1, 0.5, 0.0,
		0.0, 0.7, 0.0,
	}, "VEC3")
	blendNearPos := b.addFloat32Accessor([]float32{
		-0.1, 0.5, 1.0,
		0.1, 0.5, 1.0,
		0.0, 0.7, 1.0,
	}, "VEC3")
	blendFarPos := b.addFloat32Accessor([]float32{
		-0.1, 0.5, -2.0,
		0.1, 0.5, -2.0,
		0.0, 0.7, -2.0,
	}, "VEC3")

	// Inverse bind matrices for joints: [0:Hips(0,1,0), 1:Spine(0,1.2,0), 2:Chest(0,1.4,0), 3:Head(0,1.65,0)]
	ibm := func(tx, ty, tz float32) Mat4 {
		return Mat4{
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
			-tx, -ty, -tz, 1,
		}
	}
	ibms := make([]float32, 0, 4*16)
	for _, m := range []Mat4{ibm(0, 1.0, 0), ibm(0, 1.2, 0), ibm(0, 1.4, 0), ibm(0, 1.65, 0)} {
		ibms = append(ibms, m[:]...)
	}
	ibmAcc := b.addFloat32Accessor(ibms, "MAT4")

	nodes := []map[string]any{
		// 0: Hips
		{"name": "Hips", "translation": []float32{0, 1.0, 0}, "children": []int{1}},
		// 1: Spine
		{"name": "Spine", "translation": []float32{0, 0.2, 0}, "children": []int{2}},
		// 2: Chest
		{"name": "Chest", "translation": []float32{0, 0.2, 0}, "children": []int{3, 7, 10}},
		// 3: Head
		{"name": "Head", "translation": []float32{0, 0.25, 0}, "children": []int{4, 5, 6}},
		// 4: LeftEye
		{"name": "LeftEye", "translation": []float32{0.03, 0.05, 0.05}},
		// 5: RightEye
		{"name": "RightEye", "translation": []float32{-0.03, 0.05, 0.05}},
		// 6: HairRoot (spring root)
		{"name": "HairRoot", "translation": []float32{0, 0.05, -0.08}, "children": []int{11}},
		// 7: LeftUpperArm
		{"name": "LeftUpperArm", "translation": []float32{0.2, 0.1, 0}, "children": []int{8}},
		// 8: LeftLowerArm
		{"name": "LeftLowerArm", "translation": []float32{0.25, 0, 0}},
		// 9: SkinnedFaceMesh
		{"name": "FaceMesh", "mesh": 0, "skin": 0},
		// 10: ConstraintRotationDst (follows LeftUpperArm rotation with weight 0.5)
		{
			"name":        "ConstraintRot",
			"translation": []float32{0.1, 0.1, 0},
			"extensions": map[string]any{
				"VRMC_node_constraint": map[string]any{
					"specVersion": "1.0",
					"constraint": map[string]any{
						"rotation": map[string]any{"source": 7, "weight": 0.5},
					},
				},
			},
		},
		// 11: HairTip (spring tail)
		{"name": "HairTip", "translation": []float32{0, -0.2, -0.02}},
		// 12: ConstraintRollDst (roll around Z from LeftUpperArm)
		{
			"name":        "ConstraintRoll",
			"translation": []float32{0.1, 0.2, 0},
			"extensions": map[string]any{
				"VRMC_node_constraint": map[string]any{
					"specVersion": "1.0",
					"constraint": map[string]any{
						"roll": map[string]any{"source": 7, "rollAxis": "Z", "weight": 1.0},
					},
				},
			},
		},
		// 13: ConstraintAimDst (aim +Z toward Head)
		{
			"name":        "ConstraintAim",
			"translation": []float32{1.0, 1.65, 0.0},
			"extensions": map[string]any{
				"VRMC_node_constraint": map[string]any{
					"specVersion": "1.0",
					"constraint": map[string]any{
						"aim": map[string]any{"source": 3, "aimAxis": "PositiveZ", "weight": 1.0},
					},
				},
			},
		},
		// 14: Unskinned extra primitives mesh
		{"name": "PropsMesh", "mesh": 1},
	}

	materials := []map[string]any{
		// 0: OPAQUE with world outline
		{
			"name": "FaceMat",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor":  []float32{1, 0.9, 0.85, 1},
				"baseColorTexture": map[string]any{"index": texIdx},
			},
			"alphaMode":   "OPAQUE",
			"doubleSided": false,
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":                     "1.0",
					"shadeColorFactor":                []float32{0.8, 0.7, 0.7},
					"shadeMultiplyTexture":            map[string]any{"index": texIdx},
					"shadingShiftFactor":              -0.1,
					"shadingToonyFactor":              0.9,
					"matcapFactor":                    []float32{0.5, 0.5, 0.5},
					"matcapTexture":                   map[string]any{"index": texIdx},
					"parametricRimColorFactor":        []float32{0.2, 0.3, 0.4},
					"parametricRimFresnelPowerFactor": 4.0,
					"parametricRimLiftFactor":         0.1,
					"rimLightingMixFactor":            0.5,
					"outlineWidthMode":                "worldCoordinates",
					"outlineWidthFactor":              0.005,
					"outlineColorFactor":              []float32{0.1, 0.1, 0.1},
					"outlineLightingMixFactor":        0.8,
				},
			},
		},
		// 1: MASK
		{
			"name":        "MaskMat",
			"alphaMode":   "MASK",
			"alphaCutoff": 0.4,
			"doubleSided": true,
		},
		// 2: BLEND (near, renderQueueOffset 0)
		{
			"name":      "BlendNear",
			"alphaMode": "BLEND",
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":             "1.0",
					"renderQueueOffsetNumber": 0,
				},
			},
		},
		// 3: BLEND (far, renderQueueOffset 0)
		{
			"name":      "BlendFar",
			"alphaMode": "BLEND",
			"extensions": map[string]any{
				"VRMC_materials_mtoon": map[string]any{
					"specVersion":             "1.0",
					"renderQueueOffsetNumber": 0,
				},
			},
		},
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "vrmx-test"},
		"scene":  0,
		"scenes": []map[string]any{{"name": "VRM1Scene", "nodes": []int{0, 9, 12, 13, 14}}},
		"nodes":  nodes,
		"meshes": []map[string]any{
			{
				"name": "Face",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   posAcc,
							"NORMAL":     normAcc,
							"TEXCOORD_0": uvAcc,
							"JOINTS_0":   jointsAcc,
							"WEIGHTS_0":  weightsAcc,
						},
						"indices":  idxAcc,
						"material": 0,
						"targets": []map[string]int{
							{"POSITION": mtHappyPos},
							{"POSITION": mtBlinkPos},
							{"POSITION": mtAaPos},
						},
					},
				},
			},
			{
				"name": "Props",
				"primitives": []map[string]any{
					{"attributes": map[string]int{"POSITION": blendNearPos, "NORMAL": normAcc}, "indices": idxAcc, "material": 2},
					{"attributes": map[string]int{"POSITION": maskPos, "NORMAL": normAcc}, "indices": idxAcc, "material": 1},
					{"attributes": map[string]int{"POSITION": blendFarPos, "NORMAL": normAcc}, "indices": idxAcc, "material": 3},
				},
			},
		},
		"skins": []map[string]any{
			{
				"name":                "BodySkin",
				"joints":              []int{0, 1, 2, 3},
				"inverseBindMatrices": ibmAcc,
			},
		},
		"materials": materials,
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":           "TestAvatarVRM1",
					"version":        "1.2.3",
					"authors":        []string{"IronPark"},
					"licenseUrl":     "https://vrm.dev/licenses/1.0/",
					"thumbnailImage": imgIdx,
				},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":         map[string]int{"node": 0},
						"spine":        map[string]int{"node": 1},
						"chest":        map[string]int{"node": 2},
						"head":         map[string]int{"node": 3},
						"leftEye":      map[string]int{"node": 4},
						"rightEye":     map[string]int{"node": 5},
						"leftUpperArm": map[string]int{"node": 7},
						"leftLowerArm": map[string]int{"node": 8},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]any{
							"overrideBlink": "block",
							"morphTargetBinds": []map[string]any{
								{"node": 9, "index": 0, "weight": 1.0},
							},
						},
						"relaxed": map[string]any{
							"overrideMouth": "blend",
							"morphTargetBinds": []map[string]any{
								{"node": 9, "index": 0, "weight": 0.5},
							},
						},
						"blink": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 9, "index": 1, "weight": 1.0},
							},
						},
						"aa": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 9, "index": 2, "weight": 1.0},
							},
						},
						"lookUp":    map[string]any{},
						"lookDown":  map[string]any{},
						"lookLeft":  map[string]any{},
						"lookRight": map[string]any{},
					},
					"custom": map[string]any{
						"wink": map[string]any{
							"isBinary": true,
							"morphTargetBinds": []map[string]any{
								{"node": 9, "index": 1, "weight": 0.8},
							},
						},
					},
				},
				"lookAt": map[string]any{
					"offsetFromHeadBone":      []float32{0, 0.05, 0},
					"type":                    "bone",
					"rangeMapHorizontalInner": map[string]float32{"inputMaxValue": 90, "outputScale": 10},
					"rangeMapHorizontalOuter": map[string]float32{"inputMaxValue": 90, "outputScale": 12},
					"rangeMapVerticalDown":    map[string]float32{"inputMaxValue": 90, "outputScale": 8},
					"rangeMapVerticalUp":      map[string]float32{"inputMaxValue": 90, "outputScale": 10},
				},
			},
			"VRMC_springBone": map[string]any{
				"specVersion": "1.0",
				"colliders": []map[string]any{
					{
						"node": 3, // Head sphere collider
						"shape": map[string]any{
							"sphere": map[string]any{
								"offset": []float32{0, 0, 0},
								"radius": 0.12,
							},
						},
					},
					{
						"node": 2, // Chest capsule collider
						"shape": map[string]any{
							"capsule": map[string]any{
								"offset": []float32{0, -0.1, 0},
								"tail":   []float32{0, 0.1, 0},
								"radius": 0.1,
							},
						},
					},
				},
				"colliderGroups": []map[string]any{
					{"name": "HeadBody", "colliders": []int{0, 1}},
				},
				"springs": []map[string]any{
					{
						"name":           "BackHair",
						"colliderGroups": []int{0},
						"joints": []map[string]any{
							{
								"node":         6,
								"hitRadius":    0.02,
								"stiffness":    0.5,
								"gravityPower": 1.0,
								"gravityDir":   []float32{0, -1, 0},
								"dragForce":    0.4,
							},
							{
								"node": 11,
							},
						},
					},
				},
			},
		},
	}

	return b.build(t, root)
}

func buildTestVRM0GLB(t testing.TB) []byte {
	t.Helper()
	b := &glbBuilder{}
	_, texIdx := b.addPNGTexture(t, 2, 2, color.RGBA{R: 64, G: 200, B: 255, A: 255})

	// Vertex placed at Z = -0.5 in VRM 0.x (which faces -Z).
	// After Y-180 normalization, it must end up at Z = +0.5!
	posAcc := b.addFloat32Accessor([]float32{
		0.0, 1.5, -0.5,
		0.1, 1.5, -0.5,
		0.0, 1.6, -0.5,
	}, "VEC3")
	normAcc := b.addFloat32Accessor([]float32{
		0, 0, -1,
		0, 0, -1,
		0, 0, -1,
	}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)
	mtJoyPos := b.addFloat32Accessor([]float32{
		0, 0.2, 0,
		0, 0.2, 0,
		0, 0.2, 0,
	}, "VEC3")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 5}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 0.9, 0}, "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 0.6, 0}, "children": []int{2, 3, 4}},
			{"name": "Thumb0", "translation": []float32{-0.3, -0.2, 0}},
			{"name": "Thumb1", "translation": []float32{-0.35, -0.2, 0}},
			{"name": "Hair0", "translation": []float32{0, 0.0, 0.1}, "children": []int{6}},
			{"name": "Mesh0", "mesh": 0},
			{"name": "Hair1", "translation": []float32{0, -0.15, 0.02}},
		},
		"meshes": []map[string]any{
			{
				"name": "Body",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc},
						"indices":    idxAcc,
						"material":   0,
						"targets":    []map[string]int{{"POSITION": mtJoyPos}},
					},
				},
			},
		},
		"materials": []map[string]any{
			{"name": "MToon0"},
		},
		"extensions": map[string]any{
			"VRM": map[string]any{
				"specVersion": "0.0",
				"meta": map[string]any{
					"title":       "TestAvatarVRM0",
					"version":     "0.9",
					"author":      "LegacyAuthor",
					"licenseName": "CC0",
					"texture":     texIdx,
				},
				"humanoid": map[string]any{
					"humanBones": []map[string]any{
						{"bone": "hips", "node": 0},
						{"bone": "head", "node": 1},
						{"bone": "leftThumbProximal", "node": 2},
						{"bone": "leftThumbIntermediate", "node": 3},
					},
				},
				"blendShapeMaster": map[string]any{
					"blendShapeGroups": []map[string]any{
						{
							"name":       "Joy",
							"presetName": "joy",
							"binds": []map[string]any{
								{"mesh": 0, "index": 0, "weight": 100},
							},
						},
						{"name": "LookLeft", "presetName": "lookleft"},
						{"name": "LookRight", "presetName": "lookright"},
						{"name": "LookUp", "presetName": "lookup"},
						{"name": "LookDown", "presetName": "lookdown"},
					},
				},
				"firstPerson": map[string]any{
					"firstPersonBone":       1,
					"firstPersonBoneOffset": map[string]float32{"x": 0, "y": 0.05, "z": -0.02},
					"lookAtTypeName":        "BlendShape",
					"lookAtHorizontalOuter": map[string]float32{"xRange": 45, "yRange": 1},
					"lookAtVerticalUp":      map[string]float32{"xRange": 45, "yRange": 1},
					"lookAtVerticalDown":    map[string]float32{"xRange": 45, "yRange": 1},
				},
				"secondaryAnimation": map[string]any{
					"colliderGroups": []map[string]any{
						{
							"node": 1,
							"colliders": []map[string]any{
								{"offset": map[string]float32{"x": 0, "y": 0, "z": 0}, "radius": 0.1},
							},
						},
					},
					"boneGroups": []map[string]any{
						{
							"stiffiness":     0.8,
							"gravityPower":   1.0,
							"gravityDir":     map[string]float32{"x": 0, "y": -1, "z": 0},
							"dragForce":      0.4,
							"center":         -1,
							"hitRadius":      0.02,
							"bones":          []int{4},
							"colliderGroups": []int{0},
						},
					},
				},
				"materialProperties": []map[string]any{
					{
						"name":        "MToon0",
						"shader":      "VRM/MToon",
						"renderQueue": 2005,
						"floatProperties": map[string]float32{
							"_ShadeShift":       0.0,
							"_ShadeToony":       0.9,
							"_BlendMode":        0,
							"_CullMode":         0,
							"_OutlineWidthMode": 1,
							"_OutlineWidth":     0.5, // 0.5 cm -> 0.005 m
						},
						"vectorProperties": map[string][]float32{
							"_Color":        {1, 0.8, 0.6, 1},
							"_ShadeColor":   {0.5, 0.4, 0.3, 1},
							"_MainTex":      {0.1, 0.2, 2.0, 2.0},
							"_OutlineColor": {0.1, 0.2, 0.3, 1},
						},
						"textureProperties": map[string]int{
							"_MainTex": texIdx,
						},
					},
				},
			},
		},
	}

	return b.build(t, root)
}

func buildTestPlainGLB(t testing.TB) []byte {
	t.Helper()
	b := &glbBuilder{}

	// 4 vertices in a TRIANGLE_STRIP without NORMAL attribute (tests strip triangulation + normal generation + COLOR_0 normalized uint8)
	posAcc := b.addFloat32Accessor([]float32{
		0, 0, 0,
		1, 0, 0,
		0, 1, 0,
		1, 1, 0,
	}, "VEC3")
	colAcc := b.addUint8Accessor([]uint8{
		255, 0, 0, 255,
		0, 255, 0, 255,
		0, 0, 255, 255,
		255, 255, 255, 255,
	}, "VEC4", true)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"name": "PlainBox", "nodes": []int{0}}},
		"nodes": []map[string]any{
			{"name": "BoxNode", "mesh": 0, "translation": []float32{1, 2, 3}},
		},
		"meshes": []map[string]any{
			{
				"name": "Quad",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{"POSITION": posAcc, "COLOR_0": colAcc},
						"mode":       gltfModeTriangleStrip,
						"material":   0,
					},
				},
			},
		},
		"materials": []map[string]any{
			{
				"name": "PBRMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{0.2, 0.4, 0.6, 1.0},
				},
				"doubleSided": true,
			},
		},
	}

	return b.build(t, root)
}

func buildTestVRMAGLB(t testing.TB, headRot Quat, hipsDelta Vec3, happyVal float32, interp string) []byte {
	t.Helper()
	b := &glbBuilder{}

	timesAcc := b.addFloat32Accessor([]float32{0.0, 1.0}, "SCALAR")

	var rotVals []float32
	var hipsVals []float32
	var exprVals []float32

	restHips := Vec3{0, 2.0, 0} // 2x taller rig to verify hips height retargeting!
	endHips := restHips.Add(hipsDelta)

	if interp == "CUBICSPLINE" {
		// [inTangent, value, outTangent] per keyframe
		rotVals = []float32{
			0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0,
			0, 0, 0, 0, headRot.X, headRot.Y, headRot.Z, headRot.W, 0, 0, 0, 0,
		}
		hipsVals = []float32{
			0, 0, 0, restHips.X, restHips.Y, restHips.Z, 0, 0, 0,
			0, 0, 0, endHips.X, endHips.Y, endHips.Z, 0, 0, 0,
		}
		exprVals = []float32{
			0, 0, 0, 0, 0, 0, 0, 0, 0,
			0, 0, 0, happyVal, 0, 0, 0, 0, 0,
		}
	} else {
		rotVals = []float32{
			0, 0, 0, 1,
			headRot.X, headRot.Y, headRot.Z, headRot.W,
		}
		hipsVals = []float32{
			restHips.X, restHips.Y, restHips.Z,
			endHips.X, endHips.Y, endHips.Z,
		}
		exprVals = []float32{
			0, 0, 0,
			happyVal, 0, 0,
		}
	}

	rotAcc := b.addFloat32Accessor(rotVals, "VEC4")
	hipsAcc := b.addFloat32Accessor(hipsVals, "VEC3")
	exprAcc := b.addFloat32Accessor(exprVals, "VEC3")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 2}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{restHips.X, restHips.Y, restHips.Z}, "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 0.8, 0}},
			{"name": "ExprHappy"},
		},
		"animations": []map[string]any{
			{
				"name": "TestVRMA",
				"samplers": []map[string]any{
					{"input": timesAcc, "interpolation": interp, "output": rotAcc},
					{"input": timesAcc, "interpolation": interp, "output": hipsAcc},
					{"input": timesAcc, "interpolation": interp, "output": exprAcc},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 1, "path": "rotation"}},
					{"sampler": 1, "target": map[string]any{"node": 0, "path": "translation"}},
					{"sampler": 2, "target": map[string]any{"node": 2, "path": "translation"}},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm_animation": map[string]any{
				"specVersion": "1.0",
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips": map[string]int{"node": 0},
						"head": map[string]int{"node": 1},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]int{"node": 2},
					},
				},
			},
		},
	}

	return b.build(t, root)
}

func buildTestPlainAnimGLB(t testing.TB) []byte {
	t.Helper()
	b := &glbBuilder{}
	timesAcc := b.addFloat32Accessor([]float32{0.0, 1.0}, "SCALAR")
	posAcc := b.addFloat32Accessor([]float32{
		1, 2, 3,
		5, 2, 3,
	}, "VEC3")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes": []map[string]any{
			{"name": "BoxNode", "translation": []float32{1, 2, 3}},
		},
		"animations": []map[string]any{
			{
				"name": "SlideBox",
				"samplers": []map[string]any{
					{"input": timesAcc, "interpolation": "LINEAR", "output": posAcc},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
				},
			},
		},
	}
	return b.build(t, root)
}
