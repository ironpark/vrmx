package vrmx

import (
	"encoding/json"
	"math"
)

// ColliderShape identifies the geometry of a SpringBone collider.
type ColliderShape int

const (
	ColliderSphere ColliderShape = iota
	ColliderCapsule
	ColliderPlane
	ColliderSphereInside
	ColliderCapsuleInside
)

// SpringCollider represents a sphere, capsule, plane, or inside collider attached to a scene node.
type SpringCollider struct {
	Node   int
	Shape  ColliderShape
	Offset Vec3
	Tail   Vec3 // used for ColliderCapsule and ColliderCapsuleInside
	Normal Vec3 // used for ColliderPlane (local to Node, default (0, 0, 1))
	Radius float32

	// Per-frame cached world-space values (updated before stepping springs).
	worldHead   Vec3
	worldTail   Vec3
	worldNormal Vec3
	worldRadius float32
}

type springJoint struct {
	node         int
	childNode    int // -1 if virtual leaf tail
	centerNode   int // -1 for world space
	hitRadius    float32
	stiffness    float32
	gravityPower float32
	gravityDir   Vec3
	dragForce    float32

	boneAxis   Vec3
	boneLength float32

	// Tail positions stored in center-space (or world-space if centerNode < 0).
	prevTail    Vec3
	currentTail Vec3
	colliderIdx []int
}

const (
	springFixedDT    = 1.0 / 120.0
	springMaxSubstep = 4
)

// SpringBoneSystem simulates secondary motion (hair, skirts, accessories) using fixed-substep Verlet integration.
type SpringBoneSystem struct {
	model     *Model
	colliders []SpringCollider
	joints    []springJoint
	accum     float32
	enabled   bool
}

// Enabled reports whether spring bone simulation is active.
func (s *SpringBoneSystem) Enabled() bool {
	return s != nil && s.enabled
}

// SetEnabled enables or disables spring bone simulation.
func (s *SpringBoneSystem) SetEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.enabled = enabled
}

// JointCount returns the number of simulated spring bone segments.
func (s *SpringBoneSystem) JointCount() int {
	if s == nil {
		return 0
	}
	return len(s.joints)
}

// ColliderCount returns the number of spring bone colliders.
func (s *SpringBoneSystem) ColliderCount() int {
	if s == nil {
		return 0
	}
	return len(s.colliders)
}

// Reset snaps all spring bone chains back to their rest orientation without velocity.
func (s *SpringBoneSystem) Reset() {
	if s == nil {
		return
	}
	s.accum = 0
	if len(s.joints) == 0 {
		return
	}
	for i := range s.joints {
		j := &s.joints[i]
		node := &s.model.nodes[j.node]
		node.localRot = node.restRot
		s.model.updateSubtreeWorld(j.node)
		tailWorld := s.restTailWorld(j)
		tailSim := s.worldToCenter(j.centerNode, tailWorld)
		j.prevTail = tailSim
		j.currentTail = tailSim
	}
}

func (s *SpringBoneSystem) restTailWorld(j *springJoint) Vec3 {
	node := &s.model.nodes[j.node]
	if j.childNode >= 0 && j.childNode < len(s.model.nodes) {
		return Mat4Translation(s.model.nodes[j.childNode].worldMat)
	}
	return Mat4TransformPoint(node.worldMat, j.boneAxis.Scale(j.boneLength))
}

func (s *SpringBoneSystem) worldToCenter(centerNode int, p Vec3) Vec3 {
	if centerNode < 0 || centerNode >= len(s.model.nodes) {
		return p
	}
	inv, ok := Mat4Invert(s.model.nodes[centerNode].worldMat)
	if !ok {
		return p
	}
	return Mat4TransformPoint(inv, p)
}

func (s *SpringBoneSystem) centerToWorld(centerNode int, p Vec3) Vec3 {
	if centerNode < 0 || centerNode >= len(s.model.nodes) {
		return p
	}
	return Mat4TransformPoint(s.model.nodes[centerNode].worldMat, p)
}

