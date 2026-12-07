// Command viewer is a desktop VRM 0.x / 1.0 / glTF 2.0 avatar viewer built with
// ggui and github.com/ironpark/vrmx/ggvrm.
//
// Pass .vrm/.glb and/or .vrma paths as arguments (e.g. `viewer avatar.vrm dance.vrma`),
// drag-and-drop files onto the window, click "Open .vrm…" or "Open .vrma…", or run
// with no arguments to inspect the built-in procedural VRM 1.0 avatar.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ironpark/ggui"
	"github.com/ironpark/ggui/platform"
	"github.com/ironpark/ggui/ui"
	"github.com/ironpark/ggui/ui/theme"
	"github.com/ironpark/ggui/widget"
	"github.com/ironpark/vrmx"
	"github.com/ironpark/vrmx/ggvrm"
)

const (
	defaultLightYaw   = 34.0
	defaultLightPitch = 44.0
)

var primaryExpressionOrder = []string{
	vrmx.ExpressionHappy,
	vrmx.ExpressionAngry,
	vrmx.ExpressionSad,
	vrmx.ExpressionRelaxed,
	vrmx.ExpressionSurprised,
	vrmx.ExpressionBlink,
	vrmx.ExpressionBlinkLeft,
	vrmx.ExpressionBlinkRight,
	vrmx.ExpressionAa,
	vrmx.ExpressionIh,
	vrmx.ExpressionOu,
	vrmx.ExpressionEe,
	vrmx.ExpressionOh,
	vrmx.ExpressionNeutral,
	vrmx.ExpressionLookUp,
	vrmx.ExpressionLookDown,
	vrmx.ExpressionLookLeft,
	vrmx.ExpressionLookRight,
}

func sortExpressionNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	rank := make(map[string]int, len(primaryExpressionOrder))
	for i, n := range primaryExpressionOrder {
		rank[n] = i
	}
	out := slices.Clone(names)
	slices.SortFunc(out, func(a, b string) int {
		ra, oka := rank[a]
		rb, okb := rank[b]
		switch {
		case oka && okb:
			return ra - rb
		case oka:
			return -1
		case okb:
			return 1
		default:
			if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		}
	})
	return out
}

type exprEntry struct {
	name  string
	value *ggui.StateValue[float64]
}

type meshPartEntry struct {
	info    vrmx.MeshNodeInfo
	visible *ggui.StateValue[bool]
}

type matPartEntry struct {
	index   int
	name    string
	visible *ggui.StateValue[bool]
}

type modelSession struct {
	model     *vrmx.Model
	exprs     []exprEntry
	meshes    []meshPartEntry
	materials []matPartEntry
}

func newModelSession(m *vrmx.Model) *modelSession {
	sess := &modelSession{model: m}
	if m == nil {
		return sess
	}
	if m.Expressions != nil {
		names := sortExpressionNames(m.Expressions.Names())
		sess.exprs = make([]exprEntry, 0, len(names))
		for _, name := range names {
			sess.exprs = append(sess.exprs, exprEntry{
				name:  name,
				value: ggui.State(0.0),
			})
		}
	}
	meshInfos := m.MeshNodes()
	sess.meshes = make([]meshPartEntry, 0, len(meshInfos))
	for _, info := range meshInfos {
		sess.meshes = append(sess.meshes, meshPartEntry{
			info:    info,
			visible: ggui.State(info.Visible),
		})
	}
	mats := m.Materials()
	sess.materials = make([]matPartEntry, 0, len(mats))
	for i, mat := range mats {
		name := ""
		if mat != nil {
			name = mat.Name
		}
		if name == "" {
			name = fmt.Sprintf("Material %d", i)
		}
		sess.materials = append(sess.materials, matPartEntry{
			index:   i,
			name:    name,
			visible: ggui.State(m.MaterialVisible(i)),
		})
	}
	return sess
}

func modelDrawStats(m *vrmx.Model) (triangles, drawCalls, springs int) {
	if m == nil {
		return 0, 0, 0
	}
	dcs := m.DrawCalls()
	drawCalls = len(dcs)
	for _, dc := range dcs {
		triangles += len(dc.Indices) / 3
	}
	if m.SpringBone != nil {
		springs = m.SpringBone.JointCount()
	}
	return triangles, drawCalls, springs
}

func formatInt(n int) string {
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func lightFromAngles(yawDeg, pitchDeg float64) ggvrm.Light {
	l := ggvrm.DefaultLight()
	yaw := yawDeg * math.Pi / 180.0
	pitch := pitchDeg * math.Pi / 180.0
	cosP := math.Cos(pitch)
	l.Direction = vrmx.Vec3{
		X: float32(cosP * math.Sin(yaw)),
		Y: float32(math.Sin(pitch)),
		Z: float32(cosP * math.Cos(yaw)),
	}.Normalize()
	return l
}

// checkerboardWidget renders a crisp subtle transparency checkerboard behind the
// 3D viewport when active. It reads active/dark during Paint for zero relayout.
type checkerboardWidget struct {
	active ggui.Readable[bool]
	dark   ggui.Readable[bool]
	radius float64
}

func (w *checkerboardWidget) Layout(c ggui.Constraints, _ ggui.Env) ggui.Size {
	dw, dh := 320.0, 420.0
	if !math.IsInf(c.MaxW, 1) && c.MaxW > 0 {
		dw = c.MaxW
	}
	if !math.IsInf(c.MaxH, 1) && c.MaxH > 0 {
		dh = c.MaxH
	}
	return c.Constrain(ggui.Sz(dw, dh))
}

func (w *checkerboardWidget) Paint(dst *ggui.Canvas, r ggui.Rect) {
	if dst == nil || r.Size.W <= 0 || r.Size.H <= 0 {
		return
	}
	if w.active != nil && !w.active.Get() {
		return
	}
	isDark := w.dark == nil || w.dark.Get()
	cA := color.NRGBA{R: 46, G: 50, B: 60, A: 255}
	cB := color.NRGBA{R: 35, G: 38, B: 47, A: 255}
	if !isDark {
		cA = color.NRGBA{R: 232, G: 236, B: 243, A: 255}
		cB = color.NRGBA{R: 212, G: 217, B: 226, A: 255}
	}
	draw := func(c *ggui.Canvas) {
		c.FillRect(r, cA)
		const tile = 20.0
		cols := int(math.Ceil(r.Size.W / tile))
		rows := int(math.Ceil(r.Size.H / tile))
		for row := range rows {
			y := r.Origin.Y + float64(row)*tile
			h := min(tile, r.Origin.Y+r.Size.H-y)
			for col := range cols {
				if (row+col)&1 == 0 {
					continue
				}
				x := r.Origin.X + float64(col)*tile
				tw := min(tile, r.Origin.X+r.Size.W-x)
				c.FillRect(ggui.Rct(ggui.Pt(x, y), ggui.Sz(tw, h)), cB)
			}
		}
	}
	if w.radius > 0 {
		dst.ClipRoundRect(r, w.radius, draw)
	} else {
		draw(dst)
	}
}

type loadJobKind uint8

const (
	loadJobModel loadJobKind = iota
	loadJobAnimation
)

type loadJob struct {
	kind loadJobKind
	name string
	path string
	open func() (io.ReadCloser, error)
}

type loadedModelResult struct {
	model *vrmx.Model
	label string
}

type loadedClipResult struct {
	clip  *vrmx.AnimationClip
	label string
}

type viewerState struct {
	dialogs     platform.FilePicker
	dialogOpen  bool
	loadQueue   []loadJob
	loadRunning bool
	session     *ggui.StateValue[*modelSession]
	status      *ggui.StateValue[string]
	loading     *ggui.StateValue[bool]
	statsRev    *ggui.StateValue[int]

	preset      *ggui.StateValue[string] // "face", "bust", or "full"
	idle        *ggui.StateValue[bool]
	lookAt      *ggui.StateValue[bool]
	dark        *ggui.StateValue[bool]
	relaxedPose *ggui.StateValue[bool]
	firstPerson *ggui.StateValue[bool]
	ssaa        *ggui.StateValue[bool]

	bgPreset      *ggui.StateValue[string] // "dark", "light", "green", "checker"
	lightYaw      *ggui.StateValue[float64]
	lightPitch    *ggui.StateValue[float64]
	springEnabled *ggui.StateValue[bool]
	partsTab      *ggui.StateValue[int] // 0: Meshes, 1: Materials

	player       *vrmx.AnimationPlayer
	animClipName *ggui.StateValue[string]
	animActive   *ggui.StateValue[bool]
	animPaused   *ggui.StateValue[bool]
	animLoop     *ggui.StateValue[bool]
	animSpeed    *ggui.StateValue[float64]

	view *ggvrm.ViewWidget
}

func newViewerState(initial *vrmx.Model, status string) *viewerState {
	springOn := true
	if initial != nil && initial.SpringBone != nil {
		springOn = initial.SpringBone.Enabled()
	}
	return &viewerState{
		session:       ggui.State(newModelSession(initial)),
		status:        ggui.State(status),
		loading:       ggui.State(false),
		statsRev:      ggui.State(0),
		preset:        ggui.State("full"),
		idle:          ggui.State(true),
		lookAt:        ggui.State(true),
		dark:          ggui.State(true),
		relaxedPose:   ggui.State(true),
		firstPerson:   ggui.State(false),
		ssaa:          ggui.State(false),
		bgPreset:      ggui.State("dark"),
		lightYaw:      ggui.State(defaultLightYaw),
		lightPitch:    ggui.State(defaultLightPitch),
		springEnabled: ggui.State(springOn),
		partsTab:      ggui.State(0),
		player:        vrmx.NewAnimationPlayer(),
		animClipName:  ggui.State(""),
		animActive:    ggui.State(false),
		animPaused:    ggui.State(false),
		animLoop:      ggui.State(true),
		animSpeed:     ggui.State(1.0),
	}
}

func isVRMAPath(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".vrma")
}

