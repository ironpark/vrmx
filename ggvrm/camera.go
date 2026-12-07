// Package ggvrm provides a GPU-accelerated MToon 3D renderer and interactive
// ggui.Widget for displaying VRM 0.x, VRM 1.0, and glTF 2.0 avatars loaded
// with github.com/ironpark/vrmx.
package ggvrm

import (
	"math"

	"github.com/ironpark/vrmx"
)

const (
	defaultFOVDeg      = 35.0
	defaultFOVRad      = defaultFOVDeg * math.Pi / 180.0
	defaultNear        = float32(0.05)
	defaultFar         = float32(100.0)
	defaultMinDistance = float32(0.25)
	defaultMaxDistance = float32(25.0)
	defaultMinPitch    = float32(-1.4)
	defaultMaxPitch    = float32(1.4)
)

// Camera describes an orbital perspective camera targeting a 3D point in
// right-handed VRM world space (+X left, +Y up, +Z avatar forward).
type Camera struct {
	Yaw         float32   // horizontal orbit angle around Target (radians, 0 faces +Z)
	Pitch       float32   // vertical elevation angle (radians)
	Distance    float32   // distance from Target to eye
	Target      vrmx.Vec3 // look-at pivot point
	FOV         float32   // vertical field of view (radians)
	Near        float32   // near clip plane
	Far         float32   // far clip plane
	MinDistance float32   // minimum zoom distance
	MaxDistance float32   // maximum zoom distance
	MinPitch    float32   // minimum elevation angle (radians)
	MaxPitch    float32   // maximum elevation angle (radians)
}

// DefaultCamera returns a camera positioned in front of a standing humanoid avatar.
func DefaultCamera() Camera {
	return Camera{
		Yaw:         0,
		Pitch:       0.05,
		Distance:    2.2,
		Target:      vrmx.Vec3{X: 0, Y: 1.0, Z: 0},
		FOV:         float32(defaultFOVRad),
		Near:        defaultNear,
		Far:         defaultFar,
		MinDistance: defaultMinDistance,
		MaxDistance: defaultMaxDistance,
		MinPitch:    defaultMinPitch,
		MaxPitch:    defaultMaxPitch,
	}
}

// FrameModel returns a Camera framing the full world-space bounding box of m
// for a square (1:1) viewport. For non-square viewports, use FrameModelAspect.
func FrameModel(m *vrmx.Model) Camera {
	return FrameModelAspect(m, 1.0)
}

// FrameModelAspect returns a Camera framing the full world-space bounding box of m
// so the model fits within both vertical and horizontal fields of view for a
// viewport with the given width/height aspect ratio.
func FrameModelAspect(m *vrmx.Model, aspect float32) Camera {
	cam := DefaultCamera()
	if m == nil {
		return cam
	}
	b := m.Bounds()
	if !b.Valid() {
		return cam
	}
	if aspect <= 0 || isNaNOrInf32(aspect) {
		aspect = 1.0
	}
	center := b.Center()
	size := b.Size()
	halfX := size.X * 0.5
	halfY := size.Y * 0.5
	halfZ := size.Z * 0.5
	halfHoriz := max32(halfX, halfZ)
	maxHalf := max32(halfY, halfHoriz)
	if maxHalf < 0.05 {
		halfY = 0.5
		halfHoriz = 0.5
		maxHalf = 0.5
	}

	fov := cam.effectiveFOV()
	tanHalfV := max32(float32(math.Tan(float64(fov)*0.5)), 1e-4)
	tanHalfH := max32(tanHalfV*aspect, 1e-4)

	distV := halfY / tanHalfV
	distH := halfHoriz / tanHalfH
	baseDist := max32(distV, distH)
	dist := max32(baseDist*1.35, baseDist*1.15+halfZ)

	cam.Target = center
	cam.Pitch = 0.05
	cam.Yaw = 0
	cam.MinDistance = min32(cam.MinDistance, max32(maxHalf*0.25, 0.05))
	cam.MaxDistance = max32(cam.MaxDistance, dist*6)
	cam.Distance = clamp32(dist, cam.MinDistance, cam.MaxDistance)
	cam.Near = max32(0.01, min32(defaultNear, dist*0.02))
	cam.Far = max32(defaultFar, dist*20)
	return cam
}

