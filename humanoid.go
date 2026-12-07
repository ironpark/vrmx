package vrmx

import "math"

// HumanoidBone identifies one of the 55 standard VRM 1.0 humanoid bones.
type HumanoidBone string

// Standard VRM 1.0 humanoid bone names (55 total).
const (
	// Torso (5)
	BoneHips       HumanoidBone = "hips"
	BoneSpine      HumanoidBone = "spine"
	BoneChest      HumanoidBone = "chest"
	BoneUpperChest HumanoidBone = "upperChest"
	BoneNeck       HumanoidBone = "neck"

	// Head (4)
	BoneHead     HumanoidBone = "head"
	BoneLeftEye  HumanoidBone = "leftEye"
	BoneRightEye HumanoidBone = "rightEye"
	BoneJaw      HumanoidBone = "jaw"

	// Left Leg (4)
	BoneLeftUpperLeg HumanoidBone = "leftUpperLeg"
	BoneLeftLowerLeg HumanoidBone = "leftLowerLeg"
	BoneLeftFoot     HumanoidBone = "leftFoot"
	BoneLeftToes     HumanoidBone = "leftToes"

	// Right Leg (4)
	BoneRightUpperLeg HumanoidBone = "rightUpperLeg"
	BoneRightLowerLeg HumanoidBone = "rightLowerLeg"
	BoneRightFoot     HumanoidBone = "rightFoot"
	BoneRightToes     HumanoidBone = "rightToes"

	// Left Arm (4)
	BoneLeftShoulder HumanoidBone = "leftShoulder"
	BoneLeftUpperArm HumanoidBone = "leftUpperArm"
	BoneLeftLowerArm HumanoidBone = "leftLowerArm"
	BoneLeftHand     HumanoidBone = "leftHand"

	// Right Arm (4)
	BoneRightShoulder HumanoidBone = "rightShoulder"
	BoneRightUpperArm HumanoidBone = "rightUpperArm"
	BoneRightLowerArm HumanoidBone = "rightLowerArm"
	BoneRightHand     HumanoidBone = "rightHand"

	// Left Hand Fingers (15)
	BoneLeftThumbMetacarpal    HumanoidBone = "leftThumbMetacarpal"
	BoneLeftThumbProximal      HumanoidBone = "leftThumbProximal"
	BoneLeftThumbDistal        HumanoidBone = "leftThumbDistal"
	BoneLeftIndexProximal      HumanoidBone = "leftIndexProximal"
	BoneLeftIndexIntermediate  HumanoidBone = "leftIndexIntermediate"
	BoneLeftIndexDistal        HumanoidBone = "leftIndexDistal"
	BoneLeftMiddleProximal     HumanoidBone = "leftMiddleProximal"
	BoneLeftMiddleIntermediate HumanoidBone = "leftMiddleIntermediate"
	BoneLeftMiddleDistal       HumanoidBone = "leftMiddleDistal"
	BoneLeftRingProximal       HumanoidBone = "leftRingProximal"
	BoneLeftRingIntermediate   HumanoidBone = "leftRingIntermediate"
	BoneLeftRingDistal         HumanoidBone = "leftRingDistal"
	BoneLeftLittleProximal     HumanoidBone = "leftLittleProximal"
	BoneLeftLittleIntermediate HumanoidBone = "leftLittleIntermediate"
	BoneLeftLittleDistal       HumanoidBone = "leftLittleDistal"

	// Right Hand Fingers (15)
	BoneRightThumbMetacarpal    HumanoidBone = "rightThumbMetacarpal"
	BoneRightThumbProximal      HumanoidBone = "rightThumbProximal"
	BoneRightThumbDistal        HumanoidBone = "rightThumbDistal"
	BoneRightIndexProximal      HumanoidBone = "rightIndexProximal"
	BoneRightIndexIntermediate  HumanoidBone = "rightIndexIntermediate"
	BoneRightIndexDistal        HumanoidBone = "rightIndexDistal"
	BoneRightMiddleProximal     HumanoidBone = "rightMiddleProximal"
	BoneRightMiddleIntermediate HumanoidBone = "rightMiddleIntermediate"
	BoneRightMiddleDistal       HumanoidBone = "rightMiddleDistal"
	BoneRightRingProximal       HumanoidBone = "rightRingProximal"
	BoneRightRingIntermediate   HumanoidBone = "rightRingIntermediate"
	BoneRightRingDistal         HumanoidBone = "rightRingDistal"
	BoneRightLittleProximal     HumanoidBone = "rightLittleProximal"
	BoneRightLittleIntermediate HumanoidBone = "rightLittleIntermediate"
	BoneRightLittleDistal       HumanoidBone = "rightLittleDistal"
)

