package vrmx

import (
	"sort"
	"strings"
)

// Standard VRM 1.0 expression preset names.
const (
	ExpressionHappy      = "happy"
	ExpressionAngry      = "angry"
	ExpressionSad        = "sad"
	ExpressionRelaxed    = "relaxed"
	ExpressionSurprised  = "surprised"
	ExpressionBlink      = "blink"
	ExpressionBlinkLeft  = "blinkLeft"
	ExpressionBlinkRight = "blinkRight"
	ExpressionAa         = "aa"
	ExpressionIh         = "ih"
	ExpressionOu         = "ou"
	ExpressionEe         = "ee"
	ExpressionOh         = "oh"
	ExpressionLookUp     = "lookUp"
	ExpressionLookDown   = "lookDown"
	ExpressionLookLeft   = "lookLeft"
	ExpressionLookRight  = "lookRight"
	ExpressionNeutral    = "neutral"
)

// OverrideType defines how an expression overrides blink, lookAt, or mouth expressions.
type OverrideType int

const (
	OverrideNone OverrideType = iota
	OverrideBlock
	OverrideBlend
)

func parseOverrideType(s string) OverrideType {
	switch strings.ToLower(s) {
	case "block":
		return OverrideBlock
	case "blend":
		return OverrideBlend
	default:
		return OverrideNone
	}
}

// MorphTargetBind binds an expression to a specific morph target on a mesh/node.
type MorphTargetBind struct {
	Node   int     // node index (-1 if bound directly by mesh index, as in VRM 0.x)
	Mesh   int     // mesh index
	Index  int     // morph target index on the mesh primitives
	Weight float32 // multiplier (typically 0..1)
}

// MaterialColorType identifies which color property of a material a MaterialColorBind modifies.
type MaterialColorType string

const (
	MaterialColorBase     MaterialColorType = "color"
	MaterialColorEmission MaterialColorType = "emissionColor"
	MaterialColorShade    MaterialColorType = "shadeColor"
	MaterialColorMatCap   MaterialColorType = "matcapColor"
	MaterialColorRim      MaterialColorType = "rimColor"
	MaterialColorOutline  MaterialColorType = "outlineColor"
)

func parseMaterialColorType(s string) (MaterialColorType, bool) {
	switch MaterialColorType(s) {
	case MaterialColorBase,
		MaterialColorEmission,
		MaterialColorShade,
		MaterialColorMatCap,
		MaterialColorRim,
		MaterialColorOutline:
		return MaterialColorType(s), true
	default:
		return "", false
	}
}

// MaterialColorBind binds an expression to a material color property.
type MaterialColorBind struct {
	Material    int // material index
	Type        MaterialColorType
	TargetValue [4]float32
}

type uvAxisMask uint8

const (
	uvAxisBoth  uvAxisMask = 0
	uvAxisXOnly uvAxisMask = 1
	uvAxisYOnly uvAxisMask = 2
)

// TextureTransformBind binds an expression to a material's UV scale and offset.
type TextureTransformBind struct {
	Material int
	Scale    [2]float32 // target scale (default [1, 1])
	Offset   [2]float32 // target offset (default [0, 0])

	axisMask uvAxisMask // 0 = both axes, 1 = X only (_MainTex_ST_S), 2 = Y only (_MainTex_ST_T)
}

// VRM0MaterialValueBind represents a VRM 0.x blendShapeGroup materialValues entry.
type VRM0MaterialValueBind struct {
	MaterialName string    `json:"materialName"`
	PropertyName string    `json:"propertyName"`
	TargetValue  []float32 `json:"targetValue"`
}

type vrm1MaterialColorBindJSON struct {
	Material    int       `json:"material"`
	Type        string    `json:"type"`
	TargetValue []float32 `json:"targetValue"`
}

type vrm1TextureTransformBindJSON struct {
	Material int       `json:"material"`
	Scale    []float32 `json:"scale"`
	Offset   []float32 `json:"offset"`
}

