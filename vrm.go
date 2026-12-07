package vrmx

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
)

const maxGLBReadBytes = 256 << 20 // 256 MiB streaming read limit for Load/LoadAnimation

// Model is a loaded VRM 0.x, VRM 1.0, or glTF 2.0 3D avatar runtime.
type Model struct {
	Meta        Meta
	Humanoid    *Humanoid
	Expressions *ExpressionManager
	LookAt      *LookAt
	SpringBone  *SpringBoneSystem
	FirstPerson *FirstPerson
	Idle        *IdleController

	rootMat         Mat4
	nodes           []runtimeNode
	rootNodes       []int
	nodeOrder       []int // iterative parent-before-child evaluation order
	renderableNodes []bool
	nodeNameMap     map[string]int
	meshes          []runtimeMesh
	skins           []runtimeSkin
	materials       []*MToonMaterial
	baseMaterials   []MToonMaterial
	evalMaterials   []MToonMaterial
	defaultMat      *MToonMaterial
	textures        []*Texture
	constraints     []NodeConstraint
	meshInstances   []meshInstance
	drawCalls       []DrawCall
	bounds          AABB
	autoIdle        bool
	firstPersonMode FirstPersonMode
	elapsed         float32
	walkStack       []int // scratch stack for iterative updateSubtreeWorld
	nodeHidden      []bool
	materialHidden  []bool

	// Per-node overrides used by plain glTF node animations (when not using VRMA humanoid retargeting).
	nodeAnimPos   []Vec3
	nodeAnimRot   []Quat
	nodeAnimScale []Vec3
	nodeAnimMask  []uint8
}

const (
	animMaskPos   uint8 = 1 << 0
	animMaskRot   uint8 = 1 << 1
	animMaskScale uint8 = 1 << 2
)

// LoadFile loads a VRM 0.x, VRM 1.0, or GLB file from disk with size bounding.
func LoadFile(path string) (*Model, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Load(f)
}

// Load reads a VRM 0.x, VRM 1.0, or GLB model from r with container-header size bounding.
func Load(r io.Reader) (*Model, error) {
	data, err := readBoundedGLB(r, maxGLBReadBytes)
	if err != nil {
		return nil, err
	}
	return LoadBytes(data)
}

func readBoundedGLB(r io.Reader, maxBytes int64) ([]byte, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, fmt.Errorf("vrmx: read GLB header: %w", err)
	}
	magic := binary.LittleEndian.Uint32(hdr[0:4])
	totalLen := binary.LittleEndian.Uint32(hdr[8:12])
	if magic != glbMagic || totalLen < 12 {
		return nil, errors.New("vrmx: invalid GLB header")
	}
	if int64(totalLen) > maxBytes {
		return nil, fmt.Errorf("vrmx: GLB size %d exceeds limit %d", totalLen, maxBytes)
	}
	// Read progressively so a short/truncated stream claiming a huge totalLen cannot preallocate maxBytes.
	wantBody := int64(totalLen) - 12
	body, err := io.ReadAll(io.LimitReader(r, wantBody))
	if err != nil {
		return nil, fmt.Errorf("vrmx: read GLB body: %w", err)
	}
	if int64(len(body)) != wantBody {
		return nil, fmt.Errorf("vrmx: truncated GLB body: got %d bytes, want %d", len(body), wantBody)
	}
	buf := make([]byte, totalLen)
	copy(buf[:12], hdr[:])
	copy(buf[12:], body)
	return buf, nil
}

