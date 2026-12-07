package vrmx

import (
	"image/color"
	"math"
	"testing"
)

func TestMToonExtendedParsingVRM1AndGLTF(t *testing.T) {
	b := &glbBuilder{}
	_, tex0 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	_, tex1 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	_, tex2 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	_, tex3 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 255, G: 255, B: 0, A: 255})
	_, tex4 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 0, G: 255, B: 255, A: 255})

	posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "MeshNode", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"name": "M",
				"primitives": []map[string]any{
					{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc, "material": 0},
				},
			},
		},
		"materials": []map[string]any{
			// 0: Full VRM 1.0 MToon with all auxiliary textures, UV anim, GI equalization
			{
				"name": "MToonFull",
				"pbrMetallicRoughness": map[string]any{
					"baseColorTexture": map[string]any{"index": tex0},
				},
				"normalTexture": map[string]any{"index": tex1, "scale": 0.75},
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":                    "1.0",
						"shadingShiftTexture":            map[string]any{"index": tex2, "scale": 0.6},
						"rimMultiplyTexture":             map[string]any{"index": tex3},
						"outlineWidthMultiplyTexture":    map[string]any{"index": tex4},
						"uvAnimationMaskTexture":         map[string]any{"index": tex1},
						"uvAnimationScrollXSpeedFactor":  0.25,
						"uvAnimationScrollYSpeedFactor":  -0.5,
						"uvAnimationRotationSpeedFactor": 1.5,
						"giEqualizationFactor":           0.35,
					},
				},
			},
			// 1: Minimal VRM 1.0 MToon with KHR_materials_unlit fallback (VRMC_materials_mtoon must win -> Unlit=false)
			{
				"name": "MToonDefaults",
				"extensions": map[string]any{
					"KHR_materials_unlit": map[string]any{},
					"VRMC_materials_mtoon": map[string]any{
						"specVersion": "1.0",
					},
				},
			},
			// 2: Plain glTF PBR fallback with normalTexture and KHR_materials_unlit
			{
				"name":          "PlainUnlit",
				"normalTexture": map[string]any{"index": tex2},
				"extensions": map[string]any{
					"KHR_materials_unlit": map[string]any{},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta":        map[string]any{"name": "MToonExtTest"},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	mats := model.Materials()
	if len(mats) != 3 {
		t.Fatalf("expected 3 materials, got %d", len(mats))
	}

	// Material 0: full VRM 1.0 MToon
	m0 := mats[0]
	if m0.NormalTexture != tex1 {
		t.Fatalf("m0.NormalTexture = %d, want %d", m0.NormalTexture, tex1)
	}
	if m0.ShadingShiftTexture != tex2 || !approxEq(m0.ShadingShiftTextureScale, 0.6, 1e-6) {
		t.Fatalf("m0.ShadingShiftTexture = (%d, %v), want (%d, 0.6)", m0.ShadingShiftTexture, m0.ShadingShiftTextureScale, tex2)
	}
	if m0.RimMultiplyTexture != tex3 {
		t.Fatalf("m0.RimMultiplyTexture = %d, want %d", m0.RimMultiplyTexture, tex3)
	}
	if m0.OutlineWidthMultiplyTexture != tex4 {
		t.Fatalf("m0.OutlineWidthMultiplyTexture = %d, want %d", m0.OutlineWidthMultiplyTexture, tex4)
	}
	if m0.UVAnimationMaskTexture != tex1 {
		t.Fatalf("m0.UVAnimationMaskTexture = %d, want %d", m0.UVAnimationMaskTexture, tex1)
	}
	if !approxEq(m0.UVAnimationScrollXSpeed, 0.25, 1e-6) ||
		!approxEq(m0.UVAnimationScrollYSpeed, -0.5, 1e-6) ||
		!approxEq(m0.UVAnimationRotationSpeed, 1.5, 1e-6) {
		t.Fatalf("m0 UV anim speeds = (%v, %v, %v), want (0.25, -0.5, 1.5)",
			m0.UVAnimationScrollXSpeed, m0.UVAnimationScrollYSpeed, m0.UVAnimationRotationSpeed)
	}
	if !approxEq(m0.GIEqualizationFactor, 0.35, 1e-6) {
		t.Fatalf("m0.GIEqualizationFactor = %v, want 0.35", m0.GIEqualizationFactor)
	}
	if m0.Unlit {
		t.Fatal("m0.Unlit should be false")
	}

	// Material 1: defaults
	m1 := mats[1]
	if m1.NormalTexture != -1 || !approxEq(m1.NormalScale, 1.0, 1e-6) {
		t.Fatalf("m1 default normal = (%d, %v), want (-1, 1.0)", m1.NormalTexture, m1.NormalScale)
	}
	if m1.ShadingShiftTexture != -1 || !approxEq(m1.ShadingShiftTextureScale, 1.0, 1e-6) {
		t.Fatalf("m1 default shadingShift = (%d, %v), want (-1, 1.0)", m1.ShadingShiftTexture, m1.ShadingShiftTextureScale)
	}
	if m1.RimMultiplyTexture != -1 || m1.OutlineWidthMultiplyTexture != -1 || m1.UVAnimationMaskTexture != -1 {
		t.Fatalf("m1 default aux textures should be -1, got rim=%d outline=%d uvMask=%d",
			m1.RimMultiplyTexture, m1.OutlineWidthMultiplyTexture, m1.UVAnimationMaskTexture)
	}
	if !approxEq(m1.GIEqualizationFactor, 0.9, 1e-6) {
		t.Fatalf("m1 default GIEqualizationFactor = %v, want 0.9", m1.GIEqualizationFactor)
	}
	if m1.Unlit {
		t.Fatal("m1 VRMC_materials_mtoon must take precedence over KHR_materials_unlit (Unlit=false)")
	}

	// Material 2: plain glTF fallback with KHR_materials_unlit + normalTexture
	m2 := mats[2]
	if m2.NormalTexture != tex2 || !m2.Unlit {
		t.Fatalf("m2 plain unlit = (normal=%d, unlit=%v), want (%d, true)", m2.NormalTexture, m2.Unlit, tex2)
	}

	// Verify MToonMaterial is copyable by value cleanly
	copied := *m0
	if copied != *m0 {
		t.Fatal("MToonMaterial value copy mismatch")
	}
}

func TestMToonExtendedParsingVRM0(t *testing.T) {
	b := &glbBuilder{}
	_, tex0 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	_, tex1 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 128, G: 128, B: 255, A: 255})
	_, tex2 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 100, G: 200, B: 50, A: 255})
	_, tex3 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	_, tex4 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 50, G: 50, B: 255, A: 255})

	posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "MeshNode", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"name": "M",
				"primitives": []map[string]any{
					{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc, "material": 0},
				},
			},
		},
		"materials": []map[string]any{
			{
				"name": "VRM0MToon",
				// VRM 0.x exporters attach KHR_materials_unlit to glTF materials as a fallback.
				"extensions": map[string]any{"KHR_materials_unlit": map[string]any{}},
			},
			{
				"name": "VRM0Unlit",
			},
		},
		"extensions": map[string]any{
			"VRM": map[string]any{
				"specVersion": "0.0",
				"meta":        map[string]any{"title": "VRM0MatExt"},
				"materialProperties": []map[string]any{
					{
						"name":   "VRM0MToon",
						"shader": "VRM/MToon",
						"floatProperties": map[string]float32{
							"_BumpScale":              0.8,
							"_UvAnimScrollX":          0.4,
							"_UvAnimScrollY":          -0.2,
							"_UvAnimRotation":         0.5,  // 0.5 cycles/sec -> pi rad/sec
							"_IndirectLightIntensity": 0.25, // -> GIEqualizationFactor = 0.75
						},
						"textureProperties": map[string]int{
							"_MainTex":             tex0,
							"_BumpMap":             tex1,
							"_RimTexture":          tex2,
							"_OutlineWidthTexture": tex3,
							"_UvAnimMaskTexture":   tex4,
						},
					},
					{
						"name":   "VRM0Unlit",
						"shader": "VRM/UnlitTransparentZWrite",
						"textureProperties": map[string]int{
							"_MainTex": tex0,
						},
					},
				},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes VRM0 failed: %v", err)
	}

	mats := model.Materials()
	if len(mats) != 2 {
		t.Fatalf("expected 2 materials, got %d", len(mats))
	}

	m0 := mats[0]
	if m0.Unlit {
		t.Fatal("VRM/MToon should have Unlit=false even with glTF fallback KHR_materials_unlit")
	}
	if m0.NormalTexture != tex1 || !approxEq(m0.NormalScale, 0.8, 1e-6) {
		t.Fatalf("VRM0 normal = (%d, %v), want (%d, 0.8)", m0.NormalTexture, m0.NormalScale, tex1)
	}
	if m0.RimMultiplyTexture != tex2 {
		t.Fatalf("VRM0 RimMultiplyTexture = %d, want %d", m0.RimMultiplyTexture, tex2)
	}
	if m0.OutlineWidthMultiplyTexture != tex3 {
		t.Fatalf("VRM0 OutlineWidthMultiplyTexture = %d, want %d", m0.OutlineWidthMultiplyTexture, tex3)
	}
	if m0.UVAnimationMaskTexture != tex4 {
		t.Fatalf("VRM0 UVAnimationMaskTexture = %d, want %d", m0.UVAnimationMaskTexture, tex4)
	}
	if !approxEq(m0.UVAnimationScrollXSpeed, 0.4, 1e-6) ||
		!approxEq(m0.UVAnimationScrollYSpeed, 0.2, 1e-6) ||
		!approxEq(m0.UVAnimationRotationSpeed, math.Pi, 1e-5) {
		t.Fatalf("VRM0 UV anim speeds = (%v, %v, %v), want (0.4, 0.2, pi)",
			m0.UVAnimationScrollXSpeed, m0.UVAnimationScrollYSpeed, m0.UVAnimationRotationSpeed)
	}
	if m0.ShadeMultiplyTexture != -1 {
		t.Fatalf("VRM0 missing _ShadeTexture should leave ShadeMultiplyTexture = -1, got %d", m0.ShadeMultiplyTexture)
	}
	if m0.OutlineLightingMix != 0 {
		t.Fatalf("VRM0 missing _OutlineColorMode should default to Fixed (OutlineLightingMix=0), got %v", m0.OutlineLightingMix)
	}
	if !approxEq(m0.GIEqualizationFactor, 0.75, 1e-6) {
		t.Fatalf("VRM0 GIEqualizationFactor = %v, want 0.75", m0.GIEqualizationFactor)
	}

	m1 := mats[1]
	if !m1.Unlit || m1.AlphaMode != AlphaBlend || !m1.TransparentWithZWrite {
		t.Fatalf("VRM/UnlitTransparentZWrite mismatch: unlit=%v alpha=%v zwrite=%v",
			m1.Unlit, m1.AlphaMode, m1.TransparentWithZWrite)
	}
}