func (s *viewerState) currentModel() *vrmx.Model {
	if sess := ggui.Peek(s.session); sess != nil {
		return sess.model
	}
	return nil
}

func (s *viewerState) bumpStats() {
	s.statsRev.Set(ggui.Peek(s.statsRev) + 1)
}

func (s *viewerState) applyLoadedModel(m *vrmx.Model, status string) {
	if m == nil {
		return
	}
	if m.SpringBone != nil {
		m.SpringBone.SetEnabled(ggui.Peek(s.springEnabled))
	}
	s.session.Set(newModelSession(m))
	s.status.Set(status)
	s.bumpStats()
	ggui.RepaintAll()
}

func (s *viewerState) enqueueLoad(jobs ...loadJob) {
	if len(jobs) == 0 {
		return
	}
	s.loadQueue = append(s.loadQueue, jobs...)
	if !s.loadRunning {
		s.drainLoadQueue()
	}
}

func (s *viewerState) drainLoadQueue() {
	if len(s.loadQueue) == 0 {
		s.loadRunning = false
		s.loading.Set(false)
		return
	}
	job := s.loadQueue[0]
	s.loadQueue = s.loadQueue[1:]
	s.loadRunning = true
	s.loading.Set(true)
	if job.name != "" {
		s.status.Set("Loading " + job.name + " …")
	} else {
		s.status.Set("Loading …")
	}

	switch job.kind {
	case loadJobAnimation:
		ggui.Async(func() (loadedClipResult, error) {
			var (
				clip *vrmx.AnimationClip
				err  error
			)
			if job.path != "" {
				clip, err = vrmx.LoadAnimationFile(job.path)
			} else if job.open != nil {
				rc, openErr := job.open()
				if openErr != nil {
					return loadedClipResult{}, openErr
				}
				clip, err = vrmx.LoadAnimation(rc)
				_ = rc.Close()
			} else {
				return loadedClipResult{}, errors.New("no animation source")
			}
			if err != nil {
				return loadedClipResult{}, err
			}
			label := clip.Name
			if label == "" {
				label = job.name
			}
			return loadedClipResult{clip: clip, label: label}, nil
		}, func(res loadedClipResult, err error) {
			if err != nil {
				s.status.Set("VRMA load failed: " + err.Error())
			} else if res.clip != nil {
				s.playClip(res.clip, res.label)
				s.status.Set("Playing " + res.label)
			}
			s.drainLoadQueue()
		})

	default:
		ggui.Async(func() (loadedModelResult, error) {
			var (
				m   *vrmx.Model
				err error
			)
			if job.path != "" {
				m, err = vrmx.LoadFile(job.path)
			} else if job.open != nil {
				rc, openErr := job.open()
				if openErr != nil {
					return loadedModelResult{}, openErr
				}
				m, err = vrmx.Load(rc)
				_ = rc.Close()
			} else {
				return loadedModelResult{}, errors.New("no model source")
			}
			if err != nil {
				return loadedModelResult{}, err
			}
			return loadedModelResult{model: m, label: job.name}, nil
		}, func(res loadedModelResult, err error) {
			if err != nil {
				s.status.Set("Load failed: " + err.Error())
			} else if res.model != nil {
				s.applyLoadedModel(res.model, "Loaded "+res.label)
			}
			s.drainLoadQueue()
		})
	}
}

func (s *viewerState) loadModelPathAsync(path string) {
	if path == "" {
		return
	}
	s.enqueueLoad(loadJob{
		kind: loadJobModel,
		name: filepath.Base(path),
		path: path,
	})
}

func (s *viewerState) loadAnimationPathAsync(path string) {
	if path == "" {
		return
	}
	s.enqueueLoad(loadJob{
		kind: loadJobAnimation,
		name: filepath.Base(path),
		path: path,
	})
}

func (s *viewerState) playClip(clip *vrmx.AnimationClip, label string) {
	if clip == nil {
		return
	}
	s.player.SetLoop(s.animLoop.Get())
	s.player.SetSpeed(float32(s.animSpeed.Get()))
	s.player.Play(clip)
	s.animClipName.Set(label)
	s.animActive.Set(true)
	s.animPaused.Set(false)
	ggui.RepaintAll()
}

func (s *viewerState) playDemoWave() {
	clip, err := buildDemoWaveClip()
	if err != nil {
		s.status.Set("Demo wave error: " + err.Error())
		return
	}
	s.playClip(clip, "Demo Wave")
	s.status.Set("Playing Demo Wave")
}

func (s *viewerState) togglePlayPause() {
	clip := s.player.Clip()
	if clip == nil {
		s.playDemoWave()
		return
	}
	if !s.player.IsPlaying() {
		s.player.SetLoop(s.animLoop.Get())
		s.player.SetSpeed(float32(s.animSpeed.Get()))
		s.player.Play(clip)
		s.animActive.Set(true)
		s.animPaused.Set(false)
		ggui.RepaintAll()
		return
	}
	if s.animPaused.Get() {
		s.animPaused.Set(false)
		s.player.SetSpeed(float32(s.animSpeed.Get()))
	} else {
		s.animPaused.Set(true)
		s.player.SetSpeed(0)
	}
	ggui.RepaintAll()
}

func (s *viewerState) stopAnimation() {
	s.player.Stop()
	s.player.SetTime(0)
	s.animActive.Set(false)
	s.animPaused.Set(false)
	if m := s.currentModel(); m != nil && m.Humanoid != nil {
		if s.relaxedPose.Get() {
			m.Humanoid.SetRelaxedPose()
		} else {
			m.Humanoid.ResetPose()
		}
	}
	s.status.Set("Animation stopped")
	ggui.RepaintAll()
}