// LoadBytes parses a binary GLB/VRM payload and initializes the runtime Model.
func LoadBytes(data []byte) (*Model, error) {
	doc, err := parseGLB(data)
	if err != nil {
		return nil, err
	}

	textures, err := doc.decodeTextures()
	if err != nil {
		return nil, err
	}

	m := &Model{
		textures:    textures,
		defaultMat:  defaultMToonMaterial("default"),
		rootMat:     Mat4Identity(),
		nodeNameMap: make(map[string]int, len(doc.root.Nodes)),
		Idle:        NewIdleController(),
	}

	// Detect VRM specification version.
	rawVRM1, hasVRM1 := doc.root.Extensions["VRMC_vrm"]
	rawVRM0, hasVRM0 := doc.root.Extensions["VRM"]

	var vrm1Ext *vrm1ExtensionJSON
	var vrm0Ext *vrm0ExtensionJSON

	if hasVRM1 && len(rawVRM1) > 0 {
		var ext vrm1ExtensionJSON
		if err := json.Unmarshal(rawVRM1, &ext); err != nil {
			return nil, fmt.Errorf("vrmx: invalid VRMC_vrm extension: %w", err)
		}
		vrm1Ext = &ext
		m.Meta = parseVRM1Meta(ext.Meta, doc, textures)
	} else if hasVRM0 && len(rawVRM0) > 0 {
		var ext vrm0ExtensionJSON
		if err := json.Unmarshal(rawVRM0, &ext); err != nil {
			return nil, fmt.Errorf("vrmx: invalid VRM 0.x extension: %w", err)
		}
		vrm0Ext = &ext
		m.Meta = parseVRM0Meta(ext.Meta, textures)
		// Normalize VRM 0.x (-Z forward) to VRM 1.0 (+Z forward) by rotating root 180 deg around Y.
		m.rootMat = Mat4TRS(Vec3{}, QuatFromAxisAngle(Vec3{0, 1, 0}, math.Pi), Vec3{1, 1, 1})
	} else {
		sceneName := ""
		if len(doc.root.Scenes) > 0 {
			sceneName = doc.root.Scenes[0].Name
		}
		m.Meta = Meta{
			SpecVersion: SpecGLTF,
			Name:        sceneName,
		}
	}

	// Parse materials and prepare immutable base + per-frame evaluated material buffers.
	var vrm0MatProps []vrm0MaterialPropertyJSON
	if vrm0Ext != nil {
		vrm0MatProps = vrm0Ext.MaterialProperties
	}
	parsedMats := parseMaterials(doc, vrm0MatProps, len(textures))
	m.baseMaterials = make([]MToonMaterial, len(parsedMats))
	m.evalMaterials = make([]MToonMaterial, len(parsedMats))
	m.materials = make([]*MToonMaterial, len(parsedMats))
	for i, pm := range parsedMats {
		if pm != nil {
			m.baseMaterials[i] = *pm
		} else {
			m.baseMaterials[i] = *defaultMToonMaterial("")
		}
		m.evalMaterials[i] = m.baseMaterials[i]
		m.materials[i] = &m.evalMaterials[i]
	}

	// Parse scene nodes with cycle protection.
	buildNodes(m, doc)

	// Compute initial rest-pose world matrices (with VRM 0.x root rotation already applied).
	m.updateWorldMatrices()
	for i := range m.nodes {
		m.nodes[i].restWorldMat = m.nodes[i].worldMat
	}

	// Parse meshes and skins.
	if err := buildMeshes(m, doc); err != nil {
		return nil, err
	}
	if err := buildSkins(m, doc); err != nil {
		return nil, err
	}

	// Parse Humanoid, Expressions, LookAt, Constraints, SpringBones.
	boneMap := make(map[HumanoidBone]int)
	var expressions []Expression
	m.LookAt = defaultLookAt()

	switch {
	case vrm1Ext != nil:
		if vrm1Ext.Humanoid != nil {
			for name, hb := range vrm1Ext.Humanoid.HumanBones {
				bone := HumanoidBone(name)
				if _, valid := validHumanoidBoneSet[bone]; valid && hb.Node >= 0 && hb.Node < len(m.nodes) {
					boneMap[bone] = hb.Node
				}
			}
		}
		expressions = parseVRM1Expressions(vrm1Ext.Expressions, m.nodes)
		m.LookAt = parseVRM1LookAt(vrm1Ext.LookAt)
		m.constraints = parseNodeConstraints(doc)
		m.SpringBone = parseVRM1SpringBone(m, doc.root.Extensions["VRMC_springBone"])

	case vrm0Ext != nil:
		if vrm0Ext.Humanoid != nil {
			for _, hb := range vrm0Ext.Humanoid.HumanBones {
				if bone, ok := mapVRM0BoneName(hb.Bone); ok && hb.Node >= 0 && hb.Node < len(m.nodes) {
					boneMap[bone] = hb.Node
				}
			}
		}
		expressions = parseVRM0Expressions(vrm0Ext.BlendShapeMaster, m.baseMaterials)
		m.LookAt = parseVRM0LookAt(vrm0Ext.FirstPerson)
		m.SpringBone = parseVRM0SpringBone(m, vrm0Ext.SecondaryAnimation)

	default:
		m.SpringBone = &SpringBoneSystem{model: m, enabled: true}
	}

	m.Humanoid = newHumanoid(m, boneMap)
	m.Expressions = newExpressionManager(expressions)

	headNode := m.Humanoid.BoneNode(BoneHead)
	if headNode < 0 && vrm0Ext != nil && vrm0Ext.FirstPerson != nil &&
		vrm0Ext.FirstPerson.FirstPersonBone != nil &&
		*vrm0Ext.FirstPerson.FirstPersonBone >= 0 && *vrm0Ext.FirstPerson.FirstPersonBone < len(m.nodes) {
		headNode = *vrm0Ext.FirstPerson.FirstPersonBone
	}
	switch {
	case vrm1Ext != nil:
		m.FirstPerson = parseVRM1FirstPerson(vrm1Ext.FirstPerson, headNode)
	case vrm0Ext != nil && vrm0Ext.FirstPerson != nil:
		m.FirstPerson = parseVRM0FirstPerson(vrm0Ext.FirstPerson.MeshAnnotations, headNode)
	default:
		m.FirstPerson = NewFirstPerson(headNode, nil)
	}
	m.FirstPerson.setup(m.nodes, m.skins)

	// Allocate per-instance vertex buffers, visibility masks, and draw call slice.
	m.nodeHidden = make([]bool, len(m.nodes))
	m.materialHidden = make([]bool, len(m.baseMaterials))
	if err := m.initMeshInstances(); err != nil {
		return nil, err
	}

	// Perform initial evaluation so Bounds, HeadPosition, and DrawCalls are immediately ready.
	m.Update(0)

	return m, nil
}

// Update advances the model by dt seconds: applies poses, LookAt, Expressions,
// Node Constraints, SpringBone physics, morph targets, linear blend skinning,
// and rebuilds the sorted DrawCall list without heap allocations in steady state.
func (m *Model) Update(dt float32) {
	if m == nil {
		return
	}
	if dt > 0 {
		m.elapsed += dt
	}

	if m.autoIdle && m.Idle != nil && dt > 0 {
		m.Idle.Update(m, dt)
	}

	// 1. Reset node local transforms from rest pose, apply plain glTF anims & Humanoid pose.
	m.resetNodesToRest()
	m.applyNodeAnimOverrides()
	m.Humanoid.applyToNodes()

	// 2. First world-matrix pass so LookAt sees current head pose.
	m.updateWorldMatrices()

	// 3. Evaluate LookAt (may rotate eye bones or set lookAt expression weights).
	eyesMoved := m.LookAt.evaluate(m)

	// 4. Evaluate Expressions (per-instance morph weights + dynamic material color/UV overrides) & UV LookAt.
	m.Expressions.evaluateInstances(m.meshInstances, m.meshes)
	m.Expressions.ApplyMaterials(m.baseMaterials, m.evalMaterials)
	m.LookAt.ApplyTextureTransform(m.evalMaterials)

	// 5. Update world matrices if eye bones moved, then evaluate Node Constraints.
	if eyesMoved {
		m.updateWorldMatrices()
	}
	m.evaluateConstraints()

	// 6. Step SpringBone physics (updates spring node rotations and subtrees incrementally).
	m.SpringBone.step(dt)

	// 7. Compute morphed + skinned geometry and sorted DrawCalls.
	m.evaluateGeometryAndDrawCalls()
}

// DrawCalls returns the sorted draw calls produced by the most recent Update.
// Order: OPAQUE -> MASK -> OUTLINE -> BLEND (sorted by RenderQueueOffset).
func (m *Model) DrawCalls() []DrawCall {
	if m == nil {
		return nil
	}
	return m.drawCalls
}

