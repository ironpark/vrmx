package vrmx

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
)

// InterpolationMode defines glTF animation keyframe interpolation.
type InterpolationMode int

const (
	InterpLinear InterpolationMode = iota
	InterpStep
	InterpCubicSpline
)

type quatTrack struct {
	bone               HumanoidBone
	times              []float32
	values             []Quat // for CUBICSPLINE: [in, val, out] per keyframe
	interp             InterpolationMode
	parentRestWorldRot Quat
	restWorldRotInv    Quat
}

type vec3Track struct {
	times              []float32
	values             []Vec3 // for CUBICSPLINE: [in, val, out] per keyframe
	interp             InterpolationMode
	restLocalPos       Vec3
	parentRestWorldRot Quat
	parentRestScale    Vec3
	parentRestWorldMat Mat4
}

type exprTrack struct {
	name   string
	times  []float32
	values []float32 // for CUBICSPLINE: [in, val, out] per keyframe
	interp InterpolationMode
}

type nodeTrack struct {
	nodeName    string
	hasPos      bool
	posTimes    []float32
	posValues   []Vec3
	posInterp   InterpolationMode
	hasRot      bool
	rotTimes    []float32
	rotValues   []Quat
	rotInterp   InterpolationMode
	hasScale    bool
	scaleTimes  []float32
	scaleValues []Vec3
	scaleInterp InterpolationMode
}

// AnimationClip stores a parsed VRMA (VRMC_vrm_animation) or glTF 2.0 animation clip.
type AnimationClip struct {
	Name           string
	Duration       float32
	IsVRMA         bool
	lookAtRotTrack *quatTrack
	lookAtTrack    *vec3Track
	hipsHeight     float32
	boneTracks     []quatTrack
	hipsTrack      *vec3Track
	exprTracks     []exprTrack
	nodeTracks     []nodeTrack
}

// LoadAnimationFile loads a VRMA (.vrma) or glTF/GLB animation clip from disk.
func LoadAnimationFile(path string) (*AnimationClip, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LoadAnimationBytes(data)
}

// LoadAnimation reads all bytes from r and loads a VRMA or glTF/GLB animation clip.
func LoadAnimation(r io.Reader) (*AnimationClip, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return LoadAnimationBytes(data)
}

type vrmaExtensionJSON struct {
	SpecVersion string `json:"specVersion"`
	Humanoid    *struct {
		HumanBones map[string]struct {
			Node int `json:"node"`
		} `json:"humanBones"`
	} `json:"humanoid"`
	Expressions *struct {
		Preset map[string]struct {
			Node int `json:"node"`
		} `json:"preset"`
		Custom map[string]struct {
			Node int `json:"node"`
		} `json:"custom"`
	} `json:"expressions"`
	LookAt *struct {
		Node *int `json:"node"`
	} `json:"lookAt"`
}