func TestSpringBoneExtendedCollidersMath(t *testing.T) {
	// 1. ColliderPlane: horizontal plane y=0, normal=(0,1,0), hitRadius=0.05
	plane := SpringCollider{
		Shape:       ColliderPlane,
		worldHead:   Vec3{0, 0, 0},
		worldNormal: Vec3{0, 1, 0},
	}
	// Joint below plane at y=-0.2 -> pushed to y=+0.05
	pos, hit := resolveCollider(&plane, Vec3{0.3, -0.2, 0.4}, 0.05, Vec3{0, 1, 0})
	if !hit || !vec3ApproxEq(pos, Vec3{0.3, 0.05, 0.4}, 1e-5) {
		t.Fatalf("ColliderPlane below: got (%v, %v), want ((0.3, 0.05, 0.4), true)", pos, hit)
	}
	// Joint already above plane at y=0.2 -> no hit
	pos, hit = resolveCollider(&plane, Vec3{0.3, 0.2, 0.4}, 0.05, Vec3{0, 1, 0})
	if hit || !vec3ApproxEq(pos, Vec3{0.3, 0.2, 0.4}, 1e-5) {
		t.Fatalf("ColliderPlane above: got (%v, %v), want unchanged false", pos, hit)
	}

	// 2. ColliderSphereInside: center=(0,1,0), radius=0.5, hitRadius=0.05 -> maxDist=0.45
	sphereIn := SpringCollider{
		Shape:       ColliderSphereInside,
		worldHead:   Vec3{0, 1, 0},
		worldRadius: 0.5,
	}
	// Joint outside at (1, 1, 0) -> pulled back to (0.45, 1, 0)
	pos, hit = resolveCollider(&sphereIn, Vec3{1, 1, 0}, 0.05, Vec3{0, -1, 0})
	if !hit || !vec3ApproxEq(pos, Vec3{0.45, 1, 0}, 1e-5) {
		t.Fatalf("ColliderSphereInside outside: got (%v, %v), want ((0.45, 1, 0), true)", pos, hit)
	}
	// Joint inside at (0.2, 1, 0) -> no hit
	pos, hit = resolveCollider(&sphereIn, Vec3{0.2, 1, 0}, 0.05, Vec3{0, -1, 0})
	if hit || !vec3ApproxEq(pos, Vec3{0.2, 1, 0}, 1e-5) {
		t.Fatalf("ColliderSphereInside inside: got (%v, %v), want unchanged false", pos, hit)
	}
	// Edge case: hitRadius > radius -> clamps to center
	pos, hit = resolveCollider(&sphereIn, Vec3{0.3, 1, 0}, 0.8, Vec3{0, -1, 0})
	if !hit || !vec3ApproxEq(pos, Vec3{0, 1, 0}, 1e-5) {
		t.Fatalf("ColliderSphereInside hitRadius>radius: got (%v, %v), want ((0, 1, 0), true)", pos, hit)
	}

	// 3. ColliderCapsuleInside: segment (0,0,0)->(0,1,0), radius=0.4, hitRadius=0.05 -> maxDist=0.35
	capsuleIn := SpringCollider{
		Shape:       ColliderCapsuleInside,
		worldHead:   Vec3{0, 0, 0},
		worldTail:   Vec3{0, 1, 0},
		worldRadius: 0.4,
	}
	// Joint outside radially at (1, 0.5, 0) -> pulled to (0.35, 0.5, 0)
	pos, hit = resolveCollider(&capsuleIn, Vec3{1, 0.5, 0}, 0.05, Vec3{0, -1, 0})
	if !hit || !vec3ApproxEq(pos, Vec3{0.35, 0.5, 0}, 1e-5) {
		t.Fatalf("ColliderCapsuleInside radial: got (%v, %v), want ((0.35, 0.5, 0), true)", pos, hit)
	}
	// Joint outside top cap at (0, 2, 0) -> pulled to (0, 1.35, 0)
	pos, hit = resolveCollider(&capsuleIn, Vec3{0, 2, 0}, 0.05, Vec3{0, -1, 0})
	if !hit || !vec3ApproxEq(pos, Vec3{0, 1.35, 0}, 1e-5) {
		t.Fatalf("ColliderCapsuleInside cap: got (%v, %v), want ((0, 1.35, 0), true)", pos, hit)
	}
	// Joint inside at (0.1, 0.5, 0) -> no hit
	pos, hit = resolveCollider(&capsuleIn, Vec3{0.1, 0.5, 0}, 0.05, Vec3{0, -1, 0})
	if hit || !vec3ApproxEq(pos, Vec3{0.1, 0.5, 0}, 1e-5) {
		t.Fatalf("ColliderCapsuleInside inside: got (%v, %v), want unchanged false", pos, hit)
	}
}