// Textures returns all decoded textures in the model.
func (m *Model) Textures() []*Texture {
	if m == nil {
		return nil
	}
	return m.textures
}

// Materials returns all parsed MToon/PBR materials in the model.
func (m *Model) Materials() []*MToonMaterial {
	if m == nil {
		return nil
	}
	return m.materials
}

// Bounds returns the world-space axis-aligned bounding box of all geometry.
func (m *Model) Bounds() AABB {
	if m == nil {
		return EmptyAABB()
	}
	return m.bounds
}

// HeadPosition returns the world-space position of the humanoid head bone.
func (m *Model) HeadPosition() (Vec3, bool) {
	if m == nil || m.Humanoid == nil {
		return Vec3{}, false
	}
	return m.Humanoid.BoneWorldPosition(BoneHead)
}

// NodeCount returns the number of scene graph nodes.
func (m *Model) NodeCount() int {
	if m == nil {
		return 0
	}
	return len(m.nodes)
}

// NodeName returns the name of the node at index, or "" if out of range.
func (m *Model) NodeName(index int) string {
	if m == nil || index < 0 || index >= len(m.nodes) {
		return ""
	}
	return m.nodes[index].name
}

// NodeWorldMatrix returns the current world matrix of the node at index.
func (m *Model) NodeWorldMatrix(index int) Mat4 {
	if m == nil || index < 0 || index >= len(m.nodes) {
		return Mat4Identity()
	}
	return m.nodes[index].worldMat
}

// SetAutoIdle enables or disables automatic IdleController updates during Model.Update(dt).
func (m *Model) SetAutoIdle(enabled bool) {
	if m == nil {
		return
	}
	m.autoIdle = enabled
	if !enabled {
		if m.Expressions != nil {
			m.Expressions.clearIdleValues()
		}
		if m.Humanoid != nil {
			m.Humanoid.clearIdleOffsets()
		}
	}
}

// AutoIdle reports whether automatic IdleController updates are enabled.
func (m *Model) AutoIdle() bool {
	return m != nil && m.autoIdle
}

// SetFirstPersonMode controls which mesh annotations are emitted by DrawCalls.
func (m *Model) SetFirstPersonMode(mode FirstPersonMode) {
	if m == nil {
		return
	}
	m.firstPersonMode = mode
}

// FirstPersonMode returns the current first-person visibility mode.
func (m *Model) FirstPersonMode() FirstPersonMode {
	if m == nil {
		return FirstPersonModeThirdPerson
	}
	return m.firstPersonMode
}

// Time returns the total elapsed simulation time accumulated by Update calls, in seconds.
func (m *Model) Time() float32 {
	if m == nil {
		return 0
	}
	return m.elapsed
}

// MeshNodeInfo describes a renderable mesh-bearing scene node (avatar part).
type MeshNodeInfo struct {
	NodeIndex      int
	MeshIndex      int
	Name           string
	PrimitiveCount int
	Visible        bool
}

// MeshNodes returns metadata and current visibility for every mesh-bearing scene node.
func (m *Model) MeshNodes() []MeshNodeInfo {
	if m == nil || len(m.meshInstances) == 0 {
		return nil
	}
	out := make([]MeshNodeInfo, 0, len(m.meshInstances))
	for _, inst := range m.meshInstances {
		name := m.nodes[inst.nodeIdx].name
		if name == "" && inst.meshIdx >= 0 && inst.meshIdx < len(m.meshes) {
			name = m.meshes[inst.meshIdx].name
		}
		if name == "" {
			name = fmt.Sprintf("mesh_%d", inst.nodeIdx)
		}
		out = append(out, MeshNodeInfo{
			NodeIndex:      inst.nodeIdx,
			MeshIndex:      inst.meshIdx,
			Name:           name,
			PrimitiveCount: len(inst.primitives),
			Visible:        m.NodeVisible(inst.nodeIdx),
		})
	}
	return out
}

// SetNodeVisible toggles rendering of a scene node (and its mesh primitives).
func (m *Model) SetNodeVisible(nodeIdx int, visible bool) {
	if m == nil || nodeIdx < 0 || nodeIdx >= len(m.nodeHidden) {
		return
	}
	m.nodeHidden[nodeIdx] = !visible
}

// NodeVisible reports whether a scene node is currently visible.
func (m *Model) NodeVisible(nodeIdx int) bool {
	if m == nil || nodeIdx < 0 || nodeIdx >= len(m.nodeHidden) {
		return false
	}
	return !m.nodeHidden[nodeIdx]
}

// SetMaterialVisible toggles rendering of all primitives using matIdx.
func (m *Model) SetMaterialVisible(matIdx int, visible bool) {
	if m == nil || matIdx < 0 || matIdx >= len(m.materialHidden) {
		return
	}
	m.materialHidden[matIdx] = !visible
}

// MaterialVisible reports whether primitives using matIdx are currently visible.
func (m *Model) MaterialVisible(matIdx int) bool {
	if m == nil || matIdx < 0 || matIdx >= len(m.materialHidden) {
		return false
	}
	return !m.materialHidden[matIdx]
}

// ResetVisibility makes all scene nodes and materials visible again.
func (m *Model) ResetVisibility() {
	if m == nil {
		return
	}
	clear(m.nodeHidden)
	clear(m.materialHidden)
}

// clearNodeAnimOverrides clears plain glTF node animation overrides.
func (m *Model) clearNodeAnimOverrides() {
	for i := range m.nodeAnimMask {
		m.nodeAnimMask[i] = 0
	}
}

func (m *Model) applyNodeAnimOverrides() {
	for i, mask := range m.nodeAnimMask {
		if mask == 0 {
			continue
		}
		n := &m.nodes[i]
		if mask&animMaskPos != 0 {
			n.localPos = m.nodeAnimPos[i]
		}
		if mask&animMaskRot != 0 {
			n.localRot = m.nodeAnimRot[i]
		}
		if mask&animMaskScale != 0 {
			n.localScale = m.nodeAnimScale[i]
		}
	}
}