// LoadAnimationBytes parses a binary GLB/VRMA payload into an AnimationClip.
func LoadAnimationBytes(data []byte) (*AnimationClip, error) {
	doc, err := parseGLB(data)
	if err != nil {
		return nil, err
	}
	if len(doc.root.Animations) == 0 {
		return nil, fmt.Errorf("vrmx: GLB contains no animations")
	}

	// Build temporary node hierarchy to compute rest-pose world matrices for VRMA retargeting.
	tmpModel := &Model{
		rootMat:     Mat4Identity(),
		nodeNameMap: make(map[string]int, len(doc.root.Nodes)),
	}
	buildNodes(tmpModel, doc)
	tmpModel.updateWorldMatrices()
	for i := range tmpModel.nodes {
		tmpModel.nodes[i].restWorldMat = tmpModel.nodes[i].worldMat
	}

	anim := doc.root.Animations[0]
	clip := &AnimationClip{
		Name: anim.Name,
	}

	// Detect VRMC_vrm_animation extension.
	nodeToBone := make(map[int]HumanoidBone)
	nodeToExpr := make(map[int]string)
	lookAtNode := -1

	if raw, ok := doc.root.Extensions["VRMC_vrm_animation"]; ok && len(raw) > 0 {
		var ext vrmaExtensionJSON
		if err := json.Unmarshal(raw, &ext); err != nil {
			return nil, fmt.Errorf("vrmx: invalid VRMC_vrm_animation extension: %w", err)
		}
		clip.IsVRMA = true
		if ext.Humanoid != nil {
			for name, hb := range ext.Humanoid.HumanBones {
				b := HumanoidBone(name)
				if _, valid := validHumanoidBoneSet[b]; valid && hb.Node >= 0 && hb.Node < len(tmpModel.nodes) {
					nodeToBone[hb.Node] = b
					if b == BoneHips {
						clip.hipsHeight = Mat4Translation(tmpModel.nodes[hb.Node].restWorldMat).Y
					}
				}
			}
		}
		if ext.Expressions != nil {
			for name, ed := range ext.Expressions.Preset {
				if ed.Node >= 0 && ed.Node < len(tmpModel.nodes) {
					nodeToExpr[ed.Node] = name
				}
			}
			for name, ed := range ext.Expressions.Custom {
				if ed.Node >= 0 && ed.Node < len(tmpModel.nodes) {
					nodeToExpr[ed.Node] = name
				}
			}
		}
		if ext.LookAt != nil && ext.LookAt.Node != nil {
			if n := *ext.LookAt.Node; n >= 0 && n < len(tmpModel.nodes) {
				lookAtNode = n
			}
		}
	}

	nodeTrackMap := make(map[int]*nodeTrack)

	for _, ch := range anim.Channels {
		if ch.Target.Node == nil {
			continue
		}
		nodeIdx := *ch.Target.Node
		if nodeIdx < 0 || nodeIdx >= len(tmpModel.nodes) {
			continue
		}
		if ch.Sampler < 0 || ch.Sampler >= len(anim.Samplers) {
			continue
		}
		samp := anim.Samplers[ch.Sampler]
		times, tComp, err := doc.readAccessorFloats(samp.Input)
		if err != nil {
			return nil, fmt.Errorf("vrmx: animation input accessor: %w", err)
		}
		if tComp != 1 || len(times) == 0 {
			continue
		}
		if err := validateKeyframeTimes(times); err != nil {
			return nil, err
		}
		outFloats, outComp, err := doc.readAccessorFloats(samp.Output)
		if err != nil {
			return nil, fmt.Errorf("vrmx: animation output accessor: %w", err)
		}

		interp := parseInterpolation(samp.Interpolation)
		expectedPerKey := 1
		if interp == InterpCubicSpline {
			expectedPerKey = 3
		}
		if len(outFloats) < len(times)*expectedPerKey*outComp {
			continue
		}

		if last := times[len(times)-1]; last > clip.Duration {
			clip.Duration = last
		}

		if clip.IsVRMA {
			// Check lookAt track: VRMC_vrm_animation-1.0 specifies a quaternion rotation track
			// on lookAt.node; translation is also supported as a fallback.
			if lookAtNode >= 0 && nodeIdx == lookAtNode {
				node := &tmpModel.nodes[nodeIdx]
				switch ch.Target.Path {
				case "rotation":
					if outComp != 4 {
						continue
					}
					_, restWorldRot, _ := Mat4Decompose(node.restWorldMat)
					parentRestRot := QuatIdentity()
					if node.parent >= 0 {
						_, parentRestRot, _ = Mat4Decompose(tmpModel.nodes[node.parent].restWorldMat)
					}
					nVals := len(times) * expectedPerKey
					quats := make([]Quat, nVals)
					for i := 0; i < nVals; i++ {
						quats[i] = Quat{outFloats[i*4], outFloats[i*4+1], outFloats[i*4+2], outFloats[i*4+3]}
						if interp != InterpCubicSpline {
							quats[i] = quats[i].Normalize()
						}
					}
					clip.lookAtRotTrack = &quatTrack{
						times:              times,
						values:             quats,
						interp:             interp,
						parentRestWorldRot: parentRestRot,
						restWorldRotInv:    restWorldRot.Inverse(),
					}
					continue
				case "translation":
					if outComp != 3 {
						continue
					}
					parentRestWorldMat := Mat4Identity()
					if node.parent >= 0 {
						parentRestWorldMat = tmpModel.nodes[node.parent].restWorldMat
					}
					nVals := len(times) * expectedPerKey
					vecs := make([]Vec3, nVals)
					for i := 0; i < nVals; i++ {
						vecs[i] = Vec3{outFloats[i*3], outFloats[i*3+1], outFloats[i*3+2]}
					}
					clip.lookAtTrack = &vec3Track{
						times:              times,
						values:             vecs,
						interp:             interp,
						restLocalPos:       node.restPos,
						parentRestWorldMat: parentRestWorldMat,
					}
					continue
				}
			}

			// Check expression track (X component of translation)
			if exprName, isExpr := nodeToExpr[nodeIdx]; isExpr && ch.Target.Path == "translation" && outComp == 3 {
				nVals := len(times) * expectedPerKey
				vals := make([]float32, nVals)
				for i := 0; i < nVals; i++ {
					vals[i] = outFloats[i*3] // X component
				}
				clip.exprTracks = append(clip.exprTracks, exprTrack{
					name:   exprName,
					times:  times,
					values: vals,
					interp: interp,
				})
				continue
			}

			// Check humanoid bone track
			if bone, isBone := nodeToBone[nodeIdx]; isBone {
				node := &tmpModel.nodes[nodeIdx]
				_, restWorldRot, _ := Mat4Decompose(node.restWorldMat)
				parentRestRot := QuatIdentity()
				parentRestScale := Vec3{1, 1, 1}
				if node.parent >= 0 {
					_, parentRestRot, parentRestScale = Mat4Decompose(tmpModel.nodes[node.parent].restWorldMat)
				}

				switch ch.Target.Path {
				case "rotation":
					if outComp != 4 {
						continue
					}
					nVals := len(times) * expectedPerKey
					quats := make([]Quat, nVals)
					for i := 0; i < nVals; i++ {
						quats[i] = Quat{outFloats[i*4], outFloats[i*4+1], outFloats[i*4+2], outFloats[i*4+3]}
						if interp != InterpCubicSpline {
							quats[i] = quats[i].Normalize()
						}
					}
					clip.boneTracks = append(clip.boneTracks, quatTrack{
						bone:               bone,
						times:              times,
						values:             quats,
						interp:             interp,
						parentRestWorldRot: parentRestRot,
						restWorldRotInv:    restWorldRot.Inverse(),
					})
				case "translation":
					if bone == BoneHips && outComp == 3 {
						nVals := len(times) * expectedPerKey
						vecs := make([]Vec3, nVals)
						for i := 0; i < nVals; i++ {
							vecs[i] = Vec3{outFloats[i*3], outFloats[i*3+1], outFloats[i*3+2]}
						}
						clip.hipsTrack = &vec3Track{
							times:              times,
							values:             vecs,
							interp:             interp,
							restLocalPos:       node.restPos,
							parentRestWorldRot: parentRestRot,
							parentRestScale:    parentRestScale,
						}
					}
				}
				continue
			}
		} else {
			// Plain glTF node animation
			name := tmpModel.nodes[nodeIdx].name
			if name == "" {
				continue
			}
			nt, ok := nodeTrackMap[nodeIdx]
			if !ok {
				nt = &nodeTrack{nodeName: name}
				nodeTrackMap[nodeIdx] = nt
			}
			nVals := len(times) * expectedPerKey
			switch ch.Target.Path {
			case "translation":
				if outComp == 3 {
					vecs := make([]Vec3, nVals)
					for i := 0; i < nVals; i++ {
						vecs[i] = Vec3{outFloats[i*3], outFloats[i*3+1], outFloats[i*3+2]}
					}
					nt.hasPos = true
					nt.posTimes = times
					nt.posValues = vecs
					nt.posInterp = interp
				}
			case "rotation":
				if outComp == 4 {
					quats := make([]Quat, nVals)
					for i := 0; i < nVals; i++ {
						quats[i] = Quat{outFloats[i*4], outFloats[i*4+1], outFloats[i*4+2], outFloats[i*4+3]}
						if interp != InterpCubicSpline {
							quats[i] = quats[i].Normalize()
						}
					}
					nt.hasRot = true
					nt.rotTimes = times
					nt.rotValues = quats
					nt.rotInterp = interp
				}
			case "scale":
				if outComp == 3 {
					vecs := make([]Vec3, nVals)
					for i := 0; i < nVals; i++ {
						vecs[i] = Vec3{outFloats[i*3], outFloats[i*3+1], outFloats[i*3+2]}
					}
					nt.hasScale = true
					nt.scaleTimes = times
					nt.scaleValues = vecs
					nt.scaleInterp = interp
				}
			}
		}
	}

	if len(nodeTrackMap) > 0 {
		keys := make([]int, 0, len(nodeTrackMap))
		for k := range nodeTrackMap {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		clip.nodeTracks = make([]nodeTrack, 0, len(keys))
		for _, k := range keys {
			clip.nodeTracks = append(clip.nodeTracks, *nodeTrackMap[k])
		}
	}

	return clip, nil
}

func validateKeyframeTimes(times []float32) error {
	for i, t := range times {
		tf := float64(t)
		if math.IsNaN(tf) || math.IsInf(tf, 0) || t < 0 {
			return fmt.Errorf("vrmx: invalid animation keyframe time %v at index %d", t, i)
		}
		if i > 0 && t < times[i-1] {
			return fmt.Errorf("vrmx: non-monotonic animation keyframe time at index %d (%v < %v)", i, t, times[i-1])
		}
	}
	return nil
}

func parseInterpolation(s string) InterpolationMode {
	switch s {
	case "STEP":
		return InterpStep
	case "CUBICSPLINE":
		return InterpCubicSpline
	default:
		return InterpLinear
	}
}

// AnimationPlayer plays VRMA and glTF AnimationClips on a Model with optional crossfading.
type AnimationPlayer struct {
	clip    *AnimationClip
	time    float32
	loop    bool
	speed   float32
	playing bool

	prevClip     *AnimationClip
	prevTime     float32
	fadeDuration float32
	fadeElapsed  float32
	lastModel    *Model

	// Scratch maps/slices reused across frames during crossfading to avoid allocations.
	blendBones map[HumanoidBone]Quat
	blendExprs map[string]float32
}

// NewAnimationPlayer creates a new AnimationPlayer with looping enabled and speed 1.0.
func NewAnimationPlayer() *AnimationPlayer {
	return &AnimationPlayer{
		loop:       true,
		speed:      1.0,
		blendBones: make(map[HumanoidBone]Quat, 64),
		blendExprs: make(map[string]float32, 32),
	}
}

func clearModelAnimState(model *Model) {
	if model == nil {
		return
	}
	model.Humanoid.clearAnimPose()
	model.Expressions.clearAnimValues()
	model.LookAt.ClearAnimOverride()
	model.clearNodeAnimOverrides()
}

// Play starts playing clip from t=0 immediately (cancelling any active crossfade and
// clearing previous animation overrides on the last updated model).
func (p *AnimationPlayer) Play(clip *AnimationClip) {
	if p == nil {
		return
	}
	if p.lastModel != nil {
		clearModelAnimState(p.lastModel)
	}
	p.clip = clip
	p.time = 0
	p.playing = clip != nil
	p.prevClip = nil
	p.fadeDuration = 0
	p.fadeElapsed = 0
}

// CrossFade smoothly blends from the current clip to clip over duration seconds.
func (p *AnimationPlayer) CrossFade(clip *AnimationClip, duration float32) {
	if p == nil {
		return
	}
	if clip == nil {
		p.Stop()
		return
	}
	if p.clip == nil || duration <= 0 || math.IsNaN(float64(duration)) || math.IsInf(float64(duration), 0) {
		p.Play(clip)
		return
	}
	p.prevClip = p.clip
	p.prevTime = p.time
	p.clip = clip
	p.time = 0
	p.playing = true
	p.fadeDuration = duration
	p.fadeElapsed = 0
}

// Stop stops playback and clears animation overrides on the last updated model.
func (p *AnimationPlayer) Stop() {
	if p == nil {
		return
	}
	if p.lastModel != nil {
		clearModelAnimState(p.lastModel)
		p.lastModel = nil
	}
	p.playing = false
	p.prevClip = nil
	p.fadeDuration = 0
	p.fadeElapsed = 0
}

// SetLoop enables or disables looping.
func (p *AnimationPlayer) SetLoop(loop bool) {
	if p != nil {
		p.loop = loop
	}
}

// SetSpeed sets the playback speed multiplier (default 1.0).
func (p *AnimationPlayer) SetSpeed(speed float32) {
	if p != nil {
		p.speed = speed
	}
}

// SetTime seeks to time t in seconds.
func (p *AnimationPlayer) SetTime(t float32) {
	if p == nil {
		return
	}
	p.time = wrapOrClampTime(t, p.clip, p.loop)
}

// Time returns the current playback timestamp in seconds.
func (p *AnimationPlayer) Time() float32 {
	if p == nil {
		return 0
	}
	return p.time
}

// Clip returns the active AnimationClip.
func (p *AnimationPlayer) Clip() *AnimationClip {
	if p == nil {
		return nil
	}
	return p.clip
}

// IsPlaying reports whether the player is currently advancing playback.
func (p *AnimationPlayer) IsPlaying() bool {
	return p != nil && p.playing && p.clip != nil
}

// Update advances playback by dt seconds and applies the animation pose to model.
func (p *AnimationPlayer) Update(model *Model, dt float32) {
	if p == nil || model == nil || p.clip == nil || !p.playing {
		return
	}
	if math.IsNaN(float64(dt)) || math.IsInf(float64(dt), 0) {
		return
	}
	p.lastModel = model

	speed := p.speed
	if math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		speed = 1.0
	}
	step := dt * speed
	nextTime := p.time + step

	reachedEnd := false
	if !p.loop {
		if p.clip.Duration < 1e-6 {
			nextTime = 0
			if dt > 0 {
				reachedEnd = true
			}
		} else if speed >= 0 && nextTime >= p.clip.Duration {
			nextTime = p.clip.Duration
			reachedEnd = true
		} else if speed < 0 && nextTime <= 0 {
			nextTime = 0
			reachedEnd = true
		}
	}
	p.time = wrapOrClampTime(nextTime, p.clip, p.loop)

	if p.prevClip != nil && p.fadeDuration > 0 {
		if dt > 0 {
			p.fadeElapsed += dt
		}
		p.prevTime = wrapOrClampTime(p.prevTime+step, p.prevClip, p.loop)
		if p.fadeElapsed >= p.fadeDuration {
			p.prevClip = nil
			p.fadeDuration = 0
			p.fadeElapsed = 0
		}
	}

	// Clear animation-layer channels before writing this frame's pose so switching clips
	// or finishing a crossfade never leaves outgoing-only channels stuck.
	clearModelAnimState(model)

	if p.prevClip != nil && p.fadeDuration > 0 {
		alpha := clamp32(p.fadeElapsed/p.fadeDuration, 0, 1)
		p.applyCrossFade(model, alpha)
	} else {
		applyClipToModel(model, p.clip, p.time)
	}

	if reachedEnd && p.prevClip == nil {
		p.playing = false
	}
}