func (s *SpringBoneSystem) updateColliders() {
	for i := range s.colliders {
		c := &s.colliders[i]
		if c.Node < 0 || c.Node >= len(s.model.nodes) {
			continue
		}
		wm := s.model.nodes[c.Node].worldMat
		c.worldHead = Mat4TransformPoint(wm, c.Offset)
		switch c.Shape {
		case ColliderCapsule, ColliderCapsuleInside:
			c.worldTail = Mat4TransformPoint(wm, c.Tail)
		case ColliderPlane:
			localNormal := c.Normal
			if localNormal.LenSq() < 1e-8 {
				localNormal = Vec3{0, 0, 1}
			}
			normMat := inverseTranspose3x3(wm)
			wn := Mat4TransformDir(normMat, localNormal).Normalize()
			if wn.LenSq() < 1e-8 {
				wn = Vec3{0, 0, 1}
			}
			c.worldNormal = wn
		}
		_, _, scale := Mat4Decompose(wm)
		maxScale := max32(float32(math.Abs(float64(scale.X))),
			max32(float32(math.Abs(float64(scale.Y))), float32(math.Abs(float64(scale.Z)))))
		if maxScale < 1e-6 {
			maxScale = 1
		}
		c.worldRadius = c.Radius * maxScale
	}
}

// step advances Verlet physics using a fixed 120Hz substep accumulator (capped at
// springMaxSubstep substeps per frame) so behavior stays consistent across 10fps-120fps.
func (s *SpringBoneSystem) step(dt float32) {
	if s == nil || !s.enabled || len(s.joints) == 0 {
		return
	}
	if math.IsNaN(float64(dt)) || math.IsInf(float64(dt), 0) || dt <= 0 {
		s.stepOnce(0)
		return
	}
	const maxAccum = springFixedDT * springMaxSubstep
	s.accum += dt
	if s.accum > maxAccum {
		s.accum = maxAccum
	}
	steps := 0
	for s.accum >= springFixedDT && steps < springMaxSubstep {
		s.stepOnce(springFixedDT)
		s.accum -= springFixedDT
		steps++
	}
	if steps == 0 {
		s.stepOnce(0)
	}
}

func (s *SpringBoneSystem) stepOnce(dt float32) {
	s.updateColliders()

	nodes := s.model.nodes
	for i := range s.joints {
		j := &s.joints[i]
		if j.boneLength < 1e-6 {
			continue
		}
		node := &nodes[j.node]

		var parentWorldRot Quat
		if node.parent >= 0 {
			_, parentWorldRot, _ = Mat4Decompose(nodes[node.parent].worldMat)
		} else {
			_, parentWorldRot, _ = Mat4Decompose(s.model.rootMat)
		}

		headPos := Mat4Translation(node.worldMat)
		restWorldRot := parentWorldRot.Mul(node.restRot).Normalize()
		restDirWorld := restWorldRot.RotateVec3(j.boneAxis).Normalize()

		currTailWorld := s.centerToWorld(j.centerNode, j.currentTail)
		prevTailWorld := s.centerToWorld(j.centerNode, j.prevTail)

		var nextTailWorld Vec3
		if dt > 0 {
			// Verlet integration step
			inertia := currTailWorld.Sub(prevTailWorld).Scale(1.0 - clamp32(j.dragForce, 0, 1))
			stiffnessForce := restDirWorld.Scale(j.stiffness * dt)
			externalForce := j.gravityDir.Scale(j.gravityPower * dt)

			nextTailWorld = currTailWorld.Add(inertia).Add(stiffnessForce).Add(externalForce)
			nextTailWorld = constrainLength(headPos, nextTailWorld, j.boneLength, restDirWorld)

			// Resolve collisions against all attached colliders (sphere, capsule, plane, inside sphere/capsule).
			for _, ci := range j.colliderIdx {
				c := &s.colliders[ci]
				if resolved, hit := resolveCollider(c, nextTailWorld, j.hitRadius, restDirWorld); hit {
					nextTailWorld = constrainLength(headPos, resolved, j.boneLength, restDirWorld)
				}
			}

			j.prevTail = j.currentTail
			j.currentTail = s.worldToCenter(j.centerNode, nextTailWorld)
		} else {
			nextTailWorld = constrainLength(headPos, currTailWorld, j.boneLength, restDirWorld)
		}

		// Orient the joint node to point toward nextTailWorld.
		targetDirWorld := nextTailWorld.Sub(headPos).Normalize()
		if targetDirWorld.LenSq() < 1e-8 {
			targetDirWorld = restDirWorld
		}
		deltaWorld := QuatFromUnitVectors(restDirWorld, targetDirWorld)
		newWorldRot := deltaWorld.Mul(restWorldRot).Normalize()
		node.localRot = parentWorldRot.Inverse().Mul(newWorldRot).Normalize()

		// Update subtree immediately so child joints in the chain see the new head position.
		s.model.updateSubtreeWorld(j.node)
	}
}