func (m *Model) headWorldPose() (pos Vec3, normWorldRot Quat, ok bool) {
	if m == nil || m.Humanoid == nil {
		return Vec3{}, QuatIdentity(), false
	}
	headIdx := m.Humanoid.BoneNode(BoneHead)
	if headIdx < 0 || headIdx >= len(m.nodes) {
		return Vec3{}, QuatIdentity(), false
	}
	node := &m.nodes[headIdx]
	pos = Mat4Translation(node.worldMat)
	_, currRot, _ := Mat4Decompose(node.worldMat)
	_, restRot, _ := Mat4Decompose(node.restWorldMat)
	normWorldRot = currRot.Mul(restRot.Inverse()).Normalize()
	return pos, normWorldRot, true
}

// --- Scene / Mesh / Skin Builders ---

func buildNodes(m *Model, doc *glbDocument) {
	nCount := len(doc.root.Nodes)
	m.nodes = make([]runtimeNode, nCount)
	m.nodeAnimPos = make([]Vec3, nCount)
	m.nodeAnimRot = make([]Quat, nCount)
	m.nodeAnimScale = make([]Vec3, nCount)
	m.nodeAnimMask = make([]uint8, nCount)

	for i, gn := range doc.root.Nodes {
		rn := runtimeNode{
			name:      gn.Name,
			parent:    -1,
			mesh:      -1,
			skin:      -1,
			restRot:   QuatIdentity(),
			restScale: Vec3{1, 1, 1},
		}
		if gn.Mesh != nil && *gn.Mesh >= 0 && *gn.Mesh < len(doc.root.Meshes) {
			rn.mesh = *gn.Mesh
		}
		if gn.Skin != nil && *gn.Skin >= 0 && *gn.Skin < len(doc.root.Skins) {
			rn.skin = *gn.Skin
		}

		if len(gn.Matrix) == 16 {
			var mat Mat4
			copy(mat[:], gn.Matrix)
			rn.restPos, rn.restRot, rn.restScale = Mat4Decompose(mat)
		} else {
			if len(gn.Translation) >= 3 {
				rn.restPos = Vec3{gn.Translation[0], gn.Translation[1], gn.Translation[2]}
			}
			if len(gn.Rotation) >= 4 {
				rn.restRot = Quat{gn.Rotation[0], gn.Rotation[1], gn.Rotation[2], gn.Rotation[3]}.Normalize()
			}
			if len(gn.Scale) >= 3 {
				rn.restScale = Vec3{gn.Scale[0], gn.Scale[1], gn.Scale[2]}
			}
		}

		rn.localPos = rn.restPos
		rn.localRot = rn.restRot
		rn.localScale = rn.restScale
		if len(gn.Weights) > 0 {
			rn.weights = append([]float32(nil), gn.Weights...)
		}

		m.nodes[i] = rn
		if gn.Name != "" {
			if _, exists := m.nodeNameMap[gn.Name]; !exists {
				m.nodeNameMap[gn.Name] = i
			}
		}
	}

	// Establish parent-child edges while preventing cycles or duplicate parents.
	for i, gn := range doc.root.Nodes {
		for _, c := range gn.Children {
			if c < 0 || c >= nCount || c == i {
				continue
			}
			if m.nodes[c].parent != -1 {
				continue
			}
			// Ensure c is not an ancestor of i.
			isAncestor := false
			for p := m.nodes[i].parent; p >= 0; p = m.nodes[p].parent {
				if p == c {
					isAncestor = true
					break
				}
			}
			if isAncestor {
				continue
			}
			m.nodes[c].parent = i
			m.nodes[i].children = append(m.nodes[i].children, c)
		}
	}

	// Determine default scene roots and mark nodes reachable from the default scene as renderable.
	added := make([]bool, nCount)
	m.renderableNodes = make([]bool, nCount)
	sceneIdx := 0
	if doc.root.Scene != nil && *doc.root.Scene >= 0 && *doc.root.Scene < len(doc.root.Scenes) {
		sceneIdx = *doc.root.Scene
	}
	var markStack []int
	if sceneIdx >= 0 && sceneIdx < len(doc.root.Scenes) {
		for _, ni := range doc.root.Scenes[sceneIdx].Nodes {
			if ni >= 0 && ni < nCount && m.nodes[ni].parent == -1 && !added[ni] {
				m.rootNodes = append(m.rootNodes, ni)
				added[ni] = true
				markStack = append(markStack, ni)
			}
		}
	} else {
		// No scenes declared: all parentless roots are renderable.
		for i := 0; i < nCount; i++ {
			if m.nodes[i].parent == -1 {
				m.rootNodes = append(m.rootNodes, i)
				added[i] = true
				markStack = append(markStack, i)
			}
		}
	}
	for len(markStack) > 0 {
		cur := markStack[len(markStack)-1]
		markStack = markStack[:len(markStack)-1]
		if m.renderableNodes[cur] {
			continue
		}
		m.renderableNodes[cur] = true
		markStack = append(markStack, m.nodes[cur].children...)
	}
	// Include any remaining parentless nodes so referenced joints/bones always get transform updates.
	for i := 0; i < nCount; i++ {
		if m.nodes[i].parent == -1 && !added[i] {
			m.rootNodes = append(m.rootNodes, i)
			added[i] = true
		}
	}

	// Build iterative parent-before-child traversal order for stack-safe O(N) updates.
	m.nodeOrder = make([]int, 0, nCount)
	visited := make([]bool, nCount)
	stack := make([]int, 0, len(m.rootNodes))
	for i := len(m.rootNodes) - 1; i >= 0; i-- {
		stack = append(stack, m.rootNodes[i])
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		m.nodeOrder = append(m.nodeOrder, cur)
		ch := m.nodes[cur].children
		for i := len(ch) - 1; i >= 0; i-- {
			if !visited[ch[i]] {
				stack = append(stack, ch[i])
			}
		}
	}
}