func wrapOrClampTime(t float32, clip *AnimationClip, loop bool) float32 {
	if clip == nil {
		return 0
	}
	dur := float64(clip.Duration)
	if math.IsNaN(dur) || math.IsInf(dur, 0) || dur < 1e-6 {
		return 0
	}
	tf := float64(t)
	if math.IsNaN(tf) || math.IsInf(tf, 0) {
		return 0
	}
	if loop {
		rem := math.Mod(tf, dur)
		if rem < 0 {
			rem += dur
		}
		if rem >= dur {
			rem = 0
		}
		return float32(rem)
	}
	if tf <= 0 {
		return 0
	}
	if tf >= dur {
		return float32(dur)
	}
	return float32(tf)
}

func applyClipToModel(model *Model, clip *AnimationClip, t float32) {
	if clip.IsVRMA {
		if model.Humanoid != nil {
			for i := range clip.boneTracks {
				tr := &clip.boneTracks[i]
				rawRot := sampleQuatTrack(tr.times, tr.values, tr.interp, t)
				normRot := tr.parentRestWorldRot.Mul(rawRot).Mul(tr.restWorldRotInv).Normalize()
				model.Humanoid.setAnimRotation(tr.bone, normRot)
			}
			if clip.hipsTrack != nil {
				delta := sampleHipsDelta(clip, model, t)
				model.Humanoid.setAnimHipsTranslation(delta)
			}
		}
		if model.Expressions != nil {
			for i := range clip.exprTracks {
				tr := &clip.exprTracks[i]
				val := sampleScalarTrack(tr.times, tr.values, tr.interp, t)
				model.Expressions.setAnimValue(tr.name, val)
			}
		}
		if model.LookAt != nil {
			if clip.lookAtRotTrack != nil {
				yaw, pitch := quatToLookAtYawPitch(sampleLookAtRot(clip, t))
				model.LookAt.SetAnimYawPitch(yaw, pitch)
			} else if clip.lookAtTrack != nil {
				model.LookAt.setAnimTarget(sampleLookAtTarget(clip, t))
			}
		}
		return
	}

	// Plain glTF node animation
	for i := range clip.nodeTracks {
		nt := &clip.nodeTracks[i]
		idx, ok := model.nodeNameMap[nt.nodeName]
		if !ok || idx < 0 || idx >= len(model.nodes) {
			continue
		}
		if nt.hasPos {
			model.nodeAnimPos[idx] = sampleVec3Track(nt.posTimes, nt.posValues, nt.posInterp, t)
			model.nodeAnimMask[idx] |= animMaskPos
		}
		if nt.hasRot {
			model.nodeAnimRot[idx] = sampleQuatTrack(nt.rotTimes, nt.rotValues, nt.rotInterp, t)
			model.nodeAnimMask[idx] |= animMaskRot
		}
		if nt.hasScale {
			model.nodeAnimScale[idx] = sampleVec3Track(nt.scaleTimes, nt.scaleValues, nt.scaleInterp, t)
			model.nodeAnimMask[idx] |= animMaskScale
		}
	}
}

