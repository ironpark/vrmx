package vrmx

import (
	"encoding/json"
	"math"
	"strings"
)

// AlphaMode controls transparency rendering behavior.
type AlphaMode int

const (
	AlphaOpaque AlphaMode = iota
	AlphaMask
	AlphaBlend
)

// OutlineWidthMode controls MToon inverted-hull outline sizing.
type OutlineWidthMode int

const (
	OutlineNone OutlineWidthMode = iota
	OutlineWorld
	OutlineScreen
)

// MToonMaterial is a unified toon/PBR material parsed from VRM 1.0 VRMC_materials_mtoon,
// VRM 0.x materialProperties, or glTF 2.0 PBR metallic-roughness fallback.
type MToonMaterial struct {
	Name string

	BaseColorFactor  [4]float32
	BaseColorTexture int // -1 if none

	NormalTexture int     // -1 if none
	NormalScale   float32 // default 1.0

	ShadeColorFactor         [3]float32
	ShadeMultiplyTexture     int // -1 if none
	ShadingShiftFactor       float32
	ShadingShiftTexture      int     // -1 if none (R channel)
	ShadingShiftTextureScale float32 // default 1.0
	ShadingToonyFactor       float32

	MatCapFactor  [3]float32
	MatCapTexture int // -1 if none

	ParametricRimColor        [3]float32
	ParametricRimFresnelPower float32
	ParametricRimLiftFactor   float32
	RimLightingMixFactor      float32
	RimMultiplyTexture        int // -1 if none

	EmissiveFactor  [3]float32
	EmissiveTexture int // -1 if none

	AlphaMode             AlphaMode
	AlphaCutoff           float32
	DoubleSided           bool
	TransparentWithZWrite bool
	RenderQueueOffset     int

	OutlineWidthMode            OutlineWidthMode
	OutlineWidthFactor          float32
	OutlineWidthMultiplyTexture int // -1 if none
	OutlineColorFactor          [3]float32
	OutlineLightingMix          float32

	UVScale                  [2]float32
	UVOffset                 [2]float32
	UVAnimationMaskTexture   int     // -1 if none (B channel)
	UVAnimationScrollXSpeed  float32 // cycles/sec
	UVAnimationScrollYSpeed  float32 // cycles/sec
	UVAnimationRotationSpeed float32 // radians/sec

	GIEqualizationFactor float32 // [0, 1], default 0.9
	Unlit                bool    // KHR_materials_unlit or VRM/Unlit*
}

func defaultMToonMaterial(name string) *MToonMaterial {
	return &MToonMaterial{
		Name:                        name,
		BaseColorFactor:             [4]float32{1, 1, 1, 1},
		BaseColorTexture:            -1,
		NormalTexture:               -1,
		NormalScale:                 1.0,
		ShadeColorFactor:            [3]float32{1, 1, 1},
		ShadeMultiplyTexture:        -1,
		ShadingShiftFactor:          0,
		ShadingShiftTexture:         -1,
		ShadingShiftTextureScale:    1.0,
		ShadingToonyFactor:          0.9,
		MatCapFactor:                [3]float32{1, 1, 1},
		MatCapTexture:               -1,
		ParametricRimColor:          [3]float32{0, 0, 0},
		ParametricRimFresnelPower:   5.0,
		ParametricRimLiftFactor:     0,
		RimLightingMixFactor:        1.0,
		RimMultiplyTexture:          -1,
		EmissiveFactor:              [3]float32{0, 0, 0},
		EmissiveTexture:             -1,
		AlphaMode:                   AlphaOpaque,
		AlphaCutoff:                 0.5,
		DoubleSided:                 false,
		TransparentWithZWrite:       false,
		RenderQueueOffset:           0,
		OutlineWidthMode:            OutlineNone,
		OutlineWidthFactor:          0,
		OutlineWidthMultiplyTexture: -1,
		OutlineColorFactor:          [3]float32{0, 0, 0},
		OutlineLightingMix:          1.0,
		UVScale:                     [2]float32{1, 1},
		UVOffset:                    [2]float32{0, 0},
		UVAnimationMaskTexture:      -1,
		GIEqualizationFactor:        0.9,
	}
}

// --- VRM 1.0 VRMC_materials_mtoon JSON schema ---

type vrm1ShadingShiftTextureJSON struct {
	Index    int      `json:"index"`
	TexCoord int      `json:"texCoord"`
	Scale    *float32 `json:"scale"`
}