func (s *viewerState) syncPlayerParams() {
	s.player.SetLoop(s.animLoop.Get())
	if s.animPaused.Get() {
		s.player.SetSpeed(0)
	} else {
		s.player.SetSpeed(float32(s.animSpeed.Get()))
	}
}

func (s *viewerState) resetExpressions() {
	sess := ggui.Peek(s.session)
	if sess == nil {
		return
	}
	for _, e := range sess.exprs {
		e.value.Set(0)
	}
	if sess.model != nil && sess.model.Expressions != nil {
		sess.model.Expressions.Reset()
	}
	ggui.RepaintAll()
}

func (s *viewerState) showAllParts() {
	sess := ggui.Peek(s.session)
	if sess == nil || sess.model == nil {
		return
	}
	sess.model.ResetVisibility()
	for _, m := range sess.meshes {
		m.visible.Set(true)
	}
	for _, mat := range sess.materials {
		mat.visible.Set(true)
	}
	sess.model.Update(0)
	s.bumpStats()
	ggui.RepaintAll()
}

func (s *viewerState) resetLight() {
	s.lightYaw.Set(defaultLightYaw)
	s.lightPitch.Set(defaultLightPitch)
	ggui.RepaintAll()
}

func (s *viewerState) resetSpringBone() {
	if m := s.currentModel(); m != nil && m.SpringBone != nil {
		m.SpringBone.Reset()
		m.Update(0)
		ggui.RepaintAll()
	}
}

func (s *viewerState) openVRMFile() {
	if s.dialogs == nil || s.dialogOpen || ggui.Peek(s.loading) {
		return
	}
	dialogs := s.dialogs
	s.dialogOpen = true
	ggui.Async(func() (string, error) {
		return dialogs.OpenFile(platform.FileDialog{
			Title: "Open VRM Avatar",
			Filters: []platform.FileFilter{
				{Name: "VRM / glTF", Extensions: []string{"vrm", "glb"}},
				{Name: "All files"},
			},
		})
	}, func(path string, err error) {
		s.dialogOpen = false
		switch {
		case errors.Is(err, platform.ErrCanceled) || path == "":
			return
		case err != nil:
			s.status.Set("Load failed: " + err.Error())
		default:
			s.loadModelPathAsync(path)
		}
	})
}

func (s *viewerState) openVRMAFile() {
	if s.dialogs == nil || s.dialogOpen || ggui.Peek(s.loading) {
		return
	}
	dialogs := s.dialogs
	s.dialogOpen = true
	ggui.Async(func() (string, error) {
		return dialogs.OpenFile(platform.FileDialog{
			Title: "Open VRMA Animation",
			Filters: []platform.FileFilter{
				{Name: "VRM Animation", Extensions: []string{"vrma", "glb"}},
				{Name: "All files"},
			},
		})
	}, func(path string, err error) {
		s.dialogOpen = false
		switch {
		case errors.Is(err, platform.ErrCanceled) || path == "":
			return
		case err != nil:
			s.status.Set("VRMA load failed: " + err.Error())
		default:
			s.loadAnimationPathAsync(path)
		}
	})
}

func (s *viewerState) onDrop(ev ggui.DropEvent) {
	if len(ev.Files) == 0 {
		return
	}
	jobs := make([]loadJob, 0, len(ev.Files))
	for _, f := range ev.Files {
		if f.Dir {
			continue
		}
		file := f
		name := file.Name
		if name == "" {
			name = file.Path
		}
		kind := loadJobModel
		if isVRMAPath(name) {
			kind = loadJobAnimation
		}
		job := loadJob{
			kind: kind,
			name: filepath.Base(name),
			path: file.Path,
		}
		if job.path == "" {
			job.open = func() (io.ReadCloser, error) {
				return file.Open()
			}
		}
		jobs = append(jobs, job)
	}
	s.enqueueLoad(jobs...)
}

func (s *viewerState) setPreset(mode string) {
	s.preset.Set(mode)
	if s.view != nil {
		switch mode {
		case "face":
			s.view.FaceShot()
		case "bust":
			s.view.BustShot()
		default:
			s.view.FullBody()
		}
		ggui.RepaintAll()
	}
}

func (s *viewerState) resetCamera() {
	if s.view != nil {
		s.view.ResetCamera()
		ggui.RepaintAll()
	}
}