func (p *AnimationPlayer) applyCrossFade(model *Model, alpha float32) {
	if p.clip.IsVRMA && p.prevClip.IsVRMA {
		clear(p.blendBones)
		clear(p.blendExprs)

		// Sample previous clip
		for i := range p.prevClip.boneTracks {
			tr := &p.prevClip.boneTracks[i]
			rawRot := sampleQuatTrack(tr.times, tr.values, tr.interp, p.prevTime)
			p.blendBones[tr.bone] = tr.parentRestWorldRot.Mul(rawRot).Mul(tr.restWorldRotInv).Normalize()
		}
		for i := range p.prevClip.exprTracks {
			tr := &p.prevClip.exprTracks[i]
			p.blendExprs[tr.name] = sampleScalarTrack(tr.times, tr.values, tr.interp, p.prevTime)
		}

		// Blend with current clip
		if model.Humanoid != nil {
			for i := range p.clip.boneTracks {
				tr := &p.clip.boneTracks[i]
				rawRot := sampleQuatTrack(tr.times, tr.values, tr.interp, p.time)
				currNorm := tr.parentRestWorldRot.Mul(rawRot).Mul(tr.restWorldRotInv).Normalize()
				prevNorm, existed := p.blendBones[tr.bone]
				if !existed {
					prevNorm = QuatIdentity()
				}
				model.Humanoid.setAnimRotation(tr.bone, prevNorm.Slerp(currNorm, alpha))
				delete(p.blendBones, tr.bone)
			}
			// Fade out bones only present in previous clip back toward identity
			for bone, prevNorm := range p.blendBones {
				model.Humanoid.setAnimRotation(bone, prevNorm.Slerp(QuatIdentity(), alpha))
			}

			var prevHips, currHips Vec3
			if p.prevClip.hipsTrack != nil {
				prevHips = sampleHipsDelta(p.prevClip, model, p.prevTime)
			}
			if p.clip.hipsTrack != nil {
				currHips = sampleHipsDelta(p.clip, model, p.time)
			}
			if p.prevClip.hipsTrack != nil || p.clip.hipsTrack != nil {
				model.Humanoid.setAnimHipsTranslation(prevHips.Lerp(currHips, alpha))
			}
		}

		if model.Expressions != nil {
			for i := range p.clip.exprTracks {
				tr := &p.clip.exprTracks[i]
				currVal := sampleScalarTrack(tr.times, tr.values, tr.interp, p.time)
				prevVal := p.blendExprs[tr.name]
				model.Expressions.setAnimValue(tr.name, lerp32(prevVal, currVal, alpha))
				delete(p.blendExprs, tr.name)
			}
			for name, prevVal := range p.blendExprs {
				model.Expressions.setAnimValue(name, lerp32(prevVal, 0, alpha))
			}
		}

		if model.LookAt != nil {
			hasPrevRot := p.prevClip.lookAtRotTrack != nil
			hasCurrRot := p.clip.lookAtRotTrack != nil
			if hasPrevRot || hasCurrRot {
				prevRot := QuatIdentity()
				if hasPrevRot {
					prevRot = sampleLookAtRot(p.prevClip, p.prevTime)
				}
				currRot := QuatIdentity()
				if hasCurrRot {
					currRot = sampleLookAtRot(p.clip, p.time)
				}
				yaw, pitch := quatToLookAtYawPitch(prevRot.Slerp(currRot, alpha))
				model.LookAt.SetAnimYawPitch(yaw, pitch)
			} else {
				hasPrev := p.prevClip.lookAtTrack != nil
				hasCurr := p.clip.lookAtTrack != nil
				switch {
				case hasPrev && hasCurr:
					prevTarget := sampleLookAtTarget(p.prevClip, p.prevTime)
					currTarget := sampleLookAtTarget(p.clip, p.time)
					model.LookAt.setAnimTarget(prevTarget.Lerp(currTarget, alpha))
				case hasCurr:
					currTarget := sampleLookAtTarget(p.clip, p.time)
					if neutral, ok := lookAtNeutralTarget(model, currTarget); ok {
						model.LookAt.setAnimTarget(neutral.Lerp(currTarget, alpha))
					} else {
						model.LookAt.setAnimTarget(currTarget)
					}
				case hasPrev:
					prevTarget := sampleLookAtTarget(p.prevClip, p.prevTime)
					if neutral, ok := lookAtNeutralTarget(model, prevTarget); ok {
						model.LookAt.setAnimTarget(prevTarget.Lerp(neutral, alpha))
					} else {
						model.LookAt.setAnimTarget(prevTarget)
					}
				}
			}
		}
		return
	}

	// Fallback for plain glTF or mixed clips: apply prev then blend current onto node overrides
	applyClipToModel(model, p.prevClip, p.prevTime)
	if !p.clip.IsVRMA {
		for i := range p.clip.nodeTracks {
			nt := &p.clip.nodeTracks[i]
			idx, ok := model.nodeNameMap[nt.nodeName]
			if !ok || idx < 0 || idx >= len(model.nodes) {
				continue
			}
			if nt.hasPos {
				curr := sampleVec3Track(nt.posTimes, nt.posValues, nt.posInterp, p.time)
				prev := model.nodes[idx].restPos
				if model.nodeAnimMask[idx]&animMaskPos != 0 {
					prev = model.nodeAnimPos[idx]
				}
				model.nodeAnimPos[idx] = prev.Lerp(curr, alpha)
				model.nodeAnimMask[idx] |= animMaskPos
			}
			if nt.hasRot {
				curr := sampleQuatTrack(nt.rotTimes, nt.rotValues, nt.rotInterp, p.time)
				prev := model.nodes[idx].restRot
				if model.nodeAnimMask[idx]&animMaskRot != 0 {
					prev = model.nodeAnimRot[idx]
				}
				model.nodeAnimRot[idx] = prev.Slerp(curr, alpha)
				model.nodeAnimMask[idx] |= animMaskRot
			}
			if nt.hasScale {
				curr := sampleVec3Track(nt.scaleTimes, nt.scaleValues, nt.scaleInterp, p.time)
				prev := model.nodes[idx].restScale
				if model.nodeAnimMask[idx]&animMaskScale != 0 {
					prev = model.nodeAnimScale[idx]
				}
				model.nodeAnimScale[idx] = prev.Lerp(curr, alpha)
				model.nodeAnimMask[idx] |= animMaskScale
			}
		}
	} else {
		applyClipToModel(model, p.clip, p.time)
	}
}

