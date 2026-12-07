package vrmx

import (
	"testing"
)

func TestExpressionMaterialColorBindsAllTypes(t *testing.T) {
	base0 := *defaultMToonMaterial("face")
	base0.BaseColorFactor = [4]float32{0.8, 0.6, 0.4, 1.0}
	base0.EmissiveFactor = [3]float32{0.1, 0.2, 0.3}
	base0.ShadeColorFactor = [3]float32{0.5, 0.5, 0.5}
	base0.MatCapFactor = [3]float32{0.4, 0.4, 0.4}
	base0.ParametricRimColor = [3]float32{0.2, 0.2, 0.2}
	base0.OutlineColorFactor = [3]float32{0.0, 0.0, 0.0}

	base1 := *defaultMToonMaterial("untouched")
	base1.BaseColorFactor = [4]float32{0.3, 0.7, 0.9, 0.8}

	base := []MToonMaterial{base0, base1}
	dst := make([]MToonMaterial, len(base))

	em := newExpressionManager([]Expression{
		{
			Name: "allColors",
			MaterialColorBinds: []MaterialColorBind{
				{Material: 0, Type: MaterialColorBase, TargetValue: [4]float32{0.2, 1.0, 0.0, 0.4}},
				{Material: 0, Type: MaterialColorEmission, TargetValue: [4]float32{2.1, 0.0, 1.3, 1.0}},
				{Material: 0, Type: MaterialColorShade, TargetValue: [4]float32{0.9, 0.1, 0.3, 1.0}},
				{Material: 0, Type: MaterialColorMatCap, TargetValue: [4]float32{1.0, 0.0, 0.8, 1.0}},
				{Material: 0, Type: MaterialColorRim, TargetValue: [4]float32{0.6, 0.8, 1.0, 1.0}},
				{Material: 0, Type: MaterialColorOutline, TargetValue: [4]float32{1.0, 0.5, 0.25, 1.0}},
			},
		},
	})

	em.SetValue("allColors", 0.5)
	em.ApplyMaterials(base, dst)

	got := dst[0]
	wantBase := [4]float32{0.5, 0.8, 0.2, 0.7}
	for c := 0; c < 4; c++ {
		if !approxEq(got.BaseColorFactor[c], wantBase[c], 1e-5) {
			t.Fatalf("BaseColorFactor[%d] = %v, want %v", c, got.BaseColorFactor[c], wantBase[c])
		}
	}

	wantEmissive := [3]float32{1.1, 0.1, 0.8}
	for c := 0; c < 3; c++ {
		if !approxEq(got.EmissiveFactor[c], wantEmissive[c], 1e-5) {
			t.Fatalf("EmissiveFactor[%d] = %v, want %v", c, got.EmissiveFactor[c], wantEmissive[c])
		}
	}

	wantShade := [3]float32{0.7, 0.3, 0.4}
	for c := 0; c < 3; c++ {
		if !approxEq(got.ShadeColorFactor[c], wantShade[c], 1e-5) {
			t.Fatalf("ShadeColorFactor[%d] = %v, want %v", c, got.ShadeColorFactor[c], wantShade[c])
		}
	}

	wantMatCap := [3]float32{0.7, 0.2, 0.6}
	for c := 0; c < 3; c++ {
		if !approxEq(got.MatCapFactor[c], wantMatCap[c], 1e-5) {
			t.Fatalf("MatCapFactor[%d] = %v, want %v", c, got.MatCapFactor[c], wantMatCap[c])
		}
	}

	wantRim := [3]float32{0.4, 0.5, 0.6}
	for c := 0; c < 3; c++ {
		if !approxEq(got.ParametricRimColor[c], wantRim[c], 1e-5) {
			t.Fatalf("ParametricRimColor[%d] = %v, want %v", c, got.ParametricRimColor[c], wantRim[c])
		}
	}

	wantOutline := [3]float32{0.5, 0.25, 0.125}
	for c := 0; c < 3; c++ {
		if !approxEq(got.OutlineColorFactor[c], wantOutline[c], 1e-5) {
			t.Fatalf("OutlineColorFactor[%d] = %v, want %v", c, got.OutlineColorFactor[c], wantOutline[c])
		}
	}

	// Untouched material must remain identical to base.
	if dst[1] != base1 {
		t.Fatalf("untouched material modified: got %+v, want %+v", dst[1], base1)
	}

	// Zero heap allocations in steady state.
	em.evaluate(nil)
	allocs := testing.AllocsPerRun(100, func() {
		em.ApplyMaterials(base, dst)
	})
	if allocs != 0 {
		t.Fatalf("ApplyMaterials allocated %.1f times/op, want 0", allocs)
	}
}