func TestSpringBoneExtendedCollidersSimulation(t *testing.T) {
	// Build a VRM 1.0 model with 3 separate spring joints, each constrained by one extended collider:
	// - Spring 0: Plane at y=0.9 (normal +Y); joint root at (0, 1.0, 0), tail at (0, 0.8, 0) with downward gravity -> stays above plane!
	// - Spring 1: SphereInside at (2, 1.0, 0) radius=0.3; joint root at (2, 1.0, 0), tail length=0.25 with strong +X gravity -> stays inside sphere!
	// - Spring 2: CapsuleInside from (4, 0.9, 0) to (4, 1.1, 0) radius=0.2; joint root at (4, 1.0, 0), tail length=0.25 with strong +X gravity -> stays inside capsule!
	b := &glbBuilder{}
	posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 0.1, 0, 0, 0, 0.1, 0}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	// Node layout:
	// 0: Root (0,0,0)
	// 1: PlaneColNode (0, 0.9, 0)
	// 2: PlaneJointHead (0, 1.0, 0) -> child 3
	// 3: PlaneJointTail (0, 0.0, 0.25) -> starts horizontal at y=1.0, z=0.25; gravity pulls it down toward plane y=0.9
	// 4: SphereInColNode (2, 1.0, 0)
	// 5: SphereInHead (2, 1.0, 0) -> child 6
	// 6: SphereInTail (0, -0.25, 0) -> length 0.25 inside radius 0.30 sphere (hitRadius=0.02, maxDist=0.28)
	// 7: CapsuleInColNode (4, 1.0, 0)
	// 8: CapsuleInHead (4, 1.0, 0) -> child 9
	// 9: CapsuleInTail (0, -0.22, 0) -> length 0.22; capsule segment y=[0.8, 1.2], radius=0.20 (hitRadius=0.02, maxDist=0.18)
	// 10: MeshNode
	nodes := []map[string]any{
		{"name": "Root", "children": []int{1, 2, 4, 5, 7, 8}},
		{"name": "PlaneCol", "translation": []float32{0, 0.9, 0}},
		{"name": "PlaneHead", "translation": []float32{0, 1.0, 0}, "children": []int{3}},
		{"name": "PlaneTail", "translation": []float32{0, 0.0, 0.25}},
		{"name": "SphereInCol", "translation": []float32{2, 1.0, 0}},
		{"name": "SphereInHead", "translation": []float32{2, 1.0, 0}, "children": []int{6}},
		{"name": "SphereInTail", "translation": []float32{0, -0.25, 0}},
		{"name": "CapsuleInCol", "translation": []float32{4, 1.0, 0}},
		{"name": "CapsuleInHead", "translation": []float32{4, 1.0, 0}, "children": []int{9}},
		{"name": "CapsuleInTail", "translation": []float32{0, -0.22, 0}},
		{"name": "Mesh", "mesh": 0},
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 10}}},
		"nodes":  nodes,
		"meshes": []map[string]any{
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc}}},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta":        map[string]any{"name": "ExtColTest"},
			},
			"VRMC_springBone": map[string]any{
				"specVersion": "1.0",
				"colliders": []map[string]any{
					// 0: Plane at y=0.9, normal=(0,1,0)
					{
						"node": 1,
						"shape": map[string]any{
							"sphere": map[string]any{"offset": []float32{0, 0, 0}, "radius": 0.0},
						},
						"extensions": map[string]any{
							"VRMC_springBone_extended_collider": map[string]any{
								"specVersion": "1.0",
								"shape": map[string]any{
									"plane": map[string]any{
										"offset": []float32{0, 0, 0},
										"normal": []float32{0, 1, 0},
									},
								},
							},
						},
					},
					// 1: SphereInside centered at (2, 1.0, 0) + offset (0, -0.1, 0) = (2, 0.9, 0), radius 0.25
					{
						"node": 4,
						"shape": map[string]any{
							"sphere": map[string]any{"offset": []float32{0, -0.1, 0}, "radius": 0.25},
						},
						"extensions": map[string]any{
							"VRMC_springBone_extended_collider": map[string]any{
								"specVersion": "1.0",
								"shape": map[string]any{
									"sphere": map[string]any{
										"offset": []float32{0, -0.1, 0},
										"radius": 0.25,
										"inside": true,
									},
								},
							},
						},
					},
					// 2: CapsuleInside from (4, 0.8, 0) to (4, 1.2, 0), radius 0.16
					{
						"node": 7,
						"shape": map[string]any{
							"capsule": map[string]any{
								"offset": []float32{0, -0.2, 0},
								"tail":   []float32{0, 0.2, 0},
								"radius": 0.16,
							},
						},
						"extensions": map[string]any{
							"VRMC_springBone_extended_collider": map[string]any{
								"specVersion": "1.0",
								"shape": map[string]any{
									"capsule": map[string]any{
										"offset": []float32{0, -0.2, 0},
										"tail":   []float32{0, 0.2, 0},
										"radius": 0.16,
										"inside": true,
									},
								},
							},
						},
					},
				},
				"colliderGroups": []map[string]any{
					{"name": "PlaneGroup", "colliders": []int{0}},
					{"name": "SphereInGroup", "colliders": []int{1}},
					{"name": "CapsuleInGroup", "colliders": []int{2}},
				},
				"springs": []map[string]any{
					{
						"name":           "PlaneSpring",
						"colliderGroups": []int{0},
						"joints": []map[string]any{
							{
								"node":         2,
								"hitRadius":    0.02,
								"stiffness":    0.0,
								"gravityPower": 1.0,
								"gravityDir":   []float32{0, -1, 0},
								"dragForce":    0.5,
							},
							{"node": 3},
						},
					},
					{
						"name":           "SphereInSpring",
						"colliderGroups": []int{1},
						"joints": []map[string]any{
							{
								"node":         5,
								"hitRadius":    0.02,
								"stiffness":    0.0,
								"gravityPower": 1.0,
								"gravityDir":   []float32{1, 0, 0},
								"dragForce":    0.5,
							},
							{"node": 6},
						},
					},
					{
						"name":           "CapsuleInSpring",
						"colliderGroups": []int{2},
						"joints": []map[string]any{
							{
								"node":         8,
								"hitRadius":    0.02,
								"stiffness":    0.0,
								"gravityPower": 1.0,
								"gravityDir":   []float32{1, 0, 0},
								"dragForce":    0.5,
							},
							{"node": 9},
						},
					},
				},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	// Verify parsed shapes
	if model.SpringBone.ColliderCount() != 3 {
		t.Fatalf("ColliderCount = %d, want 3", model.SpringBone.ColliderCount())
	}
	if model.SpringBone.colliders[0].Shape != ColliderPlane {
		t.Fatalf("collider 0 shape = %v, want ColliderPlane", model.SpringBone.colliders[0].Shape)
	}
	if model.SpringBone.colliders[1].Shape != ColliderSphereInside {
		t.Fatalf("collider 1 shape = %v, want ColliderSphereInside", model.SpringBone.colliders[1].Shape)
	}
	if model.SpringBone.colliders[2].Shape != ColliderCapsuleInside {
		t.Fatalf("collider 2 shape = %v, want ColliderCapsuleInside", model.SpringBone.colliders[2].Shape)
	}

	// Step simulation 60 frames so gravity drives every joint hard into its collider constraint
	for i := 0; i < 60; i++ {
		model.Update(1.0 / 60.0)
	}

	// 1. Plane check: tail (node 3) must stay above plane y = 0.90 (without plane, gravity pulls it to y = 0.75)
	planeTail := Mat4Translation(model.NodeWorldMatrix(3))
	if planeTail.Y < 0.91 {
		t.Fatalf("PlaneSpring tail penetrated plane: y=%v (pos=%v), want >= 0.91", planeTail.Y, planeTail)
	}

	// Verify rotated plane collider transforms its local normal into world space
	rotQ := QuatFromAxisAngle(Vec3{0, 0, 1}, math.Pi/2) // rotates local +Y to world -X
	model.nodes[1].restRot = rotQ
	model.nodes[1].localRot = rotQ
	model.updateWorldMatrices()
	model.SpringBone.updateColliders()
	if got := model.SpringBone.colliders[0].worldNormal; !vec3ApproxEq(got, Vec3{-1, 0, 0}, 1e-5) {
		t.Fatalf("rotated plane worldNormal = %v, want (-1, 0, 0)", got)
	}

	// 2. SphereInside check: tail (node 6) must stay strictly inside sphere centered at (2, 0.9, 0) with radius 0.25.
	// Without the collider, +X gravity swings the tail to (2.25, 1.0, 0), distance ~0.2693 from (2, 0.9, 0).
	sphereTail := Mat4Translation(model.NodeWorldMatrix(6))
	sphereDist := sphereTail.Dist(Vec3{2, 0.9, 0})
	if sphereDist >= 0.25 {
		t.Fatalf("SphereInSpring tail escaped inside sphere: dist=%v (pos=%v), want < 0.25", sphereDist, sphereTail)
	}

	// 3. CapsuleInside check: tail (node 9) must stay strictly inside capsule of radius 0.16 around segment (4, 0.8, 0)-(4, 1.2, 0).
	// Without the collider, +X gravity swings the tail to x = 4.22 (distance 0.22 from segment).
	capsuleTail := Mat4Translation(model.NodeWorldMatrix(9))
	closest := closestPointOnSegment(Vec3{4, 0.8, 0}, Vec3{4, 1.2, 0}, capsuleTail)
	capsuleDist := capsuleTail.Dist(closest)
	if capsuleDist >= 0.16 {
		t.Fatalf("CapsuleInSpring tail escaped inside capsule: dist=%v (pos=%v), want < 0.16", capsuleDist, capsuleTail)
	}
}

