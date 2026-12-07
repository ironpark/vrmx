package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/dev/uitest"
	"github.com/ironpark/ggui/platform"
	"github.com/ironpark/vrmx"
)

func TestMain(m *testing.M) {
	uitest.Main(m)
}

func TestProceduralVRMAndDemoWave(t *testing.T) {
	m, err := buildProceduralVRM()
	if err != nil {
		t.Fatalf("buildProceduralVRM: %v", err)
	}
	if m.Humanoid == nil {
		t.Fatal("procedural VRM missing Humanoid")
	}

	// Verify FirstPerson hides head meshes while keeping BodyMesh visible.
	m.SetFirstPersonMode(vrmx.FirstPersonModeThirdPerson)
	m.Update(0)
	thirdCount := len(m.DrawCalls())
	m.SetFirstPersonMode(vrmx.FirstPersonModeFirstPerson)
	m.Update(0)
	firstCount := len(m.DrawCalls())
	if firstCount == 0 || firstCount >= thirdCount {
		t.Fatalf("FirstPerson draw call filtering unexpected: third=%d first=%d", thirdCount, firstCount)
	}
	m.SetFirstPersonMode(vrmx.FirstPersonModeThirdPerson)

	// Verify Demo Wave VRMA loads and raises the right forearm upward.
	restHand, ok := m.Humanoid.BoneWorldPosition(vrmx.BoneRightLowerArm)
	if !ok {
		t.Fatal("procedural VRM missing RightLowerArm bone")
	}

	clip, err := buildDemoWaveClip()
	if err != nil {
		t.Fatalf("buildDemoWaveClip: %v", err)
	}
	if !clip.IsVRMA || clip.Duration <= 0 {
		t.Fatalf("invalid demo wave clip: IsVRMA=%v Duration=%v", clip.IsVRMA, clip.Duration)
	}

	player := vrmx.NewAnimationPlayer()
	player.Play(clip)
	player.Update(m, 0.4)
	m.Update(0.4)

	wavingHand, _ := m.Humanoid.BoneWorldPosition(vrmx.BoneRightLowerArm)
	if !(wavingHand.Y > restHand.Y+0.1) {
		t.Fatalf("Demo Wave did not raise RightLowerArm: restY=%v wavingY=%v", restHand.Y, wavingHand.Y)
	}
}

func TestViewerBuildAndOrbitPreservation(t *testing.T) {
	m, err := buildProceduralVRM()
	if err != nil {
		t.Fatalf("buildProceduralVRM: %v", err)
	}

	s := newViewerState(m, "Test ready")
	p := ggui.ProbeBuilder(s.build, ggui.Sz(1080, 760))
	defer p.Close()

	p.Frame()
	if s.view == nil {
		t.Fatal("viewer build did not create ggvrm.ViewWidget")
	}
	initialView := s.view

	// Orbit the viewport camera by dragging in the left viewport area.
	cam0 := s.view.ActiveCamera()
	p.Press(ggui.Pt(300, 350))
	p.Move(ggui.Pt(380, 310))
	p.Release(ggui.Pt(380, 310))
	p.Frame()
	orbited := s.view.ActiveCamera()
	if orbited == cam0 {
		t.Fatal("dragging viewport did not orbit camera")
	}

	// Toggle every viewer option and verify ViewWidget is NOT rebuilt and orbit camera is preserved.
	s.idle.Set(false)
	s.lookAt.Set(false)
	s.relaxedPose.Set(false)
	s.firstPerson.Set(true)
	s.ssaa.Set(true)
	s.lightYaw.Set(-90)
	s.lightPitch.Set(20)
	s.bgPreset.Set("checker")
	s.bgPreset.Set("green")
	s.bgPreset.Set("checker")
	s.dark.Set(false)
	if sess := ggui.Peek(s.session); len(sess.exprs) > 0 {
		sess.exprs[0].value.Set(0.75)
	}
	p.Frame()

	if s.view != initialView {
		t.Fatal("toggling viewer options rebuilt ggvrm.ViewWidget")
	}
	if got := s.view.ActiveCamera(); got != orbited {
		t.Fatalf("toggling viewer options reset orbit camera: got %+v want %+v", got, orbited)
	}

	// Verify keyboard shortcuts switch camera presets (1=Face, 2=Bust, 3=Full), R resets camera, Space toggles play/pause.
	p.Key("1")
	faceCam := s.view.ActiveCamera()
	p.Key("2")
	bustCam := s.view.ActiveCamera()
	p.Key("3")
	fullCam := s.view.ActiveCamera()
	if !(faceCam.Distance < bustCam.Distance && bustCam.Distance < fullCam.Distance) {
		t.Fatalf("shortcut camera presets unexpected: face=%v bust=%v full=%v",
			faceCam.Distance, bustCam.Distance, fullCam.Distance)
	}
	p.Press(ggui.Pt(300, 350))
	p.Move(ggui.Pt(360, 330))
	p.Release(ggui.Pt(360, 330))
	p.Frame()
	if s.view.ActiveCamera() == fullCam {
		t.Fatal("orbit before R shortcut did not move camera")
	}
	p.Key("r")
	if got := s.view.ActiveCamera(); got != fullCam {
		t.Fatalf("R shortcut did not reset camera: got %+v want %+v", got, fullCam)
	}
	p.Key("space")
	if !s.animActive.Get() || s.animPaused.Get() {
		t.Fatalf("Space shortcut did not start animation: active=%v paused=%v", s.animActive.Get(), s.animPaused.Get())
	}
	p.Key("space")
	if !s.animPaused.Get() {
		t.Fatal("second Space shortcut did not pause animation")
	}

	s.resetExpressions()
	if sess := ggui.Peek(s.session); len(sess.exprs) > 0 && sess.exprs[0].value.Get() != 0 {
		t.Fatalf("resetExpressions did not zero expression: got %v", sess.exprs[0].value.Get())
	}

	// Verify parts visibility toggle + Show all.
	m.SetNodeVisible(ggui.Peek(s.session).meshes[0].info.NodeIndex, false)
	m.SetMaterialVisible(0, false)
	s.showAllParts()
	if !m.NodeVisible(ggui.Peek(s.session).meshes[0].info.NodeIndex) || !m.MaterialVisible(0) {
		t.Fatal("showAllParts did not restore node and material visibility")
	}
}

