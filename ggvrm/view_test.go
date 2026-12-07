package ggvrm

import (
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ironpark/ggfx"
	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/inspect"
	"github.com/ironpark/vrmx"
)

type layoutCounterWidget struct {
	child ggui.Widget
	count int
}

func (l *layoutCounterWidget) Layout(c ggui.Constraints, env ggui.Env) ggui.Size {
	l.count++
	return l.child.Layout(c, env)
}

func (l *layoutCounterWidget) Paint(dst *ggui.Canvas, r ggui.Rect) {
	dst.Paint(l.child, r)
}

type offscreenClipWidget struct {
	child  ggui.Widget
	hidden bool
}

func (c *offscreenClipWidget) Layout(cs ggui.Constraints, env ggui.Env) ggui.Size {
	return c.child.Layout(cs, env)
}

func (c *offscreenClipWidget) Paint(dst *ggui.Canvas, r ggui.Rect) {
	if c.hidden {
		off := ggui.Rct(ggui.Pt(r.Origin.X+r.Size.W+1000, r.Origin.Y+r.Size.H+1000), ggui.Sz(10, 10))
		dst.Clip(off).Paint(c.child, r)
		return
	}
	dst.Paint(c.child, r)
}

func TestCameraMathAndPresets(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	def := DefaultCamera()
	if def.Distance <= 0 || def.FOV <= 0 || def.Near <= 0 || def.Far <= def.Near {
		t.Fatalf("invalid DefaultCamera: %+v", def)
	}

	full := FrameModel(m)
	bust := BustShot(m)
	if bust.Distance >= full.Distance {
		t.Fatalf("expected BustShot distance (%v) < FrameModel distance (%v)", bust.Distance, full.Distance)
	}
	headPos, ok := m.HeadPosition()
	if !ok {
		t.Fatal("test model missing head bone")
	}
	if math.Abs(float64(bust.Target.Y-headPos.Y)) > 0.25 {
		t.Fatalf("BustShot target Y = %v, expected near head Y = %v", bust.Target.Y, headPos.Y)
	}

	// Orbit clamps pitch.
	c := full
	c.Orbit(0.5, 10.0)
	if c.Yaw >= full.Yaw {
		t.Fatalf("Orbit(+0.5, _) did not change Yaw: %v -> %v", full.Yaw, c.Yaw)
	}
	if c.Pitch > c.MaxPitch+1e-5 {
		t.Fatalf("Orbit exceeded MaxPitch: %v > %v", c.Pitch, c.MaxPitch)
	}

	// Pan moves Target.
	beforeTarget := c.Target
	c.Pan(0.5, -0.25)
	if c.Target == beforeTarget {
		t.Fatal("Pan did not move Target")
	}

	// Zoom clamps to [MinDistance, MaxDistance].
	c.Zoom(0.0001)
	if math.Abs(float64(c.Distance-c.MinDistance)) > 1e-5 {
		t.Fatalf("Zoom in did not clamp to MinDistance: %v vs %v", c.Distance, c.MinDistance)
	}
	c.Zoom(10000)
	if math.Abs(float64(c.Distance-c.MaxDistance)) > 1e-5 {
		t.Fatalf("Zoom out did not clamp to MaxDistance: %v vs %v", c.Distance, c.MaxDistance)
	}

	// LookAtWorldPoint maps center to eye and left/right symmetrically.
	eye := bust.EyePosition()
	centerPt := bust.LookAtWorldPoint(0, 0, 1.0)
	if centerPt.Dist(eye) > 1e-4 {
		t.Fatalf("LookAtWorldPoint(0,0) = %v, want eye %v", centerPt, eye)
	}
	rightPt := bust.LookAtWorldPoint(1, 0, 1.0)
	leftPt := bust.LookAtWorldPoint(-1, 0, 1.0)
	if !(rightPt.X > centerPt.X && leftPt.X < centerPt.X) {
		t.Fatalf("LookAtWorldPoint horizontal sign unexpected: left=%v center=%v right=%v", leftPt, centerPt, rightPt)
	}
	topPt := bust.LookAtWorldPoint(0, 1, 1.0)
	if topPt.Y <= centerPt.Y {
		t.Fatalf("LookAtWorldPoint vertical sign unexpected: top=%v center=%v", topPt, centerPt)
	}
}