// FaceShot returns a Camera framing tightly around the avatar's head and face.
// When a humanoid head bone is present, it targets head + (0, 0.04, 0) scaled
// to avatar height at a close distance (~0.55m for a 1.6m avatar); otherwise it
// falls back to the upper 15% of the model AABB.
func FaceShot(m *vrmx.Model) Camera {
	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{X: 0, Y: 1.54, Z: 0}
	cam.Distance = 0.55
	cam.Pitch = 0.02
	cam.MinDistance = 0.12
	if m == nil {
		return cam
	}

	b := m.Bounds()
	fov := cam.effectiveFOV()
	halfTan := float32(math.Tan(float64(fov) * 0.5))

	if headPos, hasHead := m.HeadPosition(); hasHead {
		height := float32(1.6)
		if b.Valid() {
			if sy := b.Size().Y; sy > 0.1 {
				height = sy
			}
		}
		scale := height / 1.6
		target := headPos.Add(vrmx.Vec3{X: 0, Y: 0.04 * scale, Z: 0})

		// ~0.173m half-height at 35° vertical FOV gives ~0.55m eye distance for a 1.6m avatar.
		span := max32(0.173*scale, 0.05)
		dist := span / max32(halfTan, 1e-4)
		cam.Target = target
		cam.MinDistance = min32(cam.MinDistance, max32(dist*0.25, 0.05))
		cam.MaxDistance = max32(cam.MaxDistance, dist*12)
		cam.Distance = clamp32(dist, cam.MinDistance, cam.MaxDistance)
		cam.Near = max32(0.01, min32(defaultNear, dist*0.02))
		cam.Far = max32(defaultFar, dist*30)
		return cam
	}

	if b.Valid() {
		center := b.Center()
		size := b.Size()
		// Upper 15% of AABB: midpoint at 92.5% height.
		target := vrmx.Vec3{X: center.X, Y: b.Min.Y + size.Y*0.925, Z: center.Z}
		span := max32(size.Y*0.11, 0.05)
		dist := span / max32(halfTan, 1e-4)
		cam.Target = target
		cam.MinDistance = min32(cam.MinDistance, max32(dist*0.25, 0.05))
		cam.MaxDistance = max32(cam.MaxDistance, dist*12)
		cam.Distance = clamp32(dist, cam.MinDistance, cam.MaxDistance)
		cam.Near = max32(0.01, min32(defaultNear, dist*0.02))
		cam.Far = max32(defaultFar, dist*30)
	}
	return cam
}

// BustShot returns a Camera framing the head and upper chest of m.
// Falls back to the upper portion of the model AABB when humanoid bones are absent.
func BustShot(m *vrmx.Model) Camera {
	cam := DefaultCamera()
	cam.Target = vrmx.Vec3{X: 0, Y: 1.45, Z: 0}
	cam.Distance = 1.0
	cam.Pitch = 0.03
	if m == nil {
		return cam
	}

	b := m.Bounds()
	fov := cam.effectiveFOV()
	halfTan := float32(math.Tan(float64(fov) * 0.5))

	if headPos, hasHead := m.HeadPosition(); hasHead {
		target := headPos
		var refSpan float32
		if m.Humanoid != nil {
			if chestPos, ok := m.Humanoid.BoneWorldPosition(vrmx.BoneUpperChest); ok {
				target = headPos.Lerp(chestPos, 0.25)
				refSpan = headPos.Dist(chestPos)
			} else if chestPos, ok := m.Humanoid.BoneWorldPosition(vrmx.BoneChest); ok {
				target = headPos.Lerp(chestPos, 0.25)
				refSpan = headPos.Dist(chestPos)
			} else if neckPos, ok := m.Humanoid.BoneWorldPosition(vrmx.BoneNeck); ok {
				target = headPos.Lerp(neckPos, 0.35)
				refSpan = headPos.Dist(neckPos) * 1.6
			}
		}
		span := refSpan
		if b.Valid() {
			topSpan := b.Max.Y - target.Y
			if topSpan > span {
				span = topSpan
			}
		}
		if span < 0.15 {
			span = 0.25
		}
		dist := (span / max32(halfTan, 1e-4)) * 1.5
		cam.Target = target
		cam.MinDistance = min32(cam.MinDistance, max32(span*0.4, 0.05))
		cam.MaxDistance = max32(cam.MaxDistance, dist*10)
		cam.Distance = clamp32(dist, cam.MinDistance, cam.MaxDistance)
		cam.Near = max32(0.01, min32(defaultNear, dist*0.02))
		cam.Far = max32(defaultFar, dist*25)
		return cam
	}

	if b.Valid() {
		center := b.Center()
		size := b.Size()
		target := vrmx.Vec3{X: center.X, Y: b.Min.Y + size.Y*0.75, Z: center.Z}
		span := max32(size.Y*0.28, 0.15)
		dist := (span / max32(halfTan, 1e-4)) * 1.4
		cam.Target = target
		cam.MinDistance = min32(cam.MinDistance, max32(span*0.4, 0.05))
		cam.MaxDistance = max32(cam.MaxDistance, dist*10)
		cam.Distance = clamp32(dist, cam.MinDistance, cam.MaxDistance)
		cam.Near = max32(0.01, min32(defaultNear, dist*0.02))
		cam.Far = max32(defaultFar, dist*25)
	}
	return cam
}