func resolveCollider(c *SpringCollider, tail Vec3, hitRadius float32, fallbackDir Vec3) (Vec3, bool) {
	switch c.Shape {
	case ColliderSphere:
		r := hitRadius + c.worldRadius
		if r <= 0 {
			return tail, false
		}
		diff := tail.Sub(c.worldHead)
		distSq := diff.LenSq()
		if distSq < r*r {
			dir := fallbackDir
			if distSq > 1e-10 {
				dir = diff.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
			}
			return c.worldHead.Add(dir.Scale(r)), true
		}
		return tail, false

	case ColliderCapsule:
		r := hitRadius + c.worldRadius
		if r <= 0 {
			return tail, false
		}
		closest := closestPointOnSegment(c.worldHead, c.worldTail, tail)
		diff := tail.Sub(closest)
		distSq := diff.LenSq()
		if distSq < r*r {
			dir := fallbackDir
			if distSq > 1e-10 {
				dir = diff.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
			}
			return closest.Add(dir.Scale(r)), true
		}
		return tail, false

	case ColliderPlane:
		d := tail.Sub(c.worldHead).Dot(c.worldNormal)
		if d < hitRadius {
			return tail.Add(c.worldNormal.Scale(hitRadius - d)), true
		}
		return tail, false

	case ColliderSphereInside:
		maxDist := c.worldRadius - hitRadius
		if maxDist < 0 {
			maxDist = 0
		}
		diff := tail.Sub(c.worldHead)
		distSq := diff.LenSq()
		if distSq > maxDist*maxDist {
			if maxDist <= 0 || distSq <= 1e-10 {
				return c.worldHead, true
			}
			dir := diff.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
			return c.worldHead.Add(dir.Scale(maxDist)), true
		}
		return tail, false

	case ColliderCapsuleInside:
		maxDist := c.worldRadius - hitRadius
		if maxDist < 0 {
			maxDist = 0
		}
		closest := closestPointOnSegment(c.worldHead, c.worldTail, tail)
		diff := tail.Sub(closest)
		distSq := diff.LenSq()
		if distSq > maxDist*maxDist {
			if maxDist <= 0 || distSq <= 1e-10 {
				return closest, true
			}
			dir := diff.Scale(1.0 / float32(math.Sqrt(float64(distSq))))
			return closest.Add(dir.Scale(maxDist)), true
		}
		return tail, false
	}
	return tail, false
}

func constrainLength(head, tail Vec3, length float32, fallbackDir Vec3) Vec3 {
	diff := tail.Sub(head)
	l := diff.Len()
	if l < 1e-6 {
		return head.Add(fallbackDir.Scale(length))
	}
	return head.Add(diff.Scale(length / l))
}

func closestPointOnSegment(a, b, p Vec3) Vec3 {
	ab := b.Sub(a)
	abLenSq := ab.LenSq()
	if abLenSq < 1e-10 {
		return a
	}
	t := p.Sub(a).Dot(ab) / abLenSq
	t = clamp32(t, 0, 1)
	return a.Add(ab.Scale(t))
}

// --- VRM 1.0 VRMC_springBone JSON schema ---

type vrm1ExtendedColliderJSON struct {
	SpecVersion string `json:"specVersion"`
	Shape       struct {
		Sphere *struct {
			Offset []float32 `json:"offset"`
			Radius float32   `json:"radius"`
			Inside bool      `json:"inside"`
		} `json:"sphere"`
		Capsule *struct {
			Offset []float32 `json:"offset"`
			Tail   []float32 `json:"tail"`
			Radius float32   `json:"radius"`
			Inside bool      `json:"inside"`
		} `json:"capsule"`
		Plane *struct {
			Offset []float32 `json:"offset"`
			Normal []float32 `json:"normal"`
		} `json:"plane"`
	} `json:"shape"`
}