func sampleLookAtRot(clip *AnimationClip, t float32) Quat {
	tr := clip.lookAtRotTrack
	rawRot := sampleQuatTrack(tr.times, tr.values, tr.interp, t)
	return tr.parentRestWorldRot.Mul(rawRot).Mul(tr.restWorldRotInv).Normalize()
}

// quatToLookAtYawPitch extracts VRMA LookAt (yawDeg, pitchDeg) from a normalized quaternion
// using extrinsic ZXY (= intrinsic YXZ: Q = Qy(yaw) * Qx(-pitch) * Qz(roll)) per VRMC_vrm_animation-1.0.
// Positive yaw looks left (+X); positive pitch looks up (+Y).
func quatToLookAtYawPitch(q Quat) (yawDeg, pitchDeg float32) {
	fwd := q.Normalize().RotateVec3(Vec3{0, 0, 1})
	const radToDeg = 180.0 / math.Pi
	yawDeg = float32(math.Atan2(float64(fwd.X), float64(fwd.Z)) * radToDeg)
	horiz := math.Hypot(float64(fwd.X), float64(fwd.Z))
	pitchDeg = float32(math.Atan2(float64(fwd.Y), horiz) * radToDeg)
	return yawDeg, pitchDeg
}

func sampleLookAtTarget(clip *AnimationClip, t float32) Vec3 {
	tr := clip.lookAtTrack
	rawPos := sampleVec3Track(tr.times, tr.values, tr.interp, t)
	return Mat4TransformPoint(tr.parentRestWorldMat, rawPos)
}