// EyePosition returns the camera's world-space position.
func (c Camera) EyePosition() vrmx.Vec3 {
	dist := c.Distance
	if dist <= 0 {
		dist = 1
	}
	cosP := float32(math.Cos(float64(c.Pitch)))
	sinP := float32(math.Sin(float64(c.Pitch)))
	cosY := float32(math.Cos(float64(c.Yaw)))
	sinY := float32(math.Sin(float64(c.Yaw)))
	return c.Target.Add(vrmx.Vec3{
		X: dist * cosP * sinY,
		Y: dist * sinP,
		Z: dist * cosP * cosY,
	})
}

// ViewMatrix returns the right-handed world-to-view matrix.
func (c Camera) ViewMatrix() vrmx.Mat4 {
	return vrmx.Mat4LookAt(c.EyePosition(), c.Target, vrmx.Vec3{X: 0, Y: 1, Z: 0})
}

// ProjectionMatrix returns the right-handed perspective matrix (clip Z in [0, 1]).
func (c Camera) ProjectionMatrix(aspect float32) vrmx.Mat4 {
	if aspect <= 0 || isNaNOrInf32(aspect) {
		aspect = 1
	}
	fov := c.effectiveFOV()
	near := c.Near
	if near <= 0 || isNaNOrInf32(near) {
		near = defaultNear
	}
	far := c.Far
	if far <= near || isNaNOrInf32(far) {
		far = near + defaultFar
	}
	return vrmx.Mat4Perspective(fov, aspect, near, far)
}

// ViewProjection returns ProjectionMatrix(aspect) * ViewMatrix().
func (c Camera) ViewProjection(aspect float32) vrmx.Mat4 {
	return vrmx.Mat4Mul(c.ProjectionMatrix(aspect), c.ViewMatrix())
}

// Orbit rotates the camera around Target by horizontal angle dx and vertical
// angle dy (in radians), clamping Pitch to [MinPitch, MaxPitch].
func (c *Camera) Orbit(dx, dy float32) {
	if isNaNOrInf32(dx) || isNaNOrInf32(dy) {
		return
	}
	c.Yaw -= dx
	c.Pitch += dy
	minP, maxP := c.pitchLimits()
	c.Pitch = clamp32(c.Pitch, minP, maxP)
}