type vrm1SpringBoneJSON struct {
	SpecVersion string `json:"specVersion"`
	Colliders   []struct {
		Node  int `json:"node"`
		Shape struct {
			Sphere *struct {
				Offset []float32 `json:"offset"`
				Radius float32   `json:"radius"`
			} `json:"sphere"`
			Capsule *struct {
				Offset []float32 `json:"offset"`
				Tail   []float32 `json:"tail"`
				Radius float32   `json:"radius"`
			} `json:"capsule"`
		} `json:"shape"`
		Extensions map[string]json.RawMessage `json:"extensions"`
	} `json:"colliders"`
	ColliderGroups []struct {
		Name      string `json:"name"`
		Colliders []int  `json:"colliders"`
	} `json:"colliderGroups"`
	Springs []struct {
		Name   string `json:"name"`
		Joints []struct {
			Node         int       `json:"node"`
			HitRadius    float32   `json:"hitRadius"`
			Stiffness    *float32  `json:"stiffness"`
			GravityPower float32   `json:"gravityPower"`
			GravityDir   []float32 `json:"gravityDir"`
			DragForce    *float32  `json:"dragForce"`
		} `json:"joints"`
		ColliderGroups []int `json:"colliderGroups"`
		Center         *int  `json:"center"`
	} `json:"springs"`
}

func parseVRM1SpringBone(m *Model, raw json.RawMessage) *SpringBoneSystem {
	sys := &SpringBoneSystem{model: m, enabled: true}
	if len(raw) == 0 {
		return sys
	}
	var ext vrm1SpringBoneJSON
	if err := json.Unmarshal(raw, &ext); err != nil {
		return sys
	}

	nodeCount := len(m.nodes)
	colliderMap := make([]int, len(ext.Colliders))
	for i := range colliderMap {
		colliderMap[i] = -1
	}

	for i, c := range ext.Colliders {
		if c.Node < 0 || c.Node >= nodeCount {
			continue
		}
		var sc SpringCollider
		sc.Node = c.Node

		parsedExt := false
		if rawExt, ok := c.Extensions["VRMC_springBone_extended_collider"]; ok && len(rawExt) > 0 {
			var extCol vrm1ExtendedColliderJSON
			if err := json.Unmarshal(rawExt, &extCol); err == nil {
				switch {
				case extCol.Shape.Plane != nil:
					sc.Shape = ColliderPlane
					sc.Offset = sliceToVec3(extCol.Shape.Plane.Offset, Vec3{})
					n := sliceToVec3(extCol.Shape.Plane.Normal, Vec3{0, 0, 1})
					if n.LenSq() < 1e-8 {
						n = Vec3{0, 0, 1}
					} else {
						n = n.Normalize()
					}
					sc.Normal = n
					parsedExt = true
				case extCol.Shape.Sphere != nil:
					if extCol.Shape.Sphere.Inside {
						sc.Shape = ColliderSphereInside
					} else {
						sc.Shape = ColliderSphere
					}
					sc.Offset = sliceToVec3(extCol.Shape.Sphere.Offset, Vec3{})
					sc.Radius = extCol.Shape.Sphere.Radius
					parsedExt = true
				case extCol.Shape.Capsule != nil:
					if extCol.Shape.Capsule.Inside {
						sc.Shape = ColliderCapsuleInside
					} else {
						sc.Shape = ColliderCapsule
					}
					sc.Offset = sliceToVec3(extCol.Shape.Capsule.Offset, Vec3{})
					sc.Tail = sliceToVec3(extCol.Shape.Capsule.Tail, Vec3{})
					sc.Radius = extCol.Shape.Capsule.Radius
					parsedExt = true
				}
			}
		}

		if !parsedExt {
			switch {
			case c.Shape.Sphere != nil:
				sc.Shape = ColliderSphere
				sc.Offset = sliceToVec3(c.Shape.Sphere.Offset, Vec3{})
				sc.Radius = c.Shape.Sphere.Radius
			case c.Shape.Capsule != nil:
				sc.Shape = ColliderCapsule
				sc.Offset = sliceToVec3(c.Shape.Capsule.Offset, Vec3{})
				sc.Tail = sliceToVec3(c.Shape.Capsule.Tail, Vec3{})
				sc.Radius = c.Shape.Capsule.Radius
			default:
				continue
			}
		}
		colliderMap[i] = len(sys.colliders)
		sys.colliders = append(sys.colliders, sc)
	}

	for _, sp := range ext.Springs {
		var resolvedColliders []int
		for _, cgIdx := range sp.ColliderGroups {
			if cgIdx < 0 || cgIdx >= len(ext.ColliderGroups) {
				continue
			}
			for _, ci := range ext.ColliderGroups[cgIdx].Colliders {
				if ci >= 0 && ci < len(colliderMap) && colliderMap[ci] >= 0 {
					resolvedColliders = append(resolvedColliders, colliderMap[ci])
				}
			}
		}

		centerNode := -1
		if sp.Center != nil && *sp.Center >= 0 && *sp.Center < nodeCount {
			centerNode = *sp.Center
		}

		if len(sp.Joints) < 2 {
			continue
		}
		for i := 0; i < len(sp.Joints)-1; i++ {
			jd := sp.Joints[i]
			nextJD := sp.Joints[i+1]
			if jd.Node < 0 || jd.Node >= nodeCount || nextJD.Node < 0 || nextJD.Node >= nodeCount {
				continue
			}
			stiffness := float32(1.0)
			if jd.Stiffness != nil {
				stiffness = *jd.Stiffness
			}
			dragForce := float32(0.5)
			if jd.DragForce != nil {
				dragForce = *jd.DragForce
			}
			gravDir := sliceToVec3(jd.GravityDir, Vec3{0, -1, 0})
			if gravDir.LenSq() < 1e-8 {
				gravDir = Vec3{0, -1, 0}
			} else {
				gravDir = gravDir.Normalize()
			}

			j := buildSpringJoint(m, jd.Node, nextJD.Node, centerNode,
				jd.HitRadius, stiffness, jd.GravityPower, gravDir, dragForce, resolvedColliders)
			sys.joints = append(sys.joints, j)
		}
	}

	sys.Reset()
	return sys
}