func lookAtNeutralTarget(model *Model, refTarget Vec3) (Vec3, bool) {
	if model == nil || model.Humanoid == nil {
		return Vec3{}, false
	}
	headIdx := model.Humanoid.BoneNode(BoneHead)
	if headIdx < 0 || headIdx >= len(model.nodes) {
		return Vec3{}, false
	}
	_, headNormRot, ok := model.headWorldPose()
	if !ok {
		return Vec3{}, false
	}
	origin := Mat4TransformPoint(model.nodes[headIdx].worldMat, model.LookAt.OffsetFromHeadBone)
	dist := refTarget.Dist(origin)
	if dist < 1e-3 {
		dist = 1.0
	}
	fwd := headNormRot.RotateVec3(Vec3{0, 0, 1})
	return origin.Add(fwd.Scale(dist)), true
}

func sampleHipsDelta(clip *AnimationClip, model *Model, t float32) Vec3 {
	tr := clip.hipsTrack
	rawPos := sampleVec3Track(tr.times, tr.values, tr.interp, t)
	localDelta := rawPos.Sub(tr.restLocalPos)
	scaledLocal := Vec3{
		localDelta.X * tr.parentRestScale.X,
		localDelta.Y * tr.parentRestScale.Y,
		localDelta.Z * tr.parentRestScale.Z,
	}
	worldDelta := tr.parentRestWorldRot.RotateVec3(scaledLocal)
	if clip.hipsHeight > 1e-4 && model.Humanoid != nil {
		if targetH := model.Humanoid.RestHipsHeight(); targetH > 1e-4 {
			worldDelta = worldDelta.Scale(targetH / clip.hipsHeight)
		}
	}
	return worldDelta
}