// AllHumanoidBones lists all 55 standard VRM 1.0 humanoid bones in canonical order.
var AllHumanoidBones = []HumanoidBone{
	BoneHips, BoneSpine, BoneChest, BoneUpperChest, BoneNeck,
	BoneHead, BoneLeftEye, BoneRightEye, BoneJaw,
	BoneLeftUpperLeg, BoneLeftLowerLeg, BoneLeftFoot, BoneLeftToes,
	BoneRightUpperLeg, BoneRightLowerLeg, BoneRightFoot, BoneRightToes,
	BoneLeftShoulder, BoneLeftUpperArm, BoneLeftLowerArm, BoneLeftHand,
	BoneRightShoulder, BoneRightUpperArm, BoneRightLowerArm, BoneRightHand,
	BoneLeftThumbMetacarpal, BoneLeftThumbProximal, BoneLeftThumbDistal,
	BoneLeftIndexProximal, BoneLeftIndexIntermediate, BoneLeftIndexDistal,
	BoneLeftMiddleProximal, BoneLeftMiddleIntermediate, BoneLeftMiddleDistal,
	BoneLeftRingProximal, BoneLeftRingIntermediate, BoneLeftRingDistal,
	BoneLeftLittleProximal, BoneLeftLittleIntermediate, BoneLeftLittleDistal,
	BoneRightThumbMetacarpal, BoneRightThumbProximal, BoneRightThumbDistal,
	BoneRightIndexProximal, BoneRightIndexIntermediate, BoneRightIndexDistal,
	BoneRightMiddleProximal, BoneRightMiddleIntermediate, BoneRightMiddleDistal,
	BoneRightRingProximal, BoneRightRingIntermediate, BoneRightRingDistal,
	BoneRightLittleProximal, BoneRightLittleIntermediate, BoneRightLittleDistal,
}

var validHumanoidBoneSet = func() map[HumanoidBone]struct{} {
	m := make(map[HumanoidBone]struct{}, len(AllHumanoidBones))
	for _, b := range AllHumanoidBones {
		m[b] = struct{}{}
	}
	return m
}()

// mapVRM0BoneName converts a VRM 0.x humanoid bone name to the VRM 1.0 HumanoidBone name.
func mapVRM0BoneName(name string) (HumanoidBone, bool) {
	switch name {
	case "leftThumbProximal":
		return BoneLeftThumbMetacarpal, true
	case "leftThumbIntermediate":
		return BoneLeftThumbProximal, true
	case "leftThumbDistal":
		return BoneLeftThumbDistal, true
	case "rightThumbProximal":
		return BoneRightThumbMetacarpal, true
	case "rightThumbIntermediate":
		return BoneRightThumbProximal, true
	case "rightThumbDistal":
		return BoneRightThumbDistal, true
	default:
		b := HumanoidBone(name)
		_, ok := validHumanoidBoneSet[b]
		return b, ok
	}
}

type humanoidBoneBinding struct {
	bone               HumanoidBone
	nodeIndex          int
	normRot            Quat // user/relaxed normalized rotation (identity at rest)
	hasUserRot         bool
	animRot            Quat // VRMA animation normalized rotation
	hasAnimRot         bool
	idleOffset         Quat // additive idle offset (breathing/head sway)
	hasIdleOffset      bool
	restWorldRot       Quat // node world rotation in rest pose (VRM 1.0 normalized world space)
	parentRestWorldInv Quat // inverse of parent's world rotation in rest pose
	parentRestScale    Vec3 // parent's world scale in rest pose
}

func isQuatIdentity(q Quat) bool {
	return q.X*q.X+q.Y*q.Y+q.Z*q.Z <= 1e-12
}

func (b *humanoidBoneBinding) effectiveRot() Quat {
	base := b.normRot
	if b.hasAnimRot {
		base = b.animRot
	}
	if b.hasIdleOffset {
		return base.Mul(b.idleOffset).Normalize()
	}
	return base
}

// Humanoid manages the VRM humanoid bone mapping and layered normalized pose state.
type Humanoid struct {
	model           *Model
	bindings        []humanoidBoneBinding
	boneToIdx       map[HumanoidBone]int
	nodeToIdx       map[int]int
	hipsBindingIdx  int
	hipsTranslation Vec3
	animHips        Vec3
	hasAnimHips     bool
	restHipsPos     Vec3
}