// --- VRM 0.x secondaryAnimation JSON schema ---

type vrm0Vec3JSON struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

type vrm0SecondaryAnimJSON struct {
	BoneGroups []struct {
		Comment        string       `json:"comment"`
		Stiffiness     *float32     `json:"stiffiness"` // sic: VRM 0.x spec typo
		Stiffness      *float32     `json:"stiffness"`
		GravityPower   float32      `json:"gravityPower"`
		GravityDir     vrm0Vec3JSON `json:"gravityDir"`
		DragForce      *float32     `json:"dragForce"`
		Center         *int         `json:"center"`
		HitRadius      float32      `json:"hitRadius"`
		Bones          []int        `json:"bones"`
		ColliderGroups []int        `json:"colliderGroups"`
	} `json:"boneGroups"`
	ColliderGroups []struct {
		Node      int `json:"node"`
		Colliders []struct {
			Offset vrm0Vec3JSON `json:"offset"`
			Radius float32      `json:"radius"`
		} `json:"colliders"`
	} `json:"colliderGroups"`
}

func parseVRM0SpringBone(m *Model, sec *vrm0SecondaryAnimJSON) *SpringBoneSystem {
	sys := &SpringBoneSystem{model: m, enabled: true}
	if sec == nil {
		return sys
	}

	nodeCount := len(m.nodes)
	groupColliders := make([][]int, len(sec.ColliderGroups))
	for gi, cg := range sec.ColliderGroups {
		if cg.Node < 0 || cg.Node >= nodeCount {
			continue
		}
		for _, c := range cg.Colliders {
			idx := len(sys.colliders)
			sys.colliders = append(sys.colliders, SpringCollider{
				Node:   cg.Node,
				Shape:  ColliderSphere,
				Offset: Vec3{c.Offset.X, c.Offset.Y, -c.Offset.Z},
				Radius: c.Radius,
			})
			groupColliders[gi] = append(groupColliders[gi], idx)
		}
	}

	for _, bg := range sec.BoneGroups {
		stiffness := float32(1.0)
		if bg.Stiffiness != nil {
			stiffness = *bg.Stiffiness
		} else if bg.Stiffness != nil {
			stiffness = *bg.Stiffness
		}
		dragForce := float32(0.4)
		if bg.DragForce != nil {
			dragForce = *bg.DragForce
		}
		// Convert VRM 0.x world gravityDir into VRM 1.0 normalized world space (Y-180 rotation: negate X, Z).
		gravDir := Vec3{-bg.GravityDir.X, bg.GravityDir.Y, -bg.GravityDir.Z}
		if gravDir.LenSq() < 1e-8 {
			gravDir = Vec3{0, -1, 0}
		} else {
			gravDir = gravDir.Normalize()
		}

		centerNode := -1
		if bg.Center != nil && *bg.Center >= 0 && *bg.Center < nodeCount {
			centerNode = *bg.Center
		}

		var resolvedColliders []int
		for _, cgi := range bg.ColliderGroups {
			if cgi >= 0 && cgi < len(groupColliders) {
				resolvedColliders = append(resolvedColliders, groupColliders[cgi]...)
			}
		}

		// Recursively traverse each root bone and its descendants (UniVRM convention:
		// use the first valid child as the bone tail, then recurse into all children so
		// branching bones never create duplicate joints fighting over the same node).
		visited := make(map[int]bool)
		var walk func(nodeIdx int)
		walk = func(nodeIdx int) {
			if nodeIdx < 0 || nodeIdx >= nodeCount || visited[nodeIdx] {
				return
			}
			visited[nodeIdx] = true
			children := m.nodes[nodeIdx].children
			firstChild := -1
			for _, childIdx := range children {
				if childIdx >= 0 && childIdx < nodeCount {
					firstChild = childIdx
					break
				}
			}
			if firstChild < 0 {
				j := buildSpringJoint(m, nodeIdx, -1, centerNode,
					bg.HitRadius, stiffness, bg.GravityPower, gravDir, dragForce, resolvedColliders)
				sys.joints = append(sys.joints, j)
				return
			}
			j := buildSpringJoint(m, nodeIdx, firstChild, centerNode,
				bg.HitRadius, stiffness, bg.GravityPower, gravDir, dragForce, resolvedColliders)
			sys.joints = append(sys.joints, j)
			for _, childIdx := range children {
				if childIdx >= 0 && childIdx < nodeCount {
					walk(childIdx)
				}
			}
		}
		for _, rootBone := range bg.Bones {
			walk(rootBone)
		}
	}

	sys.Reset()
	return sys
}