func TestExpressionMaterialColorBlendingAndClamping(t *testing.T) {
	baseMat := *defaultMToonMaterial("face")
	baseMat.BaseColorFactor = [4]float32{0.5, 0.5, 0.5, 0.5}
	baseMat.EmissiveFactor = [3]float32{0.5, 0.5, 0.5}

	base := []MToonMaterial{baseMat}
	dst := make([]MToonMaterial, 1)

	em := newExpressionManager([]Expression{
		{
			Name: "exprA",
			MaterialColorBinds: []MaterialColorBind{
				// R: +0.5*1 = +0.5, G: -0.5*1 = -0.5, B: +0.5*1 = +0.5, A: +0.5*1 = +0.5
				{Material: 0, Type: MaterialColorBase, TargetValue: [4]float32{1.0, 0.0, 1.0, 1.0}},
				// Emissive HDR R: +2.0, G: -1.5 (negative target), B: +0.5
				{Material: 0, Type: MaterialColorEmission, TargetValue: [4]float32{2.5, -1.0, 1.0, 1.0}},
				// Invalid material index must be ignored safely.
				{Material: 99, Type: MaterialColorBase, TargetValue: [4]float32{0, 0, 0, 0}},
				{Material: -1, Type: MaterialColorBase, TargetValue: [4]float32{0, 0, 0, 0}},
			},
		},
		{
			Name: "exprB",
			MaterialColorBinds: []MaterialColorBind{
				// R: +0.5*1 = +0.5 -> total 1.5 -> clamped 1.0
				// G: -0.5*1 = -0.5 -> total -0.5 -> clamped 0.0
				// B: -0.3*1 = -0.3 -> total 0.5 + 0.5 - 0.3 = 0.7 (tests no premature clamping!)
				// A: +0.3*1 = +0.3 -> total 1.3 -> clamped 1.0
				{Material: 0, Type: MaterialColorBase, TargetValue: [4]float32{1.0, 0.0, 0.2, 0.8}},
				// Emissive HDR R: +1.0 -> total 3.5 (NOT clamped to 1.0!)
				// Emissive G: -0.5 -> total -1.5 -> clamped to 0.0
				{Material: 0, Type: MaterialColorEmission, TargetValue: [4]float32{1.5, 0.0, 0.5, 1.0}},
			},
		},
	})

	em.SetValue("exprA", 1.0)
	em.SetValue("exprB", 1.0)
	em.ApplyMaterials(base, dst)

	got := dst[0]
	if !approxEq(got.BaseColorFactor[0], 1.0, 1e-5) ||
		!approxEq(got.BaseColorFactor[1], 0.0, 1e-5) ||
		!approxEq(got.BaseColorFactor[2], 0.7, 1e-5) ||
		!approxEq(got.BaseColorFactor[3], 1.0, 1e-5) {
		t.Fatalf("blended BaseColorFactor = %v, want [1 0 0.7 1]", got.BaseColorFactor)
	}
	if !approxEq(got.EmissiveFactor[0], 3.5, 1e-5) ||
		!approxEq(got.EmissiveFactor[1], 0.0, 1e-5) ||
		!approxEq(got.EmissiveFactor[2], 1.0, 1e-5) {
		t.Fatalf("blended EmissiveFactor = %v, want [3.5 0 1]", got.EmissiveFactor)
	}
}