func TestViewLayoutSizingAndSemantics(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	// Explicit Size under loose constraints.
	w := View(m).Size(240, 320).Name("Avatar preview")
	p := ggui.NewProbe(w, ggui.Sz(600, 500)).Loose()
	defer p.Close()
	got := p.Frame()
	if got != ggui.Sz(240, 320) {
		t.Fatalf("loose Size(240,320) = %v, want (240, 320)", got)
	}
	sem := p.Semantics().String()
	if !strings.Contains(sem, string(ggui.RoleImage)) || !strings.Contains(sem, "Avatar preview") {
		t.Fatalf("semantics missing RoleImage or Name: %s", sem)
	}

	// Decorative view without Name omits RoleImage.
	p2 := ggui.NewProbe(View(m).Size(100, 100), ggui.Sz(200, 200)).Loose()
	defer p2.Close()
	if s := p2.Semantics().String(); strings.Contains(s, string(ggui.RoleImage)) {
		t.Fatalf("unnamed View leaked RoleImage: %s", s)
	}

	// Nil model lays out cleanly and paints without panicking.
	pNil := ggui.NewProbe(View(nil).Size(120, 80), ggui.Sz(200, 200)).Loose()
	defer pNil.Close()
	if sz := pNil.Frame(); sz != ggui.Sz(120, 80) {
		t.Fatalf("nil model Size = %v, want (120, 80)", sz)
	}
}

func TestViewOrbitPanZoomControls(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	w := View(m).Size(200, 200).Playing(false)
	p := ggui.NewProbe(w, ggui.Sz(200, 200))
	defer p.Close()
	p.Frame()

	cam0 := w.ActiveCamera()

	// 1. Left drag orbits Yaw and Pitch.
	p.Press(ggui.Pt(100, 100))
	p.Move(ggui.Pt(140, 120))
	p.Release(ggui.Pt(140, 120))
	cam1 := w.ActiveCamera()
	if cam1.Yaw == cam0.Yaw || cam1.Pitch == cam0.Pitch {
		t.Fatalf("left drag did not orbit camera: before=(%v,%v) after=(%v,%v)",
			cam0.Yaw, cam0.Pitch, cam1.Yaw, cam1.Pitch)
	}

	// 2. Shift+left drag pans Target.
	p.MoveWith(ggui.Pt(100, 100), ggui.Mods{Shift: true})
	// Deliver Shift+left press, drag, release via PointerHandler + Probe.
	if !w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerDown,
		Pos:    ggui.Pt(100, 100),
		Button: ggui.MouseButtonLeft,
		Mods:   ggui.Mods{Shift: true},
	}) {
		t.Fatal("Shift+left PointerDown was not consumed")
	}
	w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerDrag,
		Pos:    ggui.Pt(130, 80),
		Button: ggui.MouseButtonLeft,
		Mods:   ggui.Mods{Shift: true},
	})
	w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerUp,
		Pos:    ggui.Pt(130, 80),
		Button: ggui.MouseButtonLeft,
	})
	cam2 := w.ActiveCamera()
	if cam2.Target == cam1.Target {
		t.Fatalf("Shift+left drag did not pan Target: %v", cam2.Target)
	}

	// 3. Right drag also pans Target.
	if !w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerDown,
		Pos:    ggui.Pt(100, 100),
		Button: ggui.MouseButtonRight,
	}) {
		t.Fatal("right PointerDown was not consumed")
	}
	w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerDrag,
		Pos:    ggui.Pt(70, 120),
		Button: ggui.MouseButtonRight,
	})
	w.HandlePointer(ggui.PointerEvent{
		Kind:   ggui.PointerUp,
		Pos:    ggui.Pt(70, 120),
		Button: ggui.MouseButtonRight,
	})
	cam3 := w.ActiveCamera()
	if cam3.Target == cam2.Target {
		t.Fatalf("right drag did not pan Target: %v", cam3.Target)
	}

	// 4. Wheel zooms Distance.
	p.Scroll(ggui.Pt(100, 100), ggui.Pt(0, 2))
	cam4 := w.ActiveCamera()
	if !(cam4.Distance < cam3.Distance) {
		t.Fatalf("wheel scroll up did not zoom in: before=%v after=%v", cam3.Distance, cam4.Distance)
	}
	p.Scroll(ggui.Pt(100, 100), ggui.Pt(0, -3))
	cam5 := w.ActiveCamera()
	if !(cam5.Distance > cam4.Distance) {
		t.Fatalf("wheel scroll down did not zoom out: before=%v after=%v", cam4.Distance, cam5.Distance)
	}

	// 5. Disabling Orbit/Pan/Zoom ignores pointer interactions.
	wLocked := View(m).Size(200, 200).Orbit(false).Pan(false).Zoom(false).Playing(false)
	pLocked := ggui.NewProbe(wLocked, ggui.Sz(200, 200))
	defer pLocked.Close()
	pLocked.Frame()
	locked0 := wLocked.ActiveCamera()
	pLocked.Press(ggui.Pt(100, 100))
	pLocked.Move(ggui.Pt(150, 150))
	pLocked.Release(ggui.Pt(150, 150))
	pLocked.Scroll(ggui.Pt(100, 100), ggui.Pt(0, 2))
	if got := wLocked.ActiveCamera(); got != locked0 {
		t.Fatalf("locked view camera mutated: before=%+v after=%+v", locked0, got)
	}
}