func parseVRM1MaterialColorBinds(raw []vrm1MaterialColorBindJSON) []MaterialColorBind {
	if len(raw) == 0 {
		return nil
	}
	binds := make([]MaterialColorBind, 0, len(raw))
	for _, b := range raw {
		if b.Material < 0 {
			continue
		}
		colorType, ok := parseMaterialColorType(b.Type)
		if !ok {
			continue
		}
		tv := [4]float32{0, 0, 0, 1}
		copy(tv[:], b.TargetValue)
		binds = append(binds, MaterialColorBind{
			Material:    b.Material,
			Type:        colorType,
			TargetValue: tv,
		})
	}
	if len(binds) == 0 {
		return nil
	}
	return binds
}

func parseVRM1TextureTransformBinds(raw []vrm1TextureTransformBindJSON) []TextureTransformBind {
	if len(raw) == 0 {
		return nil
	}
	binds := make([]TextureTransformBind, 0, len(raw))
	for _, b := range raw {
		if b.Material < 0 {
			continue
		}
		scale := [2]float32{1, 1}
		if len(b.Scale) >= 2 {
			scale = [2]float32{b.Scale[0], b.Scale[1]}
		}
		offset := [2]float32{0, 0}
		if len(b.Offset) >= 2 {
			offset = [2]float32{b.Offset[0], b.Offset[1]}
		}
		binds = append(binds, TextureTransformBind{
			Material: b.Material,
			Scale:    scale,
			Offset:   offset,
		})
	}
	if len(binds) == 0 {
		return nil
	}
	return binds
}

func convertVRM0ColorTarget(src []float32) [4]float32 {
	tv := [4]float32{0, 0, 0, 1}
	copy(tv[:], src)
	tv[0] = SRGBToLinear(tv[0])
	tv[1] = SRGBToLinear(tv[1])
	tv[2] = SRGBToLinear(tv[2])
	return tv
}

func parseVRM0MaterialValueBinds(matIndexByName map[string]int, props []VRM0MaterialValueBind) ([]MaterialColorBind, []TextureTransformBind) {
	if len(props) == 0 || len(matIndexByName) == 0 {
		return nil, nil
	}
	var colorBinds []MaterialColorBind
	var texBinds []TextureTransformBind
	for _, p := range props {
		matIdx, ok := matIndexByName[p.MaterialName]
		if !ok || matIdx < 0 {
			continue
		}
		switch p.PropertyName {
		case "_Color":
			colorBinds = append(colorBinds, MaterialColorBind{
				Material:    matIdx,
				Type:        MaterialColorBase,
				TargetValue: convertVRM0ColorTarget(p.TargetValue),
			})
		case "_ShadeColor":
			colorBinds = append(colorBinds, MaterialColorBind{
				Material:    matIdx,
				Type:        MaterialColorShade,
				TargetValue: convertVRM0ColorTarget(p.TargetValue),
			})
		case "_EmissionColor":
			colorBinds = append(colorBinds, MaterialColorBind{
				Material:    matIdx,
				Type:        MaterialColorEmission,
				TargetValue: convertVRM0ColorTarget(p.TargetValue),
			})
		case "_RimColor":
			colorBinds = append(colorBinds, MaterialColorBind{
				Material:    matIdx,
				Type:        MaterialColorRim,
				TargetValue: convertVRM0ColorTarget(p.TargetValue),
			})
		case "_OutlineColor":
			colorBinds = append(colorBinds, MaterialColorBind{
				Material:    matIdx,
				Type:        MaterialColorOutline,
				TargetValue: convertVRM0ColorTarget(p.TargetValue),
			})
		case "_MainTex_ST":
			scale := [2]float32{1, 1}
			var offX, offY float32
			if len(p.TargetValue) >= 2 {
				scale = [2]float32{p.TargetValue[0], p.TargetValue[1]}
			}
			if len(p.TargetValue) >= 3 {
				offX = p.TargetValue[2]
			}
			if len(p.TargetValue) >= 4 {
				offY = p.TargetValue[3]
			}
			texBinds = append(texBinds, TextureTransformBind{
				Material: matIdx,
				Scale:    scale,
				Offset:   [2]float32{offX, 1.0 - scale[1] - offY},
				axisMask: uvAxisBoth,
			})
		case "_MainTex_ST_S":
			scaleX := float32(1)
			var offX float32
			if len(p.TargetValue) >= 1 {
				scaleX = p.TargetValue[0]
			}
			if len(p.TargetValue) >= 3 {
				offX = p.TargetValue[2]
			}
			texBinds = append(texBinds, TextureTransformBind{
				Material: matIdx,
				Scale:    [2]float32{scaleX, 1},
				Offset:   [2]float32{offX, 0},
				axisMask: uvAxisXOnly,
			})
		case "_MainTex_ST_T":
			scaleY := float32(1)
			var offY float32
			if len(p.TargetValue) >= 2 {
				scaleY = p.TargetValue[1]
			}
			if len(p.TargetValue) >= 4 {
				offY = p.TargetValue[3]
			}
			texBinds = append(texBinds, TextureTransformBind{
				Material: matIdx,
				Scale:    [2]float32{1, scaleY},
				Offset:   [2]float32{0, 1.0 - scaleY - offY},
				axisMask: uvAxisYOnly,
			})
		}
	}
	return colorBinds, texBinds
}