func buildLookAtVRMAGLB(t testing.TB, startTarget, endTarget Vec3, interp string, parentOffset Vec3) []byte {
	t.Helper()
	b := &glbBuilder{}
	timesAcc := b.addFloat32Accessor([]float32{0.0, 1.0}, "SCALAR")

	localStart := startTarget.Sub(parentOffset)
	localEnd := endTarget.Sub(parentOffset)

	var vals []float32
	if interp == "CUBICSPLINE" {
		vals = []float32{
			0, 0, 0, localStart.X, localStart.Y, localStart.Z, 0, 0, 0,
			0, 0, 0, localEnd.X, localEnd.Y, localEnd.Z, 0, 0, 0,
		}
	} else {
		vals = []float32{
			localStart.X, localStart.Y, localStart.Z,
			localEnd.X, localEnd.Y, localEnd.Z,
		}
	}
	outAcc := b.addFloat32Accessor(vals, "VEC3")

	nodes := []map[string]any{
		{"name": "Parent", "translation": []float32{parentOffset.X, parentOffset.Y, parentOffset.Z}, "children": []int{1}},
		{"name": "LookAtTarget", "translation": []float32{localStart.X, localStart.Y, localStart.Z}},
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  nodes,
		"animations": []map[string]any{
			{
				"name": "LookAtAnim",
				"samplers": []map[string]any{
					{"input": timesAcc, "output": outAcc, "interpolation": interp},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm_animation": map[string]any{
				"specVersion": "1.0",
				"lookAt":      map[string]int{"node": 1},
			},
		},
	}
	return b.build(t, root)
}

func TestVRMALookAtTrackAndCrossFade(t *testing.T) {
	model, err := LoadBytes(buildTestVRM1GLB(t))
	if err != nil {
		t.Fatalf("Load VRM1: %v", err)
	}

	// Head is at (0, 1.65, 0) + offsetFromHeadBone (0, 0.05, 0) = eye origin (0, 1.70, 0).
	// Clip 1 (LINEAR): target moves from (0, 1.70, 1) (straight ahead) to (1, 1.70, 1) (45 deg left, +X),
	// using a parent offset to also verify parent world transform handling!
	clipLinear, err := LoadAnimationBytes(buildLookAtVRMAGLB(t, Vec3{0, 1.70, 1}, Vec3{1, 1.70, 1}, "LINEAR", Vec3{0, 1.0, 0}))
	if err != nil {
		t.Fatalf("LoadAnimationBytes LINEAR: %v", err)
	}
	if clipLinear.lookAtTrack == nil {
		t.Fatal("expected lookAtTrack to be parsed")
	}

	player := NewAnimationPlayer()
	player.SetLoop(false)
	player.Play(clipLinear)

	// At t=0: straight ahead -> yaw ~ 0, pitch ~ 0
	player.Update(model, 0)
	model.Update(0)
	yaw0, pitch0 := model.LookAt.YawPitch()
	if !approxEq(yaw0, 0, 1e-3) || !approxEq(pitch0, 0, 1e-3) {
		t.Fatalf("t=0 yaw/pitch = (%v, %v), want (0, 0)", yaw0, pitch0)
	}

	// At t=1.0: target=(1, 1.70, 1) -> yaw = +45 deg, pitch = 0
	player.Update(model, 1.0)
	model.Update(0)
	yaw1, pitch1 := model.LookAt.YawPitch()
	if !approxEq(yaw1, 45, 0.5) || !approxEq(pitch1, 0, 0.5) {
		t.Fatalf("t=1.0 yaw/pitch = (%v, %v), want (45, 0)", yaw1, pitch1)
	}

	// Verify STEP interpolation stays at start target at t=0.5
	clipStep, err := LoadAnimationBytes(buildLookAtVRMAGLB(t, Vec3{-1, 1.70, 1}, Vec3{1, 1.70, 1}, "STEP", Vec3{}))
	if err != nil {
		t.Fatalf("LoadAnimationBytes STEP: %v", err)
	}
	player.Play(clipStep)
	player.Update(model, 0.5)
	model.Update(0)
	yawStep, _ := model.LookAt.YawPitch()
	if !approxEq(yawStep, -45, 0.5) {
		t.Fatalf("STEP t=0.5 yaw = %v, want -45", yawStep)
	}

	// Verify CUBICSPLINE interpolation reaches midpoint (0, 1.70, 1) -> yaw=0 at t=0.5
	clipCubic, err := LoadAnimationBytes(buildLookAtVRMAGLB(t, Vec3{-1, 1.70, 1}, Vec3{1, 1.70, 1}, "CUBICSPLINE", Vec3{}))
	if err != nil {
		t.Fatalf("LoadAnimationBytes CUBICSPLINE: %v", err)
	}
	player.Play(clipCubic)
	player.Update(model, 0.5)
	model.Update(0)
	yawCubic, _ := model.LookAt.YawPitch()
	if !approxEq(yawCubic, 0, 0.5) {
		t.Fatalf("CUBICSPLINE t=0.5 yaw = %v, want 0", yawCubic)
	}

	// Verify CrossFade between looking right (-1, 1.70, 1) and looking left (+1, 1.70, 1):
	// At alpha=0.5, target lerps to (0, 1.70, 1) -> yaw ~ 0!
	clipRight, err := LoadAnimationBytes(buildLookAtVRMAGLB(t, Vec3{-1, 1.70, 1}, Vec3{-1, 1.70, 1}, "LINEAR", Vec3{}))
	if err != nil {
		t.Fatalf("Load clipRight: %v", err)
	}
	clipLeft, err := LoadAnimationBytes(buildLookAtVRMAGLB(t, Vec3{1, 1.70, 1}, Vec3{1, 1.70, 1}, "LINEAR", Vec3{}))
	if err != nil {
		t.Fatalf("Load clipLeft: %v", err)
	}
	player.Play(clipRight)
	player.Update(model, 0.1)
	model.Update(0)
	if y, _ := model.LookAt.YawPitch(); y >= -30 {
		t.Fatalf("before CrossFade expected negative yaw, got %v", y)
	}
	player.CrossFade(clipLeft, 1.0)
	player.Update(model, 0.5) // alpha = 0.5
	model.Update(0)
	if y, _ := model.LookAt.YawPitch(); !approxEq(y, 0, 0.5) {
		t.Fatalf("CrossFade midpoint yaw = %v, want 0", y)
	}
	player.Update(model, 0.6) // fade complete -> full clipLeft (+45 deg)
	model.Update(0)
	if y, _ := model.LookAt.YawPitch(); !approxEq(y, 45, 0.5) {
		t.Fatalf("after CrossFade yaw = %v, want 45", y)
	}
}

func TestHumanoidSetRelaxedPose(t *testing.T) {
	// Test on both VRM 1.0 (+X left, +Z forward) and VRM 0.x (normalized by root Y-180)
	t.Run("VRM1", func(t *testing.T) {
		b := &glbBuilder{}
		posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 0.1, 0, 0, 0, 0.1, 0}, "VEC3")
		idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

		// Canonical VRM 1.0 T-pose: +X is left, -X is right, +Y is up, +Z is forward.
		nodes := []map[string]any{
			{"name": "Hips", "translation": []float32{0, 1.0, 0}, "children": []int{1}},
			{"name": "Chest", "translation": []float32{0, 0.4, 0}, "children": []int{2, 5}},
			// Left arm along +X
			{"name": "LeftUpperArm", "translation": []float32{0.2, 0.0, 0}, "children": []int{3}},
			{"name": "LeftLowerArm", "translation": []float32{0.3, 0.0, 0}, "children": []int{4}},
			{"name": "LeftHand", "translation": []float32{0.25, 0.0, 0}},
			// Right arm along -X
			{"name": "RightUpperArm", "translation": []float32{-0.2, 0.0, 0}, "children": []int{6}},
			{"name": "RightLowerArm", "translation": []float32{-0.3, 0.0, 0}, "children": []int{7}},
			{"name": "RightHand", "translation": []float32{-0.25, 0.0, 0}},
			{"name": "Mesh", "mesh": 0},
		}
		root := map[string]any{
			"asset":  map[string]any{"version": "2.0"},
			"scene":  0,
			"scenes": []map[string]any{{"nodes": []int{0, 8}}},
			"nodes":  nodes,
			"meshes": []map[string]any{
				{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc}}},
			},
			"extensions": map[string]any{
				"VRMC_vrm": map[string]any{
					"specVersion": "1.0",
					"meta":        map[string]any{"name": "APoseVRM1"},
					"humanoid": map[string]any{
						"humanBones": map[string]any{
							"hips":          map[string]int{"node": 0},
							"chest":         map[string]int{"node": 1},
							"leftUpperArm":  map[string]int{"node": 2},
							"leftLowerArm":  map[string]int{"node": 3},
							"leftHand":      map[string]int{"node": 4},
							"rightUpperArm": map[string]int{"node": 5},
							"rightLowerArm": map[string]int{"node": 6},
							"rightHand":     map[string]int{"node": 7},
						},
					},
				},
			},
		}

		model, err := LoadBytes(b.build(t, root))
		if err != nil {
			t.Fatalf("LoadBytes VRM1 failed: %v", err)
		}
		verifyRelaxedAPose(t, model)
	})

	t.Run("VRM0", func(t *testing.T) {
		b := &glbBuilder{}
		posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 0.1, 0, 0, 0, 0.1, 0}, "VEC3")
		idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

		// VRM 0.x raw coordinates face -Z, so avatar's left is -X and right is +X before Y-180 normalization.
		nodes := []map[string]any{
			{"name": "Hips", "translation": []float32{0, 1.0, 0}, "children": []int{1}},
			{"name": "Chest", "translation": []float32{0, 0.4, 0}, "children": []int{2, 5}},
			// Left arm along raw -X (becomes +X after Y-180 normalization)
			{"name": "LeftUpperArm", "translation": []float32{-0.2, 0.0, 0}, "children": []int{3}},
			{"name": "LeftLowerArm", "translation": []float32{-0.3, 0.0, 0}, "children": []int{4}},
			{"name": "LeftHand", "translation": []float32{-0.25, 0.0, 0}},
			// Right arm along raw +X (becomes -X after Y-180 normalization)
			{"name": "RightUpperArm", "translation": []float32{0.2, 0.0, 0}, "children": []int{6}},
			{"name": "RightLowerArm", "translation": []float32{0.3, 0.0, 0}, "children": []int{7}},
			{"name": "RightHand", "translation": []float32{0.25, 0.0, 0}},
			{"name": "Mesh", "mesh": 0},
		}
		root := map[string]any{
			"asset":  map[string]any{"version": "2.0"},
			"scene":  0,
			"scenes": []map[string]any{{"nodes": []int{0, 8}}},
			"nodes":  nodes,
			"meshes": []map[string]any{
				{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc}}},
			},
			"extensions": map[string]any{
				"VRM": map[string]any{
					"specVersion": "0.0",
					"meta":        map[string]any{"title": "APoseVRM0"},
					"humanoid": map[string]any{
						"humanBones": []map[string]any{
							{"bone": "hips", "node": 0},
							{"bone": "chest", "node": 1},
							{"bone": "leftUpperArm", "node": 2},
							{"bone": "leftLowerArm", "node": 3},
							{"bone": "leftHand", "node": 4},
							{"bone": "rightUpperArm", "node": 5},
							{"bone": "rightLowerArm", "node": 6},
							{"bone": "rightHand", "node": 7},
						},
					},
				},
			},
		}

		model, err := LoadBytes(b.build(t, root))
		if err != nil {
			t.Fatalf("LoadBytes VRM0 failed: %v", err)
		}
		verifyRelaxedAPose(t, model)
	})
}