func (s *viewerState) build() ggui.Widget {
	ggui.Effect(func() ggui.Cleanup {
		s.syncPlayerParams()
		return nil
	})

	fpMode := ggui.Derived(func() vrmx.FirstPersonMode {
		if s.firstPerson.Get() {
			return vrmx.FirstPersonModeFirstPerson
		}
		return vrmx.FirstPersonModeThirdPerson
	})

	ssaaVal := ggui.Derived(func() float64 {
		if s.ssaa.Get() {
			return 2.0
		}
		return 1.0
	})

	lightSignal := ggui.Derived(func() ggvrm.Light {
		return lightFromAngles(s.lightYaw.Get(), s.lightPitch.Get())
	})

	bgSignal := ggui.Derived(func() color.Color {
		switch s.bgPreset.Get() {
		case "light":
			return color.NRGBA{R: 235, G: 238, B: 245, A: 255}
		case "green":
			return color.NRGBA{R: 0, G: 177, B: 64, A: 255}
		case "checker":
			return nil
		default:
			return color.NRGBA{R: 22, G: 25, B: 34, A: 255}
		}
	})

	isChecker := ggui.Derived(func() bool {
		return s.bgPreset.Get() == "checker"
	})

	// Rebuild ggvrm.View ONLY when s.session (the loaded model) changes.
	// Every viewer option is bound reactively so toggling options never resets
	// the user's interactive orbit camera.
	vrmView := ggui.Reactive(func() ggui.Widget {
		sess := s.session.Get()
		var m *vrmx.Model
		if sess != nil {
			m = sess.model
		}
		v := ggvrm.View(m).
			Key("vrm-viewport").
			Radius(12).
			BindBackground(bgSignal).
			BindLight(lightSignal).
			BindAutoIdle(s.idle).
			BindLookAtCursor(s.lookAt).
			BindRelaxedPose(s.relaxedPose).
			BindFirstPerson(fpMode).
			BindSupersample(ssaaVal).
			Animation(s.player).
			OnAnimationEnd(func() {
				s.animActive.Set(false)
				s.animPaused.Set(false)
				ggui.RepaintAll()
			}).
			Name("VRM Avatar Viewport")

		switch ggui.Peek(s.preset) {
		case "face":
			v.FaceShot()
		case "bust":
			v.BustShot()
		default:
			v.FullBody()
		}

		if sess != nil {
			for _, e := range sess.exprs {
				sig := e.value
				v.BindExpression(e.name, ggui.Derived(func() float32 {
					return float32(sig.Get())
				}))
			}
		}
		s.view = v
		return v
	})

	statsText := ggui.Derived(func() string {
		sess := s.session.Get()
		_ = s.statsRev.Get()
		_ = s.firstPerson.Get()
		if sess == nil || sess.model == nil {
			return "No model"
		}
		m := sess.model
		tris, draws, springs := modelDrawStats(m)
		text := fmt.Sprintf("%s · %s tris · %d draws · %d springs",
			m.Meta.SpecVersion.String(),
			formatInt(tris),
			draws,
			springs,
		)
		if s.animActive.Get() && !s.animPaused.Get() {
			if name := s.animClipName.Get(); name != "" {
				text += " · ▶ " + name
			}
		}
		return text
	})

	statsOverlay := widget.Align(
		widget.Box(
			widget.Box(
				widget.TextOf(statsText).
					Size(11).
					Color(color.NRGBA{R: 235, G: 240, B: 248, A: 240}),
			).
				Fill(color.NRGBA{R: 15, G: 18, B: 26, A: 185}).
				Border(1, color.NRGBA{R: 255, G: 255, B: 255, A: 30}).
				Radius(999).
				Pad(4, 10),
		).Pad(12),
	).Top().Left()

	viewport := widget.Stack(
		&checkerboardWidget{active: isChecker, dark: s.dark, radius: 12},
		vrmView,
		statsOverlay,
	).Expand()

	metaCard := ggui.Reactive(func() ggui.Widget {
		sess := s.session.Get()
		name := "Untitled Avatar"
		spec := "VRM"
		authors := "—"
		if sess != nil && sess.model != nil {
			m := sess.model
			if m.Meta.Name != "" {
				name = m.Meta.Name
			}
			spec = m.Meta.SpecVersion.String()
			if len(m.Meta.Authors) > 0 {
				authors = strings.Join(m.Meta.Authors, ", ")
			}
		}
		return ui.Card(widget.Column(
			ui.Heading(name),
			ui.Caption(fmt.Sprintf("%s · %s", spec, authors)),
			ui.CaptionOf(s.status),
			widget.Row(
				ui.Button("Open .vrm…", s.openVRMFile).Variant(ui.ButtonOutline).Size(ui.ButtonSmall).BindDisabled(s.loading),
				ui.Button("Open .vrma…", s.openVRMAFile).Variant(ui.ButtonOutline).Size(ui.ButtonSmall).BindDisabled(s.loading),
			).Gap(6),
		).Gap(6).Stretch())
	})

	cameraRow := widget.Row(
		ui.Button("Face", func() { s.setPreset("face") }).Variant(ui.ButtonSecondary).Size(ui.ButtonSmall),
		ui.Button("Bust", func() { s.setPreset("bust") }).Variant(ui.ButtonSecondary).Size(ui.ButtonSmall),
		ui.Button("Full", func() { s.setPreset("full") }).Variant(ui.ButtonSecondary).Size(ui.ButtonSmall),
		ui.Button("Reset", s.resetCamera).Variant(ui.ButtonOutline).Size(ui.ButtonSmall),
	).Gap(6)

	bgPicker := ui.ToggleGroup(s.bgPreset).
		Options([]string{"dark", "light", "green", "checker"}).
		Format(func(v string) string {
			switch v {
			case "light":
				return "Light"
			case "green":
				return "Green"
			case "checker":
				return "Checker"
			default:
				return "Dark"
			}
		}).
		Outline().
		Size(ui.ButtonSmall).
		Name("Viewport background")

	lightYawLabel := ggui.Derived(func() string {
		return fmt.Sprintf("Light Yaw  %.0f°", s.lightYaw.Get())
	})
	lightPitchLabel := ggui.Derived(func() string {
		return fmt.Sprintf("Light Pitch  %.0f°", s.lightPitch.Get())
	})

	lightingSection := widget.Column(
		widget.Row(
			ui.Heading("Lighting & Background"),
			widget.Spacer(),
			ui.Button("Reset", s.resetLight).Variant(ui.ButtonGhost).Size(ui.ButtonSmall),
		).Gap(8),
		ui.CaptionOf(lightYawLabel),
		ui.Slider(s.lightYaw, -180, 180).Step(1).LargeStep(15).Name("Light yaw"),
		ui.CaptionOf(lightPitchLabel),
		ui.Slider(s.lightPitch, -60, 85).Step(1).LargeStep(10).Name("Light pitch"),
		bgPicker,
	).Gap(6).Stretch()

	physicsSection := ggui.Reactive(func() ggui.Widget {
		sess := s.session.Get()
		joints, colliders := 0, 0
		if sess != nil && sess.model != nil && sess.model.SpringBone != nil {
			joints = sess.model.SpringBone.JointCount()
			colliders = sess.model.SpringBone.ColliderCount()
		}
		return widget.Column(
			widget.Row(
				ui.Heading("Physics"),
				widget.Spacer(),
				ui.Button("Reset", s.resetSpringBone).Variant(ui.ButtonGhost).Size(ui.ButtonSmall),
			).Gap(8),
			ui.Switch(s.springEnabled, "SpringBone").OnChange(func(on bool) {
				if m := s.currentModel(); m != nil && m.SpringBone != nil {
					m.SpringBone.SetEnabled(on)
					ggui.RepaintAll()
				}
			}),
			ui.Caption(fmt.Sprintf("%d joints · %d colliders", joints, colliders)),
		).Gap(6).Stretch()
	})

	animSection := ggui.Reactive(func() ggui.Widget {
		clipName := s.animClipName.Get()
		active := s.animActive.Get()
		paused := s.animPaused.Get()
		speed := s.animSpeed.Get()

		playLabel := "Play"
		if active && !paused {
			playLabel = "Pause"
		}
		clipStatus := "No animation loaded"
		if clipName != "" {
			switch {
			case active && paused:
				clipStatus = "Paused: " + clipName
			case active:
				clipStatus = "Playing: " + clipName
			default:
				clipStatus = "Loaded: " + clipName
			}
		}
		return widget.Column(
			ui.Caption(clipStatus),
			widget.Row(
				ui.Button("Demo Wave", s.playDemoWave).Variant(ui.ButtonSecondary).Size(ui.ButtonSmall),
				ui.Button(playLabel, s.togglePlayPause).Variant(ui.ButtonOutline).Size(ui.ButtonSmall),
				ui.Button("Stop", s.stopAnimation).Variant(ui.ButtonGhost).Size(ui.ButtonSmall),
			).Gap(6),
			ui.Switch(s.animLoop, "Loop"),
			ui.Caption(fmt.Sprintf("Speed  %.2f×", speed)),
			ui.Slider(s.animSpeed, 0.25, 2.0).Step(0.05).LargeStep(0.25).Name("Animation speed"),
		).Gap(6).Stretch()
	})

	partsSection := ggui.Reactive(func() ggui.Widget {
		sess := s.session.Get()
		var meshRows []ggui.Widget
		var matRows []ggui.Widget
		if sess != nil && sess.model != nil {
			m := sess.model
			for _, entry := range sess.meshes {
				nodeIdx := entry.info.NodeIndex
				meshRows = append(meshRows, ui.Switch(entry.visible, entry.info.Name).Small().OnChange(func(on bool) {
					m.SetNodeVisible(nodeIdx, on)
					m.Update(0)
					s.bumpStats()
					ggui.RepaintAll()
				}))
			}
			for _, entry := range sess.materials {
				matIdx := entry.index
				matRows = append(matRows, ui.Switch(entry.visible, entry.name).Small().OnChange(func(on bool) {
					m.SetMaterialVisible(matIdx, on)
					m.Update(0)
					s.bumpStats()
					ggui.RepaintAll()
				}))
			}
		}
		if len(meshRows) == 0 {
			meshRows = []ggui.Widget{ui.Caption("No meshes")}
		}
		if len(matRows) == 0 {
			matRows = []ggui.Widget{ui.Caption("No materials")}
		}
		return widget.Column(
			widget.Row(
				ui.Heading("Parts"),
				widget.Spacer(),
				ui.Button("Show all", s.showAllParts).Variant(ui.ButtonGhost).Size(ui.ButtonSmall),
			).Gap(8),
			ui.Tabs(s.partsTab,
				ui.Tab("Meshes", widget.Column(meshRows...).Gap(6).Stretch()),
				ui.Tab("Materials", widget.Column(matRows...).Gap(6).Stretch()),
			).Line(),
		).Gap(6).Stretch()
	})

	expressionsSection := ggui.Reactive(func() ggui.Widget {
		sess := s.session.Get()
		var sliderRows []ggui.Widget
		if sess != nil {
			for _, e := range sess.exprs {
				name := e.name
				sig := e.value
				label := ggui.Derived(func() string {
					return fmt.Sprintf("%s  %.2f", name, sig.Get())
				})
				sliderRows = append(sliderRows, widget.Column(
					ui.CaptionOf(label),
					ui.Slider(sig, 0, 1).Step(0.01).LargeStep(0.1).Name(name),
				).Gap(2).Stretch())
			}
		}
		if len(sliderRows) == 0 {
			sliderRows = []ggui.Widget{ui.Caption("No expressions defined")}
		}
		return widget.Column(
			widget.Row(
				ui.Heading("Expressions"),
				widget.Spacer(),
				ui.Button("Reset", s.resetExpressions).Variant(ui.ButtonGhost).Size(ui.ButtonSmall),
			).Gap(8),
			widget.Column(sliderRows...).Gap(8).Stretch(),
		).Gap(6).Stretch()
	})

	sidebar := widget.Scroll(widget.Column(
		metaCard,
		ui.Divider(),
		ui.Heading("Camera"),
		cameraRow,
		ui.Caption("Drag: orbit · Right/Shift: pan · Wheel: zoom · 1/2/3/R/Space"),
		ui.Divider(),
		ui.Heading("Pose & View"),
		ui.Switch(s.relaxedPose, "Relaxed A-Pose"),
		ui.Switch(s.firstPerson, "First-person").OnChange(func(on bool) {
			if m := s.currentModel(); m != nil {
				if on {
					m.SetFirstPersonMode(vrmx.FirstPersonModeFirstPerson)
				} else {
					m.SetFirstPersonMode(vrmx.FirstPersonModeThirdPerson)
				}
				m.Update(0)
				s.bumpStats()
			}
		}),
		ui.Switch(s.ssaa, "2× SSAA"),
		ui.Switch(s.idle, "Auto-idle"),
		ui.Switch(s.lookAt, "Look at cursor"),
		ui.Switch(s.dark, "Dark theme"),
		ui.Divider(),
		lightingSection,
		ui.Divider(),
		physicsSection,
		ui.Divider(),
		ui.Heading("Animation"),
		animSection,
		ui.Divider(),
		partsSection,
		ui.Divider(),
		expressionsSection,
	).Gap(10).Stretch())

	layout := widget.Row(
		widget.Flex(viewport, 1),
		widget.Box(sidebar).Width(310),
	).Gap(16).Stretch()

	root := widget.Pointer(widget.Box(layout).Pad(16)).OnDrop(s.onDrop)
	return widget.Shortcut(root, ggui.MustChord("space"), s.togglePlayPause).
		Add(ggui.MustChord("r"), s.resetCamera).
		Add(ggui.MustChord("1"), func() { s.setPreset("face") }).
		Add(ggui.MustChord("2"), func() { s.setPreset("bust") }).
		Add(ggui.MustChord("3"), func() { s.setPreset("full") })
}