type vrm1MToonJSON struct {
	SpecVersion                    string                       `json:"specVersion"`
	TransparentWithZWrite          bool                         `json:"transparentWithZWrite"`
	RenderQueueOffsetNumber        int                          `json:"renderQueueOffsetNumber"`
	ShadeColorFactor               []float32                    `json:"shadeColorFactor"`
	ShadeMultiplyTexture           *gltfTextureInfo             `json:"shadeMultiplyTexture"`
	ShadingShiftFactor             *float32                     `json:"shadingShiftFactor"`
	ShadingShiftTexture            *vrm1ShadingShiftTextureJSON `json:"shadingShiftTexture"`
	ShadingToonyFactor             *float32                     `json:"shadingToonyFactor"`
	GIEqualizationFactor           *float32                     `json:"giEqualizationFactor"`
	MatCapFactor                   []float32                    `json:"matcapFactor"`
	MatCapTexture                  *gltfTextureInfo             `json:"matcapTexture"`
	ParametricRimColorFactor       []float32                    `json:"parametricRimColorFactor"`
	ParametricRimFresnelPower      *float32                     `json:"parametricRimFresnelPowerFactor"`
	ParametricRimLiftFactor        *float32                     `json:"parametricRimLiftFactor"`
	RimMultiplyTexture             *gltfTextureInfo             `json:"rimMultiplyTexture"`
	RimLightingMixFactor           *float32                     `json:"rimLightingMixFactor"`
	OutlineWidthMode               string                       `json:"outlineWidthMode"`
	OutlineWidthFactor             *float32                     `json:"outlineWidthFactor"`
	OutlineWidthMultiplyTexture    *gltfTextureInfo             `json:"outlineWidthMultiplyTexture"`
	OutlineColorFactor             []float32                    `json:"outlineColorFactor"`
	OutlineLightingMixFactor       *float32                     `json:"outlineLightingMixFactor"`
	UVAnimationMaskTexture         *gltfTextureInfo             `json:"uvAnimationMaskTexture"`
	UVAnimationScrollXSpeedFactor  *float32                     `json:"uvAnimationScrollXSpeedFactor"`
	UVAnimationScrollYSpeedFactor  *float32                     `json:"uvAnimationScrollYSpeedFactor"`
	UVAnimationRotationSpeedFactor *float32                     `json:"uvAnimationRotationSpeedFactor"`
}

type khrTextureTransformJSON struct {
	Offset []float32 `json:"offset"`
	Scale  []float32 `json:"scale"`
}

// --- VRM 0.x materialProperties JSON schema ---

type vrm0MaterialPropertyJSON struct {
	Name              string               `json:"name"`
	Shader            string               `json:"shader"`
	RenderQueue       int                  `json:"renderQueue"`
	FloatProperties   map[string]float32   `json:"floatProperties"`
	VectorProperties  map[string][]float32 `json:"vectorProperties"`
	TextureProperties map[string]int       `json:"textureProperties"`
	KeywordMap        map[string]bool      `json:"keywordMap"`
	TagMap            map[string]string    `json:"tagMap"`
}

func parseMaterials(doc *glbDocument, vrm0Props []vrm0MaterialPropertyJSON, texCount int) []*MToonMaterial {
	if len(doc.root.Materials) == 0 {
		return nil
	}
	mats := make([]*MToonMaterial, len(doc.root.Materials))
	for i, gm := range doc.root.Materials {
		mat := defaultMToonMaterial(gm.Name)
		applyGLTFMaterialBase(mat, &gm, texCount)

		// Apply VRM 1.0 VRMC_materials_mtoon if present.
		if raw, ok := gm.Extensions["VRMC_materials_mtoon"]; ok && len(raw) > 0 {
			var ext vrm1MToonJSON
			if err := json.Unmarshal(raw, &ext); err == nil {
				applyVRM1MToon(mat, &ext, texCount)
			}
		} else if i < len(vrm0Props) {
			// Apply VRM 0.x materialProperties if present.
			applyVRM0MToon(mat, &vrm0Props[i], texCount)
		}

		mats[i] = mat
	}
	return mats
}

func validTexIdx(idx, texCount int) int {
	if idx >= 0 && idx < texCount {
		return idx
	}
	return -1
}