func buildHappyTestVRMA(t *testing.T, duration float32, weight float32) []byte {
	t.Helper()
	g := &procGLB{}
	timeAcc := g.addFloats([]float32{0, duration}, "SCALAR", 1)
	exprAcc := g.addFloats([]float32{weight, 0, 0, weight, 0, 0}, "VEC3", 3)
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "HappyExpr"}},
		"animations": []map[string]any{
			{
				"name": "HappyClip",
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
	raw, err := g.encode(root)
	if err != nil {
		t.Fatalf("encode VRMA: %v", err)
	}
	return raw
}

func buildMinimalTestVRMBytes(t *testing.T, name string) []byte {
	t.Helper()
	g := &procGLB{}
	pos, norm, uv, idx := sphereMesh(0, 1.0, 0, 0.2, 0.2, 0.2, 6, 8)
	root := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "Sphere", "mesh": 0}},
		"meshes": []map[string]any{
			{
				"name": "Sphere",
				"primitives": []map[string]any{
					{
						"attributes": map[string]int{
							"POSITION":   g.addFloats(pos, "VEC3", 3),
							"NORMAL":     g.addFloats(norm, "VEC3", 3),
							"TEXCOORD_0": g.addFloats(uv, "VEC2", 2),
						},
						"indices": g.addU16(idx),
					},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":    name,
					"version": "1.0",
					"authors": []string{"test"},
				},
			},
		},
	}
	raw, err := g.encode(root)
	if err != nil {
		t.Fatalf("encode VRM: %v", err)
	}
	return raw
}

func TestViewerUntouchedExpressionSlidersAllowBlinkAndVRMA(t *testing.T) {
	m, err := buildProceduralVRM()
	if err != nil {
		t.Fatalf("buildProceduralVRM: %v", err)
	}
	m.Idle.BlinkIntervalMin = 0.05
	m.Idle.BlinkIntervalMax = 0.05
	m.Idle.BlinkDuration = 0.20

	s := newViewerState(m, "Ready")
	p := ggui.ProbeBuilder(s.build, ggui.Sz(1080, 760))
	defer p.Close()

	// All expression sliders remain untouched at 0.0.
	p.Advance(0)
	var maxBlink float32
	for range 10 {
		p.Advance(50 * time.Millisecond)
		if v := m.Expressions.EffectiveValue(vrmx.ExpressionBlink); v > maxBlink {
			maxBlink = v
		}
	}
	if maxBlink < 0.25 {
		t.Fatalf("viewer untouched 0.0 blink slider blocked auto-blink: max=%v, want >= 0.25", maxBlink)
	}

	// Non-looping VRMA clip drives happy expression with untouched 0.0 happy slider,
	// and syncs animActive -> false once finished!
	clip, err := vrmx.LoadAnimationBytes(buildHappyTestVRMA(t, 0.15, 0.9))
	if err != nil {
		t.Fatalf("LoadAnimationBytes: %v", err)
	}
	s.animLoop.Set(false)
	p.Frame()
	s.playClip(clip, "HappyClip")

	p.Advance(50 * time.Millisecond)
	if got := m.Expressions.EffectiveValue(vrmx.ExpressionHappy); got < 0.7 {
		t.Fatalf("viewer untouched 0.0 happy slider blocked VRMA facial animation: got %v, want >= 0.7", got)
	}
	if !s.animActive.Get() {
		t.Fatal("expected animActive == true while clip is playing")
	}

	p.Advance(100 * time.Millisecond)
	p.Advance(50 * time.Millisecond)
	p.Frame()
	if s.animActive.Get() {
		t.Fatal("expected animActive == false after non-looping clip finished")
	}
}

