package vrmx

import "encoding/json"

// ConstraintType identifies the type of a VRMC_node_constraint.
type ConstraintType int

const (
	ConstraintRoll ConstraintType = iota
	ConstraintAim
	ConstraintRotation
)

// NodeConstraint represents a VRMC_node_constraint attached to a destination node.
type NodeConstraint struct {
	Type     ConstraintType
	DestNode int
	SrcNode  int
	Axis     Vec3
	Weight   float32
}

type vrmcNodeConstraintJSON struct {
	SpecVersion string `json:"specVersion"`
	Constraint  struct {
		Roll *struct {
			Source   int      `json:"source"`
			RollAxis string   `json:"rollAxis"`
			Weight   *float32 `json:"weight"`
		} `json:"roll"`
		Aim *struct {
			Source  int      `json:"source"`
			AimAxis string   `json:"aimAxis"`
			Weight  *float32 `json:"weight"`
		} `json:"aim"`
		Rotation *struct {
			Source int      `json:"source"`
			Weight *float32 `json:"weight"`
		} `json:"rotation"`
	} `json:"constraint"`
}

func parseRollAxis(s string) Vec3 {
	switch s {
	case "X":
		return Vec3{1, 0, 0}
	case "Y":
		return Vec3{0, 1, 0}
	case "Z":
		return Vec3{0, 0, 1}
	default:
		return Vec3{0, 0, 1}
	}
}

func parseAimAxis(s string) Vec3 {
	switch s {
	case "PositiveX":
		return Vec3{1, 0, 0}
	case "NegativeX":
		return Vec3{-1, 0, 0}
	case "PositiveY":
		return Vec3{0, 1, 0}
	case "NegativeY":
		return Vec3{0, -1, 0}
	case "PositiveZ":
		return Vec3{0, 0, 1}
	case "NegativeZ":
		return Vec3{0, 0, -1}
	default:
		return Vec3{0, 0, 1}
	}
}

func parseNodeConstraints(doc *glbDocument) []NodeConstraint {
	var constraints []NodeConstraint
	nodeCount := len(doc.root.Nodes)
	for dstIdx, node := range doc.root.Nodes {
		raw, ok := node.Extensions["VRMC_node_constraint"]
		if !ok || len(raw) == 0 {
			continue
		}
		var ext vrmcNodeConstraintJSON
		if err := json.Unmarshal(raw, &ext); err != nil {
			continue
		}
		weight := float32(1.0)
		switch {
		case ext.Constraint.Roll != nil:
			c := ext.Constraint.Roll
			if c.Source < 0 || c.Source >= nodeCount || c.Source == dstIdx {
				continue
			}
			if c.Weight != nil {
				weight = clamp32(*c.Weight, 0, 1)
			}
			constraints = append(constraints, NodeConstraint{
				Type:     ConstraintRoll,
				DestNode: dstIdx,
				SrcNode:  c.Source,
				Axis:     parseRollAxis(c.RollAxis),
				Weight:   weight,
			})
		case ext.Constraint.Aim != nil:
			c := ext.Constraint.Aim
			if c.Source < 0 || c.Source >= nodeCount || c.Source == dstIdx {
				continue
			}
			if c.Weight != nil {
				weight = clamp32(*c.Weight, 0, 1)
			}
			constraints = append(constraints, NodeConstraint{
				Type:     ConstraintAim,
				DestNode: dstIdx,
				SrcNode:  c.Source,
				Axis:     parseAimAxis(c.AimAxis),
				Weight:   weight,
			})
		case ext.Constraint.Rotation != nil:
			c := ext.Constraint.Rotation
			if c.Source < 0 || c.Source >= nodeCount || c.Source == dstIdx {
				continue
			}
			if c.Weight != nil {
				weight = clamp32(*c.Weight, 0, 1)
			}
			constraints = append(constraints, NodeConstraint{
				Type:     ConstraintRotation,
				DestNode: dstIdx,
				SrcNode:  c.Source,
				Weight:   weight,
			})
		}
	}
	if len(constraints) > 1 {
		parents := make([]int, nodeCount)
		for i := range parents {
			parents[i] = -1
		}
		for pi, node := range doc.root.Nodes {
			for _, child := range node.Children {
				if child >= 0 && child < nodeCount && child != pi && parents[child] == -1 {
					parents[child] = pi
				}
			}
		}
		constraints = sortConstraints(constraints, parents)
	}
	return constraints
}