func applyGLTFMaterialBase(mat *MToonMaterial, gm *gltfMaterial, texCount int) {
	if gm.PBRMetallicRoughness != nil {
		pbr := gm.PBRMetallicRoughness
		if len(pbr.BaseColorFactor) >= 4 {
			copy(mat.BaseColorFactor[:], pbr.BaseColorFactor[:4])
		} else if len(pbr.BaseColorFactor) == 3 {
			copy(mat.BaseColorFactor[:3], pbr.BaseColorFactor[:3])
		}
		if pbr.BaseColorTexture != nil {
			mat.BaseColorTexture = validTexIdx(pbr.BaseColorTexture.Index, texCount)
			if raw, ok := pbr.BaseColorTexture.Extensions["KHR_texture_transform"]; ok && len(raw) > 0 {
				var tt khrTextureTransformJSON
				if err := json.Unmarshal(raw, &tt); err == nil {
					if len(tt.Offset) >= 2 {
						mat.UVOffset = [2]float32{tt.Offset[0], tt.Offset[1]}
					}
					if len(tt.Scale) >= 2 {
						mat.UVScale = [2]float32{tt.Scale[0], tt.Scale[1]}
					}
				}
			}
		}
	}

	if gm.NormalTexture != nil {
		mat.NormalTexture = validTexIdx(gm.NormalTexture.Index, texCount)
		if gm.NormalTexture.Scale != nil {
			mat.NormalScale = *gm.NormalTexture.Scale
		}
	}

	if len(gm.EmissiveFactor) >= 3 {
		copy(mat.EmissiveFactor[:], gm.EmissiveFactor[:3])
	}
	if gm.EmissiveTexture != nil {
		mat.EmissiveTexture = validTexIdx(gm.EmissiveTexture.Index, texCount)
	}

	if _, ok := gm.Extensions["KHR_materials_unlit"]; ok {
		mat.Unlit = true
	}

	switch strings.ToUpper(gm.AlphaMode) {
	case "MASK":
		mat.AlphaMode = AlphaMask
	case "BLEND":
		mat.AlphaMode = AlphaBlend
	default:
		mat.AlphaMode = AlphaOpaque
	}
	if gm.AlphaCutoff != nil {
		mat.AlphaCutoff = *gm.AlphaCutoff
	}
	mat.DoubleSided = gm.DoubleSided

	// Default shade color for plain PBR fallback is slightly darker than base color.
	mat.ShadeColorFactor = [3]float32{
		mat.BaseColorFactor[0] * 0.8,
		mat.BaseColorFactor[1] * 0.8,
		mat.BaseColorFactor[2] * 0.8,
	}
	mat.ShadeMultiplyTexture = mat.BaseColorTexture
}