func TestViewLookAtCursor(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	w := View(m).Size(200, 200).BustShot().LookAtCursor(true).Playing(false)
	p := ggui.NewProbe(w, ggui.Sz(300, 300)).Loose()
	defer p.Close()
	p.Frame()

	// Hover right side of viewport -> positive yaw (toward +X).
	p.Move(ggui.Pt(180, 100))
	p.Frame()
	yawRight, _ := m.LookAt.YawPitch()
	if yawRight <= 0.5 {
		t.Fatalf("LookAt right hover yaw = %v, want > 0.5 deg", yawRight)
	}

	// Hover left side of viewport -> negative yaw (toward -X).
	p.Move(ggui.Pt(20, 100))
	p.Frame()
	yawLeft, _ := m.LookAt.YawPitch()
	if yawLeft >= -0.5 {
		t.Fatalf("LookAt left hover yaw = %v, want < -0.5 deg", yawLeft)
	}

	// Move outside viewport (PointerExit) -> clears target back to (0, 0).
	p.Move(ggui.Pt(280, 280))
	p.Frame()
	yawAfter, pitchAfter := m.LookAt.YawPitch()
	if yawAfter != 0 || pitchAfter != 0 {
		t.Fatalf("PointerExit did not clear LookAt: yaw=%v pitch=%v", yawAfter, pitchAfter)
	}
}

func TestViewBindExpressionAndZeroRelayout(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	happy := ggui.State[float32](0.0)
	playing := ggui.State(true)

	w := View(m).
		Size(200, 200).
		BindExpression(vrmx.ExpressionHappy, happy).
		BindPlaying(playing).
		AutoIdle(false)
	counter := &layoutCounterWidget{child: w}
	p := ggui.NewProbe(ggui.Cached(counter), ggui.Sz(200, 200))
	defer p.Close()

	p.Advance(0)
	if counter.count != 1 {
		t.Fatalf("initial layout count = %d, want 1", counter.count)
	}
	y0 := m.DrawCalls()[0].Positions[0][1]

	// Update expression signal and step multiple animation frames:
	// morph target applies and ZERO relayout occurs inside Cached!
	happy.Set(1.0)
	for range 5 {
		p.Advance(50 * time.Millisecond)
	}
	playing.Set(false)
	p.Advance(50 * time.Millisecond)

	if counter.count != 1 {
		t.Fatalf("Cached Layout re-measured during expression/animation updates: count = %d, want 1", counter.count)
	}
	if got := m.Expressions.Value(vrmx.ExpressionHappy); got != 1.0 {
		t.Fatalf("ExpressionHappy weight = %v, want 1.0", got)
	}
	y1 := m.DrawCalls()[0].Positions[0][1]
	if math.Abs(float64((y1-y0)-0.08)) > 1e-3 {
		t.Fatalf("happy morph target delta Y = %v, want +0.08", y1-y0)
	}
}

func TestViewOffscreenPauseAndRebuildSurvival(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	// 1. Offscreen clipping pauses stepping and resumes smoothly.
	w := View(m).Size(120, 120).FPS(30)
	clip := &offscreenClipWidget{child: w}
	p := ggui.NewProbe(clip, ggui.Sz(120, 120))
	defer p.Close()

	p.Advance(0)
	p.Advance(100 * time.Millisecond)
	p.Advance(100 * time.Millisecond)
	stepsOnscreen := w.state.stepped
	if stepsOnscreen == 0 {
		t.Fatal("expected onscreen animation steps > 0")
	}

	clip.hidden = true
	p.Advance(1 * time.Second)
	p.Advance(1 * time.Second)
	if w.state.stepped != stepsOnscreen {
		t.Fatalf("animation stepped while offscreen: before=%d after=%d", stepsOnscreen, w.state.stepped)
	}

	clip.hidden = false
	p.Advance(1 * time.Second) // re-establishes anchor without jumping
	if w.state.stepped != stepsOnscreen {
		t.Fatalf("first visible frame jumped after offscreen pause: before=%d after=%d", stepsOnscreen, w.state.stepped)
	}
	p.Advance(100 * time.Millisecond)
	if w.state.stepped <= stepsOnscreen {
		t.Fatalf("did not resume stepping after returning onscreen: %d", w.state.stepped)
	}

	// 2. Reactive rebuild preserves orbited camera and retained state via Retain/Retained.
	bump := ggui.State(0)
	var latest *ViewWidget
	pr := ggui.ProbeBuilder(func() ggui.Widget {
		return ggui.Reactive(func() ggui.Widget {
			_ = bump.Get()
			v := View(m).Key("hero").Size(160, 160).BustShot().Playing(false)
			latest = v
			return v
		})
	}, ggui.Sz(160, 160))
	defer pr.Close()

	pr.Frame()
	firstState := latest.state
	pr.Press(ggui.Pt(80, 80))
	pr.Move(ggui.Pt(120, 90))
	pr.Release(ggui.Pt(120, 90))
	orbitedCam := latest.ActiveCamera()

	bump.Set(1)
	pr.Frame()
	if latest.state != firstState {
		t.Fatal("rebuilt ViewWidget did not adopt retained viewState")
	}
	if latest.ActiveCamera() != orbitedCam {
		t.Fatalf("rebuilt ViewWidget lost orbited camera: got %+v want %+v", latest.ActiveCamera(), orbitedCam)
	}
}