// Expression defines a named VRM expression (preset or custom).
type Expression struct {
	Name                  string
	IsBinary              bool
	OverrideBlink         OverrideType
	OverrideLookAt        OverrideType
	OverrideMouth         OverrideType
	MorphTargetBinds      []MorphTargetBind
	MaterialColorBinds    []MaterialColorBind
	TextureTransformBinds []TextureTransformBind

	category       exprCategory
	weight         float32 // manual/user weight via SetValue [0, 1]
	animWeight     float32 // animation weight via setAnimValue [0, 1]
	idleWeight     float32 // procedural idle weight via setIdleValue [0, 1]
	lookAtWeight   float32 // internal weight driven by LookAtTypeExpression [0, 1]
	effectiveValue float32 // final weight after binary snapping & overrides
}

type exprCategory uint8

const (
	exprCatOther exprCategory = iota
	exprCatBlink
	exprCatLookAt
	exprCatMouth
)

func classifyExpression(name string) exprCategory {
	switch name {
	case ExpressionBlink, ExpressionBlinkLeft, ExpressionBlinkRight:
		return exprCatBlink
	case ExpressionLookUp, ExpressionLookDown, ExpressionLookLeft, ExpressionLookRight:
		return exprCatLookAt
	case ExpressionAa, ExpressionIh, ExpressionOu, ExpressionEe, ExpressionOh:
		return exprCatMouth
	default:
		return exprCatOther
	}
}

// mapVRM0BlendShapeName maps a VRM 0.x blendShapeGroup presetName/name to a VRM 1.0 expression name.
func mapVRM0BlendShapeName(presetName, groupName string) string {
	switch strings.ToLower(presetName) {
	case "joy":
		return ExpressionHappy
	case "angry":
		return ExpressionAngry
	case "sorrow":
		return ExpressionSad
	case "fun":
		return ExpressionRelaxed
	case "neutral":
		return ExpressionNeutral
	case "blink":
		return ExpressionBlink
	case "blink_l":
		return ExpressionBlinkLeft
	case "blink_r":
		return ExpressionBlinkRight
	case "a":
		return ExpressionAa
	case "i":
		return ExpressionIh
	case "u":
		return ExpressionOu
	case "e":
		return ExpressionEe
	case "o":
		return ExpressionOh
	case "lookup":
		return ExpressionLookUp
	case "lookdown":
		return ExpressionLookDown
	case "lookleft":
		return ExpressionLookLeft
	case "lookright":
		return ExpressionLookRight
	case "", "unknown":
		return groupName
	default:
		if groupName != "" {
			return groupName
		}
		return presetName
	}
}

// ExpressionManager manages expression weights, override rules, and morph target evaluation.
type ExpressionManager struct {
	expressions  []Expression
	nameToIdx    map[string]int
	sortedNames  []string
	weightsDirty bool
}