func verifyRelaxedAPose(t *testing.T, model *Model) {
	t.Helper()

	// T-pose baseline: all arm bones at Y = 1.4
	lShoulderT, _ := model.Humanoid.BoneWorldPosition(BoneLeftUpperArm)
	lHandT, _ := model.Humanoid.BoneWorldPosition(BoneLeftHand)
	if !approxEq(lHandT.Y, lShoulderT.Y, 1e-4) {
		t.Fatalf("T-pose baseline mismatch: shoulder=%v hand=%v", lShoulderT, lHandT)
	}

	model.Humanoid.SetRelaxedPose()
	model.Update(0)

	lUpper, _ := model.Humanoid.BoneWorldPosition(BoneLeftUpperArm)
	lLower, _ := model.Humanoid.BoneWorldPosition(BoneLeftLowerArm)
	lHand, _ := model.Humanoid.BoneWorldPosition(BoneLeftHand)
	rUpper, _ := model.Humanoid.BoneWorldPosition(BoneRightUpperArm)
	rLower, _ := model.Humanoid.BoneWorldPosition(BoneRightLowerArm)
	rHand, _ := model.Humanoid.BoneWorldPosition(BoneRightHand)

	// Both arms lowered below shoulders (Y decreases strictly: upper > lower > hand)
	if !(lLower.Y < lUpper.Y-0.2 && lHand.Y < lLower.Y-0.15) {
		t.Fatalf("left arm not lowered properly: upper=%v lower=%v hand=%v", lUpper, lLower, lHand)
	}
	if !(rLower.Y < rUpper.Y-0.2 && rHand.Y < rLower.Y-0.15) {
		t.Fatalf("right arm not lowered properly: upper=%v lower=%v hand=%v", rUpper, rLower, rHand)
	}

	// Hands stay on their respective sides (left +X, right -X) and symmetric
	if lHand.X <= 0 || rHand.X >= 0 {
		t.Fatalf("hands crossed centerline: left=%v right=%v", lHand, rHand)
	}
	if !approxEq(lHand.X, -rHand.X, 1e-4) || !approxEq(lHand.Y, rHand.Y, 1e-4) || !approxEq(lHand.Z, rHand.Z, 1e-4) {
		t.Fatalf("left/right arms not symmetric: left=%v right=%v", lHand, rHand)
	}

	// Elbows bend slightly forward (+Z)
	if lHand.Z <= lLower.Z+0.02 || rHand.Z <= rLower.Z+0.02 {
		t.Fatalf("elbows did not bend forward (+Z): lLower=%v lHand=%v rLower=%v rHand=%v", lLower, lHand, rLower, rHand)
	}

	// ResetPose restores exact T-pose
	model.Humanoid.ResetPose()
	model.Update(0)
	lHandReset, _ := model.Humanoid.BoneWorldPosition(BoneLeftHand)
	if !vec3ApproxEq(lHandReset, lHandT, 1e-4) {
		t.Fatalf("ResetPose did not restore T-pose: got %v want %v", lHandReset, lHandT)
	}
}