func buildArmPoseTestVRM(t testing.TB) *vrmx.Model {
	t.Helper()
	b := &testGLBBuilder{}

	pos, norm, uv, idx := testBoxMesh(0.40, 1.30, 0, 0.08, 0.08, 0.08)
	verts := len(pos) / 3
	joints := make([]uint8, verts*4)
	weights := make([]float32, verts*4)
	for i := range verts {
		joints[i*4] = 4 // LeftLowerArm
		weights[i*4] = 1
	}

	posAcc := b.addFloat32(pos, "VEC3")
	normAcc := b.addFloat32(norm, "VEC3")
	uvAcc := b.addFloat32(uv, "VEC2")
	jointsAcc := b.addUint8(joints, "VEC4")
	weightsAcc := b.addFloat32(weights, "VEC4")
	idxAcc := b.addUint16(idx, "SCALAR")

	ibm := func(tx, ty, tz float32) vrmx.Mat4 {
		return vrmx.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -tx, -ty, -tz, 1}
	}
	var ibms []float32
	for _, m := range []vrmx.Mat4{
		ibm(0, 0.9, 0),
		ibm(0, 1.1, 0),
		ibm(0, 1.3, 0),
		ibm(0.15, 1.3, 0),
		ibm(0.40, 1.3, 0),
		ibm(-0.15, 1.3, 0),
		ibm(-0.40, 1.3, 0),
	} {
		ibms = append(ibms, m[:]...)
	}
	ibmAcc := b.addFloat32(ibms, "MAT4")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0, 7}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 0.9, 0}, "children": []int{1}},
			{"name": "Spine", "translation": []float32{0, 0.2, 0}, "children": []int{2}},
			{"name": "Chest", "translation": []float32{0, 0.2, 0}, "children": []int{3, 5}},
			{"name": "LeftUpperArm", "translation": []float32{0.15, 0, 0}, "children": []int{4}},
			{"name": "LeftLowerArm", "translation": []float32{0.25, 0, 0}},
			{"name": "RightUpperArm", "translation": []float32{-0.15, 0, 0}, "children": []int{6}},
			{"name": "RightLowerArm", "translation": []float32{-0.25, 0, 0}},
			{"name": "ArmMesh", "mesh": 0, "skin": 0},
		},
		"meshes": []map[string]any{
			{
				"name": "Arm",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   posAcc,
							"NORMAL":     normAcc,
							"TEXCOORD_0": uvAcc,
							"JOINTS_0":   jointsAcc,
							"WEIGHTS_0":  weightsAcc,
						},
						"indices": idxAcc,
					},
				},
			},
		},
		"skins": []map[string]any{
			{
				"joints":              []int{0, 1, 2, 3, 4, 5, 6},
				"inverseBindMatrices": ibmAcc,
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":          map[string]int{"node": 0},
						"spine":         map[string]int{"node": 1},
						"chest":         map[string]int{"node": 2},
						"leftUpperArm":  map[string]int{"node": 3},
						"leftLowerArm":  map[string]int{"node": 4},
						"rightUpperArm": map[string]int{"node": 5},
						"rightLowerArm": map[string]int{"node": 6},
					},
				},
			},
		},
	}

	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(armPose): %v", err)
	}
	return m
}

func TestViewRelaxedPoseAndFirstPersonBindings(t *testing.T) {
	t.Parallel()
	m := buildArmPoseTestVRM(t)

	restPos, ok := m.Humanoid.BoneWorldPosition(vrmx.BoneLeftLowerArm)
	if !ok {
		t.Fatal("missing LeftLowerArm bone")
	}

	relaxed := ggui.State(true)
	fp := ggui.State(vrmx.FirstPersonModeThirdPerson)

	w := View(m).
		Size(160, 160).
		BindRelaxedPose(relaxed).
		BindFirstPerson(fp).
		Supersample(5.0). // clamps to 2.0
		AutoIdle(false).
		Playing(false)
	if w.supersample != 2.0 {
		t.Fatalf("Supersample(5.0) = %v, want clamped 2.0", w.supersample)
	}
	w.Supersample(0.2)
	if w.supersample != 1.0 {
		t.Fatalf("Supersample(0.2) = %v, want clamped 1.0", w.supersample)
	}

	counter := &layoutCounterWidget{child: w}
	p := ggui.NewProbe(ggui.Cached(counter), ggui.Sz(160, 160))
	defer p.Close()

	// Frame 1 with RelaxedPose(true): LeftLowerArm drops significantly below T-pose rest Y.
	p.Frame()
	if counter.count != 1 {
		t.Fatalf("initial layout count = %d, want 1", counter.count)
	}
	relaxedPos, _ := m.Humanoid.BoneWorldPosition(vrmx.BoneLeftLowerArm)
	if !(relaxedPos.Y < restPos.Y-0.15) {
		t.Fatalf("RelaxedPose(true) did not lower LeftLowerArm: restY=%v relaxedY=%v", restPos.Y, relaxedPos.Y)
	}
	if m.FirstPersonMode() != vrmx.FirstPersonModeThirdPerson {
		t.Fatalf("FirstPersonMode = %v, want ThirdPerson", m.FirstPersonMode())
	}

	// Toggle RelaxedPose -> false and FirstPerson -> FirstPerson: resets pose back to T-pose with ZERO relayout!
	relaxed.Set(false)
	fp.Set(vrmx.FirstPersonModeFirstPerson)
	p.Frame()

	if counter.count != 1 {
		t.Fatalf("Cached Layout re-measured on BindRelaxedPose/BindFirstPerson update: count = %d, want 1", counter.count)
	}
	resetPos, _ := m.Humanoid.BoneWorldPosition(vrmx.BoneLeftLowerArm)
	if math.Abs(float64(resetPos.Y-restPos.Y)) > 1e-4 {
		t.Fatalf("RelaxedPose(false) did not reset LeftLowerArm back to rest Y: got %v want %v", resetPos.Y, restPos.Y)
	}
	if m.FirstPersonMode() != vrmx.FirstPersonModeFirstPerson {
		t.Fatalf("FirstPersonMode = %v, want FirstPerson", m.FirstPersonMode())
	}
}