func newExpressionManager(exprs []Expression) *ExpressionManager {
	em := &ExpressionManager{
		expressions: make([]Expression, 0, len(exprs)),
		nameToIdx:   make(map[string]int, len(exprs)),
	}
	for _, e := range exprs {
		if e.Name == "" {
			continue
		}
		e.category = classifyExpression(e.Name)
		if existingIdx, exists := em.nameToIdx[e.Name]; exists {
			// Merge binds if duplicate expression name appears.
			em.expressions[existingIdx].MorphTargetBinds = append(
				em.expressions[existingIdx].MorphTargetBinds,
				e.MorphTargetBinds...,
			)
			em.expressions[existingIdx].MaterialColorBinds = append(
				em.expressions[existingIdx].MaterialColorBinds,
				e.MaterialColorBinds...,
			)
			em.expressions[existingIdx].TextureTransformBinds = append(
				em.expressions[existingIdx].TextureTransformBinds,
				e.TextureTransformBinds...,
			)
			continue
		}
		em.nameToIdx[e.Name] = len(em.expressions)
		em.expressions = append(em.expressions, e)
	}
	em.sortedNames = make([]string, len(em.expressions))
	for i := range em.expressions {
		em.sortedNames[i] = em.expressions[i].Name
	}
	sort.Strings(em.sortedNames)
	return em
}

// SetValue sets the manual/user weight (clamped to [0, 1]) for the named expression.
// Layered animation, idle, and lookAt weights are stored separately so setting a manual
// weight to 0 never clobbers auto-blinking or active VRMA facial animations.
func (em *ExpressionManager) SetValue(name string, weight float32) {
	if em == nil {
		return
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return
	}
	em.expressions[idx].weight = clamp32(weight, 0, 1)
	em.weightsDirty = true
}

// UserValue returns only the manual/user-assigned weight for the named expression.
func (em *ExpressionManager) UserValue(name string) float32 {
	if em == nil {
		return 0
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return 0
	}
	return em.expressions[idx].weight
}

// Value returns the combined pre-override weight (max of manual, animation, and idle layers)
// for the named expression.
func (em *ExpressionManager) Value(name string) float32 {
	if em == nil {
		return 0
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return 0
	}
	e := &em.expressions[idx]
	return max32(e.weight, max32(e.animWeight, e.idleWeight))
}

func (em *ExpressionManager) setAnimValue(name string, weight float32) {
	if em == nil {
		return
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return
	}
	em.expressions[idx].animWeight = clamp32(weight, 0, 1)
	em.weightsDirty = true
}

func (em *ExpressionManager) clearAnimValues() {
	if em == nil {
		return
	}
	for i := range em.expressions {
		em.expressions[i].animWeight = 0
	}
	em.weightsDirty = true
}

func (em *ExpressionManager) setIdleValue(name string, weight float32) {
	if em == nil {
		return
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return
	}
	em.expressions[idx].idleWeight = clamp32(weight, 0, 1)
	em.weightsDirty = true
}

func (em *ExpressionManager) clearIdleValues() {
	if em == nil {
		return
	}
	for i := range em.expressions {
		em.expressions[i].idleWeight = 0
	}
	em.weightsDirty = true
}

// EffectiveValue returns the final evaluated weight after binary quantization and override rules.
func (em *ExpressionManager) EffectiveValue(name string) float32 {
	if em == nil {
		return 0
	}
	idx, ok := em.nameToIdx[name]
	if !ok {
		return 0
	}
	return em.expressions[idx].effectiveValue
}

// Has reports whether the named expression exists on this model.
func (em *ExpressionManager) Has(name string) bool {
	if em == nil {
		return false
	}
	_, ok := em.nameToIdx[name]
	return ok
}

// Names returns all available expression names in sorted order.
func (em *ExpressionManager) Names() []string {
	if em == nil || len(em.sortedNames) == 0 {
		return nil
	}
	out := make([]string, len(em.sortedNames))
	copy(out, em.sortedNames)
	return out
}

// Reset sets all expression weights across all layers back to zero.
func (em *ExpressionManager) Reset() {
	if em == nil {
		return
	}
	for i := range em.expressions {
		em.expressions[i].weight = 0
		em.expressions[i].animWeight = 0
		em.expressions[i].idleWeight = 0
		em.expressions[i].lookAtWeight = 0
		em.expressions[i].effectiveValue = 0
	}
	em.weightsDirty = false
}

func (em *ExpressionManager) setLookAtWeight(name string, weight float32) {
	if em == nil {
		return
	}
	if idx, ok := em.nameToIdx[name]; ok {
		em.expressions[idx].lookAtWeight = clamp32(weight, 0, 1)
		em.weightsDirty = true
	}
}

func (em *ExpressionManager) setLookAtWeights(up, down, left, right float32) {
	if em == nil {
		return
	}
	em.setLookAtWeight(ExpressionLookUp, up)
	em.setLookAtWeight(ExpressionLookDown, down)
	em.setLookAtWeight(ExpressionLookLeft, left)
	em.setLookAtWeight(ExpressionLookRight, right)
}

