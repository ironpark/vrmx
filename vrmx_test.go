package vrmx

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func approxEq(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func vec3ApproxEq(a, b Vec3, eps float32) bool {
	return approxEq(a.X, b.X, eps) && approxEq(a.Y, b.Y, eps) && approxEq(a.Z, b.Z, eps)
}

func TestMath32(t *testing.T) {
	// Vec ops
	v1 := Vec3{1, 2, 3}
	v2 := Vec3{4, -1, 2}
	if got := v1.Cross(v2); !vec3ApproxEq(got, Vec3{7, 10, -9}, 1e-5) {
		t.Fatalf("Cross mismatch: got %v", got)
	}
	if !approxEq(v1.Dot(v2), 8, 1e-5) {
		t.Fatalf("Dot mismatch: got %v", v1.Dot(v2))
	}

	// Quat rotation: +90 deg around +Y rotates +Z to +X
	qY90 := QuatFromAxisAngle(Vec3{0, 1, 0}, math.Pi/2)
	rotZ := qY90.RotateVec3(Vec3{0, 0, 1})
	if !vec3ApproxEq(rotZ, Vec3{1, 0, 0}, 1e-5) {
		t.Fatalf("Quat Y90 * +Z = %v, want (1,0,0)", rotZ)
	}

	// Quat Slerp midpoint between 0 and 90 deg around Y should be 45 deg
	qMid := QuatIdentity().Slerp(qY90, 0.5)
	midZ := qMid.RotateVec3(Vec3{0, 0, 1})
	s45 := float32(math.Sqrt2 / 2)
	if !vec3ApproxEq(midZ, Vec3{s45, 0, s45}, 1e-5) {
		t.Fatalf("Slerp midpoint * +Z = %v, want (%v,0,%v)", midZ, s45, s45)
	}

	// QuatLookRotation
	qLook := QuatLookRotation(Vec3{1, 0, 0}, Vec3{0, 1, 0})
	if got := qLook.RotateVec3(Vec3{0, 0, 1}); !vec3ApproxEq(got, Vec3{1, 0, 0}, 1e-5) {
		t.Fatalf("QuatLookRotation +Z = %v, want (1,0,0)", got)
	}

	// Mat4TRS + Invert + Decompose round-trip
	tIn := Vec3{3, -4, 5}
	rIn := QuatFromEuler(0.3, -0.7, 0.2)
	sIn := Vec3{1.5, 2.0, 0.5}
	m := Mat4TRS(tIn, rIn, sIn)
	inv, ok := Mat4Invert(m)
	if !ok {
		t.Fatal("Mat4Invert failed on invertible TRS matrix")
	}
	prod := Mat4Mul(m, inv)
	ident := Mat4Identity()
	for i := 0; i < 16; i++ {
		if !approxEq(prod[i], ident[i], 1e-4) {
			t.Fatalf("M * inv(M) mismatch at %d: got %v want %v", i, prod[i], ident[i])
		}
	}
	tOut, rOut, sOut := Mat4Decompose(m)
	if !vec3ApproxEq(tOut, tIn, 1e-4) || !vec3ApproxEq(sOut, sIn, 1e-4) {
		t.Fatalf("Mat4Decompose mismatch: t=%v s=%v", tOut, sOut)
	}
	if !vec3ApproxEq(rOut.RotateVec3(Vec3{1, 2, 3}), rIn.RotateVec3(Vec3{1, 2, 3}), 1e-4) {
		t.Fatalf("Mat4Decompose rotation mismatch: got %v want %v", rOut, rIn)
	}

	// Mat4Perspective: WGSL/Metal [0,1] depth clip space, RH camera looking down -Z
	proj := Mat4Perspective(math.Pi/2, 1.0, 0.1, 100.0)
	projectZ := func(z float32) float32 {
		clipZ := proj[10]*z + proj[14]
		clipW := proj[11]*z + proj[15]
		return clipZ / clipW
	}
	if got := projectZ(-0.1); !approxEq(got, 0.0, 1e-5) {
		t.Fatalf("near plane z=-0.1 projected to %v, want 0.0", got)
	}
	if got := projectZ(-100.0); !approxEq(got, 1.0, 1e-5) {
		t.Fatalf("far plane z=-100 projected to %v, want 1.0", got)
	}

	// Mat4LookAt: camera at (0,0,5) looking at origin puts origin at (0,0,-5) in view space
	view := Mat4LookAt(Vec3{0, 0, 5}, Vec3{0, 0, 0}, Vec3{0, 1, 0})
	if got := Mat4TransformPoint(view, Vec3{0, 0, 0}); !vec3ApproxEq(got, Vec3{0, 0, -5}, 1e-5) {
		t.Fatalf("LookAt origin = %v, want (0,0,-5)", got)
	}
}

func TestVRM1FullPipeline(t *testing.T) {
	glb := buildTestVRM1GLB(t)
	model, err := Load(bytes.NewReader(glb))
	if err != nil {
		t.Fatalf("Load VRM1 failed: %v", err)
	}

	// 1. Meta & Textures
	if model.Meta.SpecVersion != SpecVRM1 {
		t.Fatalf("SpecVersion = %v, want SpecVRM1", model.Meta.SpecVersion)
	}
	if model.Meta.Name != "TestAvatarVRM1" || model.Meta.Version != "1.2.3" {
		t.Fatalf("unexpected Meta: %+v", model.Meta)
	}
	if model.Meta.Thumbnail == nil || model.Meta.Thumbnail.Bounds().Dx() != 4 {
		t.Fatalf("expected 4x4 thumbnail RGBA, got %v", model.Meta.Thumbnail)
	}
	if len(model.Textures()) != 1 || model.Textures()[0].Image == nil {
		t.Fatalf("expected 1 decoded texture, got %d", len(model.Textures()))
	}

	// 2. Materials (MToon)
	mats := model.Materials()
	if len(mats) != 4 {
		t.Fatalf("expected 4 materials, got %d", len(mats))
	}
	faceMat := mats[0]
	if faceMat.OutlineWidthMode != OutlineWorld || !approxEq(faceMat.OutlineWidthFactor, 0.005, 1e-6) {
		t.Fatalf("unexpected MToon outline: mode=%v width=%v", faceMat.OutlineWidthMode, faceMat.OutlineWidthFactor)
	}
	if faceMat.BaseColorTexture != 0 || faceMat.MatCapTexture != 0 {
		t.Fatalf("unexpected MToon textures: base=%d matcap=%d", faceMat.BaseColorTexture, faceMat.MatCapTexture)
	}

	// 3. Humanoid & HeadPosition
	headPos, ok := model.HeadPosition()
	if !ok || !vec3ApproxEq(headPos, Vec3{0, 1.65, 0}, 1e-5) {
		t.Fatalf("HeadPosition = %v (ok=%v), want (0,1.65,0)", headPos, ok)
	}
	model.Humanoid.SetHipsTranslation(Vec3{0, 0.5, 0})
	model.Update(0)
	headPos2, _ := model.HeadPosition()
	if !vec3ApproxEq(headPos2, Vec3{0, 2.15, 0}, 1e-5) {
		t.Fatalf("HeadPosition after hips +0.5Y = %v, want (0,2.15,0)", headPos2)
	}
	model.Humanoid.ResetPose()
	model.Update(0)

	// 4. Expressions: morph deformation, overrideBlink=block, overrideMouth=blend, isBinary
	baseY := model.DrawCalls()[0].Positions[0][1]
	model.Expressions.SetValue(ExpressionHappy, 1.0)
	model.Expressions.SetValue(ExpressionBlink, 1.0) // should be blocked by happy!
	model.Update(0)
	if got := model.Expressions.EffectiveValue(ExpressionBlink); got != 0 {
		t.Fatalf("blink should be blocked by happy, got effective=%v", got)
	}
	morphedY := model.DrawCalls()[0].Positions[0][1]
	if !approxEq(morphedY-baseY, 0.1, 1e-4) {
		t.Fatalf("happy morph delta Y = %v, want 0.1", morphedY-baseY)
	}

	// Blend override: relaxed(0.5) has overrideMouth=blend -> aa(1.0) becomes 0.5
	model.Expressions.Reset()
	model.Expressions.SetValue(ExpressionRelaxed, 0.5)
	model.Expressions.SetValue(ExpressionAa, 1.0)
	model.Update(0)
	if got := model.Expressions.EffectiveValue(ExpressionAa); !approxEq(got, 0.5, 1e-5) {
		t.Fatalf("aa effective with relaxed(0.5) blend override = %v, want 0.5", got)
	}

	// Binary expression: wink(0.4) -> 0, wink(0.6) -> 1
	model.Expressions.Reset()
	model.Expressions.SetValue("wink", 0.4)
	model.Update(0)
	if got := model.Expressions.EffectiveValue("wink"); got != 0 {
		t.Fatalf("binary wink(0.4) = %v, want 0", got)
	}
	model.Expressions.SetValue("wink", 0.6)
	model.Update(0)
	if got := model.Expressions.EffectiveValue("wink"); got != 1 {
		t.Fatalf("binary wink(0.6) = %v, want 1", got)
	}
	model.Expressions.Reset()

	// 5. LookAt (Bone mode)
	// Target to avatar's left (+X) and up (+Y) in front (+Z)
	model.LookAt.SetTarget(Vec3{1.0, 2.7, 1.0})
	model.Update(0)
	yaw, pitch := model.LookAt.YawPitch()
	if yaw <= 30 || pitch <= 20 {
		t.Fatalf("expected positive yaw & pitch looking left-up, got yaw=%v pitch=%v", yaw, pitch)
	}
	leftEyeNode := model.Humanoid.BoneNode(BoneLeftEye)
	_, eyeRot, _ := Mat4Decompose(model.NodeWorldMatrix(leftEyeNode))
	eyeFwd := eyeRot.RotateVec3(Vec3{0, 0, 1})
	if eyeFwd.X <= 0 || eyeFwd.Y <= 0 {
		t.Fatalf("left eye should rotate toward +X,+Y; got fwd=%v", eyeFwd)
	}
	model.LookAt.ClearTarget()

	// 6. Node Constraints (Rotation, Roll, Aim)
	// Rotate LeftUpperArm (node 7) by 60 deg around Z and 30 deg around X
	armRot := QuatFromAxisAngle(Vec3{1, 0, 0}, math.Pi/6).Mul(QuatFromAxisAngle(Vec3{0, 0, 1}, math.Pi/3))
	model.Humanoid.SetNormalizedRotation(BoneLeftUpperArm, armRot)
	model.Update(0)

	// Node 10: Rotation constraint (weight 0.5) -> localRot should be Slerp(I, armRot, 0.5)
	expectedHalf := QuatIdentity().Slerp(armRot, 0.5)
	if dot := float32(math.Abs(float64(model.nodes[10].localRot.Dot(expectedHalf)))); dot < 0.999 {
		t.Fatalf("Rotation constraint mismatch: got %v want %v", model.nodes[10].localRot, expectedHalf)
	}

	// Node 12: Roll constraint around Z -> twist around Z preserves +Z axis!
	rollZ := model.nodes[12].localRot.RotateVec3(Vec3{0, 0, 1})
	if !vec3ApproxEq(rollZ, Vec3{0, 0, 1}, 1e-4) {
		t.Fatalf("Roll constraint around Z should preserve +Z axis, got %v", rollZ)
	}

	// Node 13: Aim constraint at (1, 1.65, 0) aiming +Z toward Head at (0, 1.65, 0) -> should point along -X!
	_, aimWorldRot, _ := Mat4Decompose(model.NodeWorldMatrix(13))
	aimFwd := aimWorldRot.RotateVec3(Vec3{0, 0, 1})
	if !vec3ApproxEq(aimFwd, Vec3{-1, 0, 0}, 1e-4) {
		t.Fatalf("Aim constraint +Z = %v, want (-1,0,0)", aimFwd)
	}
	model.Humanoid.ResetPose()

	// 7. SpringBone physics: step with normal dt, verify stability on huge dt, verify Reset
	if model.SpringBone.JointCount() != 1 || model.SpringBone.ColliderCount() != 2 {
		t.Fatalf("unexpected spring counts: joints=%d colliders=%d",
			model.SpringBone.JointCount(), model.SpringBone.ColliderCount())
	}
	restTip := Mat4Translation(model.NodeWorldMatrix(11))
	// Shake head sideways so hair trails behind
	model.Humanoid.SetNormalizedRotation(BoneHead, QuatFromAxisAngle(Vec3{0, 0, 1}, 0.5))
	for i := 0; i < 10; i++ {
		model.Update(1.0 / 60.0)
	}
	// Lag spike test: dt = 5.0 must be clamped and never produce NaN/Inf
	model.Update(5.0)
	movedTip := Mat4Translation(model.NodeWorldMatrix(11))
	if math.IsNaN(float64(movedTip.X)) || math.IsInf(float64(movedTip.X), 0) {
		t.Fatalf("SpringBone exploded on large dt: %v", movedTip)
	}
	// ResetPose + SpringBone.Reset returns tip to rest pose
	model.Humanoid.ResetPose()
	model.Update(0)
	model.SpringBone.Reset()
	model.Update(0)
	resetTip := Mat4Translation(model.NodeWorldMatrix(11))
	if !vec3ApproxEq(resetTip, restTip, 1e-3) {
		t.Fatalf("SpringBone Reset tip = %v, want %v", resetTip, restTip)
	}

	// 8. DrawCall sorting: 4 MToon buckets (OPAQUE -> MASK -> BLEND+ZWrite -> BLEND),
	// with outlines paired inside their own material bucket.
	dcs := model.DrawCalls()
	// Expected 5 draw calls: Face OPAQUE, Face OPAQUE OUTLINE, Props MASK, Props BlendNear, Props BlendFar
	if len(dcs) != 5 {
		t.Fatalf("expected 5 draw calls, got %d", len(dcs))
	}
	if dcs[0].Material.AlphaMode != AlphaOpaque || dcs[0].IsOutline {
		t.Fatalf("dc[0] should be OPAQUE, got mode=%v outline=%v", dcs[0].Material.AlphaMode, dcs[0].IsOutline)
	}
	if dcs[1].Material.AlphaMode != AlphaOpaque || !dcs[1].IsOutline {
		t.Fatalf("dc[1] should be OPAQUE OUTLINE, got mode=%v outline=%v", dcs[1].Material.AlphaMode, dcs[1].IsOutline)
	}
	if dcs[2].Material.AlphaMode != AlphaMask || dcs[2].IsOutline {
		t.Fatalf("dc[2] should be MASK, got mode=%v outline=%v", dcs[2].Material.AlphaMode, dcs[2].IsOutline)
	}
	if dcs[3].Material.AlphaMode != AlphaBlend || dcs[4].Material.AlphaMode != AlphaBlend {
		t.Fatalf("dc[3..4] should be BLEND")
	}

	// SortTransparent from camera at (0, 0.5, 5): BlendFar (z=-2, dist=7) must come before BlendNear (z=1, dist=4)
	model.SortTransparent(Vec3{0, 0.5, 5})
	dcs = model.DrawCalls()
	if dcs[3].Material.Name != "BlendFar" || dcs[4].Material.Name != "BlendNear" {
		t.Fatalf("SortTransparent back-to-front failed: got %s then %s", dcs[3].Material.Name, dcs[4].Material.Name)
	}

	// SortTransparentWithForward from camera at (0, 0.5, 5) looking down -Z must match.
	model.SortTransparentWithForward(Vec3{0, 0.5, 5}, Vec3{0, 0, -1})
	dcs = model.DrawCalls()
	if dcs[3].Material.Name != "BlendFar" || dcs[4].Material.Name != "BlendNear" {
		t.Fatalf("SortTransparentWithForward failed: got %s then %s", dcs[3].Material.Name, dcs[4].Material.Name)
	}

	// 9. Zero-alloc check on steady-state Update(dt)
	allocs := testing.AllocsPerRun(20, func() {
		model.Update(1.0 / 60.0)
	})
	if allocs != 0 {
		t.Fatalf("Model.Update allocated %v times per frame, want 0", allocs)
	}
}

func TestVRM0NormalizationAndMapping(t *testing.T) {
	glb := buildTestVRM0GLB(t)
	model, err := LoadBytes(glb)
	if err != nil {
		t.Fatalf("LoadBytes VRM0 failed: %v", err)
	}

	if model.Meta.SpecVersion != SpecVRM0 {
		t.Fatalf("SpecVersion = %v, want SpecVRM0", model.Meta.SpecVersion)
	}
	if model.Meta.Name != "TestAvatarVRM0" || len(model.Meta.Authors) != 1 || model.Meta.Authors[0] != "LegacyAuthor" {
		t.Fatalf("unexpected VRM0 meta: %+v", model.Meta)
	}
	if model.Meta.Thumbnail == nil {
		t.Fatal("expected VRM0 thumbnail RGBA")
	}

	// Coordinate normalization: raw vertex at (0, 1.5, -0.5) with normal (0, 0, -1)
	// must become (0, 1.5, +0.5) with normal (0, 0, +1) after Y-180 normalization!
	dc := model.DrawCalls()[0]
	v0 := Vec3{dc.Positions[0][0], dc.Positions[0][1], dc.Positions[0][2]}
	n0 := Vec3{dc.Normals[0][0], dc.Normals[0][1], dc.Normals[0][2]}
	if !vec3ApproxEq(v0, Vec3{0, 1.5, 0.5}, 1e-4) {
		t.Fatalf("VRM0 normalized pos = %v, want (0, 1.5, 0.5)", v0)
	}
	if !vec3ApproxEq(n0, Vec3{0, 0, 1}, 1e-4) {
		t.Fatalf("VRM0 normalized normal = %v, want (0, 0, 1)", n0)
	}

	// Thumb bone mapping: leftThumbProximal -> BoneLeftThumbMetacarpal, leftThumbIntermediate -> BoneLeftThumbProximal
	if model.Humanoid.BoneNode(BoneLeftThumbMetacarpal) != 2 {
		t.Fatalf("BoneLeftThumbMetacarpal = %d, want 2", model.Humanoid.BoneNode(BoneLeftThumbMetacarpal))
	}
	if model.Humanoid.BoneNode(BoneLeftThumbProximal) != 3 {
		t.Fatalf("BoneLeftThumbProximal = %d, want 3", model.Humanoid.BoneNode(BoneLeftThumbProximal))
	}

	// VRM0 blendShapeMaster: joy (weight 100) -> happy (weight 1.0)
	model.Expressions.SetValue(ExpressionHappy, 1.0)
	model.Update(0)
	if !approxEq(model.DrawCalls()[0].Positions[0][1], 1.7, 1e-4) {
		t.Fatalf("VRM0 joy->happy morph Y = %v, want 1.7", model.DrawCalls()[0].Positions[0][1])
	}
	model.Expressions.Reset()

	// VRM0 LookAt expression mode (BlendShape)
	if model.LookAt.Type != LookAtTypeExpression {
		t.Fatalf("LookAt.Type = %v, want LookAtTypeExpression", model.LookAt.Type)
	}
	model.LookAt.SetTarget(Vec3{1.0, 1.55, 1.0}) // +X is avatar's left in normalized space
	model.Update(0)
	if got := model.Expressions.EffectiveValue(ExpressionLookLeft); got <= 0.5 {
		t.Fatalf("VRM0 LookAt expression lookLeft = %v, want > 0.5", got)
	}

	// VRM0 MToon material migration
	mat := model.Materials()[0]
	if mat.OutlineWidthMode != OutlineWorld || !approxEq(mat.OutlineWidthFactor, 0.005, 1e-6) {
		t.Fatalf("VRM0 outline width migration failed: mode=%v width=%v", mat.OutlineWidthMode, mat.OutlineWidthFactor)
	}
	if !mat.DoubleSided {
		t.Fatal("VRM0 _CullMode=0 should set DoubleSided=true")
	}
	if !approxEq(mat.UVOffset[0], 0.1, 1e-5) || !approxEq(mat.UVScale[0], 2.0, 1e-5) {
		t.Fatalf("VRM0 UV transform mismatch: offset=%v scale=%v", mat.UVOffset, mat.UVScale)
	}

	// VRM0 SpringBone (with 'stiffiness' typo): Hair0->Hair1 plus virtual leaf segment on Hair1
	if model.SpringBone.JointCount() != 2 || model.SpringBone.ColliderCount() != 1 {
		t.Fatalf("VRM0 spring bones mismatch: joints=%d colliders=%d",
			model.SpringBone.JointCount(), model.SpringBone.ColliderCount())
	}
}

func TestPlainGLBAndPlainAnimation(t *testing.T) {
	glb := buildTestPlainGLB(t)
	model, err := LoadBytes(glb)
	if err != nil {
		t.Fatalf("LoadBytes plain GLB failed: %v", err)
	}
	if model.Meta.SpecVersion != SpecGLTF || model.Meta.Name != "PlainBox" {
		t.Fatalf("unexpected plain GLB meta: %+v", model.Meta)
	}
	dcs := model.DrawCalls()
	if len(dcs) != 1 {
		t.Fatalf("expected 1 draw call, got %d", len(dcs))
	}
	// Triangle strip of 4 verts -> 2 triangles (6 indices)
	if len(dcs[0].Indices) != 6 {
		t.Fatalf("expected 6 triangle indices from strip, got %d", len(dcs[0].Indices))
	}
	// Auto-generated normal should point along +Z
	n0 := Vec3{dcs[0].Normals[0][0], dcs[0].Normals[0][1], dcs[0].Normals[0][2]}
	if !vec3ApproxEq(n0, Vec3{0, 0, 1}, 1e-4) {
		t.Fatalf("generated normal = %v, want (0,0,1)", n0)
	}
	// Normalized uint8 COLOR_0
	if len(dcs[0].Colors) != 4 || !approxEq(dcs[0].Colors[0][0], 1.0, 1e-4) {
		t.Fatalf("unexpected COLOR_0: %v", dcs[0].Colors)
	}

	// Plain glTF node animation
	animGLB := buildTestPlainAnimGLB(t)
	clip, err := LoadAnimationBytes(animGLB)
	if err != nil {
		t.Fatalf("LoadAnimationBytes plain failed: %v", err)
	}
	if clip.IsVRMA {
		t.Fatal("plain glTF animation should not be marked IsVRMA")
	}
	player := NewAnimationPlayer()
	player.SetLoop(false)
	player.Play(clip)
	player.Update(model, 0.5)
	model.Update(0)
	// BoxNode interpolated from (1,2,3) to (5,2,3) at t=0.5 -> (3,2,3)
	p0 := Vec3{model.DrawCalls()[0].Positions[0][0], model.DrawCalls()[0].Positions[0][1], model.DrawCalls()[0].Positions[0][2]}
	if !vec3ApproxEq(p0, Vec3{3, 2, 3}, 1e-4) {
		t.Fatalf("plain anim vertex0 = %v, want (3,2,3)", p0)
	}
}

func TestVRMAAnimationAndCrossFade(t *testing.T) {
	vrm1Model, err := LoadBytes(buildTestVRM1GLB(t))
	if err != nil {
		t.Fatalf("Load VRM1: %v", err)
	}
	vrm0Model, err := LoadBytes(buildTestVRM0GLB(t))
	if err != nil {
		t.Fatalf("Load VRM0: %v", err)
	}

	targetRot := QuatFromAxisAngle(Vec3{0, 1, 0}, math.Pi/2)
	clipA, err := LoadAnimationBytes(buildTestVRMAGLB(t, targetRot, Vec3{0, 0.4, 0}, 1.0, "LINEAR"))
	if err != nil {
		t.Fatalf("LoadAnimationBytes VRMA LINEAR: %v", err)
	}
	if !clipA.IsVRMA || !approxEq(clipA.Duration, 1.0, 1e-5) {
		t.Fatalf("unexpected VRMA clip metadata: IsVRMA=%v Duration=%v", clipA.IsVRMA, clipA.Duration)
	}

	// Test CUBICSPLINE and STEP parsing & sampling too
	clipCubic, err := LoadAnimationBytes(buildTestVRMAGLB(t, targetRot, Vec3{0, 0.4, 0}, 1.0, "CUBICSPLINE"))
	if err != nil {
		t.Fatalf("LoadAnimationBytes VRMA CUBICSPLINE: %v", err)
	}
	clipStep, err := LoadAnimationBytes(buildTestVRMAGLB(t, targetRot, Vec3{0, 0.4, 0}, 1.0, "STEP"))
	if err != nil {
		t.Fatalf("LoadAnimationBytes VRMA STEP: %v", err)
	}

	// Apply clipA at t=0.5 to VRM1 model (hipsHeight=1.0 vs anim hipsHeight=2.0 -> 0.5x scale on hips delta!)
	// At t=0.5: hips delta in anim = (0, 0.2, 0), scaled by 1.0/2.0 = (0, 0.1, 0).
	player := NewAnimationPlayer()
	player.SetLoop(false)
	player.Play(clipA)
	player.Update(vrm1Model, 0.5)
	vrm1Model.Update(0)

	if !vec3ApproxEq(vrm1Model.Humanoid.HipsTranslation(), Vec3{0, 0.1, 0}, 1e-4) {
		t.Fatalf("VRMA retargeted hips translation = %v, want (0, 0.1, 0)", vrm1Model.Humanoid.HipsTranslation())
	}
	if !approxEq(vrm1Model.Expressions.Value(ExpressionHappy), 0.5, 1e-4) {
		t.Fatalf("VRMA expression happy at t=0.5 = %v, want 0.5", vrm1Model.Expressions.Value(ExpressionHappy))
	}

	// Verify VRM 0.x and VRM 1.0 produce the exact same normalized head rotation!
	player0 := NewAnimationPlayer()
	player0.SetLoop(false)
	player0.Play(clipA)
	player0.Update(vrm0Model, 1.0)
	vrm0Model.Update(0)

	player.Update(vrm1Model, 0.5) // reaches t=1.0
	vrm1Model.Update(0)

	q0 := vrm0Model.Humanoid.NormalizedRotation(BoneHead)
	q1 := vrm1Model.Humanoid.NormalizedRotation(BoneHead)
	if math.Abs(float64(q0.Dot(q1))) < 0.9999 {
		t.Fatalf("VRM0 vs VRM1 head rotation mismatch: vrm0=%v vrm1=%v", q0, q1)
	}

	// Test STEP at t=0.5 stays at keyframe 0 (happy=0)
	playerStep := NewAnimationPlayer()
	playerStep.SetLoop(false)
	playerStep.Play(clipStep)
	playerStep.Update(vrm1Model, 0.5)
	if got := vrm1Model.Expressions.Value(ExpressionHappy); got != 0 {
		t.Fatalf("STEP at t=0.5 happy = %v, want 0", got)
	}

	// Test CUBICSPLINE at t=0.5 reaches midpoint 0.5 (zero tangents Hermite midpoint = 0.5)
	playerCubic := NewAnimationPlayer()
	playerCubic.SetLoop(false)
	playerCubic.Play(clipCubic)
	playerCubic.Update(vrm1Model, 0.5)
	if got := vrm1Model.Expressions.Value(ExpressionHappy); !approxEq(got, 0.5, 1e-4) {
		t.Fatalf("CUBICSPLINE at t=0.5 happy = %v, want 0.5", got)
	}

	// Test CrossFade between clipA (happy=1 at t=1) and clipB (happy=0 at t=0)
	clipB, err := LoadAnimationBytes(buildTestVRMAGLB(t, QuatIdentity(), Vec3{}, 0.0, "LINEAR"))
	if err != nil {
		t.Fatalf("Load clipB: %v", err)
	}
	playerCF := NewAnimationPlayer()
	playerCF.SetLoop(false)
	playerCF.Play(clipA)
	playerCF.Update(vrm1Model, 1.0) // happy=1.0
	playerCF.CrossFade(clipB, 1.0)
	playerCF.Update(vrm1Model, 0.5) // 50% crossfade -> happy ~ 0.5
	if got := vrm1Model.Expressions.Value(ExpressionHappy); !approxEq(got, 0.5, 1e-3) {
		t.Fatalf("CrossFade midpoint happy = %v, want 0.5", got)
	}
}

func TestIdleController(t *testing.T) {
	model, err := LoadBytes(buildTestVRM1GLB(t))
	if err != nil {
		t.Fatalf("Load VRM1: %v", err)
	}

	model.SetAutoIdle(true)
	model.Idle.SetSeed(42)
	model.Idle.BlinkIntervalMin = 0.2
	model.Idle.BlinkIntervalMax = 0.3
	model.Idle.BlinkDuration = 0.1

	sawBlink := false
	sawBreath := false
	sawHeadSway := false

	for i := 0; i < 60; i++ {
		model.Update(1.0 / 60.0)
		if model.Expressions.Value(ExpressionBlink) > 0.1 {
			sawBlink = true
		}
		if model.Humanoid.NormalizedRotation(BoneChest) != QuatIdentity() {
			sawBreath = true
		}
		if model.Humanoid.NormalizedRotation(BoneHead) != QuatIdentity() {
			sawHeadSway = true
		}
	}

	if !sawBlink || !sawBreath || !sawHeadSway {
		t.Fatalf("IdleController missing effects: blink=%v breath=%v sway=%v", sawBlink, sawBreath, sawHeadSway)
	}
}

func TestMalformedGLBValidation(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"short", []byte("glTF")},
		{"bad_magic", []byte("NOPE\x02\x00\x00\x00\x0c\x00\x00\x00")},
		{"bad_version", []byte("glTF\x01\x00\x00\x00\x0c\x00\x00\x00")},
		{"length_overflow", func() []byte {
			b := make([]byte, 12)
			binary.LittleEndian.PutUint32(b[0:], glbMagic)
			binary.LittleEndian.PutUint32(b[4:], 2)
			binary.LittleEndian.PutUint32(b[8:], 999999)
			return b
		}()},
		{"missing_json", func() []byte {
			b := make([]byte, 12)
			binary.LittleEndian.PutUint32(b[0:], glbMagic)
			binary.LittleEndian.PutUint32(b[4:], 2)
			binary.LittleEndian.PutUint32(b[8:], 12)
			return b
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadBytes(tc.data); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestNormalMatrixRotationAndScale(t *testing.T) {
	// 90-degree Y rotation + non-uniform scale (2, 1, 0.5).
	// Column-major inverse-transpose must rotate (1,0,0) -> (0,0,-1), NOT (0,0,+1) (which transposed cofactors produced).
	rotY90 := QuatFromAxisAngle(Vec3{0, 1, 0}, float32(math.Pi/2))
	m := Mat4TRS(Vec3{3, -2, 5}, rotY90, Vec3{2, 1, 0.5})
	nm := normalMatrix3x3(m)

	n := Mat4TransformDir(nm, Vec3{1, 0, 0}).Normalize()
	want := Vec3{0, 0, -1}
	if !vec3ApproxEq(n, want, 1e-5) {
		t.Fatalf("normalMatrix3x3(rotY90*scale) * (1,0,0) = %v, want %v", n, want)
	}

	// Diagonal normal under pure non-uniform scale (2, 0.5, 1) -> (0.5, 2, 0) normalized.
	ms := Mat4TRS(Vec3{}, QuatIdentity(), Vec3{2, 0.5, 1})
	nms := normalMatrix3x3(ms)
	ns := Mat4TransformDir(nms, Vec3{1, 1, 0}.Normalize()).Normalize()
	wantS := Vec3{0.5, 2, 0}.Normalize()
	if !vec3ApproxEq(ns, wantS, 1e-5) {
		t.Fatalf("normalMatrix3x3(scale) * (1,1,0) = %v, want %v", ns, wantS)
	}
}

func TestMirroredDrawCallFlagAndZWriteBucket(t *testing.T) {
	b := &glbBuilder{}
	posAcc := b.addFloat32Accessor([]float32{
		0, 0, 0,
		1, 0, 0,
		0, 1, 0,
	}, "VEC3")
	normAcc := b.addFloat32Accessor([]float32{
		0, 0, 1,
		0, 0, 1,
		0, 0, 1,
	}, "VEC3")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2}, "SCALAR", false)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 1}}},
		"nodes": []map[string]any{
			{
				"name":  "MirroredBlend",
				"mesh":  0,
				"scale": []float32{-1, 1, 1},
			},
			{
				"name": "ZWriteBlend",
				"mesh": 1,
			},
		},
		"meshes": []map[string]any{
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc}, "indices": idxAcc, "material": 0}}},
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": posAcc, "NORMAL": normAcc}, "indices": idxAcc, "material": 1}}},
		},
		"materials": []map[string]any{
			{"name": "PlainBlend", "alphaMode": "BLEND"},
			{
				"name":      "ZWriteBlendMat",
				"alphaMode": "BLEND",
				"extensions": map[string]any{
					"VRMC_materials_mtoon": map[string]any{
						"specVersion":           "1.0",
						"transparentWithZWrite": true,
					},
				},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	dcs := model.DrawCalls()
	if len(dcs) != 2 {
		t.Fatalf("expected 2 draw calls, got %d", len(dcs))
	}
	// Bucket 2 (BLEND+TransparentWithZWrite) must precede Bucket 3 (plain BLEND).
	if dcs[0].Material.Name != "ZWriteBlendMat" || dcs[0].Mirrored {
		t.Fatalf("dc[0] = (%s, mirrored=%v), want (ZWriteBlendMat, false)", dcs[0].Material.Name, dcs[0].Mirrored)
	}
	if dcs[1].Material.Name != "PlainBlend" || !dcs[1].Mirrored {
		t.Fatalf("dc[1] = (%s, mirrored=%v), want (PlainBlend, true)", dcs[1].Material.Name, dcs[1].Mirrored)
	}
}

func TestSingleSkinFirstPersonAutoTriangleFiltering(t *testing.T) {
	b := &glbBuilder{}
	// Two triangles in one skinned primitive:
	// - Triangle 0 (verts 0,1,2) weighted to Body joint (joint 0 -> node 0)
	// - Triangle 1 (verts 3,4,5) weighted to Head joint (joint 1 -> node 1)
	posAcc := b.addFloat32Accessor([]float32{
		0, 0, 0, 1, 0, 0, 0, 1, 0,
		0, 1.5, 0, 0.5, 1.5, 0, 0, 2, 0,
	}, "VEC3")
	normAcc := b.addFloat32Accessor([]float32{
		0, 0, 1, 0, 0, 1, 0, 0, 1,
		0, 0, 1, 0, 0, 1, 0, 0, 1,
	}, "VEC3")
	jointsAcc := b.addUint16Accessor([]uint16{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0,
	}, "VEC4", false)
	weightsAcc := b.addFloat32Accessor([]float32{
		1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0,
		1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0,
	}, "VEC4")
	idxAcc := b.addUint16Accessor([]uint16{0, 1, 2, 3, 4, 5}, "SCALAR", false)
	id := Mat4Identity()
	ibmAcc := b.addFloat32Accessor(append(id[:], id[:]...), "MAT4")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 2}}},
		"nodes": []map[string]any{
			{"name": "Hips", "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 1.5, 0}},
			{"name": "CombinedAvatar", "mesh": 0, "skin": 0},
		},
		"skins": []map[string]any{
			{"joints": []int{0, 1}, "inverseBindMatrices": ibmAcc},
		},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION": posAcc, "NORMAL": normAcc,
							"JOINTS_0": jointsAcc, "WEIGHTS_0": weightsAcc,
						},
						"indices": idxAcc,
					},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta":        map[string]any{"name": "SingleSkinFP"},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips": map[string]int{"node": 0},
						"head": map[string]int{"node": 1},
					},
				},
			},
		},
	}

	model, err := LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	if got := len(model.DrawCalls()[0].Indices); got != 6 {
		t.Fatalf("FirstPersonModeAll indices = %d, want 6", got)
	}

	model.SetFirstPersonMode(FirstPersonModeFirstPerson)
	model.Update(0)
	dcs := model.DrawCalls()
	if len(dcs) != 1 {
		t.Fatalf("FirstPersonModeFirstPerson draw calls = %d, want 1 (body kept)", len(dcs))
	}
	if len(dcs[0].Indices) != 3 || dcs[0].Indices[0] != 0 || dcs[0].Indices[1] != 1 || dcs[0].Indices[2] != 2 {
		t.Fatalf("FirstPersonModeFirstPerson indices = %v, want [0 1 2] (only body triangle)", dcs[0].Indices)
	}
}

