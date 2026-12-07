package ggvrm

import (
	"image/color"
	"math"
	"reflect"
	"runtime"
	"time"

	"github.com/ironpark/ggui"
	"github.com/ironpark/vrmx"
)

const (
	defaultViewWidth  = 320.0
	defaultViewHeight = 420.0
	orbitSensitivity  = float32(0.008)
)

type cameraPreset uint8

const (
	cameraPresetAuto cameraPreset = iota
	cameraPresetFace
	cameraPresetBust
	cameraPresetFull
	cameraPresetCustom
)

type dragMode uint8

const (
	dragNone dragMode = iota
	dragOrbit
	dragPan
)

type exprBinding struct {
	name   string
	reader ggui.Readable[float32]
}

// viewState is retained across reactive rebuilds via Canvas.Retain.
type viewState struct {
	model         *vrmx.Model
	surf          *surface
	cam           Camera
	camInit       bool
	lastPreset    cameraPreset
	lastCustomCam Camera
	lastTick      time.Time

	rect           ggui.Rect
	orbit          bool
	pan            bool
	zoom           bool
	lookAt         bool
	autoIdle       bool
	supersample    float64
	light          Light
	bg             color.Color
	drag           dragMode
	lastPos        ggui.Point
	hovered        bool
	hoverPos       ggui.Point
	stepped        uint64
	relaxedApplied bool
}

var viewSlot = ggui.NewSlot[*viewState]("ggvrm.view")

// ViewWidget is an interactive 3D VRM viewport widget implementing ggui.Widget,
// ggui.PointerHandler, ggui.DragCapturer, and ggui.TouchDragCapturer.
// Build one with View.
type ViewWidget struct {
	model           *vrmx.Model
	id              any
	name            string
	width           float64
	height          float64
	radius          float64
	bg              color.Color
	bgBind          ggui.Readable[color.Color]
	camPreset       cameraPreset
	customCam       Camera
	light           Light
	lightBind       ggui.Readable[Light]
	orbit           bool
	pan             bool
	zoom            bool
	lookAt          bool
	lookAtBind      ggui.Readable[bool]
	autoIdle        bool
	autoIdleBind    ggui.Readable[bool]
	fps             int
	playing         bool
	playingBind     ggui.Readable[bool]
	firstPerson     vrmx.FirstPersonMode
	hasFirstPerson  bool
	firstPersonBind ggui.Readable[vrmx.FirstPersonMode]
	relaxedPose     bool
	relaxedPoseBind ggui.Readable[bool]
	supersample     float64
	supersampleBind ggui.Readable[float64]
	player          *vrmx.AnimationPlayer
	onAnimEnd       func()
	exprBinds       []exprBinding

	env   ggui.Env
	state *viewState
}

var (
	_ ggui.Widget            = (*ViewWidget)(nil)
	_ ggui.PointerHandler    = (*ViewWidget)(nil)
	_ ggui.DragCapturer      = (*ViewWidget)(nil)
	_ ggui.TouchDragCapturer = (*ViewWidget)(nil)
	_ ggui.Identified        = (*ViewWidget)(nil)
)

// View creates an interactive 3D VRM viewer widget for model.
// A nil model lays out cleanly and paints only its background (if any).
func View(model *vrmx.Model) *ViewWidget {
	return &ViewWidget{
		model:       model,
		light:       DefaultLight(),
		orbit:       true,
		pan:         true,
		zoom:        true,
		autoIdle:    true,
		fps:         60,
		playing:     true,
		supersample: 1.0,
	}
}

// Size fixes both the logical width and height of the viewport.
func (w *ViewWidget) Size(width, height float64) *ViewWidget {
	w.width, w.height = width, height
	return w
}

// Width fixes the logical width of the viewport.
func (w *ViewWidget) Width(v float64) *ViewWidget {
	w.width = v
	return w
}