func (em *ExpressionManager) clearLookAtWeights() {
	em.setLookAtWeights(0, 0, 0, 0)
}

// evaluateWeights computes each expression's effectiveValue respecting isBinary and override rules.
func (em *ExpressionManager) evaluateWeights() {
	if em == nil || len(em.expressions) == 0 {
		return
	}

	var blinkBlock, lookAtBlock, mouthBlock bool
	var blinkBlend, lookAtBlend, mouthBlend float32

	// Pass 1: combine layered weights, quantize binary sources (> 0.5), and accumulate overrides.
	for i := range em.expressions {
		e := &em.expressions[i]
		raw := clamp32(max32(e.weight, max32(e.animWeight, max32(e.idleWeight, e.lookAtWeight))), 0, 1)
		overrideW := raw
		if e.IsBinary {
			if raw > 0.5 {
				overrideW = 1
			} else {
				overrideW = 0
			}
		}
		// Store pre-override raw weight for target categories so blend suppression
		// interacts cleanly with final binary snapping in Pass 2.
		e.effectiveValue = raw

		if overrideW <= 0 {
			continue
		}
		if e.category != exprCatBlink {
			switch e.OverrideBlink {
			case OverrideBlock:
				blinkBlock = true
			case OverrideBlend:
				blinkBlend += overrideW
			}
		}
		if e.category != exprCatLookAt {
			switch e.OverrideLookAt {
			case OverrideBlock:
				lookAtBlock = true
			case OverrideBlend:
				lookAtBlend += overrideW
			}
		}
		if e.category != exprCatMouth {
			switch e.OverrideMouth {
			case OverrideBlock:
				mouthBlock = true
			case OverrideBlend:
				mouthBlend += overrideW
			}
		}
	}

	blinkMul := float32(1)
	if blinkBlock {
		blinkMul = 0
	} else if blinkBlend > 0 {
		blinkMul = clamp32(1-blinkBlend, 0, 1)
	}

	lookAtMul := float32(1)
	if lookAtBlock {
		lookAtMul = 0
	} else if lookAtBlend > 0 {
		lookAtMul = clamp32(1-lookAtBlend, 0, 1)
	}

	mouthMul := float32(1)
	if mouthBlock {
		mouthMul = 0
	} else if mouthBlend > 0 {
		mouthMul = clamp32(1-mouthBlend, 0, 1)
	}

	// Pass 2: apply override multipliers and final binary quantization (> 0.5 per VRM 1.0 spec).
	for i := range em.expressions {
		e := &em.expressions[i]
		w := e.effectiveValue
		if w <= 0 {
			continue
		}
		switch e.category {
		case exprCatBlink:
			w *= blinkMul
		case exprCatLookAt:
			w *= lookAtMul
		case exprCatMouth:
			w *= mouthMul
		}
		if e.IsBinary {
			if w > 0.5 {
				w = 1
			} else {
				w = 0
			}
		}
		e.effectiveValue = w
	}

	em.weightsDirty = false
}

// evaluate computes effective weights respecting isBinary and override rules,
// then accumulates morph target weights onto each mesh's scratch buffer.
func (em *ExpressionManager) evaluate(meshes []runtimeMesh) {
	// Reset mesh morph weights to their default weights.
	for i := range meshes {
		m := &meshes[i]
		if len(m.morphWeights) == 0 {
			continue
		}
		copy(m.morphWeights, m.defaultWeights)
	}
	if em == nil || len(em.expressions) == 0 {
		return
	}

	em.evaluateWeights()

	for i := range em.expressions {
		e := &em.expressions[i]
		w := e.effectiveValue
		if w <= 0 {
			continue
		}
		for _, bind := range e.MorphTargetBinds {
			if bind.Mesh < 0 || bind.Mesh >= len(meshes) {
				continue
			}
			mw := meshes[bind.Mesh].morphWeights
			if bind.Index < 0 || bind.Index >= len(mw) {
				continue
			}
			mw[bind.Index] += w * bind.Weight
		}
	}
}

