package vrmx

import "strings"

// FirstPersonFlag controls mesh visibility in VR first-person vs third-person views.
type FirstPersonFlag int

const (
	FirstPersonAuto FirstPersonFlag = iota
	FirstPersonBoth
	FirstPersonThirdPersonOnly
	FirstPersonFirstPersonOnly
)

// String returns the VRM 1.0 string name of the flag.
func (f FirstPersonFlag) String() string {
	switch f {
	case FirstPersonBoth:
		return "both"
	case FirstPersonThirdPersonOnly:
		return "thirdPersonOnly"
	case FirstPersonFirstPersonOnly:
		return "firstPersonOnly"
	default:
		return "auto"
	}
}

// ParseFirstPersonFlag parses VRM 1.0 ("auto", "both", "thirdPersonOnly", "firstPersonOnly")
// and VRM 0.x ("Auto", "Both", "ThirdPersonOnly", "FirstPersonOnly") flag strings.
// Unknown or empty values default to FirstPersonAuto.
func ParseFirstPersonFlag(s string) FirstPersonFlag {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "both":
		return FirstPersonBoth
	case "thirdpersononly":
		return FirstPersonThirdPersonOnly
	case "firstpersononly":
		return FirstPersonFirstPersonOnly
	case "auto":
		return FirstPersonAuto
	default:
		return FirstPersonAuto
	}
}

// FirstPersonMode selects which meshes are rendered based on FirstPerson annotations.
type FirstPersonMode int

const (
	// FirstPersonModeThirdPerson is the default mode: shows ThirdPersonOnly, Both, and Auto;
	// hides FirstPersonOnly meshes.
	FirstPersonModeThirdPerson FirstPersonMode = iota
	// FirstPersonModeFirstPerson is VR first-person mode: shows FirstPersonOnly and Both;
	// hides ThirdPersonOnly and head-attached / head-skinned Auto meshes.
	FirstPersonModeFirstPerson
	// FirstPersonModeAll renders every mesh regardless of FirstPerson annotations.
	FirstPersonModeAll
)

// String returns a human-readable name for the mode.
func (m FirstPersonMode) String() string {
	switch m {
	case FirstPersonModeFirstPerson:
		return "firstPerson"
	case FirstPersonModeAll:
		return "all"
	default:
		return "thirdPerson"
	}
}

// MeshAnnotation associates a FirstPersonFlag with a scene node (VRM 1.0) or mesh (VRM 0.x).
type MeshAnnotation struct {
	Node int // node index (-1 if matched by Mesh index in VRM 0.x)
	Mesh int // mesh index (-1 if matched by Node index in VRM 1.0)
	Type FirstPersonFlag
}

// FirstPerson evaluates per-mesh and per-triangle visibility for VR first-person and third-person cameras.
type FirstPerson struct {
	Annotations []MeshAnnotation
	// HeadBoneNode is the humanoid head node index (-1 if none), used for FirstPersonAuto.
	HeadBoneNode int

	// headSubtree[nodeIdx] is true for HeadBoneNode and all its descendants.
	headSubtree []bool

	// cached per-node visibility under FirstPersonModeFirstPerson
	// (unskinned head-subtree nodes and skins whose joints are all in headSubtree).
	autoHiddenNodes map[int]bool

	// precomputed O(1) lookup tables built from Annotations
	nodeFlags    map[int]FirstPersonFlag
	meshFlags    map[int]FirstPersonFlag
	flagMapBuilt bool
	flagMapLen   int
}

// NewFirstPerson creates a FirstPerson controller for the given head bone node and annotations.
func NewFirstPerson(headBoneNode int, annotations []MeshAnnotation) *FirstPerson {
	var copied []MeshAnnotation
	if len(annotations) > 0 {
		copied = make([]MeshAnnotation, len(annotations))
		copy(copied, annotations)
	}
	fp := &FirstPerson{
		Annotations:     copied,
		HeadBoneNode:    headBoneNode,
		autoHiddenNodes: make(map[int]bool),
	}
	fp.rebuildFlagMaps()
	return fp
}

func (fp *FirstPerson) rebuildFlagMaps() {
	fp.nodeFlags = nil
	fp.meshFlags = nil
	for _, ann := range fp.Annotations {
		if ann.Node >= 0 {
			if fp.nodeFlags == nil {
				fp.nodeFlags = make(map[int]FirstPersonFlag)
			}
			fp.nodeFlags[ann.Node] = ann.Type
		} else if ann.Mesh >= 0 {
			if fp.meshFlags == nil {
				fp.meshFlags = make(map[int]FirstPersonFlag)
			}
			fp.meshFlags[ann.Mesh] = ann.Type
		}
	}
	fp.flagMapBuilt = true
	fp.flagMapLen = len(fp.Annotations)
}