func main() {
	var (
		initial     *vrmx.Model
		initialClip *vrmx.AnimationClip
		clipLabel   string
	)
	status := "Built-in procedural VRM 1.0 avatar (drop .vrm or .vrma files)"

	for _, arg := range os.Args[1:] {
		if isVRMAPath(arg) {
			clip, err := vrmx.LoadAnimationFile(arg)
			if err != nil {
				log.Printf("failed to load animation %q: %v", arg, err)
				continue
			}
			initialClip = clip
			clipLabel = clip.Name
			if clipLabel == "" {
				clipLabel = filepath.Base(arg)
			}
			continue
		}
		m, err := vrmx.LoadFile(arg)
		if err != nil {
			log.Printf("failed to load %q: %v (falling back to procedural avatar)", arg, err)
		} else {
			initial = m
			status = "Loaded " + filepath.Base(arg)
		}
	}
	if initial == nil {
		var err error
		initial, err = buildProceduralVRM()
		if err != nil {
			log.Fatal(err)
		}
	}

	state := newViewerState(initial, status)
	if initialClip != nil {
		state.playClip(initialClip, clipLabel)
		state.status.Set("Playing " + clipLabel)
	}

	app := ggui.New(ggui.Config{
		Title:         "ggui · VRM Viewer",
		Width:         1080,
		Height:        760,
		Resizable:     true,
		Accessibility: ggui.AccessibilityAlways,
	}, state.build)

	preset := theme.Preset{Base: theme.BaseNeutral, Accent: theme.AccentBlue}
	app.Setup(func() {
		if host, ok := ggui.LookupHost(); ok && host != nil {
			state.dialogs = host.Dialogs()
		}
		theme.Bind(state.dark, preset.Dark(), preset.Light())
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// --- Built-in Procedural VRM 1.0 Avatar & Demo Wave VRMA Builders ---

type procGLB struct {
	bin         []byte
	bufferViews []map[string]any
	accessors   []map[string]any
	images      []map[string]any
	textures    []map[string]any
	samplers    []map[string]any
}

func (b *procGLB) pad4() {
	for len(b.bin)%4 != 0 {
		b.bin = append(b.bin, 0)
	}
}

func (b *procGLB) addView(raw []byte) int {
	b.pad4()
	off := len(b.bin)
	b.bin = append(b.bin, raw...)
	idx := len(b.bufferViews)
	b.bufferViews = append(b.bufferViews, map[string]any{
		"buffer":     0,
		"byteOffset": off,
		"byteLength": len(raw),
	})
	return idx
}

func (b *procGLB) addFloats(vals []float32, typ string, comps int) int {
	raw := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(v))
	}
	bv := b.addView(raw)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": 5126,
		"count":         len(vals) / comps,
		"type":          typ,
	})
	return idx
}

func (b *procGLB) addU16(vals []uint16) int {
	raw := make([]byte, len(vals)*2)
	for i, v := range vals {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	bv := b.addView(raw)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": 5123,
		"count":         len(vals),
		"type":          "SCALAR",
	})
	return idx
}

func (b *procGLB) addU8Vec4(vals []uint8) int {
	bv := b.addView(vals)
	idx := len(b.accessors)
	b.accessors = append(b.accessors, map[string]any{
		"bufferView":    bv,
		"componentType": 5121,
		"count":         len(vals) / 4,
		"type":          "VEC4",
	})
	return idx
}

func (b *procGLB) addSolidTex(c color.RGBA) int {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	bv := b.addView(buf.Bytes())
	imgIdx := len(b.images)
	b.images = append(b.images, map[string]any{"bufferView": bv, "mimeType": "image/png"})
	if len(b.samplers) == 0 {
		b.samplers = append(b.samplers, map[string]any{
			"magFilter": vrmx.FilterLinear,
			"minFilter": vrmx.FilterLinear,
			"wrapS":     vrmx.WrapRepeat,
			"wrapT":     vrmx.WrapRepeat,
		})
	}
	texIdx := len(b.textures)
	b.textures = append(b.textures, map[string]any{"source": imgIdx, "sampler": 0})
	return texIdx
}

func (b *procGLB) encode(root map[string]any) ([]byte, error) {
	b.pad4()
	if len(b.bin) > 0 {
		root["buffers"] = []map[string]any{{"byteLength": len(b.bin)}}
	}
	if len(b.bufferViews) > 0 {
		root["bufferViews"] = b.bufferViews
	}
	if len(b.accessors) > 0 {
		root["accessors"] = b.accessors
	}
	if len(b.images) > 0 {
		root["images"] = b.images
	}
	if len(b.textures) > 0 {
		root["textures"] = b.textures
	}
	if len(b.samplers) > 0 {
		root["samplers"] = b.samplers
	}
	jb, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	for len(jb)%4 != 0 {
		jb = append(jb, 0x20)
	}
	total := 12 + 8 + len(jb)
	if len(b.bin) > 0 {
		total += 8 + len(b.bin)
	}
	out := make([]byte, 0, total)
	out = binary.LittleEndian.AppendUint32(out, 0x46546C67)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(jb)))
	out = binary.LittleEndian.AppendUint32(out, 0x4E4F534A)
	out = append(out, jb...)
	if len(b.bin) > 0 {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(b.bin)))
		out = binary.LittleEndian.AppendUint32(out, 0x004E4942)
		out = append(out, b.bin...)
	}
	return out, nil
}