func TestExpressionMaterialOverrideInteraction(t *testing.T) {
	baseMat := *defaultMToonMaterial("eye")
	baseMat.BaseColorFactor = [4]float32{1, 1, 1, 1}
	baseMat.UVOffset = [2]float32{0, 0}

	base := []MToonMaterial{baseMat}
	dst := make([]MToonMaterial, 1)

	em := newExpressionManager([]Expression{
		{
			Name:          ExpressionHappy,
			OverrideBlink: OverrideBlock,
			OverrideMouth: OverrideBlend,
		},
		{
			Name: ExpressionBlink,
			MaterialColorBinds: []MaterialColorBind{
				{Material: 0, Type: MaterialColorBase, TargetValue: [4]float32{0, 0, 0, 1}},
			},
			TextureTransformBinds: []TextureTransformBind{
				{Material: 0, Scale: [2]float32{1, 1}, Offset: [2]float32{0.5, 0.25}},
			},
		},
		{
			Name: ExpressionAa,
			MaterialColorBinds: []MaterialColorBind{
				{Material: 0, Type: MaterialColorShade, TargetValue: [4]float32{0, 0, 0, 1}},
			},
		},
		{
			Name:     "binaryGlow",
			IsBinary: true,
			MaterialColorBinds: []MaterialColorBind{
				{Material: 0, Type: MaterialColorEmission, TargetValue: [4]float32{2, 2, 2, 1}},
			},
		},
	})

	// Happy at 0.4 blocks blink completely and blends mouth by (1 - 0.4) = 0.6.
	em.SetValue(ExpressionHappy, 0.4)
	em.SetValue(ExpressionBlink, 1.0)
	em.SetValue(ExpressionAa, 1.0)
	em.SetValue("binaryGlow", 0.49)
	em.ApplyMaterials(base, dst)

	if !approxEq(dst[0].BaseColorFactor[0], 1.0, 1e-5) {
		t.Fatalf("blink material color should be blocked, got R=%v", dst[0].BaseColorFactor[0])
	}
	if !approxEq(dst[0].UVOffset[0], 0.0, 1e-5) {
		t.Fatalf("blink texture transform should be blocked, got UVOffset=%v", dst[0].UVOffset)
	}
	// Shade base is 1.0, target is 0.0, effective weight of aa is 0.6 -> 1.0 + (0-1)*0.6 = 0.4.
	if !approxEq(dst[0].ShadeColorFactor[0], 0.4, 1e-5) {
		t.Fatalf("mouth blend ShadeColorFactor[0] = %v, want 0.4", dst[0].ShadeColorFactor[0])
	}
	// Binary expression at 0.49 snaps to 0.
	if !approxEq(dst[0].EmissiveFactor[0], 0.0, 1e-5) {
		t.Fatalf("binary expression at 0.49 should snap to 0, got Emissive=%v", dst[0].EmissiveFactor)
	}

	// Binary expression at 0.5 snaps to 0 (strictly > 0.5 per VRM 1.0 spec).
	em.SetValue("binaryGlow", 0.5)
	em.ApplyMaterials(base, dst)
	if !approxEq(dst[0].EmissiveFactor[0], 0.0, 1e-5) {
		t.Fatalf("binary expression at 0.5 should snap to 0, got Emissive=%v", dst[0].EmissiveFactor)
	}

	// Binary expression at 0.51 snaps to 1.0.
	em.SetValue("binaryGlow", 0.51)
	em.ApplyMaterials(base, dst)
	if !approxEq(dst[0].EmissiveFactor[0], 2.0, 1e-5) {
		t.Fatalf("binary expression at 0.51 should snap to 1, got Emissive=%v", dst[0].EmissiveFactor)
	}

	// Binary target receiving blend override must remain strictly binary (0 or 1).
	emBin := newExpressionManager([]Expression{
		{Name: ExpressionHappy, OverrideBlink: OverrideBlend},
		{Name: ExpressionBlink, IsBinary: true},
	})
	emBin.SetValue(ExpressionBlink, 1.0)
	emBin.SetValue(ExpressionHappy, 0.3) // blinkMul = 0.7 -> 1.0 * 0.7 = 0.7 > 0.5 -> 1.0
	emBin.evaluateWeights()
	if got := emBin.EffectiveValue(ExpressionBlink); got != 1.0 {
		t.Fatalf("binary blink(1.0) with blend(0.3) = %v, want 1.0", got)
	}
	emBin.SetValue(ExpressionHappy, 0.5) // blinkMul = 0.5 -> 1.0 * 0.5 = 0.5 (not > 0.5) -> 0.0
	emBin.evaluateWeights()
	if got := emBin.EffectiveValue(ExpressionBlink); got != 0.0 {
		t.Fatalf("binary blink(1.0) with blend(0.5) = %v, want 0.0", got)
	}
	emBin.SetValue(ExpressionBlink, 0.6)
	emBin.SetValue(ExpressionHappy, 0.3) // 0.6 * 0.7 = 0.42 <= 0.5 -> 0.0
	emBin.evaluateWeights()
	if got := emBin.EffectiveValue(ExpressionBlink); got != 0.0 {
		t.Fatalf("binary blink(0.6) with blend(0.3) = %v, want 0.0", got)
	}
}