func buildMeshes(m *Model, doc *glbDocument) error {
	m.meshes = make([]runtimeMesh, len(doc.root.Meshes))
	for mi, gm := range doc.root.Meshes {
		rm := runtimeMesh{
			name:       gm.Name,
			primitives: make([]runtimePrimitive, 0, len(gm.Primitives)),
		}
		maxTargets := 0

		dracoRequired := slices.Contains(doc.root.ExtensionsRequired, "KHR_draco_mesh_compression")

		for _, gp := range gm.Primitives {
			var dracoMesh *DracoMesh
			if rawDraco, ok := gp.Extensions["KHR_draco_mesh_compression"]; ok && len(rawDraco) > 0 {
				dracoExt, err := ParseDracoPrimitiveExt(rawDraco)
				if err != nil {
					return fmt.Errorf("vrmx: mesh %d KHR_draco_mesh_compression: %w", mi, err)
				}
				bitstream, _, err := doc.bufferViewSlice(dracoExt.BufferView)
				if err != nil {
					return fmt.Errorf("vrmx: mesh %d draco bufferView: %w", mi, err)
				}
				dm, err := DecodeDraco(bitstream, dracoExt.Attributes)
				if err != nil {
					if !dracoRequired && errors.Is(err, ErrUnsupportedCompression) {
						// Optional Draco extension unavailable; fall back to uncompressed accessors.
						dm = nil
					} else {
						return fmt.Errorf("vrmx: mesh %d draco decode: %w", mi, err)
					}
				}
				dracoMesh = dm
			}

			var positions [][3]float32
			if dracoMesh != nil && len(dracoMesh.Positions) > 0 {
				positions = dracoMesh.Positions
			} else {
				posAcc, hasPos := gp.Attributes["POSITION"]
				if !hasPos {
					continue
				}
				posFloats, posComp, err := doc.readAccessorFloats(posAcc)
				if err != nil {
					return fmt.Errorf("vrmx: mesh %d POSITION: %w", mi, err)
				}
				if posComp != 3 {
					return fmt.Errorf("vrmx: mesh %d POSITION must be VEC3", mi)
				}
				vcount := len(posFloats) / 3
				positions = make([][3]float32, vcount)
				for i := 0; i < vcount; i++ {
					positions[i] = [3]float32{posFloats[i*3], posFloats[i*3+1], posFloats[i*3+2]}
				}
			}
			vcount := len(positions)
			if vcount == 0 {
				continue
			}

			// Indices
			var rawIndices []uint32
			if dracoMesh != nil && len(dracoMesh.Indices) > 0 {
				rawIndices = dracoMesh.Indices
			} else if gp.Indices != nil {
				idxData, idxComp, err := doc.readAccessorUint32(*gp.Indices)
				if err != nil {
					return fmt.Errorf("vrmx: mesh %d indices: %w", mi, err)
				}
				if idxComp != 1 {
					return fmt.Errorf("vrmx: mesh %d indices must be SCALAR", mi)
				}
				rawIndices = idxData
			} else {
				rawIndices = make([]uint32, vcount)
				for i := 0; i < vcount; i++ {
					rawIndices[i] = uint32(i)
				}
			}

			mode := gltfModeTriangles
			if gp.Mode != nil {
				mode = *gp.Mode
			}
			indices, err := convertToTriangleIndices(rawIndices, mode, vcount)
			if err != nil {
				return fmt.Errorf("vrmx: mesh %d indices: %w", mi, err)
			}

			// Normals
			var normals [][3]float32
			if dracoMesh != nil && len(dracoMesh.Normals) == vcount {
				normals = dracoMesh.Normals
			} else {
				normals = make([][3]float32, vcount)
				if normAcc, ok := gp.Attributes["NORMAL"]; ok && dracoMesh == nil {
					nf, nc, err := doc.readAccessorFloats(normAcc)
					if err != nil {
						return fmt.Errorf("vrmx: mesh %d NORMAL: %w", mi, err)
					}
					if nc == 3 && len(nf)/3 == vcount {
						for i := 0; i < vcount; i++ {
							normals[i] = [3]float32{nf[i*3], nf[i*3+1], nf[i*3+2]}
						}
					} else {
						computeVertexNormals(positions, indices, normals)
					}
				} else {
					computeVertexNormals(positions, indices, normals)
				}
			}

			// UVs (TEXCOORD_0)
			var uvs [][2]float32
			if dracoMesh != nil && len(dracoMesh.UVs) == vcount {
				uvs = dracoMesh.UVs
			} else {
				uvs = make([][2]float32, vcount)
				if uvAcc, ok := gp.Attributes["TEXCOORD_0"]; ok && dracoMesh == nil {
					uf, uc, err := doc.readAccessorFloats(uvAcc)
					if err != nil {
						return fmt.Errorf("vrmx: mesh %d TEXCOORD_0: %w", mi, err)
					}
					if uc == 2 && len(uf)/2 == vcount {
						for i := 0; i < vcount; i++ {
							uvs[i] = [2]float32{uf[i*2], uf[i*2+1]}
						}
					}
				}
			}

			// Vertex Colors (COLOR_0, optional)
			var colors [][4]float32
			if dracoMesh != nil && len(dracoMesh.Colors) == vcount {
				colors = dracoMesh.Colors
			} else if colAcc, ok := gp.Attributes["COLOR_0"]; ok && dracoMesh == nil {
				cf, cc, err := doc.readAccessorFloats(colAcc)
				if err != nil {
					return fmt.Errorf("vrmx: mesh %d COLOR_0: %w", mi, err)
				}
				if (cc == 3 || cc == 4) && len(cf)/cc == vcount {
					colors = make([][4]float32, vcount)
					for i := 0; i < vcount; i++ {
						if cc == 4 {
							colors[i] = [4]float32{cf[i*4], cf[i*4+1], cf[i*4+2], cf[i*4+3]}
						} else {
							colors[i] = [4]float32{cf[i*3], cf[i*3+1], cf[i*3+2], 1}
						}
					}
				}
			}

			// Skinning attributes (JOINTS_0 & WEIGHTS_0)
			var joints [][4]uint16
			var weights [][4]float32
			hasSkinning := false
			if dracoMesh != nil && len(dracoMesh.Joints) == vcount && len(dracoMesh.Weights) == vcount {
				joints = dracoMesh.Joints
				weights = dracoMesh.Weights
				hasSkinning = true
			} else if jAcc, hasJ := gp.Attributes["JOINTS_0"]; hasJ {
				if wAcc, hasW := gp.Attributes["WEIGHTS_0"]; hasW && dracoMesh == nil {
					jd, jc, err := doc.readAccessorUint32(jAcc)
					if err != nil {
						return fmt.Errorf("vrmx: mesh %d JOINTS_0: %w", mi, err)
					}
					wd, wc, err := doc.readAccessorFloats(wAcc)
					if err != nil {
						return fmt.Errorf("vrmx: mesh %d WEIGHTS_0: %w", mi, err)
					}
					if jc == 4 && wc == 4 && len(jd)/4 == vcount && len(wd)/4 == vcount {
						joints = make([][4]uint16, vcount)
						weights = make([][4]float32, vcount)
						for i := 0; i < vcount; i++ {
							joints[i] = [4]uint16{uint16(jd[i*4]), uint16(jd[i*4+1]), uint16(jd[i*4+2]), uint16(jd[i*4+3])}
							weights[i] = [4]float32{wd[i*4], wd[i*4+1], wd[i*4+2], wd[i*4+3]}
						}
						hasSkinning = true
					}
				}
			}

			// Morph targets
			var targets []morphTarget
			if len(gp.Targets) > 0 {
				targets = make([]morphTarget, len(gp.Targets))
				for ti, tgt := range gp.Targets {
					var mt morphTarget
					if tPosAcc, ok := tgt["POSITION"]; ok {
						tf, tc, err := doc.readAccessorFloats(tPosAcc)
						if err != nil {
							return fmt.Errorf("vrmx: mesh %d target %d POSITION: %w", mi, ti, err)
						}
						if tc == 3 && len(tf)/3 == vcount {
							mt.positions = make([][3]float32, vcount)
							for v := 0; v < vcount; v++ {
								mt.positions[v] = [3]float32{tf[v*3], tf[v*3+1], tf[v*3+2]}
							}
						}
					}
					if tNormAcc, ok := tgt["NORMAL"]; ok {
						tf, tc, err := doc.readAccessorFloats(tNormAcc)
						if err != nil {
							return fmt.Errorf("vrmx: mesh %d target %d NORMAL: %w", mi, ti, err)
						}
						if tc == 3 && len(tf)/3 == vcount {
							mt.normals = make([][3]float32, vcount)
							for v := 0; v < vcount; v++ {
								mt.normals[v] = [3]float32{tf[v*3], tf[v*3+1], tf[v*3+2]}
							}
						}
					}
					targets[ti] = mt
				}
				if len(targets) > maxTargets {
					maxTargets = len(targets)
				}
			}

			matIdx := -1
			if gp.Material != nil && *gp.Material >= 0 && *gp.Material < len(m.materials) {
				matIdx = *gp.Material
			}

			rm.primitives = append(rm.primitives, runtimePrimitive{
				materialIndex: matIdx,
				positions:     positions,
				normals:       normals,
				uvs:           uvs,
				colors:        colors,
				joints:        joints,
				weights:       weights,
				indices:       indices,
				targets:       targets,
				hasSkinning:   hasSkinning,
			})
		}

		if len(gm.Weights) > maxTargets {
			maxTargets = len(gm.Weights)
		}
		if maxTargets > 0 {
			rm.defaultWeights = make([]float32, maxTargets)
			copy(rm.defaultWeights, gm.Weights)
			rm.morphWeights = make([]float32, maxTargets)
			copy(rm.morphWeights, rm.defaultWeights)
		}

		m.meshes[mi] = rm
	}
	return nil
}