// buildDemoWaveClip creates a looping procedural VRMA clip that raises and waves
// the avatar's right arm while gently tilting the head and keeping the left arm relaxed.
func buildDemoWaveClip() (*vrmx.AnimationClip, error) {
	g := &procGLB{}
	const deg = math.Pi / 180.0

	times := []float32{0.0, 0.4, 0.8, 1.2, 1.6}
	timeAcc := g.addFloats(times, "SCALAR", 1)

	packQuats := func(qs ...vrmx.Quat) int {
		flat := make([]float32, 0, len(qs)*4)
		for _, q := range qs {
			q = q.Normalize()
			flat = append(flat, q.X, q.Y, q.Z, q.W)
		}
		return g.addFloats(flat, "VEC4", 4)
	}

	// Right arm raised up (-Z lifts -X arm toward +Y) + slight forward reach.
	rUpperBase := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 1, Z: 0}, 18*deg)
	rUpperA := rUpperBase.Mul(vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -50*deg))
	rUpperB := rUpperBase.Mul(vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -60*deg))
	rUpperAcc := packQuats(rUpperA, rUpperB, rUpperA, rUpperB, rUpperA)

	// Right forearm waves back and forth.
	rLowerFwd := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 1, Z: 0}, 20*deg)
	rLowerWaveIn := rLowerFwd.Mul(vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -80*deg))
	rLowerWaveOut := rLowerFwd.Mul(vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -30*deg))
	rLowerAcc := packQuats(rLowerWaveOut, rLowerWaveIn, rLowerWaveOut, rLowerWaveIn, rLowerWaveOut)

	// Left arm held in a relaxed A-pose.
	lUpper := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -65*deg)
	lUpperAcc := packQuats(lUpper, lUpper, lUpper, lUpper, lUpper)
	lLower := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 1, Z: 0}, -10*deg)
	lLowerAcc := packQuats(lLower, lLower, lLower, lLower, lLower)

	// Subtle friendly head tilt + gentle chest sway.
	headA := vrmx.QuatFromEuler(2*deg, 6*deg, 8*deg)
	headB := vrmx.QuatFromEuler(-2*deg, -4*deg, -6*deg)
	headAcc := packQuats(headA, headB, headA, headB, headA)

	chestA := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, 3*deg)
	chestB := vrmx.QuatFromAxisAngle(vrmx.Vec3{X: 0, Y: 0, Z: 1}, -2*deg)
	chestAcc := packQuats(chestA, chestB, chestA, chestB, chestA)

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "ggvrm-demo-wave"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 0.90, 0}, "children": []int{1}},
			{"name": "Spine", "translation": []float32{0, 0.18, 0}, "children": []int{2}},
			{"name": "Chest", "translation": []float32{0, 0.16, 0}, "children": []int{3, 4, 6}},
			{"name": "Head", "translation": []float32{0, 0.32, 0}},
			{"name": "RightUpperArm", "translation": []float32{-0.17, 0.10, 0}, "children": []int{5}},
			{"name": "RightLowerArm", "translation": []float32{-0.24, 0, 0}},
			{"name": "LeftUpperArm", "translation": []float32{0.17, 0.10, 0}, "children": []int{7}},
			{"name": "LeftLowerArm", "translation": []float32{0.24, 0, 0}},
		},
		"animations": []map[string]any{
			{
				"name": "Demo Wave",
				"samplers": []map[string]any{
					{"input": timeAcc, "output": chestAcc, "interpolation": "LINEAR"},
					{"input": timeAcc, "output": headAcc, "interpolation": "LINEAR"},
					{"input": timeAcc, "output": rUpperAcc, "interpolation": "LINEAR"},
					{"input": timeAcc, "output": rLowerAcc, "interpolation": "LINEAR"},
					{"input": timeAcc, "output": lUpperAcc, "interpolation": "LINEAR"},
					{"input": timeAcc, "output": lLowerAcc, "interpolation": "LINEAR"},
				},
				"channels": []map[string]any{
					{"sampler": 0, "target": map[string]any{"node": 2, "path": "rotation"}},
					{"sampler": 1, "target": map[string]any{"node": 3, "path": "rotation"}},
					{"sampler": 2, "target": map[string]any{"node": 4, "path": "rotation"}},
					{"sampler": 3, "target": map[string]any{"node": 5, "path": "rotation"}},
					{"sampler": 4, "target": map[string]any{"node": 6, "path": "rotation"}},
					{"sampler": 5, "target": map[string]any{"node": 7, "path": "rotation"}},
				},
			},
		},
		"extensions": map[string]any{
			"VRMC_vrm_animation": map[string]any{
				"specVersion": "1.0",
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":          map[string]int{"node": 0},
						"spine":         map[string]int{"node": 1},
						"chest":         map[string]int{"node": 2},
						"head":          map[string]int{"node": 3},
						"rightUpperArm": map[string]int{"node": 4},
						"rightLowerArm": map[string]int{"node": 5},
						"leftUpperArm":  map[string]int{"node": 6},
						"leftLowerArm":  map[string]int{"node": 7},
					},
				},
			},
		},
	}

	glbBytes, err := g.encode(root)
	if err != nil {
		return nil, err
	}
	return vrmx.LoadAnimationBytes(glbBytes)
}

func sphereMesh(cx, cy, cz, rx, ry, rz float32, stacks, slices int) (pos, norm, uv []float32, idx []uint16) {
	for i := 0; i <= stacks; i++ {
		v := float64(i) / float64(stacks)
		phi := v * math.Pi
		sinP, cosP := math.Sin(phi), math.Cos(phi)
		for j := 0; j <= slices; j++ {
			u := float64(j) / float64(slices)
			theta := u * 2 * math.Pi
			sinT, cosT := math.Sin(theta), math.Cos(theta)
			nx := float32(sinP * cosT)
			ny := float32(cosP)
			nz := float32(sinP * sinT)
			pos = append(pos, cx+rx*nx, cy+ry*ny, cz+rz*nz)
			norm = append(norm, nx, ny, nz)
			uv = append(uv, float32(u), float32(v))
		}
	}
	stride := slices + 1
	for i := 0; i < stacks; i++ {
		for j := 0; j < slices; j++ {
			a := uint16(i*stride + j)
			b := uint16((i+1)*stride + j)
			c := uint16((i+1)*stride + j + 1)
			d := uint16(i*stride + j + 1)
			idx = append(idx, a, c, b, a, d, c)
		}
	}
	return pos, norm, uv, idx
}

func singleJointWeights(vertCount int, joint uint8) ([]uint8, []float32) {
	j := make([]uint8, vertCount*4)
	w := make([]float32, vertCount*4)
	for i := range vertCount {
		j[i*4] = joint
		w[i*4] = 1
	}
	return j, w
}