func TestExpressionMaterialTextureTransformAndVRM0Parsing(t *testing.T) {
	// Test VRM 1.0 JSON bind parsers.
	v1Colors := parseVRM1MaterialColorBinds([]vrm1MaterialColorBindJSON{
		{Material: 0, Type: "color", TargetValue: []float32{0.2, 0.3, 0.4, 0.5}},
		{Material: 1, Type: "matcapColor", TargetValue: []float32{0.9, 0.8, 0.7}},
		{Material: 0, Type: "unknownType", TargetValue: []float32{1, 1, 1, 1}},
		{Material: -1, Type: "color", TargetValue: []float32{1, 1, 1, 1}},
	})
	if len(v1Colors) != 2 {
		t.Fatalf("parseVRM1MaterialColorBinds len = %d, want 2", len(v1Colors))
	}
	if v1Colors[1].Type != MaterialColorMatCap || !approxEq(v1Colors[1].TargetValue[3], 1.0, 1e-5) {
		t.Fatalf("unexpected v1Colors[1]: %+v", v1Colors[1])
	}

	v1Tex := parseVRM1TextureTransformBinds([]vrm1TextureTransformBindJSON{
		{Material: 0, Scale: []float32{2.0, 0.5}, Offset: []float32{0.25, -0.5}},
		{Material: 1}, // defaults: scale=[1,1], offset=[0,0]
		{Material: -1, Scale: []float32{2, 2}},
	})
	if len(v1Tex) != 2 {
		t.Fatalf("parseVRM1TextureTransformBinds len = %d, want 2", len(v1Tex))
	}
	if v1Tex[1].Scale != [2]float32{1, 1} || v1Tex[1].Offset != [2]float32{0, 0} {
		t.Fatalf("expected default scale [1,1] offset [0,0], got %+v", v1Tex[1])
	}

	// Test VRM 0.x materialValues parser (sRGB->linear colors, _MainTex_ST V-flip, _MainTex_ST_S, _MainTex_ST_T).
	matByName := map[string]int{"Face": 0, "Eye": 1}
	v0Colors, v0Tex := parseVRM0MaterialValueBinds(matByName, []VRM0MaterialValueBind{
		{MaterialName: "Face", PropertyName: "_Color", TargetValue: []float32{1, 0.5, 0.5, 0.9}},
		{MaterialName: "Face", PropertyName: "_ShadeColor", TargetValue: []float32{0.8, 0.2, 0.2, 1}},
		{MaterialName: "Face", PropertyName: "_EmissionColor", TargetValue: []float32{1.5, 0, 0, 1}},
		{MaterialName: "Face", PropertyName: "_RimColor", TargetValue: []float32{0, 1, 0, 1}},
		{MaterialName: "Face", PropertyName: "_OutlineColor", TargetValue: []float32{0, 0, 1, 1}},
		{MaterialName: "Eye", PropertyName: "_MainTex_ST", TargetValue: []float32{0.5, 2.0, 0.25, 0.75}},
		{MaterialName: "Missing", PropertyName: "_Color", TargetValue: []float32{1, 1, 1, 1}},
		{MaterialName: "Face", PropertyName: "_UnknownProp", TargetValue: []float32{1, 1, 1, 1}},
	})
	if len(v0Colors) != 5 {
		t.Fatalf("parseVRM0MaterialValueBinds color binds = %d, want 5", len(v0Colors))
	}
	if !approxEq(v0Colors[0].TargetValue[1], SRGBToLinear(0.5), 1e-5) || !approxEq(v0Colors[0].TargetValue[3], 0.9, 1e-5) {
		t.Fatalf("VRM0 _Color sRGB->linear mismatch: got %v", v0Colors[0].TargetValue)
	}
	if !approxEq(v0Colors[2].TargetValue[0], SRGBToLinear(1.5), 1e-5) {
		t.Fatalf("VRM0 _EmissionColor HDR sRGB->linear mismatch: got %v", v0Colors[2].TargetValue)
	}
	if len(v0Tex) != 1 {
		t.Fatalf("parseVRM0MaterialValueBinds tex binds = %d, want 1", len(v0Tex))
	}
	// _MainTex_ST V-offset converted to glTF: 1 - scaleY(2.0) - offsetY(0.75) = -1.75
	if v0Tex[0].Material != 1 || v0Tex[0].Scale != [2]float32{0.5, 2.0} || !approxEq(v0Tex[0].Offset[0], 0.25, 1e-5) || !approxEq(v0Tex[0].Offset[1], -1.75, 1e-5) {
		t.Fatalf("unexpected _MainTex_ST bind: %+v", v0Tex[0])
	}

	// Test _MainTex_ST_S and _MainTex_ST_T single-axis UV binds preserve the orthogonal axis.
	_, stSingle := parseVRM0MaterialValueBinds(matByName, []VRM0MaterialValueBind{
		{MaterialName: "Eye", PropertyName: "_MainTex_ST_S", TargetValue: []float32{0.5, 9.0, 0.3, 9.0}},
		{MaterialName: "Eye", PropertyName: "_MainTex_ST_T", TargetValue: []float32{9.0, 0.5, 9.0, 0.25}},
	})
	if len(stSingle) != 2 {
		t.Fatalf("expected 2 _MainTex_ST_S/T binds, got %d", len(stSingle))
	}
	baseEye := *defaultMToonMaterial("Eye")
	baseEye.UVScale = [2]float32{1.0, 1.0}
	baseEye.UVOffset = [2]float32{0.1, 0.2}
	base := []MToonMaterial{*defaultMToonMaterial("Face"), baseEye}
	dst := make([]MToonMaterial, 2)

	emSingle := newExpressionManager([]Expression{
		{Name: "onlyS", TextureTransformBinds: stSingle[:1]},
		{Name: "onlyT", TextureTransformBinds: stSingle[1:]},
	})
	emSingle.SetValue("onlyS", 1.0)
	emSingle.ApplyMaterials(base, dst)
	if !approxEq(dst[1].UVScale[0], 0.5, 1e-5) || !approxEq(dst[1].UVOffset[0], 0.3, 1e-5) ||
		!approxEq(dst[1].UVScale[1], 1.0, 1e-5) || !approxEq(dst[1].UVOffset[1], 0.2, 1e-5) {
		t.Fatalf("_MainTex_ST_S corrupted Y axis: scale=%v offset=%v", dst[1].UVScale, dst[1].UVOffset)
	}
	emSingle.Reset()
	emSingle.SetValue("onlyT", 1.0)
	emSingle.ApplyMaterials(base, dst)
	// glTF Y offset for scaleY=0.5, unityOffsetY=0.25 -> 1 - 0.5 - 0.25 = 0.25
	if !approxEq(dst[1].UVScale[0], 1.0, 1e-5) || !approxEq(dst[1].UVOffset[0], 0.1, 1e-5) ||
		!approxEq(dst[1].UVScale[1], 0.5, 1e-5) || !approxEq(dst[1].UVOffset[1], 0.25, 1e-5) {
		t.Fatalf("_MainTex_ST_T mismatch: scale=%v offset=%v", dst[1].UVScale, dst[1].UVOffset)
	}

	// Test blending multiple TextureTransformBinds relative to base (and duplicate expression merging).
	em := newExpressionManager([]Expression{
		{
			Name:                  "sparkle",
			TextureTransformBinds: v0Tex, // scale [0.5, 2.0], offset [0.25, -1.75]
		},
		{
			// Duplicate expression name merges binds.
			Name: "sparkle",
			TextureTransformBinds: []TextureTransformBind{
				{Material: 1, Scale: [2]float32{1.5, 1.0}, Offset: [2]float32{0.05, -0.25}},
			},
		},
	})

	em.SetValue("sparkle", 0.5)
	em.ApplyMaterials(base, dst)

	// ScaleX: 1.0 + (0.5 - 1.0)*0.5 + (1.5 - 1.0)*0.5 = 1.0
	// ScaleY: 1.0 + (2.0 - 1.0)*0.5 + (1.0 - 1.0)*0.5 = 1.5
	// OffsetX: 0.1 + (0.25 - 0.1)*0.5 + (0.05 - 0.1)*0.5 = 0.15
	// OffsetY: 0.2 + (-1.75 - 0.2)*0.5 + (-0.25 - 0.2)*0.5 = -1.0
	if !approxEq(dst[1].UVScale[0], 1.0, 1e-5) || !approxEq(dst[1].UVScale[1], 1.5, 1e-5) {
		t.Fatalf("UVScale = %v, want [1.0 1.5]", dst[1].UVScale)
	}
	if !approxEq(dst[1].UVOffset[0], 0.15, 1e-5) || !approxEq(dst[1].UVOffset[1], -1.0, 1e-5) {
		t.Fatalf("UVOffset = %v, want [0.15 -1.0]", dst[1].UVOffset)
	}
}