func applyVRM1MToon(mat *MToonMaterial, ext *vrm1MToonJSON, texCount int) {
	// VRMC_materials_mtoon takes precedence over KHR_materials_unlit glTF fallbacks.
	mat.Unlit = false
	mat.TransparentWithZWrite = ext.TransparentWithZWrite
	mat.RenderQueueOffset = ext.RenderQueueOffsetNumber

	if len(ext.ShadeColorFactor) >= 3 {
		copy(mat.ShadeColorFactor[:], ext.ShadeColorFactor[:3])
	} else {
		mat.ShadeColorFactor = [3]float32{1, 1, 1}
	}
	if ext.ShadeMultiplyTexture != nil {
		mat.ShadeMultiplyTexture = validTexIdx(ext.ShadeMultiplyTexture.Index, texCount)
	} else {
		mat.ShadeMultiplyTexture = -1
	}

	if ext.ShadingShiftFactor != nil {
		mat.ShadingShiftFactor = *ext.ShadingShiftFactor
	}
	if ext.ShadingShiftTexture != nil {
		mat.ShadingShiftTexture = validTexIdx(ext.ShadingShiftTexture.Index, texCount)
		if ext.ShadingShiftTexture.Scale != nil {
			mat.ShadingShiftTextureScale = *ext.ShadingShiftTexture.Scale
		}
	}
	if ext.ShadingToonyFactor != nil {
		mat.ShadingToonyFactor = *ext.ShadingToonyFactor
	}
	if ext.GIEqualizationFactor != nil {
		mat.GIEqualizationFactor = clamp32(*ext.GIEqualizationFactor, 0, 1)
	}

	if len(ext.MatCapFactor) >= 3 {
		copy(mat.MatCapFactor[:], ext.MatCapFactor[:3])
	}
	if ext.MatCapTexture != nil {
		mat.MatCapTexture = validTexIdx(ext.MatCapTexture.Index, texCount)
	}

	if len(ext.ParametricRimColorFactor) >= 3 {
		copy(mat.ParametricRimColor[:], ext.ParametricRimColorFactor[:3])
	}
	if ext.ParametricRimFresnelPower != nil {
		mat.ParametricRimFresnelPower = *ext.ParametricRimFresnelPower
	}
	if ext.ParametricRimLiftFactor != nil {
		mat.ParametricRimLiftFactor = *ext.ParametricRimLiftFactor
	}
	if ext.RimMultiplyTexture != nil {
		mat.RimMultiplyTexture = validTexIdx(ext.RimMultiplyTexture.Index, texCount)
	}
	if ext.RimLightingMixFactor != nil {
		mat.RimLightingMixFactor = *ext.RimLightingMixFactor
	}

	switch ext.OutlineWidthMode {
	case "worldCoordinates":
		mat.OutlineWidthMode = OutlineWorld
	case "screenCoordinates":
		mat.OutlineWidthMode = OutlineScreen
	default:
		mat.OutlineWidthMode = OutlineNone
	}
	if ext.OutlineWidthFactor != nil {
		mat.OutlineWidthFactor = *ext.OutlineWidthFactor
	}
	if ext.OutlineWidthMultiplyTexture != nil {
		mat.OutlineWidthMultiplyTexture = validTexIdx(ext.OutlineWidthMultiplyTexture.Index, texCount)
	}
	if len(ext.OutlineColorFactor) >= 3 {
		copy(mat.OutlineColorFactor[:], ext.OutlineColorFactor[:3])
	}
	if ext.OutlineLightingMixFactor != nil {
		mat.OutlineLightingMix = *ext.OutlineLightingMixFactor
	}

	if ext.UVAnimationMaskTexture != nil {
		mat.UVAnimationMaskTexture = validTexIdx(ext.UVAnimationMaskTexture.Index, texCount)
	}
	if ext.UVAnimationScrollXSpeedFactor != nil {
		mat.UVAnimationScrollXSpeed = *ext.UVAnimationScrollXSpeedFactor
	}
	if ext.UVAnimationScrollYSpeedFactor != nil {
		mat.UVAnimationScrollYSpeed = *ext.UVAnimationScrollYSpeedFactor
	}
	if ext.UVAnimationRotationSpeedFactor != nil {
		mat.UVAnimationRotationSpeed = *ext.UVAnimationRotationSpeedFactor
	}
}

