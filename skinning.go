package vrmx

import (
	"fmt"
	"math"
	"slices"
)

const maxTotalInstanceVerts = 16_000_000

// DrawCall represents a single renderable primitive in world space after morphing and skinning.
type DrawCall struct {
	MaterialIndex int
	Material      *MToonMaterial
	Positions     [][3]float32
	Normals       [][3]float32
	UVs           [][2]float32
	Colors        [][4]float32
	Indices       []uint32
	IsOutline     bool
	Mirrored      bool
	Bounds        AABB

	// Internal deterministic tie-breaker for stable sorting.
	order int
}

type runtimeNode struct {
	name     string
	parent   int
	children []int
	mesh     int // -1 if none
	skin     int // -1 if none
	weights  []float32

	restPos   Vec3
	restRot   Quat
	restScale Vec3

	localPos   Vec3
	localRot   Quat
	localScale Vec3

	localMat     Mat4
	worldMat     Mat4
	restWorldMat Mat4
}

type morphTarget struct {
	positions [][3]float32
	normals   [][3]float32
}

type runtimePrimitive struct {
	materialIndex int
	positions     [][3]float32
	normals       [][3]float32
	uvs           [][2]float32
	colors        [][4]float32
	joints        [][4]uint16
	weights       [][4]float32
	indices       []uint32
	targets       []morphTarget
	hasSkinning   bool
}

type runtimeMesh struct {
	name           string
	primitives     []runtimePrimitive
	defaultWeights []float32
	morphWeights   []float32 // legacy/mesh-level scratch buffer
}

type runtimeSkin struct {
	joints              []int
	inverseBindMatrices []Mat4
	skeleton            int
	jointMats           []Mat4 // per-frame scratch buffer: jointWorld * IBM
	jointNormMats       []Mat4 // per-frame scratch buffer: inverseTranspose3x3(jointMats[i])
}

type primitiveInstance struct {
	primIdx              int
	morphedPos           [][3]float32
	morphedNorm          [][3]float32
	skinnedPos           [][3]float32
	skinnedNorm          [][3]float32
	firstPersonIndices   []uint32
	hasFirstPersonFilter bool
	bounds               AABB
}

type meshInstance struct {
	nodeIdx        int
	meshIdx        int
	skinIdx        int
	defaultWeights []float32
	morphWeights   []float32
	primitives     []primitiveInstance
}

func (m *Model) initMeshInstances() error {
	m.meshInstances = nil
	totalCalls := 0
	var totalVerts int64

	for nodeIdx := range m.nodes {
		if nodeIdx < len(m.renderableNodes) && !m.renderableNodes[nodeIdx] {
			continue
		}
		n := &m.nodes[nodeIdx]
		if n.mesh < 0 || n.mesh >= len(m.meshes) {
			continue
		}
		mesh := &m.meshes[n.mesh]
		skinIdx := n.skin
		if skinIdx < 0 || skinIdx >= len(m.skins) {
			skinIdx = -1
		}
		var skin *runtimeSkin
		if skinIdx >= 0 {
			skin = &m.skins[skinIdx]
		}

		// Budget check before allocating per-instance vertex buffers.
		for pi := range mesh.primitives {
			prim := &mesh.primitives[pi]
			vcount := int64(len(prim.positions))
			mult := int64(1)
			if len(prim.targets) > 0 {
				mult = 2
			}
			totalVerts += vcount * mult
			if totalVerts > maxTotalInstanceVerts {
				return fmt.Errorf("vrmx: total instanced vertex budget exceeded (%d > %d)", totalVerts, maxTotalInstanceVerts)
			}
		}

		numWeights := len(mesh.defaultWeights)
		var defWeights []float32
		var morphWeights []float32
		if numWeights > 0 {
			defWeights = make([]float32, numWeights)
			if len(n.weights) > 0 {
				copy(defWeights, n.weights)
			} else {
				copy(defWeights, mesh.defaultWeights)
			}
			morphWeights = make([]float32, numWeights)
			copy(morphWeights, defWeights)
		}

		inst := meshInstance{
			nodeIdx:        nodeIdx,
			meshIdx:        n.mesh,
			skinIdx:        skinIdx,
			defaultWeights: defWeights,
			morphWeights:   morphWeights,
			primitives:     make([]primitiveInstance, len(mesh.primitives)),
		}
		for pi := range mesh.primitives {
			prim := &mesh.primitives[pi]
			vcount := len(prim.positions)
			pinst := primitiveInstance{
				primIdx:     pi,
				skinnedPos:  make([][3]float32, vcount),
				skinnedNorm: make([][3]float32, vcount),
			}
			if len(prim.targets) > 0 {
				pinst.morphedPos = make([][3]float32, vcount)
				pinst.morphedNorm = make([][3]float32, vcount)
			}
			if m.FirstPerson != nil {
				filtered, changed := m.FirstPerson.FilterPrimitiveIndices(
					nodeIdx, n.mesh, skin, prim.joints, prim.weights, prim.indices,
				)
				if changed {
					pinst.firstPersonIndices = filtered
					pinst.hasFirstPersonFilter = true
				}
			}
			inst.primitives[pi] = pinst

			totalCalls++
			mat := m.materialAt(prim.materialIndex)
			if mat.OutlineWidthMode != OutlineNone && mat.OutlineWidthFactor > 0 {
				totalCalls++
			}
		}
		m.meshInstances = append(m.meshInstances, inst)
	}

	m.drawCalls = make([]DrawCall, 0, totalCalls)
	return nil
}