func buildNoHumanoidTestGLB(t testing.TB) *vrmx.Model {
	t.Helper()
	b := &testGLBBuilder{}
	pos, norm, uv, idx := testBoxMesh(0, 1.0, 0, 0.3, 1.0, 0.2) // Y in [0, 2.0]
	posAcc := b.addFloat32(pos, "VEC3")
	normAcc := b.addFloat32(norm, "VEC3")
	uvAcc := b.addFloat32(uv, "VEC2")
	idxAcc := b.addUint16(idx, "SCALAR")

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "Body", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"name": "Body",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   posAcc,
							"NORMAL":     normAcc,
							"TEXCOORD_0": uvAcc,
						},
						"indices": idxAcc,
					},
				},
			},
		},
	}
	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(noHumanoid): %v", err)
	}
	return m
}

func TestFaceShotPresetAndLiveSwitch(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	// Nil model returns sensible defaults.
	nilCam := FaceShot(nil)
	if nilCam.Distance <= 0 || nilCam.Distance >= DefaultCamera().Distance {
		t.Fatalf("FaceShot(nil) unexpected distance: %+v", nilCam)
	}

	// Humanoid model frames tightly around head + (0, 0.04*scale, 0), closer than BustShot.
	face := FaceShot(m)
	bust := BustShot(m)
	full := FrameModel(m)
	if !(face.Distance < bust.Distance && bust.Distance < full.Distance) {
		t.Fatalf("expected FaceShot(%v) < BustShot(%v) < FrameModel(%v)", face.Distance, bust.Distance, full.Distance)
	}
	headPos, ok := m.HeadPosition()
	if !ok {
		t.Fatal("test model missing head bone")
	}
	scale := m.Bounds().Size().Y / 1.6
	wantTargetY := headPos.Y + 0.04*scale
	if math.Abs(float64(face.Target.Y-wantTargetY)) > 1e-4 {
		t.Fatalf("FaceShot target Y = %v, want %v", face.Target.Y, wantTargetY)
	}

	// Fallback AABB model without humanoid bones frames upper 15% of AABB.
	noHum := buildNoHumanoidTestGLB(t)
	fbFace := FaceShot(noHum)
	b := noHum.Bounds()
	wantFallbackY := b.Min.Y + b.Size().Y*0.925
	if math.Abs(float64(fbFace.Target.Y-wantFallbackY)) > 1e-4 {
		t.Fatalf("FaceShot fallback target Y = %v, want %v", fbFace.Target.Y, wantFallbackY)
	}
	if !(fbFace.Distance < BustShot(noHum).Distance) {
		t.Fatalf("FaceShot fallback distance (%v) not closer than BustShot (%v)", fbFace.Distance, BustShot(noHum).Distance)
	}

	// Builder option mode: View(m).FaceShot() resolves to FaceShot(m).
	wBuilder := View(m).Size(200, 200).FaceShot().Playing(false)
	pBuilder := ggui.NewProbe(wBuilder, ggui.Sz(200, 200))
	defer pBuilder.Close()
	pBuilder.Frame()
	if got := wBuilder.ActiveCamera(); got != face {
		t.Fatalf("builder FaceShot() camera = %+v, want %+v", got, face)
	}

	// Live method mode: start in FullBody, orbit, then switch live to FaceShot() and ResetCamera().
	wLive := View(m).Size(200, 200).FullBody().Playing(false)
	pLive := ggui.NewProbe(wLive, ggui.Sz(200, 200))
	defer pLive.Close()
	pLive.Frame()
	if wLive.ActiveCamera() != full {
		t.Fatalf("initial FullBody camera = %+v, want %+v", wLive.ActiveCamera(), full)
	}
	wLive.FaceShot()
	if got := wLive.ActiveCamera(); got != face {
		t.Fatalf("live FaceShot() camera = %+v, want %+v", got, face)
	}
	pLive.Press(ggui.Pt(100, 100))
	pLive.Move(ggui.Pt(130, 110))
	pLive.Release(ggui.Pt(130, 110))
	if wLive.ActiveCamera() == face {
		t.Fatal("orbit after live FaceShot() did not move camera")
	}
	wLive.ResetCamera()
	if got := wLive.ActiveCamera(); got != face {
		t.Fatalf("ResetCamera() after live FaceShot() = %+v, want %+v", got, face)
	}
}