// Height fixes the logical height of the viewport.
func (w *ViewWidget) Height(v float64) *ViewWidget {
	w.height = v
	return w
}

// Radius sets the corner radius (in logical pixels) used to clip the viewport.
func (w *ViewWidget) Radius(r float64) *ViewWidget {
	if r < 0 || math.IsNaN(r) || math.IsInf(r, 0) {
		r = 0
	}
	w.radius = r
	return w
}

// Background sets the viewport background fill color, clearing any
// BindBackground reader. Nil (default) leaves the viewport background
// transparent so the avatar composites over content behind it.
// Supports ggui.EnvColor values resolved during Paint.
func (w *ViewWidget) Background(c color.Color) *ViewWidget {
	w.bg = c
	w.bgBind = nil
	return w
}

// BindBackground reactively controls the viewport background fill color during
// Paint without causing Layout re-measurement. Returning nil renders a
// transparent background. Supports ggui.EnvColor values resolved during Paint.
func (w *ViewWidget) BindBackground(r ggui.Readable[color.Color]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindBackground requires a non-nil reader")
	}
	w.bgBind = r
	return w
}

// Camera sets an explicit camera configuration for the viewport.
func (w *ViewWidget) Camera(cam Camera) *ViewWidget {
	w.camPreset = cameraPresetCustom
	w.customCam = cam
	if w.state != nil {
		w.state.cam = cam
		w.state.camInit = true
		w.state.lastPreset = cameraPresetCustom
		w.state.lastCustomCam = cam
	}
	return w
}

// FaceShot configures the camera to frame tightly around the avatar's head and face.
func (w *ViewWidget) FaceShot() *ViewWidget {
	w.camPreset = cameraPresetFace
	if w.state != nil {
		w.state.cam = FaceShot(w.model)
		w.state.camInit = true
		w.state.lastPreset = cameraPresetFace
	}
	return w
}

// BustShot configures the camera to frame the avatar's head and upper chest.
func (w *ViewWidget) BustShot() *ViewWidget {
	w.camPreset = cameraPresetBust
	if w.state != nil {
		w.state.cam = BustShot(w.model)
		w.state.camInit = true
		w.state.lastPreset = cameraPresetBust
	}
	return w
}

// FullBody configures the camera to frame the avatar's full bounding box.
func (w *ViewWidget) FullBody() *ViewWidget {
	w.camPreset = cameraPresetFull
	if w.state != nil {
		w.state.cam = FrameModelAspect(w.model, w.viewportAspect())
		w.state.camInit = true
		w.state.lastPreset = cameraPresetFull
	}
	return w
}

// SetModel replaces the displayed model and immediately releases GPU texture
// resources belonging to the previous model.
func (w *ViewWidget) SetModel(model *vrmx.Model) *ViewWidget {
	if w.model == model {
		return w
	}
	w.model = model
	if w.state != nil {
		if w.state.surf != nil {
			if model == nil {
				w.state.surf.release()
				w.state.surf = nil
			} else {
				w.state.surf.freeTextures()
			}
		}
		w.state.model = model
		w.state.camInit = false
		w.state.relaxedApplied = false
		w.state.lastTick = time.Time{}
	}
	return w
}

// Release explicitly disposes GPU render target and texture resources owned by
// this viewport without waiting for garbage collection.
func (w *ViewWidget) Release() {
	if w == nil || w.state == nil || w.state.surf == nil {
		return
	}
	w.state.surf.release()
	w.state.surf = nil
}

// ResetCamera snaps the active interactive camera back to the widget's configured
// preset or explicit Camera.
func (w *ViewWidget) ResetCamera() *ViewWidget {
	if w.state != nil {
		w.state.cam = w.resolveCamera()
		w.state.camInit = true
		w.state.lastPreset = w.camPreset
		w.state.lastCustomCam = w.customCam
	}
	return w
}

