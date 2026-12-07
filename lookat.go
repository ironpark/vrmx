package vrmx

import (
	"math"
	"strings"
)

// LookAtType specifies whether LookAt drives eye bones, facial expressions, or UV offsets.
type LookAtType int

const (
	LookAtTypeBone LookAtType = iota
	LookAtTypeExpression
	LookAtTypeTextureTransform
)

func parseLookAtType(name string) LookAtType {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "expression", "blendshape":
		return LookAtTypeExpression
	case "uvcoordinate", "texturetransform", "uv":
		return LookAtTypeTextureTransform
	default:
		return LookAtTypeBone
	}
}

// LookAtRangeMap linearly maps an input angle in degrees [0, InputMaxValue] to [0, OutputScale].
type LookAtRangeMap struct {
	InputMaxValue float32
	OutputScale   float32
}

// Map evaluates the clamped linear curve for a non-negative input angle in degrees.
func (r LookAtRangeMap) Map(inputDeg float32) float32 {
	if inputDeg <= 0 || r.InputMaxValue <= 1e-6 {
		return 0
	}
	t := inputDeg / r.InputMaxValue
	if t > 1 {
		t = 1
	}
	return t * r.OutputScale
}

// LookAt controls eye gaze tracking via bone rotation, expression weights, or UV offsets.
type LookAt struct {
	Type                 LookAtType
	OffsetFromHeadBone   Vec3
	RangeMapHorizInner   LookAtRangeMap
	RangeMapHorizOuter   LookAtRangeMap
	RangeMapVerticalDown LookAtRangeMap
	RangeMapVerticalUp   LookAtRangeMap
	UVMaterials          []int // material indices affected when Type == LookAtTypeTextureTransform

	hasTarget       bool
	targetPos       Vec3
	manualYawPitch  bool
	userYawDeg      float32
	userPitchDeg    float32
	hasAnimYawPitch bool
	animYawDeg      float32
	animPitchDeg    float32
	hasAnimTarget   bool
	animTargetPos   Vec3
	yawDeg          float32
	pitchDeg        float32
}

func defaultLookAt() *LookAt {
	return &LookAt{
		Type:                 LookAtTypeBone,
		RangeMapHorizInner:   LookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
		RangeMapHorizOuter:   LookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
		RangeMapVerticalDown: LookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
		RangeMapVerticalUp:   LookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
	}
}

// SetTarget aims the avatar's gaze toward worldPos.
func (l *LookAt) SetTarget(worldPos Vec3) {
	if l == nil {
		return
	}
	l.hasTarget = true
	l.manualYawPitch = false
	l.targetPos = worldPos
}

// ClearTarget disables user target tracking and resets user gaze to forward (0, 0).
func (l *LookAt) ClearTarget() {
	if l == nil {
		return
	}
	l.hasTarget = false
	l.manualYawPitch = false
	l.userYawDeg = 0
	l.userPitchDeg = 0
	if !l.hasAnimYawPitch && !l.hasAnimTarget {
		l.yawDeg = 0
		l.pitchDeg = 0
	}
}

// SetYawPitch explicitly sets user gaze yaw and pitch in degrees.
// Positive yaw looks toward the avatar's left (+X); positive pitch looks up (+Y).
func (l *LookAt) SetYawPitch(yawDeg, pitchDeg float32) {
	if l == nil {
		return
	}
	l.hasTarget = false
	l.manualYawPitch = true
	l.userYawDeg = clamp32(yawDeg, -180, 180)
	l.userPitchDeg = clamp32(pitchDeg, -90, 90)
	if !l.hasAnimYawPitch && !l.hasAnimTarget {
		l.yawDeg = l.userYawDeg
		l.pitchDeg = l.userPitchDeg
	}
}

// SetAnimYawPitch sets an animation-layer gaze yaw and pitch override in degrees
// (used by VRMA quaternion lookAt tracks). It takes precedence over user gaze until
// ClearAnimOverride is called.
func (l *LookAt) SetAnimYawPitch(yawDeg, pitchDeg float32) {
	if l == nil {
		return
	}
	l.hasAnimYawPitch = true
	l.hasAnimTarget = false
	l.animYawDeg = clamp32(yawDeg, -180, 180)
	l.animPitchDeg = clamp32(pitchDeg, -90, 90)
	l.yawDeg = l.animYawDeg
	l.pitchDeg = l.animPitchDeg
}

func (l *LookAt) setAnimTarget(worldPos Vec3) {
	if l == nil {
		return
	}
	l.hasAnimTarget = true
	l.hasAnimYawPitch = false
	l.animTargetPos = worldPos
}

// ClearAnimOverride clears any animation-layer LookAt override, restoring user gaze if active.
func (l *LookAt) ClearAnimOverride() {
	if l == nil {
		return
	}
	l.hasAnimYawPitch = false
	l.hasAnimTarget = false
	l.animYawDeg = 0
	l.animPitchDeg = 0
	if l.manualYawPitch {
		l.yawDeg = l.userYawDeg
		l.pitchDeg = l.userPitchDeg
	} else if !l.hasTarget {
		l.yawDeg = 0
		l.pitchDeg = 0
	}
}

func (l *LookAt) isActive() bool {
	return l != nil && (l.hasAnimYawPitch || l.hasAnimTarget || l.hasTarget || l.manualYawPitch)
}

// YawPitch returns the current gaze yaw and pitch in degrees.
func (l *LookAt) YawPitch() (yawDeg, pitchDeg float32) {
	if l == nil {
		return 0, 0
	}
	return l.yawDeg, l.pitchDeg
}