func TestLookAtUVTextureTransform(t *testing.T) {
	if parseLookAtType("UVCoordinate") != LookAtTypeTextureTransform ||
		parseLookAtType("TextureTransform") != LookAtTypeTextureTransform ||
		parseLookAtType("BlendShape") != LookAtTypeExpression ||
		parseLookAtType("expression") != LookAtTypeExpression ||
		parseLookAtType("Bone") != LookAtTypeBone {
		t.Fatal("parseLookAtType returned unexpected values")
	}

	la := &LookAt{
		Type:                 LookAtTypeTextureTransform,
		RangeMapHorizOuter:   LookAtRangeMap{InputMaxValue: 60, OutputScale: 0.2},
		RangeMapHorizInner:   LookAtRangeMap{InputMaxValue: 60, OutputScale: 0.1},
		RangeMapVerticalUp:   LookAtRangeMap{InputMaxValue: 40, OutputScale: 0.16},
		RangeMapVerticalDown: LookAtRangeMap{InputMaxValue: 40, OutputScale: 0.08},
		UVMaterials:          []int{1, 99, -1},
	}

	baseBody := *defaultMToonMaterial("body")
	baseEye := *defaultMToonMaterial("eye")
	baseEye.UVOffset = [2]float32{0.05, -0.02}

	// Positive yaw (+30 -> half of 60 -> +0.10) & positive pitch (+20 -> half of 40 -> +0.08).
	dst := []MToonMaterial{baseBody, baseEye}
	la.SetYawPitch(30, 20)
	la.ApplyTextureTransform(dst)

	if dst[0].UVOffset != [2]float32{0, 0} {
		t.Fatalf("non-eye material modified: %v", dst[0].UVOffset)
	}
	if !approxEq(dst[1].UVOffset[0], 0.15, 1e-5) || !approxEq(dst[1].UVOffset[1], 0.06, 1e-5) {
		t.Fatalf("positive yaw/pitch UVOffset = %v, want [0.15 0.06]", dst[1].UVOffset)
	}

	// Negative yaw (-90 -> clamped at 60 -> symmetric RangeMapHorizOuter -0.20) & negative pitch (-20 -> -0.04).
	dst = []MToonMaterial{baseBody, baseEye}
	la.SetYawPitch(-90, -20)
	la.ApplyTextureTransform(dst)
	if !approxEq(dst[1].UVOffset[0], -0.15, 1e-5) || !approxEq(dst[1].UVOffset[1], -0.06, 1e-5) {
		t.Fatalf("negative yaw/pitch UVOffset = %v, want [-0.15 -0.06]", dst[1].UVOffset)
	}

	// ClearTarget disables UV offset.
	dst = []MToonMaterial{baseBody, baseEye}
	la.ClearTarget()
	la.ApplyTextureTransform(dst)
	if dst[1].UVOffset != baseEye.UVOffset {
		t.Fatalf("after ClearTarget UVOffset = %v, want %v", dst[1].UVOffset, baseEye.UVOffset)
	}

	// Non-TextureTransform LookAt must not modify dst.
	laBone := &LookAt{
		Type:               LookAtTypeBone,
		RangeMapHorizOuter: LookAtRangeMap{InputMaxValue: 60, OutputScale: 0.2},
		RangeMapVerticalUp: LookAtRangeMap{InputMaxValue: 40, OutputScale: 0.16},
		UVMaterials:        []int{1},
	}
	laBone.SetYawPitch(30, 20)
	dst = []MToonMaterial{baseBody, baseEye}
	laBone.ApplyTextureTransform(dst)
	if dst[1].UVOffset != baseEye.UVOffset {
		t.Fatalf("LookAtTypeBone should not modify UVOffset, got %v", dst[1].UVOffset)
	}

	// Zero heap allocations.
	la.SetYawPitch(15, 10)
	allocs := testing.AllocsPerRun(100, func() {
		dst[1].UVOffset = baseEye.UVOffset
		la.ApplyTextureTransform(dst)
	})
	if allocs != 0 {
		t.Fatalf("ApplyTextureTransform allocated %.1f times/op, want 0", allocs)
	}
}