func convertToTriangleIndices(raw []uint32, mode, vcount int) ([]uint32, error) {
	if vcount <= 0 {
		return nil, nil
	}
	maxIdx := uint32(vcount - 1)
	for i, idx := range raw {
		if idx > maxIdx {
			return nil, fmt.Errorf("index %d (%d) out of range [0, %d]", i, idx, maxIdx)
		}
	}

	switch mode {
	case gltfModeTriangles:
		if len(raw)%3 != 0 {
			return nil, fmt.Errorf("TRIANGLES index count %d is not a multiple of 3", len(raw))
		}
		out := make([]uint32, len(raw))
		copy(out, raw)
		return out, nil
	case gltfModeTriangleStrip:
		if len(raw) < 3 {
			return nil, nil
		}
		out := make([]uint32, 0, (len(raw)-2)*3)
		for i := 0; i+2 < len(raw); i++ {
			a, b, c := raw[i], raw[i+1], raw[i+2]
			if i%2 == 0 {
				out = append(out, a, b, c)
			} else {
				out = append(out, b, a, c)
			}
		}
		return out, nil
	case gltfModeTriangleFan:
		if len(raw) < 3 {
			return nil, nil
		}
		a := raw[0]
		out := make([]uint32, 0, (len(raw)-2)*3)
		for i := 1; i+1 < len(raw); i++ {
			out = append(out, a, raw[i], raw[i+1])
		}
		return out, nil
	default:
		return nil, nil
	}
}

func computeVertexNormals(positions [][3]float32, indices []uint32, out [][3]float32) {
	for i := 0; i+2 < len(indices); i += 3 {
		i0, i1, i2 := indices[i], indices[i+1], indices[i+2]
		p0 := Vec3{positions[i0][0], positions[i0][1], positions[i0][2]}
		p1 := Vec3{positions[i1][0], positions[i1][1], positions[i1][2]}
		p2 := Vec3{positions[i2][0], positions[i2][1], positions[i2][2]}
		n := p1.Sub(p0).Cross(p2.Sub(p0))
		out[i0][0] += n.X
		out[i0][1] += n.Y
		out[i0][2] += n.Z
		out[i1][0] += n.X
		out[i1][1] += n.Y
		out[i1][2] += n.Z
		out[i2][0] += n.X
		out[i2][1] += n.Y
		out[i2][2] += n.Z
	}
	for i := range out {
		v := Vec3{out[i][0], out[i][1], out[i][2]}
		l := v.Len()
		if l > 1e-8 {
			inv := 1 / l
			out[i] = [3]float32{v.X * inv, v.Y * inv, v.Z * inv}
		} else {
			out[i] = [3]float32{0, 1, 0}
		}
	}
}