func buildSpringJoint(
	m *Model,
	nodeIdx, childIdx, centerNode int,
	hitRadius, stiffness, gravityPower float32,
	gravityDir Vec3,
	dragForce float32,
	colliders []int,
) springJoint {
	node := &m.nodes[nodeIdx]
	headWorld := Mat4Translation(node.restWorldMat)

	var boneAxis Vec3
	var boneLength float32

	if childIdx >= 0 && childIdx < len(m.nodes) {
		childWorld := Mat4Translation(m.nodes[childIdx].restWorldMat)
		worldDiff := childWorld.Sub(headWorld)
		boneLength = worldDiff.Len()
		invWorld, ok := Mat4Invert(node.restWorldMat)
		if ok && boneLength > 1e-6 {
			localChild := Mat4TransformPoint(invWorld, childWorld)
			if localChild.LenSq() > 1e-10 {
				boneAxis = localChild.Normalize()
			}
		}
	} else {
		// Virtual tail for leaf spring bone (7cm along local offset from parent or down).
		boneLength = 0.07
		if node.restPos.LenSq() > 1e-8 {
			boneAxis = node.restPos.Normalize()
		} else {
			boneAxis = Vec3{0, -1, 0}
		}
	}

	if boneAxis.LenSq() < 1e-8 {
		boneAxis = Vec3{0, -1, 0}
	}

	return springJoint{
		node:         nodeIdx,
		childNode:    childIdx,
		centerNode:   centerNode,
		hitRadius:    hitRadius,
		stiffness:    stiffness,
		gravityPower: gravityPower,
		gravityDir:   gravityDir,
		dragForce:    dragForce,
		boneAxis:     boneAxis,
		boneLength:   boneLength,
		colliderIdx:  colliders,
	}
}

func sliceToVec3(s []float32, def Vec3) Vec3 {
	if len(s) < 3 {
		return def
	}
	return Vec3{s[0], s[1], s[2]}
}