func TestFirstPersonVisibilityModes(t *testing.T) {
	// Test flag parsing for both VRM 1.0 and VRM 0.x casing.
	cases := map[string]FirstPersonFlag{
		"auto":            FirstPersonAuto,
		"Auto":            FirstPersonAuto,
		"both":            FirstPersonBoth,
		"Both":            FirstPersonBoth,
		"thirdPersonOnly": FirstPersonThirdPersonOnly,
		"ThirdPersonOnly": FirstPersonThirdPersonOnly,
		"firstPersonOnly": FirstPersonFirstPersonOnly,
		"FirstPersonOnly": FirstPersonFirstPersonOnly,
		"":                FirstPersonAuto,
		"invalid":         FirstPersonAuto,
	}
	for in, want := range cases {
		if got := ParseFirstPersonFlag(in); got != want {
			t.Fatalf("ParseFirstPersonFlag(%q) = %v, want %v", in, got, want)
		}
	}

	// Scene hierarchy:
	// 0: Root
	//   1: Spine
	//     2: Head (HeadBoneNode)
	//       3: Glasses (direct head child, unskinned, Auto)
	//       4: HairRoot
	//         5: HairRibbon (deep head descendant, unskinned, Auto)
	//       6: VRVisor (direct head child, annotated FirstPersonFirstPersonOnly)
	//       7: EarAccessory (direct head child, annotated FirstPersonBoth)
	//   8: BodyMesh (root child, skinned to skin 0 = [Spine], Auto)
	//   9: FaceMesh (root child, skinned to skin 1 = [Spine, Head], Auto)
	//  10: HairSkinnedMesh (root child, skinned to skin 2 = [HairRoot], Auto)
	//  11: MirrorProp (root child, unskinned, annotated FirstPersonThirdPersonOnly)
	//  12: HandsOnly (root child, unskinned, VRM 0.x mesh-level FirstPersonFirstPersonOnly)
	nodes := []runtimeNode{
		{name: "Root", parent: -1, children: []int{1, 8, 9, 10, 11, 12}, mesh: -1, skin: -1},
		{name: "Spine", parent: 0, children: []int{2}, mesh: -1, skin: -1},
		{name: "Head", parent: 1, children: []int{3, 4, 6, 7}, mesh: 0, skin: -1},
		{name: "Glasses", parent: 2, mesh: 1, skin: -1},
		{name: "HairRoot", parent: 2, children: []int{5}, mesh: -1, skin: -1},
		{name: "HairRibbon", parent: 4, mesh: 2, skin: -1},
		{name: "VRVisor", parent: 2, mesh: 3, skin: -1},
		{name: "EarAccessory", parent: 2, mesh: 4, skin: -1},
		{name: "BodyMesh", parent: 0, mesh: 5, skin: 0},
		{name: "FaceMesh", parent: 0, mesh: 6, skin: 1},
		{name: "HairSkinnedMesh", parent: 0, mesh: 7, skin: 2},
		{name: "MirrorProp", parent: 0, mesh: 8, skin: -1},
		{name: "HandsOnly", parent: 0, mesh: 9, skin: -1},
	}
	skins := []runtimeSkin{
		{joints: []int{1}},    // skin 0: torso only
		{joints: []int{1, 2}}, // skin 1: references Head directly
		{joints: []int{4}},    // skin 2: references HairRoot (descendant of Head)
	}

	annotations := []MeshAnnotation{
		{Node: 6, Mesh: -1, Type: FirstPersonFirstPersonOnly},
		{Node: 7, Mesh: -1, Type: FirstPersonBoth},
		{Node: 11, Mesh: -1, Type: FirstPersonThirdPersonOnly},
		{Node: -1, Mesh: 9, Type: FirstPersonFirstPersonOnly}, // VRM 0.x mesh-matched annotation
	}

	fp := NewFirstPerson(2, annotations)
	fp.setup(nodes, skins)

	type visExpect struct {
		name  string
		node  int
		mesh  int
		third bool
		first bool
		all   bool
	}
	expectations := []visExpect{
		{"Head (Auto, is head bone)", 2, 0, true, false, true},
		{"Glasses (Auto, child of head)", 3, 1, true, false, true},
		{"HairRibbon (Auto, deep descendant of head)", 5, 2, true, false, true},
		{"VRVisor (FirstPersonOnly on head)", 6, 3, false, true, true},
		{"EarAccessory (Both on head)", 7, 4, true, true, true},
		{"BodyMesh (Auto, torso-only skin)", 8, 5, true, true, true},
		// Mixed-skin Auto node stays visible at node-level so per-triangle filtering strips only head triangles.
		{"FaceMesh (Auto, mixed Spine+Head skin)", 9, 6, true, true, true},
		// Pure head-subtree skin hides the entire node.
		{"HairSkinnedMesh (Auto, pure head-descendant skin)", 10, 7, true, false, true},
		{"MirrorProp (ThirdPersonOnly)", 11, 8, true, false, true},
		{"HandsOnly (VRM0 mesh FirstPersonOnly)", 12, 9, false, true, true},
	}

	for _, tc := range expectations {
		if got := fp.Visible(tc.node, tc.mesh, FirstPersonModeThirdPerson); got != tc.third {
			t.Errorf("%s: ThirdPerson visible = %v, want %v", tc.name, got, tc.third)
		}
		if got := fp.Visible(tc.node, tc.mesh, FirstPersonModeFirstPerson); got != tc.first {
			t.Errorf("%s: FirstPerson visible = %v, want %v", tc.name, got, tc.first)
		}
		if got := fp.Visible(tc.node, tc.mesh, FirstPersonModeAll); got != tc.all {
			t.Errorf("%s: All visible = %v, want %v", tc.name, got, tc.all)
		}
	}

	// Verify true per-triangle FirstPersonAuto filtering on mixed skin 1 ([Spine, Head]):
	// - Tri 0 (verts 0,1,2): weighted purely to joint 0 (Spine) -> KEPT
	// - Tri 1 (verts 2,3,4): vert 3 has weight 0.2 on joint 1 (Head) -> OMITTED
	// - Tri 2 (verts 4,5,6): all weighted to joint 1 (Head) -> OMITTED
	joints := [][4]uint16{
		{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0},
		{0, 1, 0, 0},
		{1, 0, 0, 0}, {1, 0, 0, 0}, {1, 0, 0, 0},
	}
	weights := [][4]float32{
		{1, 0, 0, 0}, {1, 0, 0, 0}, {1, 0, 0, 0},
		{0.8, 0.2, 0, 0},
		{1, 0, 0, 0}, {1, 0, 0, 0}, {1, 0, 0, 0},
	}
	allIndices := []uint32{0, 1, 2, 2, 3, 4, 4, 5, 6}
	filtered, modified := fp.FilterPrimitiveIndices(9, 6, &skins[1], joints, weights, allIndices)
	if !modified {
		t.Fatal("expected mixed-skin primitive to be filtered")
	}
	if len(filtered) != 3 || filtered[0] != 0 || filtered[1] != 1 || filtered[2] != 2 {
		t.Fatalf("filtered indices = %v, want [0 1 2]", filtered)
	}
	// Torso-only skin 0 keeps all triangles unchanged.
	kept, mod0 := fp.FilterPrimitiveIndices(8, 5, &skins[0], joints, weights, allIndices)
	if mod0 || len(kept) != len(allIndices) {
		t.Fatalf("torso-only skin should not be filtered: mod=%v len=%d", mod0, len(kept))
	}

	// HeadBoneNode == -1 should keep Auto meshes visible in FirstPerson mode.
	fpNoHead := NewFirstPerson(-1, nil)
	fpNoHead.setup(nodes, skins)
	if !fpNoHead.Visible(2, 0, FirstPersonModeFirstPerson) || !fpNoHead.Visible(9, 6, FirstPersonModeFirstPerson) {
		t.Fatal("Auto meshes should remain visible when HeadBoneNode == -1")
	}

	// JSON parsing helpers.
	v1Raw := &vrm1FirstPersonJSON{
		MeshAnnotations: []struct {
			Node int    `json:"node"`
			Type string `json:"type"`
		}{
			{Node: 11, Type: "thirdPersonOnly"},
		},
	}
	fpV1 := parseVRM1FirstPerson(v1Raw, 2)
	fpV1.setup(nodes, skins)
	if fpV1.Visible(11, 8, FirstPersonModeFirstPerson) {
		t.Fatal("parseVRM1FirstPerson: node 11 should be hidden in FirstPerson mode")
	}
	if fpV1.Visible(10, 7, FirstPersonModeFirstPerson) {
		t.Fatal("parseVRM1FirstPerson: pure head-descendant-skinned Auto node 10 should be hidden in FirstPerson mode")
	}

	fpV0 := parseVRM0FirstPerson([]vrm0MeshAnnotationJSON{
		{Mesh: 9, FirstPersonFlag: "FirstPersonOnly"},
	}, 2)
	fpV0.setup(nodes, skins)
	if fpV0.Visible(12, 9, FirstPersonModeThirdPerson) {
		t.Fatal("parseVRM0FirstPerson: mesh 9 should be hidden in ThirdPerson mode")
	}
	if !fpV0.Visible(12, 9, FirstPersonModeFirstPerson) {
		t.Fatal("parseVRM0FirstPerson: mesh 9 should be visible in FirstPerson mode")
	}

	// Zero heap allocations in Visible.
	allocs := testing.AllocsPerRun(100, func() {
		_ = fp.Visible(9, 6, FirstPersonModeFirstPerson)
		_ = fp.Visible(12, 9, FirstPersonModeThirdPerson)
	})
	if allocs != 0 {
		t.Fatalf("FirstPerson.Visible allocated %.1f times/op, want 0", allocs)
	}
}