func (fp *FirstPerson) flagFor(nodeIdx, meshIdx int) FirstPersonFlag {
	if fp == nil {
		return FirstPersonAuto
	}
	if fp.flagMapBuilt && len(fp.Annotations) == fp.flagMapLen {
		if nodeIdx >= 0 {
			if f, ok := fp.nodeFlags[nodeIdx]; ok {
				return f
			}
		}
		if meshIdx >= 0 {
			if f, ok := fp.meshFlags[meshIdx]; ok {
				return f
			}
		}
		return FirstPersonAuto
	}
	for _, ann := range fp.Annotations {
		if ann.Node >= 0 && ann.Node == nodeIdx {
			return ann.Type
		}
	}
	for _, ann := range fp.Annotations {
		if ann.Node < 0 && ann.Mesh >= 0 && ann.Mesh == meshIdx {
			return ann.Type
		}
	}
	return FirstPersonAuto
}

// setup analyzes the scene hierarchy and skins to precompute head-subtree masks for FirstPersonAuto.
func (fp *FirstPerson) setup(nodes []runtimeNode, skins []runtimeSkin) {
	fp.buildAutoMasks(nodes, skins)
}

// buildAutoMasks analyzes the scene hierarchy and skins to precompute which nodes belong to
// the head subtree and which FirstPersonAuto nodes can be hidden in full in first-person mode.
// Mixed-skin FirstPersonAuto nodes (whose skin contains both head and body joints) remain
// node-visible so FilterPrimitiveIndices can strip only head-weighted triangles.
func (fp *FirstPerson) buildAutoMasks(nodes []runtimeNode, skins []runtimeSkin) {
	if fp == nil {
		return
	}
	fp.rebuildFlagMaps()
	fp.autoHiddenNodes = make(map[int]bool)
	fp.headSubtree = nil

	if fp.HeadBoneNode < 0 || fp.HeadBoneNode >= len(nodes) {
		return
	}

	// Mark HeadBoneNode and all of its descendants via children links.
	headSubtree := make([]bool, len(nodes))
	stack := make([]int, 0, 16)
	headSubtree[fp.HeadBoneNode] = true
	stack = append(stack, fp.HeadBoneNode)

	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, child := range nodes[curr].children {
			if child >= 0 && child < len(nodes) && !headSubtree[child] {
				headSubtree[child] = true
				stack = append(stack, child)
			}
		}
	}

	// Also support parent-only node graphs (when roots explicitly use parent < 0).
	hasExplicitParents := false
	for i := range nodes {
		if nodes[i].parent < 0 {
			hasExplicitParents = true
			break
		}
	}
	if hasExplicitParents {
		for i := range nodes {
			if headSubtree[i] {
				continue
			}
			curr := nodes[i].parent
			for steps := 0; curr >= 0 && curr < len(nodes) && steps < len(nodes); steps++ {
				if headSubtree[curr] {
					headSubtree[i] = true
					break
				}
				curr = nodes[curr].parent
			}
		}
	}
	fp.headSubtree = headSubtree

	// Identify skins whose joints are ALL inside the head subtree (pure head/hair skins).
	skinAllHead := make([]bool, len(skins))
	for si := range skins {
		if len(skins[si].joints) == 0 {
			continue
		}
		allHead := true
		for _, jointNode := range skins[si].joints {
			if jointNode < 0 || jointNode >= len(nodes) || !headSubtree[jointNode] {
				allHead = false
				break
			}
		}
		skinAllHead[si] = allHead
	}

	// For FirstPersonAuto nodes:
	// - Unskinned nodes in headSubtree are hidden completely.
	// - Skinned nodes whose skin references ONLY head-subtree joints are hidden completely.
	// - Skinned nodes with mixed head+body skins remain visible and use per-triangle filtering.
	for nodeIdx := range nodes {
		n := &nodes[nodeIdx]
		if fp.flagFor(nodeIdx, n.mesh) != FirstPersonAuto {
			continue
		}
		if n.skin >= 0 && n.skin < len(skins) {
			if skinAllHead[n.skin] {
				fp.autoHiddenNodes[nodeIdx] = true
			}
			continue
		}
		if headSubtree[nodeIdx] {
			fp.autoHiddenNodes[nodeIdx] = true
		}
	}
}