func buildProceduralVRM() (*vrmx.Model, error) {
	g := &procGLB{}

	skinTex := g.addSolidTex(color.RGBA{R: 255, G: 218, B: 192, A: 255})
	hairTex := g.addSolidTex(color.RGBA{R: 72, G: 112, B: 210, A: 255})
	eyeTex := g.addSolidTex(color.RGBA{R: 35, G: 48, B: 96, A: 255})
	bodyTex := g.addSolidTex(color.RGBA{R: 238, G: 242, B: 252, A: 255})
	mouthTex := g.addSolidTex(color.RGBA{R: 220, G: 105, B: 115, A: 255})

	// Head sphere skinned to Head joint (3).
	hPos, hNorm, hUV, hIdx := sphereMesh(0, 1.56, 0, 0.145, 0.155, 0.145, 14, 20)
	hJoints, hWeights := singleJointWeights(len(hPos)/3, 3)

	// Hair cap slightly larger and shifted up/back, also skinned to Head (3).
	hairPos, hairNorm, hairUV, hairIdx := sphereMesh(0, 1.60, -0.02, 0.156, 0.155, 0.155, 12, 18)
	hairJoints, hairWeights := singleJointWeights(len(hairPos)/3, 3)

	// Eyes skinned to LeftEye (4) and RightEye (5) with blink / emotion morph targets.
	lePos, leNorm, leUV, leIdx := sphereMesh(0.052, 1.57, 0.132, 0.022, 0.026, 0.014, 8, 12)
	leVerts := len(lePos) / 3
	leJoints, leWeights := singleJointWeights(leVerts, 4)
	leBlink := make([]float32, len(lePos))
	leHappy := make([]float32, len(lePos))
	leAngry := make([]float32, len(lePos))
	leSad := make([]float32, len(lePos))
	leSurp := make([]float32, len(lePos))
	for i := range leVerts {
		dy := lePos[i*3+1] - 1.57
		leBlink[i*3+1] = -dy * 0.88
		leHappy[i*3+1] = -dy*0.45 + 0.008
		leAngry[i*3+1] = -dy*0.35 - 0.006
		leSad[i*3+1] = -dy*0.25 - 0.008
		leSurp[i*3+1] = dy * 0.35
	}

	rePos, reNorm, reUV, reIdx := sphereMesh(-0.052, 1.57, 0.132, 0.022, 0.026, 0.014, 8, 12)
	reVerts := len(rePos) / 3
	reJoints, reWeights := singleJointWeights(reVerts, 5)
	reBlink := make([]float32, len(rePos))
	reHappy := make([]float32, len(rePos))
	reAngry := make([]float32, len(rePos))
	reSad := make([]float32, len(rePos))
	reSurp := make([]float32, len(rePos))
	for i := range reVerts {
		dy := rePos[i*3+1] - 1.57
		reBlink[i*3+1] = -dy * 0.88
		reHappy[i*3+1] = -dy*0.45 + 0.008
		reAngry[i*3+1] = -dy*0.35 - 0.006
		reSad[i*3+1] = -dy*0.25 - 0.008
		reSurp[i*3+1] = dy * 0.35
	}

	// Mouth skinned to Head (3) with aa / happy / sad / surprised morph targets.
	mPos, mNorm, mUV, mIdx := sphereMesh(0, 1.495, 0.135, 0.028, 0.008, 0.010, 6, 10)
	mVerts := len(mPos) / 3
	mJoints, mWeights := singleJointWeights(mVerts, 3)
	mAa := make([]float32, len(mPos))
	mHappy := make([]float32, len(mPos))
	mSad := make([]float32, len(mPos))
	mSurp := make([]float32, len(mPos))
	for i := range mVerts {
		dx := mPos[i*3]
		dy := mPos[i*3+1] - 1.495
		mAa[i*3+1] = dy * 2.2
		mHappy[i*3+1] = float32(math.Abs(float64(dx))) * 0.55
		mSad[i*3+1] = -float32(math.Abs(float64(dx))) * 0.45
		mSurp[i*3+1] = dy * 1.8
		mSurp[i*3] = -dx * 0.35
	}

	// Torso skinned to Chest (2), Hips/Legs skinned to Hips (0).
	tPos, tNorm, tUV, tIdx := sphereMesh(0, 1.18, 0, 0.16, 0.24, 0.11, 12, 16)
	tJoints, tWeights := singleJointWeights(len(tPos)/3, 2)

	lPos, lNorm, lUV, lIdx := sphereMesh(0, 0.50, 0, 0.14, 0.48, 0.10, 10, 14)
	lJoints, lWeights := singleJointWeights(len(lPos)/3, 0)

	// Arms in T-pose along +X (left) and -X (right), skinned to joints 6..9.
	luaPos, luaNorm, luaUV, luaIdx := sphereMesh(0.29, 1.34, 0, 0.13, 0.048, 0.048, 8, 12)
	luaJoints, luaWeights := singleJointWeights(len(luaPos)/3, 6)

	llaPos, llaNorm, llaUV, llaIdx := sphereMesh(0.53, 1.34, 0, 0.13, 0.042, 0.042, 8, 12)
	llaJoints, llaWeights := singleJointWeights(len(llaPos)/3, 7)

	ruaPos, ruaNorm, ruaUV, ruaIdx := sphereMesh(-0.29, 1.34, 0, 0.13, 0.048, 0.048, 8, 12)
	ruaJoints, ruaWeights := singleJointWeights(len(ruaPos)/3, 8)

	rlaPos, rlaNorm, rlaUV, rlaIdx := sphereMesh(-0.53, 1.34, 0, 0.13, 0.042, 0.042, 8, 12)
	rlaJoints, rlaWeights := singleJointWeights(len(rlaPos)/3, 9)

	ibm := func(tx, ty, tz float32) vrmx.Mat4 {
		return vrmx.Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -tx, -ty, -tz, 1}
	}
	var ibms []float32
	for _, m := range []vrmx.Mat4{
		ibm(0, 0.90, 0),          // 0: Hips
		ibm(0, 1.08, 0),          // 1: Spine
		ibm(0, 1.24, 0),          // 2: Chest
		ibm(0, 1.56, 0),          // 3: Head
		ibm(0.052, 1.57, 0.132),  // 4: LeftEye
		ibm(-0.052, 1.57, 0.132), // 5: RightEye
		ibm(0.17, 1.34, 0),       // 6: LeftUpperArm
		ibm(0.41, 1.34, 0),       // 7: LeftLowerArm
		ibm(-0.17, 1.34, 0),      // 8: RightUpperArm
		ibm(-0.41, 1.34, 0),      // 9: RightLowerArm
	} {
		ibms = append(ibms, m[:]...)
	}
	ibmAcc := g.addFloats(ibms, "MAT4", 16)

	addPrim := func(pos, norm, uv []float32, j []uint8, w []float32, idx []uint16, mat int, targets [][]float32) map[string]any {
		p := map[string]any{
			"attributes": map[string]int{
				"POSITION":   g.addFloats(pos, "VEC3", 3),
				"NORMAL":     g.addFloats(norm, "VEC3", 3),
				"TEXCOORD_0": g.addFloats(uv, "VEC2", 2),
				"JOINTS_0":   g.addU8Vec4(j),
				"WEIGHTS_0":  g.addFloats(w, "VEC4", 4),
			},
			"indices":  g.addU16(idx),
			"material": mat,
		}
		if len(targets) > 0 {
			ts := make([]map[string]int, len(targets))
			for i, td := range targets {
				ts[i] = map[string]int{"POSITION": g.addFloats(td, "VEC3", 3)}
			}
			p["targets"] = ts
		}
		return p
	}

	mtoonMat := func(name string, tex int, shade [3]float32, outlineWidth float32, outlineCol [3]float32) map[string]any {
		mtoon := map[string]any{
			"specVersion":                     "1.0",
			"shadeColorFactor":                shade[:],
			"shadeMultiplyTexture":            map[string]any{"index": tex},
			"shadingShiftFactor":              -0.05,
			"shadingToonyFactor":              0.9,
			"parametricRimColorFactor":        []float32{0.18, 0.24, 0.35},
			"parametricRimFresnelPowerFactor": 4.5,
			"parametricRimLiftFactor":         0.08,
			"rimLightingMixFactor":            0.5,
		}
		if outlineWidth > 0 {
			mtoon["outlineWidthMode"] = "worldCoordinates"
			mtoon["outlineWidthFactor"] = outlineWidth
			mtoon["outlineColorFactor"] = outlineCol[:]
			mtoon["outlineLightingMixFactor"] = 0.25
		}
		return map[string]any{
			"name": name,
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor":  []float32{1, 1, 1, 1},
				"baseColorTexture": map[string]any{"index": tex},
			},
			"alphaMode":  "OPAQUE",
			"extensions": map[string]any{"VRMC_materials_mtoon": mtoon},
		}
	}

	root := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "ggui-vrm-example"},
		"scene":  0,
		"scenes": []map[string]any{{"name": "ProceduralAvatar", "nodes": []int{0, 10, 11, 12, 13, 14}}},
		"nodes": []map[string]any{
			{"name": "Hips", "translation": []float32{0, 0.90, 0}, "children": []int{1}},
			{"name": "Spine", "translation": []float32{0, 0.18, 0}, "children": []int{2}},
			{"name": "Chest", "translation": []float32{0, 0.16, 0}, "children": []int{3, 6, 8}},
			{"name": "Head", "translation": []float32{0, 0.32, 0}, "children": []int{4, 5}},
			{"name": "LeftEye", "translation": []float32{0.052, 0.01, 0.132}},
			{"name": "RightEye", "translation": []float32{-0.052, 0.01, 0.132}},
			{"name": "LeftUpperArm", "translation": []float32{0.17, 0.10, 0}, "children": []int{7}},
			{"name": "LeftLowerArm", "translation": []float32{0.24, 0, 0}},
			{"name": "RightUpperArm", "translation": []float32{-0.17, 0.10, 0}, "children": []int{9}},
			{"name": "RightLowerArm", "translation": []float32{-0.24, 0, 0}},
			{"name": "HeadMesh", "mesh": 0, "skin": 0},
			{"name": "LeftEyeMesh", "mesh": 1, "skin": 0},
			{"name": "RightEyeMesh", "mesh": 2, "skin": 0},
			{"name": "MouthMesh", "mesh": 3, "skin": 0},
			{"name": "BodyMesh", "mesh": 4, "skin": 0},
		},
		"meshes": []map[string]any{
			{
				"name": "Head",
				"primitives": []map[string]any{
					addPrim(hPos, hNorm, hUV, hJoints, hWeights, hIdx, 0, nil),
					addPrim(hairPos, hairNorm, hairUV, hairJoints, hairWeights, hairIdx, 1, nil),
				},
			},
			{
				"name": "LeftEye",
				"primitives": []map[string]any{
					addPrim(lePos, leNorm, leUV, leJoints, leWeights, leIdx, 2, [][]float32{leBlink, leHappy, leAngry, leSad, leSurp}),
				},
			},
			{
				"name": "RightEye",
				"primitives": []map[string]any{
					addPrim(rePos, reNorm, reUV, reJoints, reWeights, reIdx, 2, [][]float32{reBlink, reHappy, reAngry, reSad, reSurp}),
				},
			},
			{
				"name": "Mouth",
				"primitives": []map[string]any{
					addPrim(mPos, mNorm, mUV, mJoints, mWeights, mIdx, 4, [][]float32{mAa, mHappy, mSad, mSurp}),
				},
			},
			{
				"name": "Body",
				"primitives": []map[string]any{
					addPrim(tPos, tNorm, tUV, tJoints, tWeights, tIdx, 3, nil),
					addPrim(lPos, lNorm, lUV, lJoints, lWeights, lIdx, 1, nil),
					addPrim(luaPos, luaNorm, luaUV, luaJoints, luaWeights, luaIdx, 3, nil),
					addPrim(llaPos, llaNorm, llaUV, llaJoints, llaWeights, llaIdx, 0, nil),
					addPrim(ruaPos, ruaNorm, ruaUV, ruaJoints, ruaWeights, ruaIdx, 3, nil),
					addPrim(rlaPos, rlaNorm, rlaUV, rlaJoints, rlaWeights, rlaIdx, 0, nil),
				},
			},
		},
		"skins": []map[string]any{
			{"name": "AvatarSkin", "joints": []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, "inverseBindMatrices": ibmAcc},
		},
		"materials": []map[string]any{
			mtoonMat("Skin", skinTex, [3]float32{0.82, 0.72, 0.68}, 0.006, [3]float32{0.18, 0.12, 0.14}),
			mtoonMat("Hair", hairTex, [3]float32{0.58, 0.65, 0.85}, 0.008, [3]float32{0.08, 0.10, 0.22}),
			mtoonMat("Eyes", eyeTex, [3]float32{0.7, 0.75, 0.9}, 0, [3]float32{0, 0, 0}),
			mtoonMat("Outfit", bodyTex, [3]float32{0.72, 0.76, 0.88}, 0.007, [3]float32{0.12, 0.14, 0.22}),
			mtoonMat("Mouth", mouthTex, [3]float32{0.75, 0.4, 0.45}, 0, [3]float32{0, 0, 0}),
		},
		"extensions": map[string]any{
			"VRMC_vrm": map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":    "Procedural VRM Sample",
					"version": "1.0",
					"authors": []string{"ggui"},
				},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":          map[string]int{"node": 0},
						"spine":         map[string]int{"node": 1},
						"chest":         map[string]int{"node": 2},
						"head":          map[string]int{"node": 3},
						"leftEye":       map[string]int{"node": 4},
						"rightEye":      map[string]int{"node": 5},
						"leftUpperArm":  map[string]int{"node": 6},
						"leftLowerArm":  map[string]int{"node": 7},
						"rightUpperArm": map[string]int{"node": 8},
						"rightLowerArm": map[string]int{"node": 9},
					},
				},
				"firstPerson": map[string]any{
					"meshAnnotations": []map[string]any{
						{"node": 10, "type": "thirdPersonOnly"},
						{"node": 11, "type": "thirdPersonOnly"},
						{"node": 12, "type": "thirdPersonOnly"},
						{"node": 13, "type": "thirdPersonOnly"},
						{"node": 14, "type": "both"},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"blink": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 11, "index": 0, "weight": 1.0},
								{"node": 12, "index": 0, "weight": 1.0},
							},
						},
						"happy": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 11, "index": 1, "weight": 1.0},
								{"node": 12, "index": 1, "weight": 1.0},
								{"node": 13, "index": 1, "weight": 1.0},
							},
						},
						"angry": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 11, "index": 2, "weight": 1.0},
								{"node": 12, "index": 2, "weight": 1.0},
							},
						},
						"sad": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 11, "index": 3, "weight": 1.0},
								{"node": 12, "index": 3, "weight": 1.0},
								{"node": 13, "index": 2, "weight": 1.0},
							},
						},
						"surprised": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 11, "index": 4, "weight": 1.0},
								{"node": 12, "index": 4, "weight": 1.0},
								{"node": 13, "index": 3, "weight": 1.0},
							},
						},
						"aa": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 13, "index": 0, "weight": 1.0},
							},
						},
					},
				},
				"lookAt": map[string]any{
					"offsetFromHeadBone":      []float32{0, 0.01, 0.13},
					"type":                    "bone",
					"rangeMapHorizontalInner": map[string]float32{"inputMaxValue": 60, "outputScale": 14},
					"rangeMapHorizontalOuter": map[string]float32{"inputMaxValue": 60, "outputScale": 14},
					"rangeMapVerticalDown":    map[string]float32{"inputMaxValue": 60, "outputScale": 10},
					"rangeMapVerticalUp":      map[string]float32{"inputMaxValue": 60, "outputScale": 10},
				},
			},
		},
	}

	glbBytes, err := g.encode(root)
	if err != nil {
		return nil, err
	}
	return vrmx.LoadBytes(glbBytes)
}