func buildSkins(m *Model, doc *glbDocument) error {
	m.skins = make([]runtimeSkin, len(doc.root.Skins))
	for si, gs := range doc.root.Skins {
		rs := runtimeSkin{
			joints:              append([]int(nil), gs.Joints...),
			inverseBindMatrices: make([]Mat4, len(gs.Joints)),
			skeleton:            -1,
			jointMats:           make([]Mat4, len(gs.Joints)),
			jointNormMats:       make([]Mat4, len(gs.Joints)),
		}
		if gs.Skeleton != nil {
			rs.skeleton = *gs.Skeleton
		}
		for i := range rs.inverseBindMatrices {
			rs.inverseBindMatrices[i] = Mat4Identity()
			rs.jointMats[i] = Mat4Identity()
			rs.jointNormMats[i] = Mat4Identity()
		}
		if gs.InverseBindMatrices != nil {
			floats, comp, err := doc.readAccessorFloats(*gs.InverseBindMatrices)
			if err != nil {
				return fmt.Errorf("vrmx: skin %d inverseBindMatrices: %w", si, err)
			}
			if comp == 16 {
				count := len(floats) / 16
				if count > len(rs.inverseBindMatrices) {
					count = len(rs.inverseBindMatrices)
				}
				for i := 0; i < count; i++ {
					copy(rs.inverseBindMatrices[i][:], floats[i*16:(i+1)*16])
				}
			}
		}
		m.skins[si] = rs
	}
	return nil
}

// --- VRM 1.0 VRMC_vrm JSON schema ---

type vrm1ExtensionJSON struct {
	SpecVersion string               `json:"specVersion"`
	Meta        *vrm1MetaJSON        `json:"meta"`
	Humanoid    *vrm1HumanoidJSON    `json:"humanoid"`
	FirstPerson *vrm1FirstPersonJSON `json:"firstPerson"`
	Expressions *vrm1ExprsJSON       `json:"expressions"`
	LookAt      *vrm1LookAtJSON      `json:"lookAt"`
}

type vrm1HumanoidJSON struct {
	HumanBones map[string]struct {
		Node int `json:"node"`
	} `json:"humanBones"`
}

type vrm1ExpressionDefJSON struct {
	IsBinary         bool   `json:"isBinary"`
	OverrideBlink    string `json:"overrideBlink"`
	OverrideLookAt   string `json:"overrideLookAt"`
	OverrideMouth    string `json:"overrideMouth"`
	MorphTargetBinds []struct {
		Node   int     `json:"node"`
		Index  int     `json:"index"`
		Weight float32 `json:"weight"`
	} `json:"morphTargetBinds"`
	MaterialColorBinds    []vrm1MaterialColorBindJSON    `json:"materialColorBinds"`
	TextureTransformBinds []vrm1TextureTransformBindJSON `json:"textureTransformBinds"`
}

type vrm1ExprsJSON struct {
	Preset map[string]vrm1ExpressionDefJSON `json:"preset"`
	Custom map[string]vrm1ExpressionDefJSON `json:"custom"`
}

type vrm1RangeMapJSON struct {
	InputMaxValue *float32 `json:"inputMaxValue"`
	OutputScale   *float32 `json:"outputScale"`
}

type vrm1LookAtJSON struct {
	OffsetFromHeadBone      []float32         `json:"offsetFromHeadBone"`
	Type                    string            `json:"type"`
	RangeMapHorizontalInner *vrm1RangeMapJSON `json:"rangeMapHorizontalInner"`
	RangeMapHorizontalOuter *vrm1RangeMapJSON `json:"rangeMapHorizontalOuter"`
	RangeMapVerticalDown    *vrm1RangeMapJSON `json:"rangeMapVerticalDown"`
	RangeMapVerticalUp      *vrm1RangeMapJSON `json:"rangeMapVerticalUp"`
}

func parseVRM1Expressions(raw *vrm1ExprsJSON, nodes []runtimeNode) []Expression {
	if raw == nil {
		return nil
	}
	var out []Expression
	convert := func(name string, def vrm1ExpressionDefJSON) Expression {
		binds := make([]MorphTargetBind, 0, len(def.MorphTargetBinds))
		for _, b := range def.MorphTargetBinds {
			meshIdx := -1
			if b.Node >= 0 && b.Node < len(nodes) {
				meshIdx = nodes[b.Node].mesh
			}
			binds = append(binds, MorphTargetBind{
				Node:   b.Node,
				Mesh:   meshIdx,
				Index:  b.Index,
				Weight: b.Weight,
			})
		}
		return Expression{
			Name:                  name,
			IsBinary:              def.IsBinary,
			OverrideBlink:         parseOverrideType(def.OverrideBlink),
			OverrideLookAt:        parseOverrideType(def.OverrideLookAt),
			OverrideMouth:         parseOverrideType(def.OverrideMouth),
			MorphTargetBinds:      binds,
			MaterialColorBinds:    parseVRM1MaterialColorBinds(def.MaterialColorBinds),
			TextureTransformBinds: parseVRM1TextureTransformBinds(def.TextureTransformBinds),
		}
	}
	for _, name := range slices.Sorted(maps.Keys(raw.Preset)) {
		out = append(out, convert(name, raw.Preset[name]))
	}
	for _, name := range slices.Sorted(maps.Keys(raw.Custom)) {
		out = append(out, convert(name, raw.Custom[name]))
	}
	return out
}

func parseVRM1LookAt(raw *vrm1LookAtJSON) *LookAt {
	la := defaultLookAt()
	if raw == nil {
		return la
	}
	la.OffsetFromHeadBone = sliceToVec3(raw.OffsetFromHeadBone, Vec3{})
	la.Type = parseLookAtType(raw.Type)
	if la.Type == LookAtTypeExpression || la.Type == LookAtTypeTextureTransform {
		la.RangeMapHorizInner.OutputScale = 1
		la.RangeMapHorizOuter.OutputScale = 1
		la.RangeMapVerticalDown.OutputScale = 1
		la.RangeMapVerticalUp.OutputScale = 1
	}
	applyMap := func(dst *LookAtRangeMap, src *vrm1RangeMapJSON) {
		if src == nil {
			return
		}
		if src.InputMaxValue != nil {
			dst.InputMaxValue = *src.InputMaxValue
		}
		if src.OutputScale != nil {
			dst.OutputScale = *src.OutputScale
		}
	}
	applyMap(&la.RangeMapHorizInner, raw.RangeMapHorizontalInner)
	applyMap(&la.RangeMapHorizOuter, raw.RangeMapHorizontalOuter)
	applyMap(&la.RangeMapVerticalDown, raw.RangeMapVerticalDown)
	applyMap(&la.RangeMapVerticalUp, raw.RangeMapVerticalUp)
	return la
}