func TestViewReactiveBindingsZeroRelayout(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)

	autoIdle := ggui.State(true)
	lookAt := ggui.State(true)
	supersample := ggui.State(1.0)
	light := ggui.State(DefaultLight())
	bg := ggui.State[color.Color](color.NRGBA{R: 20, G: 24, B: 32, A: 255})

	w := View(m).
		Size(200, 200).
		BustShot().
		BindAutoIdle(autoIdle).
		BindLookAtCursor(lookAt).
		BindSupersample(supersample).
		BindLight(light).
		BindBackground(bg)

	counter := &layoutCounterWidget{child: w}
	p := ggui.NewProbe(ggui.Cached(counter), ggui.Sz(200, 200))
	defer p.Close()

	p.Advance(0)
	if counter.count != 1 {
		t.Fatalf("initial layout count = %d, want 1", counter.count)
	}

	// Hover right side with LookAtCursor enabled -> gaze turns right.
	p.Move(ggui.Pt(180, 100))
	p.Advance(50 * time.Millisecond)
	yawOn, _ := m.LookAt.YawPitch()
	if yawOn <= 0.5 {
		t.Fatalf("BindLookAtCursor(true) right hover yaw = %v, want > 0.5", yawOn)
	}

	// Orbit camera so we also verify reactive bindings preserve camera angle.
	p.Press(ggui.Pt(100, 100))
	p.Move(ggui.Pt(135, 110))
	p.Release(ggui.Pt(135, 110))
	orbited := w.ActiveCamera()

	// Mutate all 5 bound signals: verify state updates, gaze clears, supersample clamps,
	// camera stays untouched, and ZERO relayout occurs inside Cached!
	customLight := Light{
		Direction: vrmx.Vec3{X: -0.6, Y: 0.5, Z: 0.6}.Normalize(),
		Color:     [3]float32{1.0, 0.9, 0.8},
		Ambient:   [3]float32{0.15, 0.15, 0.2},
	}
	autoIdle.Set(false)
	lookAt.Set(false)
	supersample.Set(3.5) // clamps to 2.0
	light.Set(customLight)
	bg.Set(nil) // transparent
	p.Advance(50 * time.Millisecond)

	if counter.count != 1 {
		t.Fatalf("Cached Layout re-measured during reactive binding updates: count = %d, want 1", counter.count)
	}
	if w.ActiveCamera() != orbited {
		t.Fatalf("reactive binding updates mutated camera: got %+v want %+v", w.ActiveCamera(), orbited)
	}
	if w.state.autoIdle {
		t.Fatal("BindAutoIdle(false) did not update state.autoIdle")
	}
	if w.state.lookAt {
		t.Fatal("BindLookAtCursor(false) did not update state.lookAt")
	}
	yawOff, pitchOff := m.LookAt.YawPitch()
	if yawOff != 0 || pitchOff != 0 {
		t.Fatalf("BindLookAtCursor(false) did not clear LookAt target: yaw=%v pitch=%v", yawOff, pitchOff)
	}
	if w.state.supersample != 2.0 {
		t.Fatalf("BindSupersample(3.5) = %v, want clamped 2.0", w.state.supersample)
	}
	if w.state.light != customLight {
		t.Fatalf("BindLight = %+v, want %+v", w.state.light, customLight)
	}
	if w.state.bg != nil {
		t.Fatalf("BindBackground(nil) = %v, want nil", w.state.bg)
	}

	// Update background to green chroma key and supersample below minimum (clamps to 1.0).
	green := color.NRGBA{R: 0, G: 177, B: 64, A: 255}
	bg.Set(green)
	supersample.Set(0.25)
	p.Advance(50 * time.Millisecond)

	if counter.count != 1 {
		t.Fatalf("second Cached Layout count = %d, want 1", counter.count)
	}
	if w.state.bg != green {
		t.Fatalf("BindBackground(green) = %v, want %v", w.state.bg, green)
	}
	if w.state.supersample != 1.0 {
		t.Fatalf("BindSupersample(0.25) = %v, want clamped 1.0", w.state.supersample)
	}
}