func (m *Model) materialAt(idx int) *MToonMaterial {
	if idx >= 0 && idx < len(m.materials) && m.materials[idx] != nil {
		return m.materials[idx]
	}
	return m.defaultMat
}

func (m *Model) resetNodesToRest() {
	for i := range m.nodes {
		n := &m.nodes[i]
		n.localPos = n.restPos
		n.localRot = n.restRot
		n.localScale = n.restScale
	}
}

// updateWorldMatrices recomputes local and world matrices in parent-before-child
// iterative order without recursion.
func (m *Model) updateWorldMatrices() {
	if len(m.nodeOrder) == 0 && len(m.nodes) > 0 {
		m.rebuildNodeOrder()
	}
	for _, idx := range m.nodeOrder {
		n := &m.nodes[idx]
		n.localMat = Mat4TRS(n.localPos, n.localRot, n.localScale)
		if n.parent >= 0 {
			n.worldMat = Mat4Mul(m.nodes[n.parent].worldMat, n.localMat)
		} else {
			n.worldMat = Mat4Mul(m.rootMat, n.localMat)
		}
	}
}

func (m *Model) rebuildNodeOrder() {
	nCount := len(m.nodes)
	m.nodeOrder = make([]int, 0, nCount)
	visited := make([]bool, nCount)
	stack := make([]int, 0, len(m.rootNodes))
	for i := len(m.rootNodes) - 1; i >= 0; i-- {
		r := m.rootNodes[i]
		if r >= 0 && r < nCount {
			stack = append(stack, r)
		}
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
			if ch[i] >= 0 && ch[i] < nCount && !visited[ch[i]] {
				stack = append(stack, ch[i])
			}
		}
	}
}

// updateSubtreeWorld recomputes local and world matrices for idx and all its
// descendants iteratively using a reusable scratch stack (zero allocations in steady state).
func (m *Model) updateSubtreeWorld(idx int) {
	if idx < 0 || idx >= len(m.nodes) {
		return
	}
	stack := m.walkStack[:0]
	stack = append(stack, idx)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &m.nodes[cur]
		n.localMat = Mat4TRS(n.localPos, n.localRot, n.localScale)
		if n.parent >= 0 {
			n.worldMat = Mat4Mul(m.nodes[n.parent].worldMat, n.localMat)
		} else {
			n.worldMat = Mat4Mul(m.rootMat, n.localMat)
		}
		for i := len(n.children) - 1; i >= 0; i-- {
			stack = append(stack, n.children[i])
		}
	}
	m.walkStack = stack
}