func newHumanoid(model *Model, boneMap map[HumanoidBone]int) *Humanoid {
	h := &Humanoid{
		model:          model,
		bindings:       make([]humanoidBoneBinding, 0, len(boneMap)),
		boneToIdx:      make(map[HumanoidBone]int, len(boneMap)),
		nodeToIdx:      make(map[int]int, len(boneMap)),
		hipsBindingIdx: -1,
	}

	// Build in canonical order for deterministic evaluation.
	for _, bone := range AllHumanoidBones {
		nodeIdx, ok := boneMap[bone]
		if !ok || nodeIdx < 0 || nodeIdx >= len(model.nodes) {
			continue
		}
		node := &model.nodes[nodeIdx]
		_, restWorldRot, _ := Mat4Decompose(node.restWorldMat)

		var parentRestRot Quat
		parentRestScale := Vec3{1, 1, 1}
		if node.parent >= 0 {
			_, parentRestRot, parentRestScale = Mat4Decompose(model.nodes[node.parent].restWorldMat)
		} else {
			_, parentRestRot, parentRestScale = Mat4Decompose(model.rootMat)
		}

		idx := len(h.bindings)
		h.bindings = append(h.bindings, humanoidBoneBinding{
			bone:               bone,
			nodeIndex:          nodeIdx,
			normRot:            QuatIdentity(),
			animRot:            QuatIdentity(),
			idleOffset:         QuatIdentity(),
			restWorldRot:       restWorldRot,
			parentRestWorldInv: parentRestRot.Inverse(),
			parentRestScale:    parentRestScale,
		})
		h.boneToIdx[bone] = idx
		h.nodeToIdx[nodeIdx] = idx
		if bone == BoneHips {
			h.hipsBindingIdx = idx
			h.restHipsPos = Mat4Translation(node.restWorldMat)
		}
	}

	return h
}

// BoneNode returns the scene node index for bone, or -1 if unmapped.
func (h *Humanoid) BoneNode(bone HumanoidBone) int {
	if h == nil {
		return -1
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return -1
	}
	return h.bindings[idx].nodeIndex
}

// BoneWorldPosition returns the current world-space position of bone.
func (h *Humanoid) BoneWorldPosition(bone HumanoidBone) (Vec3, bool) {
	nodeIdx := h.BoneNode(bone)
	if nodeIdx < 0 || nodeIdx >= len(h.model.nodes) {
		return Vec3{}, false
	}
	return Mat4Translation(h.model.nodes[nodeIdx].worldMat), true
}

// SetNormalizedRotation sets the user/manual normalized local rotation for bone.
// In VRM 1.0 normalized space, identity is the model's T-pose and axes align with
// +X (avatar's left), +Y (up), +Z (avatar's forward).
func (h *Humanoid) SetNormalizedRotation(bone HumanoidBone, q Quat) {
	if h == nil {
		return
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return
	}
	norm := q.Normalize()
	h.bindings[idx].normRot = norm
	h.bindings[idx].hasUserRot = !isQuatIdentity(norm)
}

// NormalizedRotation returns the current effective normalized rotation of bone
// (combining active animation or user rotation with any additive idle offset).
func (h *Humanoid) NormalizedRotation(bone HumanoidBone) Quat {
	if h == nil {
		return QuatIdentity()
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return QuatIdentity()
	}
	return h.bindings[idx].effectiveRot()
}

func (h *Humanoid) setAnimRotation(bone HumanoidBone, q Quat) {
	if h == nil {
		return
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return
	}
	h.bindings[idx].animRot = q.Normalize()
	h.bindings[idx].hasAnimRot = true
}

func (h *Humanoid) setAnimHipsTranslation(v Vec3) {
	if h == nil {
		return
	}
	h.animHips = v
	h.hasAnimHips = true
}

func (h *Humanoid) clearAnimPose() {
	if h == nil {
		return
	}
	for i := range h.bindings {
		h.bindings[i].animRot = QuatIdentity()
		h.bindings[i].hasAnimRot = false
	}
	h.animHips = Vec3{}
	h.hasAnimHips = false
}

func (h *Humanoid) setIdleOffset(bone HumanoidBone, q Quat) {
	if h == nil {
		return
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return
	}
	norm := q.Normalize()
	h.bindings[idx].idleOffset = norm
	h.bindings[idx].hasIdleOffset = !isQuatIdentity(norm)
}

func (h *Humanoid) clearIdleOffsets() {
	if h == nil {
		return
	}
	for i := range h.bindings {
		h.bindings[i].idleOffset = QuatIdentity()
		h.bindings[i].hasIdleOffset = false
	}
}

// HasActivePose reports whether nodeIdx is a mapped humanoid bone with an active
// user, animation, or idle pose override.
func (h *Humanoid) HasActivePose(nodeIdx int) bool {
	if h == nil {
		return false
	}
	idx, ok := h.nodeToIdx[nodeIdx]
	if !ok {
		return false
	}
	b := &h.bindings[idx]
	if b.hasUserRot || b.hasAnimRot || b.hasIdleOffset {
		return true
	}
	if idx == h.hipsBindingIdx && (h.hasAnimHips || h.hipsTranslation.LenSq() > 0) {
		return true
	}
	return false
}