func TestViewReactiveBindingsPanicOnNil(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)
	cases := []struct {
		name string
		fn   func()
	}{
		{"BindAutoIdle", func() { View(m).BindAutoIdle(nil) }},
		{"BindLookAtCursor", func() { View(m).BindLookAtCursor(nil) }},
		{"BindSupersample", func() { View(m).BindSupersample(nil) }},
		{"BindLight", func() { View(m).BindLight(nil) }},
		{"BindBackground", func() { View(m).BindBackground(nil) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s(nil) did not panic", tc.name)
				}
			}()
			tc.fn()
		})
	}
}

func buildBoxModelOfHalfExtents(t testing.TB, hx, hy, hz float32) *vrmx.Model {
	t.Helper()
	b := &testGLBBuilder{}
	pos, norm, uv, idx := testBoxMesh(0, hy, 0, hx, hy, hz)
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "Box", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   b.addFloat32(pos, "VEC3"),
							"NORMAL":     b.addFloat32(norm, "VEC3"),
							"TEXCOORD_0": b.addFloat32(uv, "VEC2"),
						},
						"indices": b.addUint16(idx, "SCALAR"),
					},
				},
			},
		},
	}
	m, err := vrmx.LoadBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadBytes(box): %v", err)
	}
	return m
}

func TestFrameModelAspectWideAndTall(t *testing.T) {
	t.Parallel()

	assertAllCornersInside := func(t *testing.T, m *vrmx.Model, cam Camera, aspect float32) {
		t.Helper()
		b := m.Bounds()
		vp := cam.ViewProjection(aspect)
		xs := [2]float32{b.Min.X, b.Max.X}
		ys := [2]float32{b.Min.Y, b.Max.Y}
		zs := [2]float32{b.Min.Z, b.Max.Z}
		for _, x := range xs {
			for _, y := range ys {
				for _, z := range zs {
					cx := vp[0]*x + vp[4]*y + vp[8]*z + vp[12]
					cy := vp[1]*x + vp[5]*y + vp[9]*z + vp[13]
					cw := vp[3]*x + vp[7]*y + vp[11]*z + vp[15]
					if cw <= 0 {
						t.Fatalf("corner (%v,%v,%v) behind camera (w=%v)", x, y, z, cw)
					}
					ndcX, ndcY := cx/cw, cy/cw
					if ndcX < -1.0 || ndcX > 1.0 || ndcY < -1.0 || ndcY > 1.0 {
						t.Fatalf("corner (%v,%v,%v) outside frustum at aspect=%v: ndc=(%v,%v)",
							x, y, z, aspect, ndcX, ndcY)
					}
				}
			}
		}
	}

	wideModel := buildBoxModelOfHalfExtents(t, 2.0, 0.5, 0.3)
	tallModel := buildBoxModelOfHalfExtents(t, 0.3, 1.5, 0.3)

	if FrameModel(wideModel) != FrameModelAspect(wideModel, 1.0) {
		t.Fatal("FrameModel(m) != FrameModelAspect(m, 1.0)")
	}

	narrowWide := FrameModelAspect(wideModel, 0.5)
	wideWide := FrameModelAspect(wideModel, 2.0)
	if !(narrowWide.Distance > wideWide.Distance*1.5) {
		t.Fatalf("expected narrow viewport to pull back farther for wide model: narrow=%v wide=%v",
			narrowWide.Distance, wideWide.Distance)
	}

	for _, aspect := range []float32{0.4, 0.75, 1.0, 1.77, 2.5} {
		assertAllCornersInside(t, wideModel, FrameModelAspect(wideModel, aspect), aspect)
		assertAllCornersInside(t, tallModel, FrameModelAspect(tallModel, aspect), aspect)
	}

	// ViewWidget uses its viewport aspect for FullBody framing.
	wNarrow := View(wideModel).Size(100, 200).FullBody().Playing(false)
	pNarrow := ggui.NewProbe(wNarrow, ggui.Sz(100, 200))
	defer pNarrow.Close()
	pNarrow.Frame()
	if got := wNarrow.ActiveCamera(); got != narrowWide {
		t.Fatalf("narrow ViewWidget FullBody camera = %+v, want %+v", got, narrowWide)
	}
}

func buildExpressionVRMA(t testing.TB, duration float32, happyWeight float32) *vrmx.AnimationClip {
	t.Helper()
	b := &testGLBBuilder{}
	timeAcc := b.addFloat32([]float32{0, duration}, "SCALAR")
	exprAcc := b.addFloat32([]float32{
		happyWeight, 0, 0,
		happyWeight, 0, 0,
	}, "VEC3")
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "HappyExpr"}},
		"animations": []map[string]any{
			{
				"name": "SmileClip",
				"samplers": []map[string]any{
					{"input": timeAcc, "output": exprAcc, "interpolation": "LINEAR"},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm_animation": map[string]any{
				"specVersion": "1.0",
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]int{"node": 0},
					},
				},
			},
		},
	}
	clip, err := vrmx.LoadAnimationBytes(b.build(t, root))
	if err != nil {
		t.Fatalf("vrmx.LoadAnimationBytes: %v", err)
	}
	return clip
}