func TestAccessorOverflowAndAllocBombRejected(t *testing.T) {
	// 1. uint64 overflow via huge byteStride on tiny buffer.
	b := &glbBuilder{}
	bv := b.addBufferView([]byte{0, 0, 0, 0})
	b.bufferViews[bv]["byteStride"] = int64(1) << 62
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": gltfComponentFloat,
		"count":         5,
		"type":          "VEC3",
	})
	rootOverflow := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"mesh": 0}},
		"meshes": []map[string]any{
			{"primitives": []map[string]any{{"attributes": map[string]int{"POSITION": 0}}}},
		},
	}
	if _, err := LoadBytes(b.build(t, rootOverflow)); err == nil {
		t.Fatalf("expected error for byteStride overflow")
	}

	// 2. Accessor allocation bomb without bufferView (count=6_000_000 x 12 VEC4 accessors > 512 MiB budget).
	b2 := &glbBuilder{}
	prims := make([]map[string]any, 0, 12)
	for i := 0; i < 12; i++ {
		b2.accessors = append(b2.accessors, map[string]any{
			"componentType": gltfComponentFloat,
			"count":         6_000_000,
			"type":          "VEC4",
		})
		prims = append(prims, map[string]any{
			"attributes": map[string]int{"POSITION": i},
		})
	}
	rootBomb := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"mesh": 0}},
		"meshes": []map[string]any{{"primitives": prims}},
	}
	if _, err := LoadBytes(b2.build(t, rootBomb)); err == nil {
		t.Fatalf("expected error for cumulative accessor allocation bomb")
	}
}

func FuzzLoadBytes(f *testing.F) {
	f.Add(buildTestVRM1GLB(f))
	f.Add(buildTestVRM0GLB(f))
	f.Add(buildTestPlainGLB(f))
	f.Add([]byte("glTF\x02\x00\x00\x00\x1c\x00\x00\x00\x08\x00\x00\x00JSON{}      "))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		model, err := LoadBytes(data)
		if err != nil {
			return
		}
		// Exercise per-frame update path on any successfully loaded fuzzed model to ensure zero panics.
		model.Update(1.0 / 60.0)
		model.SortTransparent(Vec3{0, 1, 3})
		_ = model.DrawCalls()
		_ = model.Bounds()
	})
}