func (m *Model) evaluateGeometryAndDrawCalls() {
	// Precompute joint skinning and inverse-transpose normal matrices once per skin.
	for si := range m.skins {
		skin := &m.skins[si]
		for ji, jointNode := range skin.joints {
			if jointNode >= 0 && jointNode < len(m.nodes) {
				jm := Mat4Mul(m.nodes[jointNode].worldMat, skin.inverseBindMatrices[ji])
				skin.jointMats[ji] = jm
				skin.jointNormMats[ji] = inverseTranspose3x3(jm)
			} else {
				id := Mat4Identity()
				skin.jointMats[ji] = id
				skin.jointNormMats[ji] = id
			}
		}
	}

	modelBounds := EmptyAABB()
	m.drawCalls = m.drawCalls[:0]
	order := 0

	for ii := range m.meshInstances {
		inst := &m.meshInstances[ii]
		if inst.nodeIdx < len(m.nodeHidden) && m.nodeHidden[inst.nodeIdx] {
			continue
		}
		if m.FirstPerson != nil && !m.FirstPerson.Visible(inst.nodeIdx, inst.meshIdx, m.firstPersonMode) {
			continue
		}
		mesh := &m.meshes[inst.meshIdx]
		nodeWorld := m.nodes[inst.nodeIdx].worldMat
		var skin *runtimeSkin
		if inst.skinIdx >= 0 && inst.skinIdx < len(m.skins) {
			skin = &m.skins[inst.skinIdx]
		}

		// Lazily compute rigid inverse-transpose normal matrix only if needed.
		var rigidNormMat Mat4
		rigidNormReady := false
		getRigidNormMat := func() Mat4 {
			if !rigidNormReady {
				rigidNormMat = inverseTranspose3x3(nodeWorld)
				rigidNormReady = true
			}
			return rigidNormMat
		}
		nodeMirrored := mat3Determinant(nodeWorld) < 0

		for pi := range inst.primitives {
			pinst := &inst.primitives[pi]
			prim := &mesh.primitives[pinst.primIdx]
			if prim.materialIndex >= 0 && prim.materialIndex < len(m.materialHidden) && m.materialHidden[prim.materialIndex] {
				continue
			}

			indices := prim.indices
			if m.firstPersonMode == FirstPersonModeFirstPerson && pinst.hasFirstPersonFilter {
				indices = pinst.firstPersonIndices
				if len(indices) == 0 {
					continue
				}
			}

			vcount := len(prim.positions)
			if vcount == 0 {
				continue
			}

			// Step 1: Morph targets (fast-path skip copy when all weights are zero).
			srcPos := prim.positions
			srcNorm := prim.normals
			if len(prim.targets) > 0 && len(inst.morphWeights) > 0 {
				anyMorph := false
				limit := len(prim.targets)
				if len(inst.morphWeights) < limit {
					limit = len(inst.morphWeights)
				}
				for ti := 0; ti < limit; ti++ {
					w := inst.morphWeights[ti]
					if w <= -1e-6 || w >= 1e-6 {
						anyMorph = true
						break
					}
				}
				if anyMorph {
					copy(pinst.morphedPos, prim.positions)
					copy(pinst.morphedNorm, prim.normals)
					for ti := 0; ti < limit; ti++ {
						w := inst.morphWeights[ti]
						if w > -1e-6 && w < 1e-6 {
							continue
						}
						tgt := &prim.targets[ti]
						if len(tgt.positions) == vcount {
							mp := pinst.morphedPos
							tp := tgt.positions
							for v := 0; v < vcount; v++ {
								mp[v][0] += tp[v][0] * w
								mp[v][1] += tp[v][1] * w
								mp[v][2] += tp[v][2] * w
							}
						}
						if len(tgt.normals) == vcount {
							mn := pinst.morphedNorm
							tn := tgt.normals
							for v := 0; v < vcount; v++ {
								mn[v][0] += tn[v][0] * w
								mn[v][1] += tn[v][1] * w
								mn[v][2] += tn[v][2] * w
							}
						}
					}
					srcPos = pinst.morphedPos
					srcNorm = pinst.morphedNorm
				}
			}

			// Step 2: Skinning or rigid transform into world space + AABB.
			dstPos := pinst.skinnedPos
			dstNorm := pinst.skinnedNorm
			bounds := EmptyAABB()
			mirrored := nodeMirrored

			if skin != nil && prim.hasSkinning && len(skin.jointMats) > 0 {
				jmats := skin.jointMats
				jnmats := skin.jointNormMats
				jcount := len(jmats)
				joints := prim.joints
				weights := prim.weights
				mirrored = mat3Determinant(jmats[0]) < 0
				for v := 0; v < vcount; v++ {
					px, py, pz := srcPos[v][0], srcPos[v][1], srcPos[v][2]
					nx, ny, nz := srcNorm[v][0], srcNorm[v][1], srcNorm[v][2]
					jv := joints[v]
					wv := weights[v]
					wsum := wv[0] + wv[1] + wv[2] + wv[3]

					var ox, oy, oz float32
					var onx, ony, onz float32
					if wsum > 1e-6 {
						invW := float32(1.0)
						if wsum < 0.9999 || wsum > 1.0001 {
							invW = 1.0 / wsum
						}
						for k := 0; k < 4; k++ {
							wk := wv[k] * invW
							if wk == 0 {
								continue
							}
							ji := int(jv[k])
							if ji >= jcount {
								ji = 0
							}
							jm := &jmats[ji]
							jn := &jnmats[ji]
							ox += (jm[0]*px + jm[4]*py + jm[8]*pz + jm[12]) * wk
							oy += (jm[1]*px + jm[5]*py + jm[9]*pz + jm[13]) * wk
							oz += (jm[2]*px + jm[6]*py + jm[10]*pz + jm[14]) * wk

							onx += (jn[0]*nx + jn[4]*ny + jn[8]*nz) * wk
							ony += (jn[1]*nx + jn[5]*ny + jn[9]*nz) * wk
							onz += (jn[2]*nx + jn[6]*ny + jn[10]*nz) * wk
						}
					} else {
						nm := getRigidNormMat()
						ox = nodeWorld[0]*px + nodeWorld[4]*py + nodeWorld[8]*pz + nodeWorld[12]
						oy = nodeWorld[1]*px + nodeWorld[5]*py + nodeWorld[9]*pz + nodeWorld[13]
						oz = nodeWorld[2]*px + nodeWorld[6]*py + nodeWorld[10]*pz + nodeWorld[14]
						onx = nm[0]*nx + nm[4]*ny + nm[8]*nz
						ony = nm[1]*nx + nm[5]*ny + nm[9]*nz
						onz = nm[2]*nx + nm[6]*ny + nm[10]*nz
					}

					dstPos[v] = [3]float32{ox, oy, oz}
					nlenSq := onx*onx + ony*ony + onz*onz
					if nlenSq > 1e-12 {
						invL := 1.0 / float32(math.Sqrt(float64(nlenSq)))
						dstNorm[v] = [3]float32{onx * invL, ony * invL, onz * invL}
					} else {
						dstNorm[v] = [3]float32{0, 1, 0}
					}

					if ox < bounds.Min.X {
						bounds.Min.X = ox
					}
					if oy < bounds.Min.Y {
						bounds.Min.Y = oy
					}
					if oz < bounds.Min.Z {
						bounds.Min.Z = oz
					}
					if ox > bounds.Max.X {
						bounds.Max.X = ox
					}
					if oy > bounds.Max.Y {
						bounds.Max.Y = oy
					}
					if oz > bounds.Max.Z {
						bounds.Max.Z = oz
					}
				}
			} else {
				normMat := getRigidNormMat()
				for v := 0; v < vcount; v++ {
					px, py, pz := srcPos[v][0], srcPos[v][1], srcPos[v][2]
					nx, ny, nz := srcNorm[v][0], srcNorm[v][1], srcNorm[v][2]

					ox := nodeWorld[0]*px + nodeWorld[4]*py + nodeWorld[8]*pz + nodeWorld[12]
					oy := nodeWorld[1]*px + nodeWorld[5]*py + nodeWorld[9]*pz + nodeWorld[13]
					oz := nodeWorld[2]*px + nodeWorld[6]*py + nodeWorld[10]*pz + nodeWorld[14]

					onx := normMat[0]*nx + normMat[4]*ny + normMat[8]*nz
					ony := normMat[1]*nx + normMat[5]*ny + normMat[9]*nz
					onz := normMat[2]*nx + normMat[6]*ny + normMat[10]*nz

					dstPos[v] = [3]float32{ox, oy, oz}
					nlenSq := onx*onx + ony*ony + onz*onz
					if nlenSq > 1e-12 {
						invL := 1.0 / float32(math.Sqrt(float64(nlenSq)))
						dstNorm[v] = [3]float32{onx * invL, ony * invL, onz * invL}
					} else {
						dstNorm[v] = [3]float32{0, 1, 0}
					}

					if ox < bounds.Min.X {
						bounds.Min.X = ox
					}
					if oy < bounds.Min.Y {
						bounds.Min.Y = oy
					}
					if oz < bounds.Min.Z {
						bounds.Min.Z = oz
					}
					if ox > bounds.Max.X {
						bounds.Max.X = ox
					}
					if oy > bounds.Max.Y {
						bounds.Max.Y = oy
					}
					if oz > bounds.Max.Z {
						bounds.Max.Z = oz
					}
				}
			}

			pinst.bounds = bounds
			modelBounds.ExpandAABB(bounds)

			mat := m.materialAt(prim.materialIndex)
			dc := DrawCall{
				MaterialIndex: prim.materialIndex,
				Material:      mat,
				Positions:     dstPos,
				Normals:       dstNorm,
				UVs:           prim.uvs,
				Colors:        prim.colors,
				Indices:       indices,
				IsOutline:     false,
				Mirrored:      mirrored,
				Bounds:        bounds,
				order:         order,
			}
			order++
			m.drawCalls = append(m.drawCalls, dc)

			if mat.OutlineWidthMode != OutlineNone && mat.OutlineWidthFactor > 0 {
				outlineDC := dc
				outlineDC.IsOutline = true
				outlineDC.order = order
				order++
				m.drawCalls = append(m.drawCalls, outlineDC)
			}
		}
	}

	m.bounds = modelBounds

	// Deterministic 4-bucket MToon sort:
	// 0: OPAQUE, 1: MASK, 2: BLEND+TransparentWithZWrite, 3: BLEND (no ZWrite).
	// Outlines stay in their material's own bucket, sorted by RenderQueueOffset then order.
	slices.SortFunc(m.drawCalls, compareDrawCalls)
}