func TestMath32SmallScaleInvertAndSRGB(t *testing.T) {
	small := Mat4TRS(Vec3{1, 2, 3}, QuatFromEuler(0.2, -0.4, 0.1), Vec3{0.0001, 0.0001, 0.0001})
	inv, ok := Mat4Invert(small)
	if !ok {
		t.Fatal("Mat4Invert failed on valid scale(0.0001) matrix")
	}
	prod := Mat4Mul(small, inv)
	ident := Mat4Identity()
	for i := 0; i < 16; i++ {
		if !approxEq(prod[i], ident[i], 1e-3) {
			t.Fatalf("small-scale M*inv(M)[%d] = %v, want %v", i, prod[i], ident[i])
		}
	}

	// Truly singular matrix must still return false.
	singular := Mat4TRS(Vec3{}, QuatIdentity(), Vec3{1, 0, 1})
	if _, ok := Mat4Invert(singular); ok {
		t.Fatal("Mat4Invert succeeded on singular matrix")
	}

	// sRGB <-> Linear IEC 61966-2-1 round-trip and key points.
	if !approxEq(SRGBToLinear(0), 0, 1e-6) || !approxEq(SRGBToLinear(1), 1, 1e-6) {
		t.Fatalf("SRGBToLinear endpoints mismatch: 0->%v 1->%v", SRGBToLinear(0), SRGBToLinear(1))
	}
	if !approxEq(SRGBToLinear(0.5), 0.21404114, 1e-5) {
		t.Fatalf("SRGBToLinear(0.5) = %v, want ~0.21404", SRGBToLinear(0.5))
	}
	for _, s := range []float32{0.0, 0.02, 0.04045, 0.2, 0.5, 0.85, 1.0, 1.5} {
		lin := SRGBToLinear(s)
		back := LinearToSRGB(lin)
		if !approxEq(back, s, 1e-5) {
			t.Fatalf("SRGB round-trip(%v): lin=%v back=%v", s, lin, back)
		}
	}
}

func TestVRM0MToonSpecCompatConversions(t *testing.T) {
	b := &glbBuilder{}
	_, tex0 := b.addPNGTexture(t, 2, 2, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "N", "mesh": 0}},
		"meshes": []map[string]any{
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc, "material": 0}}},
		},
		"materials": []map[string]any{{"name": "M0"}, {"name": "M1"}},
		"extensions": map[string]any{
			"VRM": map[string]any{
				"specVersion": "0.0",
				"meta": map[string]any{
					"title":              "CompatVRM0",
					"licenseName":        "CC_BY",
					"otherPermissionUrl": "https://example.com/perm",
					"otherLicenseUrl":    "https://example.com/lic",
				},
				"materialProperties": []map[string]any{
					{
						"name":        "M0",
						"shader":      "VRM/MToon",
						"renderQueue": 3050, // transparent offset +50 -> clamped to +9
						"floatProperties": map[string]float32{
							"_BlendMode":          2,
							"_OutlineWidthMode":   2, // Screen
							"_OutlineWidth":       2.0,
							"_OutlineColorMode":   1,
							"_OutlineLightingMix": 0.4,
						},
						"vectorProperties": map[string][]float32{
							"_Color":         {0.5, 0.5, 0.5, 0.5},
							"_ShadeColor":    {0.5, 0.25, 0.75, 1.0},
							"_RimColor":      {0.5, 0.5, 0.5, 1.0},
							"_EmissionColor": {0.5, 0.0, 1.5, 1.0},
							"_OutlineColor":  {0.5, 0.5, 0.5, 1.0},
							"_MainTex":       {0.1, 0.25, 0.5, 0.5}, // scale=[0.5,0.5], unityOff=[0.1,0.25] -> gltfOffY = 1 - 0.5 - 0.25 = 0.25
						},
						"textureProperties": map[string]int{"_MainTex": tex0},
					},
					{
						"name":        "M1",
						"shader":      "VRM/MToon",
						"renderQueue": 2050, // opaque -> RenderQueueOffset must be 0
						"floatProperties": map[string]float32{
							"_BlendMode": 0,
						},
					},
				},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes: %v", err)
	}
	if model.Meta.LicenseName != "CC_BY" || model.Meta.OtherPermissionURL != "https://example.com/perm" || model.Meta.OtherLicenseURL != "https://example.com/lic" {
		t.Fatalf("VRM0 Meta license fields mismatch: %+v", model.Meta)
	}
	m0 := model.Materials()[0]
	wantLin := SRGBToLinear(0.5)
	if !approxEq(m0.BaseColorFactor[0], wantLin, 1e-5) || !approxEq(m0.BaseColorFactor[3], 0.5, 1e-5) {
		t.Fatalf("VRM0 _Color sRGB->linear + linear alpha mismatch: %v", m0.BaseColorFactor)
	}
	if !approxEq(m0.ShadeColorFactor[0], wantLin, 1e-5) ||
		!approxEq(m0.ParametricRimColor[0], wantLin, 1e-5) ||
		!approxEq(m0.EmissiveFactor[0], wantLin, 1e-5) ||
		!approxEq(m0.EmissiveFactor[2], SRGBToLinear(1.5), 1e-5) ||
		!approxEq(m0.OutlineColorFactor[0], wantLin, 1e-5) {
		t.Fatalf("VRM0 auxiliary color sRGB->linear mismatch: shade=%v rim=%v emit=%v out=%v",
			m0.ShadeColorFactor, m0.ParametricRimColor, m0.EmissiveFactor, m0.OutlineColorFactor)
	}
	if !approxEq(m0.UVOffset[0], 0.1, 1e-5) || !approxEq(m0.UVOffset[1], 0.25, 1e-5) {
		t.Fatalf("VRM0 _MainTex UVOffset = %v, want [0.1 0.25]", m0.UVOffset)
	}
	if m0.OutlineWidthMode != OutlineScreen || !approxEq(m0.OutlineWidthFactor, 0.01, 1e-6) {
		t.Fatalf("VRM0 screen outline = (%v, %v), want (Screen, 0.01)", m0.OutlineWidthMode, m0.OutlineWidthFactor)
	}
	if !approxEq(m0.OutlineLightingMix, 0.4, 1e-6) {
		t.Fatalf("VRM0 OutlineLightingMix = %v, want 0.4", m0.OutlineLightingMix)
	}
	if m0.RenderQueueOffset != 9 {
		t.Fatalf("VRM0 transparent RenderQueueOffset = %d, want 9 (clamped)", m0.RenderQueueOffset)
	}
	m1 := model.Materials()[1]
	if m1.RenderQueueOffset != 0 {
		t.Fatalf("VRM0 opaque RenderQueueOffset = %d, want 0", m1.RenderQueueOffset)
	}
}