// evaluateInstances computes effective expression weights and accumulates morph target weights
// onto each meshInstance's per-instance morphWeights slice.
// VRM 1.0 binds (bind.Node >= 0) target only the matching node's meshInstance;
// VRM 0.x binds (bind.Node < 0) target all instances referencing bind.Mesh.
func (em *ExpressionManager) evaluateInstances(instances []meshInstance, meshes []runtimeMesh) {
	for ii := range instances {
		inst := &instances[ii]
		if len(inst.morphWeights) == 0 {
			continue
		}
		if len(inst.defaultWeights) > 0 {
			copy(inst.morphWeights, inst.defaultWeights)
		} else if inst.meshIdx >= 0 && inst.meshIdx < len(meshes) {
			copy(inst.morphWeights, meshes[inst.meshIdx].defaultWeights)
		} else {
			clear(inst.morphWeights)
		}
	}
	if em == nil || len(em.expressions) == 0 {
		return
	}

	em.evaluateWeights()

	for i := range em.expressions {
		e := &em.expressions[i]
		w := e.effectiveValue
		if w <= 0 {
			continue
		}
		for _, bind := range e.MorphTargetBinds {
			if bind.Index < 0 {
				continue
			}
			if bind.Node >= 0 {
				for ii := range instances {
					if instances[ii].nodeIdx == bind.Node {
						mw := instances[ii].morphWeights
						if bind.Index < len(mw) {
							mw[bind.Index] += w * bind.Weight
						}
						break
					}
				}
			} else if bind.Mesh >= 0 {
				for ii := range instances {
					if instances[ii].meshIdx == bind.Mesh {
						mw := instances[ii].morphWeights
						if bind.Index < len(mw) {
							mw[bind.Index] += w * bind.Weight
						}
					}
				}
			}
		}
	}
}