func drawCallBucket(dc *DrawCall) int {
	if dc.Material == nil {
		return 0
	}
	switch dc.Material.AlphaMode {
	case AlphaOpaque:
		return 0
	case AlphaMask:
		return 1
	case AlphaBlend:
		if dc.Material.TransparentWithZWrite {
			return 2
		}
		return 3
	default:
		return 0
	}
}

func compareDrawCalls(a, b DrawCall) int {
	ba := drawCallBucket(&a)
	bb := drawCallBucket(&b)
	if ba != bb {
		if ba < bb {
			return -1
		}
		return 1
	}
	var ra, rb int
	if a.Material != nil {
		ra = a.Material.RenderQueueOffset
	}
	if b.Material != nil {
		rb = b.Material.RenderQueueOffset
	}
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	if a.order < b.order {
		return -1
	}
	if a.order > b.order {
		return 1
	}
	return 0
}

// SortTransparent sorts non-ZWrite AlphaBlend draw calls by RenderQueueOffset, then
// back-to-front by Euclidean distance from cameraPos to each draw call's AABB center.
func (m *Model) SortTransparent(cameraPos Vec3) {
	m.SortTransparentWithForward(cameraPos, Vec3{})
}

// SortTransparentWithForward sorts non-ZWrite AlphaBlend draw calls by RenderQueueOffset,
// then back-to-front by view-depth projection along cameraForward (or Euclidean distance
// from cameraPos if cameraForward is zero-length).
func (m *Model) SortTransparentWithForward(cameraPos, cameraForward Vec3) {
	// Find start of bucket 3 (AlphaBlend without TransparentWithZWrite; always at tail).
	start := len(m.drawCalls)
	for i := range m.drawCalls {
		if drawCallBucket(&m.drawCalls[i]) == 3 {
			start = i
			break
		}
	}
	if len(m.drawCalls)-start <= 1 {
		return
	}
	useForward := cameraForward.LenSq() > 1e-12
	var fwd Vec3
	if useForward {
		fwd = cameraForward.Normalize()
	}
	blend := m.drawCalls[start:]
	slices.SortFunc(blend, func(a, b DrawCall) int {
		var ra, rb int
		if a.Material != nil {
			ra = a.Material.RenderQueueOffset
		}
		if b.Material != nil {
			rb = b.Material.RenderQueueOffset
		}
		if ra != rb {
			if ra < rb {
				return -1
			}
			return 1
		}
		var da, db float32
		if useForward {
			da = a.Bounds.Center().Sub(cameraPos).Dot(fwd)
			db = b.Bounds.Center().Sub(cameraPos).Dot(fwd)
		} else {
			da = a.Bounds.Center().Sub(cameraPos).LenSq()
			db = b.Bounds.Center().Sub(cameraPos).LenSq()
		}
		// Back-to-front: farther objects first.
		if da > db {
			return -1
		}
		if da < db {
			return 1
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
}

func mat3Determinant(m Mat4) float32 {
	a00, a10, a20 := m[0], m[1], m[2]
	a01, a11, a21 := m[4], m[5], m[6]
	a02, a12, a22 := m[8], m[9], m[10]
	return a00*(a11*a22-a12*a21) - a01*(a10*a22-a12*a20) + a02*(a10*a21-a11*a20)
}

// normalMatrix3x3 computes the inverse-transpose of the upper-left 3x3 of m
// (stored in the upper-left 3x3 of the returned Mat4).
func normalMatrix3x3(m Mat4) Mat4 {
	return inverseTranspose3x3(m)
}