// sortConstraints topologically orders constraints so chained dependencies (where constraint B's
// source node, or an ancestor of B's source/dest node, is constraint A's destination node) evaluate
// in dependency order. Independent constraints retain their original order, and cyclic graphs fall
// back deterministically without looping.
func sortConstraints(constraints []NodeConstraint, parents []int) []NodeConstraint {
	n := len(constraints)
	if n <= 1 {
		return constraints
	}
	destToIdx := make(map[int]int, n)
	for i, c := range constraints {
		if _, exists := destToIdx[c.DestNode]; !exists {
			destToIdx[c.DestNode] = i
		}
	}

	adj := make([][]int, n)
	inDegree := make([]int, n)
	hasEdge := make(map[uint64]bool, n)
	addEdge := func(u, v int) {
		if u == v || u < 0 || v < 0 {
			return
		}
		key := (uint64(u) << 32) | uint64(v)
		if hasEdge[key] {
			return
		}
		hasEdge[key] = true
		adj[u] = append(adj[u], v)
		inDegree[v]++
	}

	addAncestorDeps := func(startNode, consumerIdx int, includeSelf bool) {
		curr := startNode
		if !includeSelf {
			if curr < 0 || curr >= len(parents) {
				return
			}
			curr = parents[curr]
		}
		maxSteps := len(parents) + 1
		if maxSteps < 1 {
			maxSteps = 1
		}
		for steps := 0; curr >= 0 && steps < maxSteps; steps++ {
			if depIdx, ok := destToIdx[curr]; ok {
				addEdge(depIdx, consumerIdx)
			}
			if curr >= len(parents) {
				break
			}
			curr = parents[curr]
		}
	}

	for i, c := range constraints {
		addAncestorDeps(c.SrcNode, i, true)
		if c.Type == ConstraintAim {
			addAncestorDeps(c.DestNode, i, false)
		}
	}

	sorted := make([]NodeConstraint, 0, n)
	emitted := make([]bool, n)
	for len(sorted) < n {
		picked := -1
		for i := 0; i < n; i++ {
			if !emitted[i] && inDegree[i] == 0 {
				picked = i
				break
			}
		}
		if picked < 0 {
			// Cycle detected: append remaining constraints in original order.
			for i := 0; i < n; i++ {
				if !emitted[i] {
					emitted[i] = true
					sorted = append(sorted, constraints[i])
				}
			}
			break
		}
		emitted[picked] = true
		sorted = append(sorted, constraints[picked])
		for _, nxt := range adj[picked] {
			inDegree[nxt]--
		}
	}
	return sorted
}

func (m *Model) evaluateConstraints() bool {
	if len(m.constraints) == 0 {
		return false
	}
	for i := range m.constraints {
		c := &m.constraints[i]
		if c.Weight <= 0 {
			continue
		}
		src := &m.nodes[c.SrcNode]
		dst := &m.nodes[c.DestNode]

		switch c.Type {
		case ConstraintRotation:
			delta := src.restRot.Inverse().Mul(src.localRot).Normalize()
			target := dst.restRot.Mul(delta).Normalize()
			dst.localRot = dst.restRot.Slerp(target, c.Weight)

		case ConstraintRoll:
			// Per VRMC_node_constraint-1.0: express source's parent-relative delta in destination's
			// rest frame (dstRestInv * srcDeltaParent * dstRest) before swing-twist extraction.
			srcDeltaParent := src.localRot.Mul(src.restRot.Inverse()).Normalize()
			deltaInDst := dst.restRot.Inverse().Mul(srcDeltaParent).Mul(dst.restRot).Normalize()
			toVec := deltaInDst.RotateVec3(c.Axis)
			swing := QuatFromUnitVectors(c.Axis, toVec)
			twist := swing.Inverse().Mul(deltaInDst).Normalize()
			target := dst.restRot.Mul(twist).Normalize()
			dst.localRot = dst.restRot.Slerp(target, c.Weight)

		case ConstraintAim:
			var parentWorldRot Quat
			if dst.parent >= 0 {
				_, parentWorldRot, _ = Mat4Decompose(m.nodes[dst.parent].worldMat)
			} else {
				_, parentWorldRot, _ = Mat4Decompose(m.rootMat)
			}
			dstRestWorldRot := parentWorldRot.Mul(dst.restRot).Normalize()
			fromVec := dstRestWorldRot.RotateVec3(c.Axis)
			srcPos := Mat4Translation(src.worldMat)
			dstPos := Mat4Translation(dst.worldMat)
			toVec := srcPos.Sub(dstPos)
			if toVec.LenSq() < 1e-8 {
				continue
			}
			fromTo := QuatFromUnitVectors(fromVec, toVec.Normalize())
			targetWorldRot := fromTo.Mul(dstRestWorldRot).Normalize()
			targetLocalRot := parentWorldRot.Inverse().Mul(targetWorldRot).Normalize()
			dst.localRot = dst.restRot.Slerp(targetLocalRot, c.Weight)
		}

		// Update the destination node's subtree so downstream constraints see current world matrices.
		m.updateSubtreeWorld(c.DestNode)
	}
	return true
}