type blockingPicker struct {
	ready  chan struct{}
	result chan string
}

func (b *blockingPicker) OpenFile(platform.FileDialog) (string, error) {
	close(b.ready)
	path := <-b.result
	if path == "" {
		return "", platform.ErrCanceled
	}
	return path, nil
}
func (b *blockingPicker) OpenFiles(platform.FileDialog) ([]string, error) {
	return nil, platform.ErrCanceled
}
func (b *blockingPicker) PickFolder(platform.FileDialog) (string, error) {
	return "", platform.ErrCanceled
}
func (b *blockingPicker) SaveFile(platform.FileDialog) (string, error) {
	return "", platform.ErrCanceled
}

func TestViewerMultiFileDropAndDialogLoadingStatus(t *testing.T) {
	m, err := buildProceduralVRM()
	if err != nil {
		t.Fatalf("buildProceduralVRM: %v", err)
	}
	s := newViewerState(m, "Initial status")
	p := ggui.ProbeBuilder(s.build, ggui.Sz(1080, 760))
	defer p.Close()
	p.Frame()

	vrmBytes := buildMinimalTestVRMBytes(t, "DroppedAvatar")
	vrmaBytes := buildHappyTestVRMA(t, 0.5, 0.8)

	// 1. Pathless multi-file drop (.vrm + .vrma together via MapFS / DroppedFile.Open)
	//    must enqueue and process BOTH asynchronously on background workers and apply on UI thread!
	fsys := fstest.MapFS{
		"avatar.vrm": &fstest.MapFile{Data: vrmBytes},
		"smile.vrma": &fstest.MapFile{Data: vrmaBytes},
	}
	p.Drop(ggui.Pt(300, 350), fsys)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.Frame()
		cur := s.currentModel()
		if cur != nil && cur.Meta.Name == "DroppedAvatar" && s.animActive.Get() && !s.loading.Get() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cur := s.currentModel(); cur == nil || cur.Meta.Name != "DroppedAvatar" {
		t.Fatalf("multi-file pathless drop did not apply model: got %v", cur)
	}
	if !s.animActive.Get() || s.animClipName.Get() != "HappyClip" {
		t.Fatalf("multi-file pathless drop dropped .vrma: active=%v clip=%q", s.animActive.Get(), s.animClipName.Get())
	}

	// 2. Path-backed multi-file drop (.vrm + .vrma together) also processes BOTH.
	dir := t.TempDir()
	vrmPath := filepath.Join(dir, "second.vrm")
	vrmaPath := filepath.Join(dir, "second.vrma")
	if err := os.WriteFile(vrmPath, buildMinimalTestVRMBytes(t, "PathDroppedAvatar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vrmaPath, vrmaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	s.stopAnimation()
	p.DropPaths(ggui.Pt(300, 350), vrmPath, vrmaPath)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.Frame()
		cur := s.currentModel()
		if cur != nil && cur.Meta.Name == "PathDroppedAvatar" && s.animActive.Get() && !s.loading.Get() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cur := s.currentModel(); cur == nil || cur.Meta.Name != "PathDroppedAvatar" {
		t.Fatalf("multi-file path drop did not apply model: got %v", cur)
	}
	if !s.animActive.Get() {
		t.Fatal("multi-file path drop dropped second file (.vrma)")
	}

	// 3. OS file dialog open must NOT set loading=true or "Loading …" until a file is chosen!
	picker := &blockingPicker{
		ready:  make(chan struct{}),
		result: make(chan string, 1),
	}
	s.dialogs = picker
	s.status.Set("Idle status")
	s.openVRMFile()
	<-picker.ready
	p.Frame()

	if s.loading.Get() {
		t.Fatal("loading became true while OS file dialog was still open")
	}
	if strings.Contains(s.status.Get(), "Loading") {
		t.Fatalf("status changed to %q while OS file dialog was still open", s.status.Get())
	}

	// Cancel dialog -> status stays untouched, loading remains false.
	picker.result <- ""
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p.Frame()
		if !s.dialogOpen {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s.loading.Get() || s.status.Get() != "Idle status" {
		t.Fatalf("canceled dialog corrupted state: loading=%v status=%q", s.loading.Get(), s.status.Get())
	}
}