// ApplyMaterials copies base into dst and applies all active expressions'
// MaterialColorBinds and TextureTransformBinds according to the VRM 1.0 specification.
// It performs zero heap allocations.
func (em *ExpressionManager) ApplyMaterials(base []MToonMaterial, dst []MToonMaterial) {
	n := len(base)
	if len(dst) < n {
		n = len(dst)
	}
	if n == 0 {
		return
	}
	copy(dst[:n], base[:n])

	if em == nil || len(em.expressions) == 0 {
		return
	}
	if em.weightsDirty {
		em.evaluateWeights()
	}

	hasColorBinds := false
	for i := range em.expressions {
		e := &em.expressions[i]
		w := e.effectiveValue
		if w <= 0 {
			continue
		}
		for _, bind := range e.MaterialColorBinds {
			if bind.Material < 0 || bind.Material >= n {
				continue
			}
			b := &base[bind.Material]
			d := &dst[bind.Material]
			switch bind.Type {
			case MaterialColorBase:
				d.BaseColorFactor[0] += (bind.TargetValue[0] - b.BaseColorFactor[0]) * w
				d.BaseColorFactor[1] += (bind.TargetValue[1] - b.BaseColorFactor[1]) * w
				d.BaseColorFactor[2] += (bind.TargetValue[2] - b.BaseColorFactor[2]) * w
				d.BaseColorFactor[3] += (bind.TargetValue[3] - b.BaseColorFactor[3]) * w
				hasColorBinds = true
			case MaterialColorEmission:
				d.EmissiveFactor[0] += (bind.TargetValue[0] - b.EmissiveFactor[0]) * w
				d.EmissiveFactor[1] += (bind.TargetValue[1] - b.EmissiveFactor[1]) * w
				d.EmissiveFactor[2] += (bind.TargetValue[2] - b.EmissiveFactor[2]) * w
				hasColorBinds = true
			case MaterialColorShade:
				d.ShadeColorFactor[0] += (bind.TargetValue[0] - b.ShadeColorFactor[0]) * w
				d.ShadeColorFactor[1] += (bind.TargetValue[1] - b.ShadeColorFactor[1]) * w
				d.ShadeColorFactor[2] += (bind.TargetValue[2] - b.ShadeColorFactor[2]) * w
				hasColorBinds = true
			case MaterialColorMatCap:
				d.MatCapFactor[0] += (bind.TargetValue[0] - b.MatCapFactor[0]) * w
				d.MatCapFactor[1] += (bind.TargetValue[1] - b.MatCapFactor[1]) * w
				d.MatCapFactor[2] += (bind.TargetValue[2] - b.MatCapFactor[2]) * w
				hasColorBinds = true
			case MaterialColorRim:
				d.ParametricRimColor[0] += (bind.TargetValue[0] - b.ParametricRimColor[0]) * w
				d.ParametricRimColor[1] += (bind.TargetValue[1] - b.ParametricRimColor[1]) * w
				d.ParametricRimColor[2] += (bind.TargetValue[2] - b.ParametricRimColor[2]) * w
				hasColorBinds = true
			case MaterialColorOutline:
				d.OutlineColorFactor[0] += (bind.TargetValue[0] - b.OutlineColorFactor[0]) * w
				d.OutlineColorFactor[1] += (bind.TargetValue[1] - b.OutlineColorFactor[1]) * w
				d.OutlineColorFactor[2] += (bind.TargetValue[2] - b.OutlineColorFactor[2]) * w
				hasColorBinds = true
			}
		}
		for _, bind := range e.TextureTransformBinds {
			if bind.Material < 0 || bind.Material >= n {
				continue
			}
			b := &base[bind.Material]
			d := &dst[bind.Material]
			if bind.axisMask != uvAxisYOnly {
				d.UVScale[0] += (bind.Scale[0] - b.UVScale[0]) * w
				d.UVOffset[0] += (bind.Offset[0] - b.UVOffset[0]) * w
			}
			if bind.axisMask != uvAxisXOnly {
				d.UVScale[1] += (bind.Scale[1] - b.UVScale[1]) * w
				d.UVOffset[1] += (bind.Offset[1] - b.UVOffset[1]) * w
			}
		}
	}

	if !hasColorBinds {
		return
	}

	// Clamp accumulated color deltas once after blending all expressions.
	for i := range em.expressions {
		e := &em.expressions[i]
		if e.effectiveValue <= 0 || len(e.MaterialColorBinds) == 0 {
			continue
		}
		for _, bind := range e.MaterialColorBinds {
			if bind.Material < 0 || bind.Material >= n {
				continue
			}
			d := &dst[bind.Material]
			switch bind.Type {
			case MaterialColorBase:
				d.BaseColorFactor[0] = clamp32(d.BaseColorFactor[0], 0, 1)
				d.BaseColorFactor[1] = clamp32(d.BaseColorFactor[1], 0, 1)
				d.BaseColorFactor[2] = clamp32(d.BaseColorFactor[2], 0, 1)
				d.BaseColorFactor[3] = clamp32(d.BaseColorFactor[3], 0, 1)
			case MaterialColorEmission:
				if d.EmissiveFactor[0] < 0 {
					d.EmissiveFactor[0] = 0
				}
				if d.EmissiveFactor[1] < 0 {
					d.EmissiveFactor[1] = 0
				}
				if d.EmissiveFactor[2] < 0 {
					d.EmissiveFactor[2] = 0
				}
			case MaterialColorShade:
				d.ShadeColorFactor[0] = clamp32(d.ShadeColorFactor[0], 0, 1)
				d.ShadeColorFactor[1] = clamp32(d.ShadeColorFactor[1], 0, 1)
				d.ShadeColorFactor[2] = clamp32(d.ShadeColorFactor[2], 0, 1)
			case MaterialColorMatCap:
				d.MatCapFactor[0] = clamp32(d.MatCapFactor[0], 0, 1)
				d.MatCapFactor[1] = clamp32(d.MatCapFactor[1], 0, 1)
				d.MatCapFactor[2] = clamp32(d.MatCapFactor[2], 0, 1)
			case MaterialColorRim:
				d.ParametricRimColor[0] = clamp32(d.ParametricRimColor[0], 0, 1)
				d.ParametricRimColor[1] = clamp32(d.ParametricRimColor[1], 0, 1)
				d.ParametricRimColor[2] = clamp32(d.ParametricRimColor[2], 0, 1)
			case MaterialColorOutline:
				d.OutlineColorFactor[0] = clamp32(d.OutlineColorFactor[0], 0, 1)
				d.OutlineColorFactor[1] = clamp32(d.OutlineColorFactor[1], 0, 1)
				d.OutlineColorFactor[2] = clamp32(d.OutlineColorFactor[2], 0, 1)
			}
		}
	}
}