func findKeyframeBracket(times []float32, t float32) (i0, i1 int, frac, dt float32) {
	n := len(times)
	if n <= 1 || t <= times[0] {
		return 0, 0, 0, 0
	}
	if t >= times[n-1] {
		return n - 1, n - 1, 0, 0
	}
	// Binary search for largest index i0 with times[i0] <= t.
	lo, hi := 0, n-1
	for lo+1 < hi {
		mid := (lo + hi) >> 1
		if times[mid] <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	dt = times[hi] - times[lo]
	if dt <= 1e-8 {
		return lo, hi, 0, 0
	}
	return lo, hi, (t - times[lo]) / dt, dt
}

func sampleScalarTrack(times, values []float32, interp InterpolationMode, t float32) float32 {
	if len(times) == 0 || len(values) == 0 {
		return 0
	}
	i0, i1, s, dt := findKeyframeBracket(times, t)
	if interp == InterpCubicSpline {
		v0 := values[i0*3+1]
		if i0 == i1 {
			return v0
		}
		out0 := values[i0*3+2]
		in1 := values[i1*3+0]
		v1 := values[i1*3+1]
		s2 := s * s
		s3 := s2 * s
		return (2*s3-3*s2+1)*v0 + (s3-2*s2+s)*dt*out0 + (-2*s3+3*s2)*v1 + (s3-s2)*dt*in1
	}
	if interp == InterpStep || i0 == i1 {
		return values[i0]
	}
	return lerp32(values[i0], values[i1], s)
}

func sampleVec3Track(times []float32, values []Vec3, interp InterpolationMode, t float32) Vec3 {
	if len(times) == 0 || len(values) == 0 {
		return Vec3{}
	}
	i0, i1, s, dt := findKeyframeBracket(times, t)
	if interp == InterpCubicSpline {
		v0 := values[i0*3+1]
		if i0 == i1 {
			return v0
		}
		out0 := values[i0*3+2]
		in1 := values[i1*3+0]
		v1 := values[i1*3+1]
		s2 := s * s
		s3 := s2 * s
		h00 := 2*s3 - 3*s2 + 1
		h10 := (s3 - 2*s2 + s) * dt
		h01 := -2*s3 + 3*s2
		h11 := (s3 - s2) * dt
		return Vec3{
			X: h00*v0.X + h10*out0.X + h01*v1.X + h11*in1.X,
			Y: h00*v0.Y + h10*out0.Y + h01*v1.Y + h11*in1.Y,
			Z: h00*v0.Z + h10*out0.Z + h01*v1.Z + h11*in1.Z,
		}
	}
	if interp == InterpStep || i0 == i1 {
		return values[i0]
	}
	return values[i0].Lerp(values[i1], s)
}

func sampleQuatTrack(times []float32, values []Quat, interp InterpolationMode, t float32) Quat {
	if len(times) == 0 || len(values) == 0 {
		return QuatIdentity()
	}
	i0, i1, s, dt := findKeyframeBracket(times, t)
	if interp == InterpCubicSpline {
		v0 := values[i0*3+1]
		if i0 == i1 {
			return v0.Normalize()
		}
		out0 := values[i0*3+2]
		in1 := values[i1*3+0]
		v1 := values[i1*3+1]
		s2 := s * s
		s3 := s2 * s
		h00 := 2*s3 - 3*s2 + 1
		h10 := (s3 - 2*s2 + s) * dt
		h01 := -2*s3 + 3*s2
		h11 := (s3 - s2) * dt
		return Quat{
			X: h00*v0.X + h10*out0.X + h01*v1.X + h11*in1.X,
			Y: h00*v0.Y + h10*out0.Y + h01*v1.Y + h11*in1.Y,
			Z: h00*v0.Z + h10*out0.Z + h01*v1.Z + h11*in1.Z,
			W: h00*v0.W + h10*out0.W + h01*v1.W + h11*in1.W,
		}.Normalize()
	}
	if interp == InterpStep || i0 == i1 {
		return values[i0].Normalize()
	}
	return values[i0].Slerp(values[i1], s)
}