// SetHipsTranslation sets the world-space displacement of the hips from rest pose.
func (h *Humanoid) SetHipsTranslation(v Vec3) {
	if h == nil {
		return
	}
	h.hipsTranslation = v
}

// HipsTranslation returns the current effective hips displacement from rest pose.
func (h *Humanoid) HipsTranslation() Vec3 {
	if h == nil {
		return Vec3{}
	}
	if h.hasAnimHips {
		return h.animHips
	}
	return h.hipsTranslation
}

// RestHipsHeight returns the Y height of the hips bone in rest pose.
func (h *Humanoid) RestHipsHeight() float32 {
	if h == nil || h.hipsBindingIdx < 0 {
		return 0
	}
	return h.restHipsPos.Y
}

// ResetPose resets all user humanoid bone rotations to identity and hips translation to zero.
func (h *Humanoid) ResetPose() {
	if h == nil {
		return
	}
	for i := range h.bindings {
		h.bindings[i].normRot = QuatIdentity()
		h.bindings[i].hasUserRot = false
	}
	h.hipsTranslation = Vec3{}
}

// SetRelaxedPose resets the humanoid pose and applies a natural relaxed standing A-pose.
//
// In VRM 1.0 normalized bone space (+X avatar's left, +Y up, +Z avatar's forward,
// right-handed coordinates):
//   - Left upper arm (extending along +X in T-pose) rotates by -65° around +Z to lower toward -Y.
//   - Right upper arm (extending along -X in T-pose) rotates by +65° around +Z to lower toward -Y.
//   - Left lower arm rotates by -10° around +Y for a slight forward (+Z) elbow bend.
//   - Right lower arm rotates by +10° around +Y for a slight forward (+Z) elbow bend.
func (h *Humanoid) SetRelaxedPose() {
	if h == nil {
		return
	}
	h.ResetPose()
	const degToRad = math.Pi / 180.0
	h.SetNormalizedRotation(BoneLeftUpperArm, QuatFromAxisAngle(Vec3{0, 0, 1}, -65*degToRad))
	h.SetNormalizedRotation(BoneRightUpperArm, QuatFromAxisAngle(Vec3{0, 0, 1}, 65*degToRad))
	h.SetNormalizedRotation(BoneLeftLowerArm, QuatFromAxisAngle(Vec3{0, 1, 0}, -10*degToRad))
	h.SetNormalizedRotation(BoneRightLowerArm, QuatFromAxisAngle(Vec3{0, 1, 0}, 10*degToRad))
}

// applyToNodes writes active normalized humanoid poses onto the model's node local transforms.
// Bones with no active user, animation, or idle rotation are left untouched so plain glTF
// node animations on mapped bones are not wiped at neutral.
func (h *Humanoid) applyToNodes() {
	if h == nil {
		return
	}
	nodes := h.model.nodes
	for i := range h.bindings {
		b := &h.bindings[i]
		if !b.hasUserRot && !b.hasAnimRot && !b.hasIdleOffset {
			continue
		}
		n := &nodes[b.nodeIndex]
		eff := b.effectiveRot()
		// rawLocalRot = inv(parentRestWorldRot) * eff * restWorldRot
		n.localRot = b.parentRestWorldInv.Mul(eff).Mul(b.restWorldRot).Normalize()
	}
	hipsTrans := h.hipsTranslation
	if h.hasAnimHips {
		hipsTrans = h.animHips
	}
	if h.hipsBindingIdx >= 0 && (h.hasAnimHips || hipsTrans.LenSq() > 0) {
		b := &h.bindings[h.hipsBindingIdx]
		n := &nodes[b.nodeIndex]
		delta := b.parentRestWorldInv.RotateVec3(hipsTrans)
		if math.Abs(float64(b.parentRestScale.X)) > 1e-6 {
			delta.X /= b.parentRestScale.X
		}
		if math.Abs(float64(b.parentRestScale.Y)) > 1e-6 {
			delta.Y /= b.parentRestScale.Y
		}
		if math.Abs(float64(b.parentRestScale.Z)) > 1e-6 {
			delta.Z /= b.parentRestScale.Z
		}
		n.localPos = n.restPos.Add(delta)
	}
}

// composeNormalizedRotationOnNode applies a normalized rotation directly to a specific humanoid bone's node.
// Used by LookAt (bone mode) to compose eye rotation after humanoid pose.
func (h *Humanoid) composeNormalizedRotationOnNode(bone HumanoidBone, extraNormRot Quat) {
	if h == nil {
		return
	}
	idx, ok := h.boneToIdx[bone]
	if !ok {
		return
	}
	b := &h.bindings[idx]
	combined := b.effectiveRot().Mul(extraNormRot).Normalize()
	h.model.nodes[b.nodeIndex].localRot = b.parentRestWorldInv.Mul(combined).Mul(b.restWorldRot).Normalize()
}