func applyVRM0MToon(mat *MToonMaterial, prop *vrm0MaterialPropertyJSON, texCount int) {
	if prop == nil {
		return
	}
	if prop.Name != "" && mat.Name == "" {
		mat.Name = prop.Name
	}

	// Only apply MToon-specific overrides when the shader is VRM/MToon (or unlit VRM shaders).
	isMToon := prop.Shader == "VRM/MToon"
	isVRMUnlit := strings.HasPrefix(prop.Shader, "VRM/Unlit")
	if !isMToon && !isVRMUnlit {
		return
	}

	if c, ok := prop.VectorProperties["_Color"]; ok && len(c) >= 4 {
		mat.BaseColorFactor = [4]float32{
			SRGBToLinear(c[0]),
			SRGBToLinear(c[1]),
			SRGBToLinear(c[2]),
			c[3],
		}
	}
	if t, ok := prop.TextureProperties["_MainTex"]; ok {
		mat.BaseColorTexture = validTexIdx(t, texCount)
	}
	// VRM 0.x stores UV transform in vectorProperties["_MainTex"] = [offsetX, offsetY, scaleX, scaleY]
	// in Unity's bottom-left V convention; convert V offset to glTF's top-left V convention.
	if uv, ok := prop.VectorProperties["_MainTex"]; ok && len(uv) >= 4 {
		mat.UVScale = [2]float32{uv[2], uv[3]}
		mat.UVOffset = [2]float32{uv[0], 1.0 - uv[3] - uv[1]}
	}

	if isVRMUnlit {
		mat.Unlit = true
		mat.ShadeColorFactor = [3]float32{mat.BaseColorFactor[0], mat.BaseColorFactor[1], mat.BaseColorFactor[2]}
		mat.ShadeMultiplyTexture = mat.BaseColorTexture
		mat.ShadingToonyFactor = 1.0
		mat.ShadingShiftFactor = 1.0
		switch prop.Shader {
		case "VRM/UnlitCutout":
			mat.AlphaMode = AlphaMask
		case "VRM/UnlitTransparent", "VRM/UnlitTransparentZWrite":
			mat.AlphaMode = AlphaBlend
			mat.TransparentWithZWrite = prop.Shader == "VRM/UnlitTransparentZWrite"
		}
		if cutoff, ok := prop.FloatProperties["_Cutoff"]; ok {
			mat.AlphaCutoff = cutoff
		}
		return
	}

	// VRM/MToon is lit toon shading (VRM 0.x exporters attach KHR_materials_unlit only as glTF fallback).
	mat.Unlit = false

	// Normal map (_BumpMap / _BumpScale)
	if nt, ok := prop.TextureProperties["_BumpMap"]; ok {
		mat.NormalTexture = validTexIdx(nt, texCount)
	}
	if ns, ok := prop.FloatProperties["_BumpScale"]; ok {
		mat.NormalScale = ns
	}

	// VRM/MToon properties
	if sc, ok := prop.VectorProperties["_ShadeColor"]; ok && len(sc) >= 3 {
		mat.ShadeColorFactor = [3]float32{
			SRGBToLinear(sc[0]),
			SRGBToLinear(sc[1]),
			SRGBToLinear(sc[2]),
		}
	} else {
		mat.ShadeColorFactor = [3]float32{1, 1, 1}
	}
	if st, ok := prop.TextureProperties["_ShadeTexture"]; ok {
		mat.ShadeMultiplyTexture = validTexIdx(st, texCount)
	} else {
		mat.ShadeMultiplyTexture = -1
	}

	// Migrate VRM 0.x _ShadeShift & _ShadeToony to VRM 1.0 ShadingShiftFactor & ShadingToonyFactor.
	v0Shift := prop.FloatProperties["_ShadeShift"]
	v0Toony := float32(0.9)
	if v, ok := prop.FloatProperties["_ShadeToony"]; ok {
		v0Toony = v
	}
	v0Min := v0Shift
	v0Max := lerp32(1.0, v0Shift, v0Toony)
	mat.ShadingShiftFactor = clamp32(-0.5*(v0Min+v0Max), -1, 1)
	mat.ShadingToonyFactor = clamp32(1.0-0.5*(v0Max-v0Min), 0, 1)

	if mt, ok := prop.TextureProperties["_SphereAdd"]; ok {
		mat.MatCapTexture = validTexIdx(mt, texCount)
		mat.MatCapFactor = [3]float32{1, 1, 1}
	}

	if rc, ok := prop.VectorProperties["_RimColor"]; ok && len(rc) >= 3 {
		mat.ParametricRimColor = [3]float32{
			SRGBToLinear(rc[0]),
			SRGBToLinear(rc[1]),
			SRGBToLinear(rc[2]),
		}
	}
	if fp, ok := prop.FloatProperties["_RimFresnelPower"]; ok {
		mat.ParametricRimFresnelPower = fp
	}
	if rl, ok := prop.FloatProperties["_RimLift"]; ok {
		mat.ParametricRimLiftFactor = rl
	}
	if rm, ok := prop.FloatProperties["_RimLightingMix"]; ok {
		mat.RimLightingMixFactor = rm
	}
	if rt, ok := prop.TextureProperties["_RimTexture"]; ok {
		mat.RimMultiplyTexture = validTexIdx(rt, texCount)
	}

	// VRM 0.x _IndirectLightIntensity (default 0.1) maps to VRM 1.0 giEqualizationFactor = 1 - _IndirectLightIntensity (default 0.9).
	if gi, ok := prop.FloatProperties["_IndirectLightIntensity"]; ok {
		mat.GIEqualizationFactor = clamp32(1.0-gi, 0, 1)
	}

	if ec, ok := prop.VectorProperties["_EmissionColor"]; ok && len(ec) >= 3 {
		mat.EmissiveFactor = [3]float32{
			SRGBToLinear(ec[0]),
			SRGBToLinear(ec[1]),
			SRGBToLinear(ec[2]),
		}
	}
	if et, ok := prop.TextureProperties["_EmissionMap"]; ok {
		mat.EmissiveTexture = validTexIdx(et, texCount)
	}

	if bm, ok := prop.FloatProperties["_BlendMode"]; ok {
		switch int(bm + 0.5) {
		case 0:
			mat.AlphaMode = AlphaOpaque
			mat.TransparentWithZWrite = false
		case 1:
			mat.AlphaMode = AlphaMask
			mat.TransparentWithZWrite = false
		case 2:
			mat.AlphaMode = AlphaBlend
			mat.TransparentWithZWrite = false
		case 3:
			mat.AlphaMode = AlphaBlend
			mat.TransparentWithZWrite = true
		}
	}
	if cutoff, ok := prop.FloatProperties["_Cutoff"]; ok {
		mat.AlphaCutoff = cutoff
	}
	if cull, ok := prop.FloatProperties["_CullMode"]; ok {
		// Unity CullMode: 0 = Off (double sided), 1 = Front, 2 = Back
		mat.DoubleSided = int(cull+0.5) == 0
	}

	// RenderQueue offset relative to Unity's Transparent queue (3000) or TransparentZWrite (2501),
	// clamped to [-9, 9] for transparent materials and 0 for opaque/mask per VRM 1.0 migration.
	mat.RenderQueueOffset = 0
	if mat.AlphaMode == AlphaBlend && prop.RenderQueue > 0 {
		var offset int
		if mat.TransparentWithZWrite {
			offset = prop.RenderQueue - 2501
		} else {
			offset = prop.RenderQueue - 3000
		}
		if offset < -9 {
			offset = -9
		} else if offset > 9 {
			offset = 9
		}
		mat.RenderQueueOffset = offset
	}

	if om, ok := prop.FloatProperties["_OutlineWidthMode"]; ok {
		switch int(om + 0.5) {
		case 1:
			mat.OutlineWidthMode = OutlineWorld
		case 2:
			mat.OutlineWidthMode = OutlineScreen
		default:
			mat.OutlineWidthMode = OutlineNone
		}
	}
	if ow, ok := prop.FloatProperties["_OutlineWidth"]; ok {
		switch mat.OutlineWidthMode {
		case OutlineWorld:
			// VRM 0.x stores world outline width in centimeters; VRM 1.0 uses meters.
			mat.OutlineWidthFactor = ow * 0.01
		case OutlineScreen:
			// VRM 0.x screen outline width scales by 0.005 in VRM 1.0 migration.
			mat.OutlineWidthFactor = ow * 0.005
		default:
			mat.OutlineWidthFactor = 0
		}
	}
	if ot, ok := prop.TextureProperties["_OutlineWidthTexture"]; ok {
		mat.OutlineWidthMultiplyTexture = validTexIdx(ot, texCount)
	}
	if oc, ok := prop.VectorProperties["_OutlineColor"]; ok && len(oc) >= 3 {
		mat.OutlineColorFactor = [3]float32{
			SRGBToLinear(oc[0]),
			SRGBToLinear(oc[1]),
			SRGBToLinear(oc[2]),
		}
	}
	// VRM 0.x _OutlineColorMode defaults to 0 (Fixed -> OutlineLightingMix = 0);
	// mode 1 (Mixed) uses _OutlineLightingMix (default 1.0).
	if cm, ok := prop.FloatProperties["_OutlineColorMode"]; ok && int(cm+0.5) == 1 {
		if mix, ok2 := prop.FloatProperties["_OutlineLightingMix"]; ok2 {
			mat.OutlineLightingMix = mix
		} else {
			mat.OutlineLightingMix = 1.0
		}
	} else {
		mat.OutlineLightingMix = 0
	}

	// UV animation properties (_UvAnimRotation is in cycles/sec in VRM 0.x; convert to radians/sec;
	// _UvAnimScrollY is negated to match glTF's top-left V axis).
	if mt, ok := prop.TextureProperties["_UvAnimMaskTexture"]; ok {
		mat.UVAnimationMaskTexture = validTexIdx(mt, texCount)
	}
	if sx, ok := prop.FloatProperties["_UvAnimScrollX"]; ok {
		mat.UVAnimationScrollXSpeed = sx
	}
	if sy, ok := prop.FloatProperties["_UvAnimScrollY"]; ok {
		mat.UVAnimationScrollYSpeed = -sy
	}
	if rot, ok := prop.FloatProperties["_UvAnimRotation"]; ok {
		mat.UVAnimationRotationSpeed = rot * (2.0 * math.Pi)
	}
}