// Pan translates Target parallel to the camera image plane.
// dx and dy are normalized viewport deltas (positive dx shifts view right,
// positive dy shifts view down, matching pointer drag direction).
func (c *Camera) Pan(dx, dy float32) {
	if isNaNOrInf32(dx) || isNaNOrInf32(dy) {
		return
	}
	eye := c.EyePosition()
	forward := c.Target.Sub(eye).Normalize()
	right := forward.Cross(vrmx.Vec3{X: 0, Y: 1, Z: 0}).Normalize()
	if right.LenSq() < 1e-6 {
		right = vrmx.Vec3{X: 1, Y: 0, Z: 0}
	}
	up := right.Cross(forward).Normalize()

	dist := c.Distance
	if dist <= 0 {
		dist = 1
	}
	scale := dist * float32(math.Tan(float64(c.effectiveFOV())*0.5))
	c.Target = c.Target.
		Sub(right.Scale(dx * scale)).
		Add(up.Scale(dy * scale))
}

// Zoom multiplies Distance by factor and clamps it to [MinDistance, MaxDistance].
// Values less than 1 zoom in; values greater than 1 zoom out.
func (c *Camera) Zoom(factor float32) {
	if factor <= 0 || isNaNOrInf32(factor) {
		return
	}
	minD, maxD := c.distanceLimits()
	dist := c.Distance
	if dist <= 0 {
		dist = minD
	}
	c.Distance = clamp32(dist*factor, minD, maxD)
}

// LookAtWorldPoint maps normalized viewport pointer coordinates normX, normY
// in [-1, 1] (normX: -1 left to +1 right; normY: -1 bottom to +1 top) onto a
// 3D world-space target point in front of the avatar for natural eye tracking.
func (c Camera) LookAtWorldPoint(normX, normY, aspect float32) vrmx.Vec3 {
	if isNaNOrInf32(normX) {
		normX = 0
	}
	if isNaNOrInf32(normY) {
		normY = 0
	}
	if aspect <= 0 || isNaNOrInf32(aspect) {
		aspect = 1
	}
	eye := c.EyePosition()
	forward := c.Target.Sub(eye).Normalize()
	if forward.LenSq() < 1e-6 {
		forward = vrmx.Vec3{X: 0, Y: 0, Z: -1}
	}
	right := forward.Cross(vrmx.Vec3{X: 0, Y: 1, Z: 0}).Normalize()
	if right.LenSq() < 1e-6 {
		right = vrmx.Vec3{X: 1, Y: 0, Z: 0}
	}
	up := right.Cross(forward).Normalize()

	dist := max32(c.Distance, 0.5)
	halfH := dist * float32(math.Tan(float64(c.effectiveFOV())*0.5))
	halfW := halfH * aspect

	return eye.
		Add(right.Scale(normX * halfW)).
		Add(up.Scale(normY * halfH))
}

func (c Camera) effectiveFOV() float32 {
	if c.FOV > 0.05 && c.FOV < math.Pi-0.05 && !isNaNOrInf32(c.FOV) {
		return c.FOV
	}
	return float32(defaultFOVRad)
}

func (c Camera) pitchLimits() (float32, float32) {
	lo, hi := c.MinPitch, c.MaxPitch
	if lo == 0 && hi == 0 {
		return defaultMinPitch, defaultMaxPitch
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	return clamp32(lo, -1.55, 1.55), clamp32(hi, -1.55, 1.55)
}

func (c Camera) distanceLimits() (float32, float32) {
	lo, hi := c.MinDistance, c.MaxDistance
	if lo <= 0 {
		lo = defaultMinDistance
	}
	if hi <= lo {
		hi = max32(defaultMaxDistance, lo*10)
	}
	return lo, hi
}

// Light describes the directional key light and ambient fill for MToon shading.
type Light struct {
	Direction vrmx.Vec3  // direction toward the light source
	Color     [3]float32 // linear RGB key light intensity
	Ambient   [3]float32 // linear RGB ambient fill
}

// DefaultLight returns a balanced front-top-right anime key light with soft fill.
func DefaultLight() Light {
	return Light{
		Direction: vrmx.Vec3{X: 0.4, Y: 0.7, Z: 0.6}.Normalize(),
		Color:     [3]float32{0.80, 0.79, 0.78},
		Ambient:   [3]float32{0.20, 0.20, 0.22},
	}
}

func clamp32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func isNaNOrInf32(v float32) bool {
	f := float64(v)
	return math.IsNaN(f) || math.IsInf(f, 0)
}