// ActiveCamera returns the current interactive camera state (reflecting any
// user orbit, pan, or zoom), or the resolved preset camera before first paint.
func (w *ViewWidget) ActiveCamera() Camera {
	if w.state != nil && w.state.camInit {
		return w.state.cam
	}
	return w.resolveCamera()
}

// Light sets the directional key light and ambient fill for MToon shading,
// clearing any BindLight reader.
func (w *ViewWidget) Light(light Light) *ViewWidget {
	w.light = light
	w.lightBind = nil
	return w
}

// BindLight reactively controls the directional key light and ambient fill
// during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindLight(r ggui.Readable[Light]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindLight requires a non-nil reader")
	}
	w.lightBind = r
	return w
}

// Orbit enables or disables left-drag turntable camera orbiting (default true).
func (w *ViewWidget) Orbit(on bool) *ViewWidget {
	w.orbit = on
	return w
}

// Pan enables or disables right-drag and Shift+left-drag camera panning (default true).
func (w *ViewWidget) Pan(on bool) *ViewWidget {
	w.pan = on
	return w
}

// Zoom enables or disables scroll-wheel camera zooming (default true).
func (w *ViewWidget) Zoom(on bool) *ViewWidget {
	w.zoom = on
	return w
}

// LookAtCursor enables or disables eye gaze tracking toward the hovered pointer
// position (default false), clearing any BindLookAtCursor reader.
func (w *ViewWidget) LookAtCursor(on bool) *ViewWidget {
	w.lookAt = on
	w.lookAtBind = nil
	return w
}

// BindLookAtCursor reactively controls eye gaze tracking toward the hovered
// pointer position during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindLookAtCursor(r ggui.Readable[bool]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindLookAtCursor requires a non-nil reader")
	}
	w.lookAtBind = r
	return w
}

// AutoIdle enables or disables procedural breathing, head sway, and blinking
// via model.Idle when no AnimationPlayer clip is playing (default true),
// clearing any BindAutoIdle reader.
func (w *ViewWidget) AutoIdle(on bool) *ViewWidget {
	w.autoIdle = on
	w.autoIdleBind = nil
	return w
}

// BindAutoIdle reactively controls procedural idle animation during Paint
// without causing Layout re-measurement.
func (w *ViewWidget) BindAutoIdle(r ggui.Readable[bool]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindAutoIdle requires a non-nil reader")
	}
	w.autoIdleBind = r
	return w
}

// FPS sets the target animation pacing in frames per second (default 60).
func (w *ViewWidget) FPS(fps int) *ViewWidget {
	if fps <= 0 {
		fps = 60
	}
	w.fps = fps
	return w
}

// Playing enables or disables animation stepping and frame pacing (default true),
// clearing any BindPlaying reader.
func (w *ViewWidget) Playing(on bool) *ViewWidget {
	w.playing = on
	w.playingBind = nil
	return w
}

// BindPlaying reactively controls whether the viewport is playing during Paint
// without causing Layout re-measurement.
func (w *ViewWidget) BindPlaying(r ggui.Readable[bool]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindPlaying requires a non-nil reader")
	}
	w.playingBind = r
	return w
}

// FirstPerson sets the VR first-person mesh visibility mode (default
// vrmx.FirstPersonModeThirdPerson), clearing any BindFirstPerson reader.
func (w *ViewWidget) FirstPerson(mode vrmx.FirstPersonMode) *ViewWidget {
	w.firstPerson = mode
	w.hasFirstPerson = true
	w.firstPersonBind = nil
	return w
}

// BindFirstPerson reactively controls the VR first-person mesh visibility mode
// during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindFirstPerson(r ggui.Readable[vrmx.FirstPersonMode]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindFirstPerson requires a non-nil reader")
	}
	w.firstPersonBind = r
	return w
}

// RelaxedPose enables or disables the natural standing A-pose via
// model.Humanoid.SetRelaxedPose() whenever no AnimationPlayer clip is playing,
// clearing any BindRelaxedPose reader.
func (w *ViewWidget) RelaxedPose(on bool) *ViewWidget {
	w.relaxedPose = on
	w.relaxedPoseBind = nil
	return w
}