func TestViewExpressionLayeringAndNonLoopingCompletion(t *testing.T) {
	t.Parallel()
	m := buildTestVRMModel(t)
	m.Idle.BlinkIntervalMin = 0.05
	m.Idle.BlinkIntervalMax = 0.05
	m.Idle.BlinkDuration = 0.20

	// Untouched 0.0 sliders bound for BOTH blink and happy.
	blinkSlider := ggui.State[float32](0.0)
	happySlider := ggui.State[float32](0.0)
	player := vrmx.NewAnimationPlayer()
	ended := false

	w := View(m).
		Size(160, 160).
		AutoIdle(true).
		RelaxedPose(true).
		Animation(player).
		OnAnimationEnd(func() { ended = true }).
		BindExpression(vrmx.ExpressionBlink, blinkSlider).
		BindExpression(vrmx.ExpressionHappy, happySlider)

	p := ggui.NewProbe(w, ggui.Sz(160, 160))
	defer p.Close()

	// 1. With blink slider bound at 0.0, auto-blink must still drive EffectiveValue("blink") > 0.
	p.Advance(0)
	var maxBlink float32
	for range 10 {
		p.Advance(50 * time.Millisecond)
		if v := m.Expressions.EffectiveValue(vrmx.ExpressionBlink); v > maxBlink {
			maxBlink = v
		}
	}
	if maxBlink < 0.25 {
		t.Fatalf("auto-blink suppressed with 0.0 bound slider: max EffectiveValue(blink) = %v, want >= 0.25", maxBlink)
	}

	// 2. With happy slider bound at 0.0, a non-looping VRMA clip drives EffectiveValue("happy") > 0.5,
	//    then clears animation overrides and invokes OnAnimationEnd upon completion.
	clip := buildExpressionVRMA(t, 0.15, 0.85)
	player.SetLoop(false)
	player.Play(clip)

	p.Advance(50 * time.Millisecond)
	if got := m.Expressions.EffectiveValue(vrmx.ExpressionHappy); got < 0.7 {
		t.Fatalf("VRMA happy expression suppressed with 0.0 bound slider: got %v, want >= 0.7", got)
	}
	if ended {
		t.Fatal("OnAnimationEnd fired prematurely before clip finished")
	}

	// Advance past clip end + one more frame to drain posted OnAnimationEnd callback.
	p.Advance(100 * time.Millisecond)
	p.Advance(50 * time.Millisecond)
	p.Frame()

	if player.IsPlaying() {
		t.Fatal("non-looping player still playing after advancing past duration")
	}
	if !ended {
		t.Fatal("OnAnimationEnd callback did not fire after non-looping clip completed")
	}
	if got := m.Expressions.EffectiveValue(vrmx.ExpressionHappy); got != 0 {
		t.Fatalf("VRMA happy expression stayed stuck after completion: got %v, want 0", got)
	}
}

func TestViewPreservesUserPoseAndExplicitRelease(t *testing.T) {
	// 1. User-applied bone rotation must not be wiped every frame while Playing(true).
	m := buildArmPoseTestVRM(t)
	w := View(m).Size(120, 120).RelaxedPose(true).AutoIdle(false).Playing(true)
	p := ggui.NewProbe(w, ggui.Sz(120, 120))
	defer p.Close()

	p.Advance(0)
	customRot := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, 0.6)
	m.Humanoid.SetNormalizedRotation(vrmx.BoneLeftUpperArm, customRot)

	p.Advance(50 * time.Millisecond)
	p.Advance(50 * time.Millisecond)

	gotRot := m.Humanoid.NormalizedRotation(vrmx.BoneLeftUpperArm)
	if math.Abs(float64(gotRot.Z-customRot.Z)) > 1e-3 || math.Abs(float64(gotRot.W-customRot.W)) > 1e-3 {
		t.Fatalf("ViewWidget overwrote user bone rotation while playing: got %+v want %+v", gotRot, customRot)
	}

	// 2. Explicit Release() frees GPU render target & textures immediately without waiting for GC.
	target := ggfx.NewImage(64, 64)
	defer target.Deallocate()
	mGPU := buildTestVRMModel(t)
	base := inspect.ReadTextureBytes().Images
	wGPU := View(mGPU).Size(64, 64).Playing(false)
	pGPU := ggui.NewProbe(wGPU, ggui.Sz(64, 64))
	defer pGPU.Close()
	pGPU.RenderTo(target)
	pGPU.Frame()

	if inspect.ReadTextureBytes().Images <= base {
		t.Fatalf("expected TextureImages > baseline (%d) after GPU render, got %d", base, inspect.ReadTextureBytes().Images)
	}
	wGPU.Release()
	if got := inspect.ReadTextureBytes().Images; got != base {
		t.Fatalf("ViewWidget.Release() did not immediately free GPU memory: got %d, want %d", got, base)
	}
}