// FilterPrimitiveIndices filters triangle indices for a FirstPersonAuto primitive in
// FirstPersonModeFirstPerson. It returns (filteredIndices, true) if any triangles were
// removed, or (indices, false) if all triangles are kept unchanged.
//
// For a skinned FirstPersonAuto primitive whose skin includes joints in the head subtree,
// any triangle with at least one vertex weighted (> 0) to a head-subtree joint is omitted,
// preserving all body/arm/outfit triangles on single-skin avatars.
func (fp *FirstPerson) FilterPrimitiveIndices(
	nodeIdx, meshIdx int,
	skin *runtimeSkin,
	joints [][4]uint16,
	weights [][4]float32,
	indices []uint32,
) ([]uint32, bool) {
	if fp == nil || len(fp.headSubtree) == 0 || fp.flagFor(nodeIdx, meshIdx) != FirstPersonAuto {
		return indices, false
	}

	if skin == nil || len(joints) == 0 || len(weights) == 0 {
		if nodeIdx >= 0 && nodeIdx < len(fp.headSubtree) && fp.headSubtree[nodeIdx] {
			return nil, true
		}
		return indices, false
	}

	jointIsHead := make([]bool, len(skin.joints))
	hasHeadJoint := false
	for ji, jointNode := range skin.joints {
		if jointNode >= 0 && jointNode < len(fp.headSubtree) && fp.headSubtree[jointNode] {
			jointIsHead[ji] = true
			hasHeadJoint = true
		}
	}
	if !hasHeadJoint {
		return indices, false
	}

	vcount := len(joints)
	if len(weights) < vcount {
		vcount = len(weights)
	}
	vertexIsHead := make([]bool, vcount)
	anyHeadVertex := false
	for v := 0; v < vcount; v++ {
		jv := joints[v]
		wv := weights[v]
		for k := 0; k < 4; k++ {
			if wv[k] > 0 {
				ji := int(jv[k])
				if ji < len(jointIsHead) && jointIsHead[ji] {
					vertexIsHead[v] = true
					anyHeadVertex = true
					break
				}
			}
		}
	}
	if !anyHeadVertex {
		return indices, false
	}

	triEnd := (len(indices) / 3) * 3
	removed := false
	var filtered []uint32
	for i := 0; i < triEnd; i += 3 {
		i0, i1, i2 := indices[i], indices[i+1], indices[i+2]
		isHeadTri := (int(i0) < vcount && vertexIsHead[i0]) ||
			(int(i1) < vcount && vertexIsHead[i1]) ||
			(int(i2) < vcount && vertexIsHead[i2])
		if isHeadTri {
			if !removed {
				removed = true
				if i > 0 {
					filtered = make([]uint32, i, triEnd-3)
					copy(filtered, indices[:i])
				}
			}
			continue
		}
		if removed {
			filtered = append(filtered, i0, i1, i2)
		}
	}
	if !removed {
		return indices, false
	}
	return filtered, true
}

// Visible reports whether a mesh instance at (nodeIdx, meshIdx) should be rendered under mode.
// It performs zero heap allocations.
func (fp *FirstPerson) Visible(nodeIdx, meshIdx int, mode FirstPersonMode) bool {
	if mode == FirstPersonModeAll || fp == nil {
		return true
	}

	flag := fp.flagFor(nodeIdx, meshIdx)
	switch mode {
	case FirstPersonModeThirdPerson:
		return flag != FirstPersonFirstPersonOnly
	case FirstPersonModeFirstPerson:
		switch flag {
		case FirstPersonBoth, FirstPersonFirstPersonOnly:
			return true
		case FirstPersonThirdPersonOnly:
			return false
		default: // FirstPersonAuto
			return !fp.autoHiddenNodes[nodeIdx]
		}
	default:
		return true
	}
}

// --- VRM 1.0 / VRM 0.x JSON parsing helpers ---

type vrm1FirstPersonJSON struct {
	MeshAnnotations []struct {
		Node int    `json:"node"`
		Type string `json:"type"`
	} `json:"meshAnnotations"`
}

type vrm0MeshAnnotationJSON struct {
	Mesh            int    `json:"mesh"`
	FirstPersonFlag string `json:"firstPersonFlag"`
}

func parseVRM1FirstPerson(raw *vrm1FirstPersonJSON, headBoneNode int) *FirstPerson {
	var anns []MeshAnnotation
	if raw != nil && len(raw.MeshAnnotations) > 0 {
		anns = make([]MeshAnnotation, 0, len(raw.MeshAnnotations))
		for _, a := range raw.MeshAnnotations {
			anns = append(anns, MeshAnnotation{
				Node: a.Node,
				Mesh: -1,
				Type: ParseFirstPersonFlag(a.Type),
			})
		}
	}
	return NewFirstPerson(headBoneNode, anns)
}

func parseVRM0FirstPerson(raw []vrm0MeshAnnotationJSON, headBoneNode int) *FirstPerson {
	var anns []MeshAnnotation
	if len(raw) > 0 {
		anns = make([]MeshAnnotation, 0, len(raw))
		for _, a := range raw {
			anns = append(anns, MeshAnnotation{
				Node: -1,
				Mesh: a.Mesh,
				Type: ParseFirstPersonFlag(a.FirstPersonFlag),
			})
		}
	}
	return NewFirstPerson(headBoneNode, anns)
}