// BindRelaxedPose reactively controls whether the relaxed standing A-pose is
// applied during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindRelaxedPose(r ggui.Readable[bool]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindRelaxedPose requires a non-nil reader")
	}
	w.relaxedPoseBind = r
	return w
}

// Supersample sets the offscreen render supersampling factor (default 1.0,
// clamped to [1.0, 2.0]), clearing any BindSupersample reader. Factors above 1
// render to a larger offscreen buffer and downsample during compositing for
// SSAA anti-aliasing.
func (w *ViewWidget) Supersample(factor float64) *ViewWidget {
	w.supersample = clampSupersample(factor)
	w.supersampleBind = nil
	return w
}

// BindSupersample reactively controls the offscreen render supersampling factor
// (clamped to [1.0, 2.0]) during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindSupersample(r ggui.Readable[float64]) *ViewWidget {
	if isNilReadable(r) {
		panic("vrm: View.BindSupersample requires a non-nil reader")
	}
	w.supersampleBind = r
	return w
}

func clampSupersample(factor float64) float64 {
	if math.IsNaN(factor) || math.IsInf(factor, 0) || factor < 1.0 {
		return 1.0
	}
	if factor > 2.0 {
		return 2.0
	}
	return factor
}

// Animation attaches a vrmx.AnimationPlayer to drive VRMA or glTF animations.
func (w *ViewWidget) Animation(player *vrmx.AnimationPlayer) *ViewWidget {
	w.player = player
	return w
}

// OnAnimationEnd registers a callback invoked on the UI thread when a
// non-looping AnimationPlayer clip finishes playback.
func (w *ViewWidget) OnAnimationEnd(fn func()) *ViewWidget {
	w.onAnimEnd = fn
	return w
}

// BindExpression reactively drives the named VRM expression weight from weight
// during Paint without causing Layout re-measurement.
func (w *ViewWidget) BindExpression(name string, weight ggui.Readable[float32]) *ViewWidget {
	if isNilReadable(weight) {
		panic("vrm: View.BindExpression requires a non-nil reader")
	}
	for i := range w.exprBinds {
		if w.exprBinds[i].name == name {
			w.exprBinds[i].reader = weight
			return w
		}
	}
	w.exprBinds = append(w.exprBinds, exprBinding{name: name, reader: weight})
	return w
}

// Name sets the accessible label for the viewport, emitting a ggui.RoleImage
// semantic leaf node when non-empty.
func (w *ViewWidget) Name(label string) *ViewWidget {
	w.name = label
	return w
}

// Key assigns an explicit retention key so GPU surface, camera, and animation
// state follow the widget across rebuilds even when its layout Rect moves.
func (w *ViewWidget) Key(k any) *ViewWidget {
	w.id = k
	return w
}

// HitID implements ggui.Identified.
func (w *ViewWidget) HitID() any { return w.id }

// CaptureDrag implements ggui.DragCapturer.
func (w *ViewWidget) CaptureDrag() bool { return w.orbit || w.pan }

// CaptureTouchDrag implements ggui.TouchDragCapturer.
func (w *ViewWidget) CaptureTouchDrag() bool { return w.orbit || w.pan }

// Layout implements ggui.Widget. It reads only explicit dimensions and
// constraints; bound expressions and playing state are read during Paint so
// animation and expression updates cause zero relayout.
func (w *ViewWidget) Layout(c ggui.Constraints, env ggui.Env) ggui.Size {
	w.env = env

	dw := w.width
	if dw <= 0 {
		if !math.IsInf(c.MaxW, 1) && c.MaxW > 0 {
			dw = c.MaxW
		} else {
			dw = defaultViewWidth
		}
	}
	dh := w.height
	if dh <= 0 {
		if !math.IsInf(c.MaxH, 1) && c.MaxH > 0 {
			dh = c.MaxH
		} else {
			dh = defaultViewHeight
		}
	}
	return c.Constrain(ggui.Sz(dw, dh))
}