func TestRollConstraintRestFrameAndTopoSort(t *testing.T) {
	// Test RollConstraint conjugation when dst has non-identity restRot = Qz(90°):
	// dst's local +X aligns with parent +Y. Source (restRot=I) rotates +30° around parent +Y.
	// With rollAxis=X, dst MUST roll +30° around its local +X (i.e. dst.restRot * Qx(30°)).
	dstRest := QuatFromAxisAngle(Vec3{0, 0, 1}, math.Pi/2)
	srcRot := QuatFromAxisAngle(Vec3{0, 1, 0}, math.Pi/6)
	m := &Model{
		rootMat:   Mat4Identity(),
		rootNodes: []int{0, 1, 2},
		nodes: []runtimeNode{
			{name: "Src", parent: -1, restRot: QuatIdentity(), localRot: srcRot, restScale: Vec3{1, 1, 1}, localScale: Vec3{1, 1, 1}},
			{name: "Dst1", parent: -1, restRot: dstRest, localRot: dstRest, restScale: Vec3{1, 1, 1}, localScale: Vec3{1, 1, 1}},
			{name: "Dst2", parent: -1, restRot: dstRest, localRot: dstRest, restScale: Vec3{1, 1, 1}, localScale: Vec3{1, 1, 1}},
		},
	}
	// Deliberately put chained constraint (Dst2 <- Dst1) BEFORE (Dst1 <- Src) to verify topological sort!
	unsorted := []NodeConstraint{
		{Type: ConstraintRoll, DestNode: 2, SrcNode: 1, Axis: Vec3{1, 0, 0}, Weight: 1.0},
		{Type: ConstraintRoll, DestNode: 1, SrcNode: 0, Axis: Vec3{1, 0, 0}, Weight: 1.0},
	}
	m.constraints = sortConstraints(unsorted, []int{-1, -1, -1})
	if m.constraints[0].DestNode != 1 || m.constraints[1].DestNode != 2 {
		t.Fatalf("sortConstraints order = [%d, %d], want [1, 2]", m.constraints[0].DestNode, m.constraints[1].DestNode)
	}
	m.updateWorldMatrices()
	m.evaluateConstraints()

	want := dstRest.Mul(QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi/6)).Normalize()
	if dot := float32(math.Abs(float64(m.nodes[1].localRot.Dot(want)))); dot < 0.9999 {
		t.Fatalf("RollConstraint Dst1 localRot = %v, want %v", m.nodes[1].localRot, want)
	}
	if dot := float32(math.Abs(float64(m.nodes[2].localRot.Dot(want)))); dot < 0.9999 {
		t.Fatalf("Chained RollConstraint Dst2 localRot = %v, want %v", m.nodes[2].localRot, want)
	}
}

func TestSpringBoneVRM0FixesAndNonUniformPlane(t *testing.T) {
	// 1. VRM 0.x: omitted center -> world space (-1), collider offset Z flip (-z),
	//    and branching bone -> 1 joint per node (no duplicate joints on Root).
	b := &glbBuilder{}
	posAcc := b.addFloat32Accessor([]float32{0, 0, 0, 0.1, 0, 0, 0, 0.1, 0}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 4}}},
		"nodes": []map[string]any{
			{"name": "Head", "translation": []float32{0, 1.5, 0}, "children": []int{1}},
			{"name": "HairRoot", "translation": []float32{0, 0, 0.1}, "children": []int{2, 3}},
			{"name": "BranchA", "translation": []float32{-0.05, -0.15, 0}},
			{"name": "BranchB", "translation": []float32{0.05, -0.15, 0}},
			{"name": "Mesh", "mesh": 0},
		},
		"meshes": []map[string]any{
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc}, "indices": idxAcc}}},
		},
		"extensions": map[string]any{
			"VRM": map[string]any{
				"specVersion": "0.0",
				"meta":        map[string]any{"title": "SpringVRM0"},
				"secondaryAnimation": map[string]any{
					"colliderGroups": []map[string]any{
						{
							"node": 0,
							"colliders": []map[string]any{
								{"offset": map[string]float32{"x": 0.1, "y": 0.2, "z": 0.3}, "radius": 0.1},
							},
						},
					},
					"boneGroups": []map[string]any{
						{
							// Note: "center" intentionally omitted -> must default to -1 (world), NOT node 0!
							"stiffiness":     1.0,
							"gravityPower":   0.5,
							"dragForce":      0.4,
							"hitRadius":      0.02,
							"bones":          []int{1},
							"colliderGroups": []int{0},
						},
					},
				},
			},
		},
	}
	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes VRM0 spring: %v", err)
	}
	if model.SpringBone.JointCount() != 3 {
		t.Fatalf("branching VRM0 spring JointCount = %d, want 3 (HairRoot, BranchA, BranchB)", model.SpringBone.JointCount())
	}
	if model.SpringBone.joints[0].centerNode != -1 {
		t.Fatalf("omitted VRM0 center became %d, want -1 (world space)", model.SpringBone.joints[0].centerNode)
	}
	if !vec3ApproxEq(model.SpringBone.colliders[0].Offset, Vec3{0.1, 0.2, -0.3}, 1e-6) {
		t.Fatalf("VRM0 collider offset Z flip failed: got %v, want (0.1, 0.2, -0.3)", model.SpringBone.colliders[0].Offset)
	}

	// 2. Plane collider default normal (+Z) and inverse-transpose normal transform under non-uniform scale.
	mPlane := &Model{
		rootMat:   Mat4Identity(),
		rootNodes: []int{0},
		nodes: []runtimeNode{
			{
				name:       "ScaledPlane",
				parent:     -1,
				restRot:    QuatIdentity(),
				localRot:   QuatIdentity(),
				restScale:  Vec3{2, 0.5, 1},
				localScale: Vec3{2, 0.5, 1},
			},
		},
	}
	mPlane.updateWorldMatrices()
	sb := &SpringBoneSystem{
		model: mPlane,
		colliders: []SpringCollider{
			{Node: 0, Shape: ColliderPlane, Normal: Vec3{}}, // default -> (0, 0, 1)
			{Node: 0, Shape: ColliderPlane, Normal: Vec3{1, 1, 0}.Normalize()},
		},
	}
	sb.updateColliders()
	if !vec3ApproxEq(sb.colliders[0].worldNormal, Vec3{0, 0, 1}, 1e-5) {
		t.Fatalf("default ColliderPlane normal = %v, want (0, 0, 1)", sb.colliders[0].worldNormal)
	}
	// Under scale(2, 0.5, 1), inverse-transpose maps (1, 1, 0) -> (0.5, 2, 0) normalized.
	wantN := Vec3{0.5, 2.0, 0}.Normalize()
	if !vec3ApproxEq(sb.colliders[1].worldNormal, wantN, 1e-5) {
		t.Fatalf("non-uniform scaled plane worldNormal = %v, want %v", sb.colliders[1].worldNormal, wantN)
	}
}

func buildLookAtQuatVRMAGLB(t testing.TB, startRot, endRot Quat, interp string) []byte {
	t.Helper()
	b := &glbBuilder{}
	timesAcc := b.addFloat32Accessor([]float32{0.0, 1.0}, "SCALAR")
	vals := []float32{
		startRot.X, startRot.Y, startRot.Z, startRot.W,
		endRot.X, endRot.Y, endRot.Z, endRot.W,
	}
	outAcc := b.addFloat32Accessor(vals, "VEC4")
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "LookAtNode"}},
		"animations": []map[string]any{
			{
				"name":     "LookAtQuatAnim",
				"samplers": []map[string]any{{"input": timesAcc, "output": outAcc, "interpolation": interp}},
				"channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 0, "path": "rotation"}}},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm_animation": map[string]any{
				"specVersion": "1.0",
				"lookAt":      map[string]int{"node": 0},
			},
		},
	}
	return b.build(t, root)
}