func TestPartsVisibilityNodeAndMaterial(t *testing.T) {
	m, err := LoadBytes(buildTestVRM1GLB(t))
	if err != nil {
		t.Fatalf("LoadBytes: %v", err)
	}
	parts := m.MeshNodes()
	if len(parts) == 0 {
		t.Fatal("expected at least one mesh node")
	}
	initialCalls := len(m.DrawCalls())
	if initialCalls == 0 {
		t.Fatal("expected initial draw calls")
	}

	// Hiding the mesh node removes its draw calls.
	nodeIdx := parts[0].NodeIndex
	m.SetNodeVisible(nodeIdx, false)
	if m.NodeVisible(nodeIdx) {
		t.Fatal("NodeVisible should be false after SetNodeVisible(false)")
	}
	m.Update(0)
	if got := len(m.DrawCalls()); got >= initialCalls {
		t.Fatalf("hiding mesh node %d did not reduce DrawCalls (%d >= %d)", nodeIdx, got, initialCalls)
	}

	// Restoring visibility brings draw calls back.
	m.ResetVisibility()
	m.Update(0)
	if got := len(m.DrawCalls()); got != initialCalls {
		t.Fatalf("after ResetVisibility DrawCalls = %d, want %d", got, initialCalls)
	}

	// Hiding material 0 skips primitives using material 0.
	m.SetMaterialVisible(0, false)
	if m.MaterialVisible(0) {
		t.Fatal("MaterialVisible(0) should be false")
	}
	m.Update(0)
	for _, dc := range m.DrawCalls() {
		if dc.MaterialIndex == 0 {
			t.Fatal("hidden material 0 still appeared in DrawCalls")
		}
	}

	// Steady-state Update with hidden material allocates 0 times/op.
	allocs := testing.AllocsPerRun(50, func() {
		m.Update(1.0 / 60.0)
	})
	if allocs != 0 {
		t.Fatalf("Update with hidden material allocated %.1f times/op, want 0", allocs)
	}
}