// Paint implements ggui.Widget.
func (w *ViewWidget) Paint(dst *ggui.Canvas, r ggui.Rect) {
	if dst != nil && w.name != "" {
		dst.Leaf(r, ggui.SemanticsNode{Role: ggui.RoleImage, Name: w.name})
	}
	if r.Size.W <= 0 || r.Size.H <= 0 ||
		math.IsNaN(r.Origin.X+r.Origin.Y+r.Size.W+r.Size.H) ||
		math.IsInf(r.Origin.X+r.Origin.Y+r.Size.W+r.Size.H, 0) {
		return
	}

	lookAt := w.lookAt
	if w.lookAtBind != nil {
		lookAt = w.lookAtBind.Get()
	}

	st := w.retainState(dst, r)
	prevLookAt := st.lookAt
	st.rect = r
	st.orbit = w.orbit
	st.pan = w.pan
	st.zoom = w.zoom
	st.lookAt = lookAt
	st.model = w.model

	if dst != nil {
		if w.orbit || w.pan || w.zoom || lookAt {
			dst.HitPointer(r, w)
		}
		if w.orbit || w.pan {
			dst.HitCursor(r, ggui.CursorShapeMove)
		}
	}

	rawBg := w.bg
	if w.bgBind != nil {
		rawBg = w.bgBind.Get()
	}
	bg := resolveColor(rawBg, w.env)
	st.bg = bg
	if w.model == nil {
		if bg != nil && dst != nil {
			if w.radius > 0 {
				dst.FillRoundRect(r, w.radius, bg)
			} else {
				dst.FillRect(r, bg)
			}
		}
		return
	}

	// Offscreen pause: reset clock anchor, avoid waking the frame clock, and
	// skip stepping/rendering while preserving retained state.
	frameNow := ggui.FrameTime()
	if dst != nil && dst.Visible(r).Empty() {
		st.lastTick = time.Time{}
		return
	}

	playing := w.playing
	if w.playingBind != nil {
		playing = w.playingBind.Get()
	}

	fps := w.fps
	if fps <= 0 {
		fps = 60
	}
	step := time.Second / time.Duration(fps)

	var dt float32
	if playing {
		if st.lastTick.IsZero() {
			st.lastTick = frameNow
		} else {
			elapsed := frameNow.Sub(st.lastTick)
			if elapsed < 0 {
				st.lastTick = frameNow
			} else if elapsed >= step {
				dtSec := elapsed.Seconds()
				if dtSec > 0.1 {
					dtSec = 0.1
				}
				dt = float32(dtSec)
				st.stepped++
				st.lastTick = frameNow
			}
		}
		ggui.Paced(step)
	} else {
		st.lastTick = time.Time{}
	}

	relaxed := w.relaxedPose
	if w.relaxedPoseBind != nil {
		relaxed = w.relaxedPoseBind.Get()
	}
	// Apply or clear relaxed pose only on transitions so external/user poses
	// and layered VRMA/idle poses are never destructively overwritten every frame.
	if relaxed && !st.relaxedApplied {
		if w.model.Humanoid != nil {
			w.model.Humanoid.SetRelaxedPose()
		}
		st.relaxedApplied = true
	} else if !relaxed && st.relaxedApplied {
		if w.model.Humanoid != nil {
			w.model.Humanoid.ResetPose()
		}
		st.relaxedApplied = false
	}

	autoIdle := w.autoIdle
	if w.autoIdleBind != nil {
		autoIdle = w.autoIdleBind.Get()
	}
	st.autoIdle = autoIdle

	animActive := w.player != nil && w.player.IsPlaying()
	if animActive {
		w.model.SetAutoIdle(false)
		if playing && dt > 0 {
			w.player.Update(w.model, dt)
			if !w.player.IsPlaying() {
				// Non-looping clip completed: clear animation overrides and
				// cleanly resume idle/relaxed pose.
				w.player.Stop()
				animActive = false
				w.model.SetAutoIdle(autoIdle)
				if w.onAnimEnd != nil {
					cb := w.onAnimEnd
					if host, ok := ggui.LookupHost(); ok && host != nil {
						host.Post(cb)
					} else {
						cb()
					}
				}
			}
		}
	} else {
		w.model.SetAutoIdle(autoIdle)
	}

	if w.firstPersonBind != nil {
		w.model.SetFirstPersonMode(w.firstPersonBind.Get())
	} else if w.hasFirstPerson {
		w.model.SetFirstPersonMode(w.firstPerson)
	}

	for _, b := range w.exprBinds {
		if w.model.Expressions != nil {
			w.model.Expressions.SetValue(b.name, b.reader.Get())
		}
	}

	if lookAt && st.hovered && w.model.LookAt != nil {
		w.updateLookAtFromPoint(st, st.hoverPos)
	} else if !lookAt && prevLookAt && w.model.LookAt != nil {
		w.model.LookAt.ClearTarget()
	}

	w.model.Update(dt)

	light := w.light
	if w.lightBind != nil {
		light = w.lightBind.Get()
	}
	st.light = light

	ss := w.supersample
	if w.supersampleBind != nil {
		ss = w.supersampleBind.Get()
	}
	ss = clampSupersample(ss)
	st.supersample = ss

	// Headless probes without RenderTo still run layout, input, animation,
	// expressions, and semantics above while skipping GPU surface allocation.
	if dst == nil || dst.Image == nil {
		return
	}

	pw, ph := surfacePixelSize(r.Size, dst.Scale()*ss)
	if pw <= 0 || ph <= 0 {
		return
	}
	if st.surf == nil {
		st.surf = newSurface()
	}
	img := st.surf.render(w.model, st.cam, light, pw, ph, bg)
	if img != nil {
		dst.DrawImage(img, r, ggui.ImageOptions{
			Fit:    ggui.FitFill,
			Radius: w.radius,
		})
	}
	runtime.KeepAlive(st)
}