func TestVRMAQuatLookAtLifecycleAndLayeredComposition(t *testing.T) {
	model, err := LoadBytes(buildTestVRM1GLB(t))
	if err != nil {
		t.Fatalf("Load VRM1: %v", err)
	}

	// 1. VRMA quaternion LookAt: start = straight ahead, end = +30° yaw (left) & +20° pitch (up).
	const degToRad = math.Pi / 180.0
	endQ := QuatFromEuler(-20*degToRad, 30*degToRad, 15*degToRad) // roll=15° must not affect yaw/pitch
	clipLook, err := LoadAnimationBytes(buildLookAtQuatVRMAGLB(t, QuatIdentity(), endQ, "LINEAR"))
	if err != nil {
		t.Fatalf("LoadAnimationBytes LookAtQuat: %v", err)
	}
	if clipLook.lookAtRotTrack == nil {
		t.Fatal("expected lookAtRotTrack to be parsed")
	}

	// Set a user LookAt yaw/pitch to verify VRMA overrides it during playback and Stop() restores it!
	model.LookAt.SetYawPitch(-15, -5)
	player := NewAnimationPlayer()
	player.SetLoop(false)
	player.Play(clipLook)
	player.Update(model, 1.0) // reaches end -> evaluates final pose AND stops playing
	model.Update(0)

	if player.IsPlaying() {
		t.Fatal("non-looping player should set IsPlaying()=false upon reaching clip.Duration")
	}
	yaw, pitch := model.LookAt.YawPitch()
	if !approxEq(yaw, 30, 0.5) || !approxEq(pitch, 20, 0.5) {
		t.Fatalf("VRMA quat LookAt = (%v, %v), want (30, 20)", yaw, pitch)
	}

	// Stop() clears anim LookAt override and restores user LookAt (-15, -5).
	player.Stop()
	model.Update(0)
	yaw, pitch = model.LookAt.YawPitch()
	if !approxEq(yaw, -15, 0.1) || !approxEq(pitch, -5, 0.1) {
		t.Fatalf("after Stop(), user LookAt not restored: got (%v, %v), want (-15, -5)", yaw, pitch)
	}
	model.LookAt.ClearTarget()

	// 2. Layered IdleController + SetRelaxedPose + manual SetValue(ExpressionBlink, 0) composition.
	model.Humanoid.SetRelaxedPose()
	relaxedArm := model.Humanoid.NormalizedRotation(BoneLeftUpperArm)
	model.SetAutoIdle(true)
	model.Idle.SetSeed(42)
	model.Idle.BlinkIntervalMin = 0.05
	model.Idle.BlinkIntervalMax = 0.05
	model.Idle.BlinkDuration = 0.2

	sawBlink := false
	for i := 0; i < 30; i++ {
		// Simulate UI slider writing 0.0 every frame -> MUST NOT clobber IdleController blink!
		model.Expressions.SetValue(ExpressionBlink, 0.0)
		model.Update(1.0 / 60.0)
		if model.Expressions.EffectiveValue(ExpressionBlink) > 0.2 {
			sawBlink = true
		}
	}
	if !sawBlink {
		t.Fatal("UI SetValue(blink, 0) clobbered IdleController auto-blink")
	}
	// Relaxed pose arm must remain intact alongside IdleController breathing/head sway.
	gotArm := model.Humanoid.NormalizedRotation(BoneLeftUpperArm)
	if math.Abs(float64(gotArm.Dot(relaxedArm))) < 0.9999 {
		t.Fatalf("IdleController clobbered SetRelaxedPose arm: got %v want %v", gotArm, relaxedArm)
	}
	// Reset clears idle weights & offsets.
	model.SetAutoIdle(false)
	model.Idle.Reset()
	model.Update(0)
	if model.Expressions.EffectiveValue(ExpressionBlink) != 0 {
		t.Fatalf("Idle.Reset did not clear idle blink weight: %v", model.Expressions.EffectiveValue(ExpressionBlink))
	}

	// 3. C3 wrapOrClampTime O(1) guards for tiny duration, huge time, NaN, Inf.
	tinyClip := &AnimationClip{Duration: 1e-30}
	if got := wrapOrClampTime(1e30, tinyClip, true); got != 0 {
		t.Fatalf("wrapOrClampTime tiny duration = %v, want 0", got)
	}
	normalClip := &AnimationClip{Duration: 2.0}
	if got := wrapOrClampTime(float32(math.NaN()), normalClip, true); got != 0 {
		t.Fatalf("wrapOrClampTime NaN = %v, want 0", got)
	}
	if got := wrapOrClampTime(float32(math.Inf(1)), normalClip, true); got != 0 {
		t.Fatalf("wrapOrClampTime +Inf = %v, want 0", got)
	}
	if got := wrapOrClampTime(-0.5, normalClip, true); !approxEq(got, 1.5, 1e-5) {
		t.Fatalf("wrapOrClampTime(-0.5, dur=2) = %v, want 1.5", got)
	}

	// 4. Reject non-monotonic keyframe times at load.
	b := &glbBuilder{}
	badTimes := b.addFloat32Accessor([]float32{0.0, 1.0, 0.5}, "SCALAR")
	badVals := b.addFloat32Accessor([]float32{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1}, "VEC4")
	badRoot := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "N"}},
		"animations": []map[string]any{
			{
				"samplers": []map[string]any{{"input": badTimes, "output": badVals}},
				"channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 0, "path": "rotation"}}},
			},
		},
	}
	if _, err := LoadAnimationBytes(b.build(t, badRoot)); err == nil {
		t.Fatal("expected LoadAnimationBytes to reject non-monotonic keyframe times")
	}
}

func FuzzLoadAnimationBytes(f *testing.F) {
	f.Add(buildTestVRMAGLB(f, QuatFromAxisAngle(Vec3{0, 1, 0}, 0.5), Vec3{0, 0.2, 0}, 1.0, "LINEAR"))
	f.Add(buildTestVRMAGLB(f, QuatFromAxisAngle(Vec3{1, 0, 0}, 0.5), Vec3{0, 0.1, 0}, 0.5, "CUBICSPLINE"))
	f.Add(buildLookAtQuatVRMAGLB(f, QuatIdentity(), QuatFromAxisAngle(Vec3{0, 1, 0}, 0.4), "LINEAR"))
	f.Add(buildLookAtVRMAGLB(f, Vec3{0, 1.7, 1}, Vec3{1, 1.7, 1}, "LINEAR", Vec3{}))
	f.Add([]byte{})
	f.Add([]byte("glTF\x02\x00\x00\x00\x1c\x00\x00\x00\x08\x00\x00\x00JSON{}      "))

	baseModel, err := LoadBytes(buildTestVRM1GLB(f))
	if err != nil {
		f.Fatalf("buildTestVRM1GLB: %v", err)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		clip, err := LoadAnimationBytes(data)
		if err != nil {
			return
		}
		player := NewAnimationPlayer()
		player.SetLoop(true)
		player.Play(clip)
		for _, dt := range []float32{0, 1.0 / 60.0, 0.5, 1e6, -10.0, float32(math.NaN()), float32(math.Inf(1))} {
			player.Update(baseModel, dt)
		}
		player.SetLoop(false)
		player.SetSpeed(-1.0)
		player.Update(baseModel, 1.0)
		player.Stop()
	})
}