// --- VRM 0.x VRM JSON schema ---

type vrm0ExtensionJSON struct {
	ExporterVersion    string                     `json:"exporterVersion"`
	SpecVersion        string                     `json:"specVersion"`
	Meta               *vrm0MetaJSON              `json:"meta"`
	Humanoid           *vrm0HumanoidJSON          `json:"humanoid"`
	FirstPerson        *vrm0FirstPersonJSON       `json:"firstPerson"`
	BlendShapeMaster   *vrm0BlendShapeMasterJSON  `json:"blendShapeMaster"`
	SecondaryAnimation *vrm0SecondaryAnimJSON     `json:"secondaryAnimation"`
	MaterialProperties []vrm0MaterialPropertyJSON `json:"materialProperties"`
}

type vrm0HumanoidJSON struct {
	HumanBones []struct {
		Bone string `json:"bone"`
		Node int    `json:"node"`
	} `json:"humanBones"`
}

type vrm0BlendShapeMasterJSON struct {
	BlendShapeGroups []struct {
		Name       string `json:"name"`
		PresetName string `json:"presetName"`
		IsBinary   bool   `json:"isBinary"`
		Binds      []struct {
			Mesh   int     `json:"mesh"`
			Index  int     `json:"index"`
			Weight float32 `json:"weight"` // 0..100 in VRM 0.x
		} `json:"binds"`
		MaterialValues []VRM0MaterialValueBind `json:"materialValues"`
	} `json:"blendShapeGroups"`
}

type vrm0CurveMapJSON struct {
	XRange *float32 `json:"xRange"`
	YRange *float32 `json:"yRange"`
}

type vrm0FirstPersonJSON struct {
	FirstPersonBone       *int                     `json:"firstPersonBone"`
	FirstPersonBoneOffset vrm0Vec3JSON             `json:"firstPersonBoneOffset"`
	MeshAnnotations       []vrm0MeshAnnotationJSON `json:"meshAnnotations"`
	LookAtTypeName        string                   `json:"lookAtTypeName"`
	LookAtHorizontalInner *vrm0CurveMapJSON        `json:"lookAtHorizontalInner"`
	LookAtHorizontalOuter *vrm0CurveMapJSON        `json:"lookAtHorizontalOuter"`
	LookAtVerticalDown    *vrm0CurveMapJSON        `json:"lookAtVerticalDown"`
	LookAtVerticalUp      *vrm0CurveMapJSON        `json:"lookAtVerticalUp"`
}

func parseVRM0Expressions(raw *vrm0BlendShapeMasterJSON, mats []MToonMaterial) []Expression {
	if raw == nil {
		return nil
	}
	matIndexByName := make(map[string]int, len(mats))
	for i := range mats {
		if mats[i].Name != "" {
			if _, exists := matIndexByName[mats[i].Name]; !exists {
				matIndexByName[mats[i].Name] = i
			}
		}
	}
	out := make([]Expression, 0, len(raw.BlendShapeGroups))
	for _, g := range raw.BlendShapeGroups {
		name := mapVRM0BlendShapeName(g.PresetName, g.Name)
		if name == "" {
			continue
		}
		binds := make([]MorphTargetBind, 0, len(g.Binds))
		for _, b := range g.Binds {
			binds = append(binds, MorphTargetBind{
				Node:   -1,
				Mesh:   b.Mesh,
				Index:  b.Index,
				Weight: b.Weight * 0.01, // VRM 0.x weight is 0..100
			})
		}
		colorBinds, uvBinds := parseVRM0MaterialValueBinds(matIndexByName, g.MaterialValues)
		out = append(out, Expression{
			Name:                  name,
			IsBinary:              g.IsBinary,
			MorphTargetBinds:      binds,
			MaterialColorBinds:    colorBinds,
			TextureTransformBinds: uvBinds,
		})
	}
	return out
}

func parseVRM0LookAt(raw *vrm0FirstPersonJSON) *LookAt {
	la := defaultLookAt()
	if raw == nil {
		return la
	}
	// Convert Unity VRM 0.x offset (+X right, +Y up, +Z forward) to VRM 0.x glTF head-local space
	// (+X right, +Y up, -Z forward). headNode.worldMat includes the Y-180 root normalization.
	la.OffsetFromHeadBone = Vec3{
		raw.FirstPersonBoneOffset.X,
		raw.FirstPersonBoneOffset.Y,
		-raw.FirstPersonBoneOffset.Z,
	}
	la.Type = parseLookAtType(raw.LookAtTypeName)
	if la.Type == LookAtTypeExpression || la.Type == LookAtTypeTextureTransform {
		la.RangeMapHorizInner.OutputScale = 1
		la.RangeMapHorizOuter.OutputScale = 1
		la.RangeMapVerticalDown.OutputScale = 1
		la.RangeMapVerticalUp.OutputScale = 1
	}
	applyMap := func(dst *LookAtRangeMap, src *vrm0CurveMapJSON) {
		if src == nil {
			return
		}
		if src.XRange != nil {
			dst.InputMaxValue = *src.XRange
		}
		if src.YRange != nil {
			dst.OutputScale = *src.YRange
		}
	}
	applyMap(&la.RangeMapHorizInner, raw.LookAtHorizontalInner)
	applyMap(&la.RangeMapHorizOuter, raw.LookAtHorizontalOuter)
	applyMap(&la.RangeMapVerticalDown, raw.LookAtVerticalDown)
	applyMap(&la.RangeMapVerticalUp, raw.LookAtVerticalUp)
	return la
}