// HandlePointer implements ggui.PointerHandler for orbit, pan, zoom, and eye look-at.
func (w *ViewWidget) HandlePointer(ev ggui.PointerEvent) bool {
	st := w.state
	if st == nil {
		return false
	}

	switch ev.Kind {
	case ggui.PointerDown:
		switch ev.Button {
		case ggui.MouseButtonLeft:
			if ev.Mods.Shift && st.pan {
				st.drag = dragPan
				st.lastPos = ev.Pos
				return true
			}
			if st.orbit {
				st.drag = dragOrbit
				st.lastPos = ev.Pos
				return true
			}
			if st.pan {
				st.drag = dragPan
				st.lastPos = ev.Pos
				return true
			}
		case ggui.MouseButtonRight, ggui.MouseButtonMiddle:
			if st.pan {
				st.drag = dragPan
				st.lastPos = ev.Pos
				return true
			}
		}
		return false

	case ggui.PointerDrag:
		if st.drag == dragNone {
			return false
		}
		dx := float32(ev.Pos.X - st.lastPos.X)
		dy := float32(ev.Pos.Y - st.lastPos.Y)
		st.lastPos = ev.Pos
		switch st.drag {
		case dragOrbit:
			st.cam.Orbit(dx*orbitSensitivity, dy*orbitSensitivity)
		case dragPan:
			h := float32(max(st.rect.Size.H, 1))
			st.cam.Pan((dx/h)*2.0, (dy/h)*2.0)
		}
		return true

	case ggui.PointerUp:
		if st.drag != dragNone {
			st.drag = dragNone
			return true
		}
		return false

	case ggui.PointerScroll:
		if !st.zoom {
			return false
		}
		var delta float64
		if ev.ScrollPixels {
			delta = ev.Scroll.Y / 100.0
		} else {
			delta = ev.Scroll.Y
		}
		if delta == 0 {
			return false
		}
		factor := float32(math.Pow(0.9, delta))
		st.cam.Zoom(factor)
		return true

	case ggui.PointerEnter, ggui.PointerMove:
		if ev.Inner {
			return false
		}
		st.hovered = true
		st.hoverPos = ev.Pos
		if st.lookAt && st.model != nil && st.model.LookAt != nil {
			w.updateLookAtFromPoint(st, ev.Pos)
			return true
		}
		return st.orbit || st.pan || st.zoom

	case ggui.PointerExit:
		st.hovered = false
		if st.lookAt && st.model != nil && st.model.LookAt != nil {
			st.model.LookAt.ClearTarget()
		}
		return true
	}

	return false
}