// evaluate computes yaw/pitch from target (if set) and applies eye bone rotations
// or lookAt expression weights. Returns true if bone local transforms were modified.
func (l *LookAt) evaluate(m *Model) bool {
	if l == nil {
		return false
	}
	if m.Expressions != nil {
		m.Expressions.clearLookAtWeights()
	}

	if !l.isActive() {
		return false
	}

	switch {
	case l.hasAnimYawPitch:
		l.yawDeg = l.animYawDeg
		l.pitchDeg = l.animPitchDeg
	case l.hasAnimTarget || l.hasTarget:
		targetPos := l.targetPos
		if l.hasAnimTarget {
			targetPos = l.animTargetPos
		}
		if m.Humanoid == nil {
			return false
		}
		headIdx := m.Humanoid.BoneNode(BoneHead)
		if headIdx < 0 || headIdx >= len(m.nodes) {
			return false
		}
		_, headNormRot, ok := m.headWorldPose()
		if !ok {
			return false
		}
		// OffsetFromHeadBone is defined in head-bone local space per VRM 1.0 spec.
		origin := Mat4TransformPoint(m.nodes[headIdx].worldMat, l.OffsetFromHeadBone)
		toTarget := targetPos.Sub(origin)
		if toTarget.LenSq() < 1e-8 {
			l.yawDeg = 0
			l.pitchDeg = 0
		} else {
			dirLocal := headNormRot.Inverse().RotateVec3(toTarget.Normalize())
			const radToDeg = 180.0 / math.Pi
			l.yawDeg = float32(math.Atan2(float64(dirLocal.X), float64(dirLocal.Z)) * radToDeg)
			horiz := math.Hypot(float64(dirLocal.X), float64(dirLocal.Z))
			l.pitchDeg = float32(math.Atan2(float64(dirLocal.Y), horiz) * radToDeg)
		}
	case l.manualYawPitch:
		l.yawDeg = l.userYawDeg
		l.pitchDeg = l.userPitchDeg
	}

	const degToRad = math.Pi / 180.0

	switch l.Type {
	case LookAtTypeBone:
		if m.Humanoid == nil {
			return false
		}
		var leftYawDeg, rightYawDeg float32
		if l.yawDeg >= 0 {
			leftYawDeg = l.RangeMapHorizOuter.Map(l.yawDeg)
			rightYawDeg = l.RangeMapHorizInner.Map(l.yawDeg)
		} else {
			leftYawDeg = -l.RangeMapHorizInner.Map(-l.yawDeg)
			rightYawDeg = -l.RangeMapHorizOuter.Map(-l.yawDeg)
		}
		var pitchOutDeg float32
		if l.pitchDeg >= 0 {
			pitchOutDeg = l.RangeMapVerticalUp.Map(l.pitchDeg)
		} else {
			pitchOutDeg = -l.RangeMapVerticalDown.Map(-l.pitchDeg)
		}
		pitchRad := pitchOutDeg * degToRad
		leftRot := QuatFromEuler(-pitchRad, leftYawDeg*degToRad, 0)
		rightRot := QuatFromEuler(-pitchRad, rightYawDeg*degToRad, 0)

		modified := false
		if m.Humanoid.BoneNode(BoneLeftEye) >= 0 {
			m.Humanoid.composeNormalizedRotationOnNode(BoneLeftEye, leftRot)
			modified = true
		}
		if m.Humanoid.BoneNode(BoneRightEye) >= 0 {
			m.Humanoid.composeNormalizedRotationOnNode(BoneRightEye, rightRot)
			modified = true
		}
		return modified

	case LookAtTypeExpression:
		if m.Expressions == nil {
			return false
		}
		var up, down, left, right float32
		if l.yawDeg >= 0 {
			left = l.RangeMapHorizOuter.Map(l.yawDeg)
		} else {
			right = l.RangeMapHorizOuter.Map(-l.yawDeg)
		}
		if l.pitchDeg >= 0 {
			up = l.RangeMapVerticalUp.Map(l.pitchDeg)
		} else {
			down = l.RangeMapVerticalDown.Map(-l.pitchDeg)
		}
		m.Expressions.setLookAtWeights(up, down, left, right)
		return false

	case LookAtTypeTextureTransform:
		// yawDeg and pitchDeg are updated above; UV offsets are applied via ApplyTextureTransform.
		return false
	}

	return false
}

// ApplyTextureTransform applies gaze-driven UV offsets to materials listed in UVMaterials
// when Type is LookAtTypeTextureTransform. It adds the mapped (yaw, pitch) delta onto each
// target material's UVOffset in dst with zero heap allocations.
func (l *LookAt) ApplyTextureTransform(dst []MToonMaterial) {
	if l == nil || l.Type != LookAtTypeTextureTransform || !l.isActive() {
		return
	}
	if len(l.UVMaterials) == 0 || len(dst) == 0 {
		return
	}

	var du, dv float32
	if l.yawDeg >= 0 {
		du = l.RangeMapHorizOuter.Map(l.yawDeg)
	} else {
		du = -l.RangeMapHorizOuter.Map(-l.yawDeg)
	}
	if l.pitchDeg >= 0 {
		dv = l.RangeMapVerticalUp.Map(l.pitchDeg)
	} else {
		dv = -l.RangeMapVerticalDown.Map(-l.pitchDeg)
	}

	for _, matIdx := range l.UVMaterials {
		if matIdx < 0 || matIdx >= len(dst) {
			continue
		}
		dst[matIdx].UVOffset[0] += du
		dst[matIdx].UVOffset[1] += dv
	}
}