func (w *ViewWidget) updateLookAtFromPoint(st *viewState, pos ggui.Point) {
	if st.rect.Size.W <= 0 || st.rect.Size.H <= 0 || st.model == nil || st.model.LookAt == nil {
		return
	}
	nx := float32((pos.X-st.rect.Origin.X)/st.rect.Size.W*2.0 - 1.0)
	ny := float32(1.0 - (pos.Y-st.rect.Origin.Y)/st.rect.Size.H*2.0)
	aspect := float32(st.rect.Size.W / st.rect.Size.H)
	st.model.LookAt.SetTarget(st.cam.LookAtWorldPoint(nx, ny, aspect))
}

func (w *ViewWidget) retainState(dst *ggui.Canvas, r ggui.Rect) *viewState {
	anchor := ggui.Anchor{Rect: r, ID: w.id}
	if w.state == nil {
		if prev, ok := dst.Retained(anchor, viewSlot); ok && prev != nil {
			if prev.model == w.model {
				w.state = prev
			} else {
				// Release the replaced model's GPU surface immediately rather
				// than waiting for garbage collection.
				if prev.surf != nil {
					prev.surf.release()
					prev.surf = nil
				}
				w.state = &viewState{model: w.model}
			}
		} else {
			w.state = &viewState{model: w.model}
		}
	}
	st := w.state
	st.rect = r
	if !st.camInit {
		st.cam = w.resolveCamera()
		st.camInit = true
		st.lastPreset = w.camPreset
		st.lastCustomCam = w.customCam
	} else if st.lastPreset != w.camPreset || (w.camPreset == cameraPresetCustom && st.lastCustomCam != w.customCam) {
		st.cam = w.resolveCamera()
		st.lastPreset = w.camPreset
		st.lastCustomCam = w.customCam
	}
	dst.Retain(anchor, viewSlot, st)
	return st
}

func (w *ViewWidget) viewportAspect() float32 {
	if w.state != nil && w.state.rect.Size.W > 0 && w.state.rect.Size.H > 0 {
		return float32(w.state.rect.Size.W / w.state.rect.Size.H)
	}
	if w.width > 0 && w.height > 0 {
		return float32(w.width / w.height)
	}
	return 1.0
}

func (w *ViewWidget) resolveCamera() Camera {
	switch w.camPreset {
	case cameraPresetFace:
		return FaceShot(w.model)
	case cameraPresetBust:
		return BustShot(w.model)
	case cameraPresetFull:
		return FrameModelAspect(w.model, w.viewportAspect())
	case cameraPresetCustom:
		return w.customCam
	default:
		return FrameModelAspect(w.model, w.viewportAspect())
	}
}

func resolveColor(c color.Color, env ggui.Env) color.Color {
	if c == nil {
		return nil
	}
	if ec, ok := c.(ggui.EnvColor); ok {
		return ec.Resolve(env)
	}
	return c
}

func isNilReadable[T any](r ggui.Readable[T]) bool {
	if r == nil {
		return true
	}
	v := reflect.ValueOf(r)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}
