package vrmx

import "math"

// IdleController drives subtle procedural life-like idle motion:
// natural random blinking, gentle chest/spine breathing, and subtle head sway.
type IdleController struct {
	EnableBlink     bool
	EnableBreathing bool
	EnableHeadSway  bool

	// Blink configuration (seconds)
	BlinkIntervalMin float32
	BlinkIntervalMax float32
	BlinkDuration    float32

	// Breathing configuration
	BreathSpeed     float32 // radians per second
	BreathAmplitude float32 // pitch amplitude in radians

	// Head sway configuration
	HeadSwaySpeed     float32 // radians per second
	HeadSwayAmplitude float32 // angle amplitude in radians

	elapsed      float32
	blinkTimer   float32
	nextBlink    float32
	blinkElapsed float32
	blinking     bool
	rngState     uint64
	lastModel    *Model
}

// NewIdleController returns an IdleController with natural default timings.
func NewIdleController() *IdleController {
	ic := &IdleController{
		EnableBlink:       true,
		EnableBreathing:   true,
		EnableHeadSway:    true,
		BlinkIntervalMin:  2.2,
		BlinkIntervalMax:  5.5,
		BlinkDuration:     0.18,
		BreathSpeed:       1.4,
		BreathAmplitude:   0.025,
		HeadSwaySpeed:     0.55,
		HeadSwayAmplitude: 0.035,
		rngState:          0x9e3779b97f4a7c15,
	}
	ic.nextBlink = ic.sampleBlinkInterval()
	return ic
}

// SetSeed sets the PRNG seed for blink interval variation.
func (ic *IdleController) SetSeed(seed uint64) {
	if ic == nil {
		return
	}
	if seed == 0 {
		seed = 1
	}
	ic.rngState = seed
	ic.nextBlink = ic.sampleBlinkInterval()
}

// Reset resets all internal timers back to t=0 and clears idle weights and bone offsets
// on the last updated model.
func (ic *IdleController) Reset() {
	if ic == nil {
		return
	}
	ic.elapsed = 0
	ic.blinkTimer = 0
	ic.blinkElapsed = 0
	ic.blinking = false
	ic.nextBlink = ic.sampleBlinkInterval()
	if ic.lastModel != nil {
		ic.lastModel.Expressions.clearIdleValues()
		ic.lastModel.Humanoid.clearIdleOffsets()
		ic.lastModel = nil
	}
}

// Update advances procedural idle timers by dt seconds and applies blinking,
// breathing, and head sway as layered idle overrides so they compose cleanly
// with user poses (e.g. SetRelaxedPose), manual expressions, and AnimationPlayer.
func (ic *IdleController) Update(model *Model, dt float32) {
	if ic == nil || model == nil || dt <= 0 {
		return
	}
	ic.lastModel = model
	if dt > 0.1 {
		dt = 0.1
	}
	ic.elapsed += dt

	// 1. Natural random blink cycle (written to idle expression layer)
	if model.Expressions != nil {
		if ic.EnableBlink {
			blinkWeight := float32(0)
			if ic.blinking {
				ic.blinkElapsed += dt
				dur := ic.BlinkDuration
				if dur < 0.02 {
					dur = 0.02
				}
				if ic.blinkElapsed >= dur {
					ic.blinking = false
					ic.blinkElapsed = 0
					ic.blinkTimer = 0
					ic.nextBlink = ic.sampleBlinkInterval()
					blinkWeight = 0
				} else {
					// Smooth close-and-open sine arch
					p := ic.blinkElapsed / dur
					blinkWeight = float32(math.Sin(float64(p) * math.Pi))
				}
			} else {
				if ic.BlinkIntervalMax > 0 && ic.nextBlink > ic.BlinkIntervalMax {
					ic.nextBlink = ic.sampleBlinkInterval()
				}
				ic.blinkTimer += dt
				if ic.blinkTimer >= ic.nextBlink {
					ic.blinking = true
					ic.blinkElapsed = 0
				}
			}
			if model.Expressions.Has(ExpressionBlink) {
				model.Expressions.setIdleValue(ExpressionBlink, blinkWeight)
			} else {
				if model.Expressions.Has(ExpressionBlinkLeft) {
					model.Expressions.setIdleValue(ExpressionBlinkLeft, blinkWeight)
				}
				if model.Expressions.Has(ExpressionBlinkRight) {
					model.Expressions.setIdleValue(ExpressionBlinkRight, blinkWeight)
				}
			}
		} else {
			model.Expressions.setIdleValue(ExpressionBlink, 0)
			model.Expressions.setIdleValue(ExpressionBlinkLeft, 0)
			model.Expressions.setIdleValue(ExpressionBlinkRight, 0)
		}
	}

	if model.Humanoid == nil {
		return
	}

	// 2. Gentle chest/spine breathing (additive bone offsets)
	if ic.EnableBreathing {
		breath := float32(math.Sin(float64(ic.elapsed*ic.BreathSpeed))) * ic.BreathAmplitude
		spineRot := QuatFromAxisAngle(Vec3{1, 0, 0}, -breath*0.4)
		chestRot := QuatFromAxisAngle(Vec3{1, 0, 0}, -breath*0.6)
		if model.Humanoid.BoneNode(BoneSpine) >= 0 {
			model.Humanoid.setIdleOffset(BoneSpine, spineRot)
		}
		if model.Humanoid.BoneNode(BoneChest) >= 0 {
			model.Humanoid.setIdleOffset(BoneChest, chestRot)
		}
	} else {
		model.Humanoid.setIdleOffset(BoneSpine, QuatIdentity())
		model.Humanoid.setIdleOffset(BoneChest, QuatIdentity())
	}

	// 3. Subtle head sway (additive bone offset)
	if ic.EnableHeadSway {
		t := float64(ic.elapsed * ic.HeadSwaySpeed)
		yaw := float32(math.Sin(t)) * ic.HeadSwayAmplitude
		roll := float32(math.Sin(t*0.73+1.2)) * (ic.HeadSwayAmplitude * 0.5)
		pitch := float32(math.Sin(t*0.51+0.4)) * (ic.HeadSwayAmplitude * 0.35)
		headRot := QuatFromEuler(pitch, yaw, roll)
		if model.Humanoid.BoneNode(BoneHead) >= 0 {
			model.Humanoid.setIdleOffset(BoneHead, headRot)
		}
	} else {
		model.Humanoid.setIdleOffset(BoneHead, QuatIdentity())
	}
}

func (ic *IdleController) nextRand01() float32 {
	// xorshift64*
	x := ic.rngState
	if x == 0 {
		x = 0x9e3779b97f4a7c15
	}
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	ic.rngState = x
	v := (x * 0x2545F4914F6CDD1D) >> 40
	return float32(v) / float32(1<<24)
}

func (ic *IdleController) sampleBlinkInterval() float32 {
	lo := ic.BlinkIntervalMin
	hi := ic.BlinkIntervalMax
	if hi < lo {
		hi = lo
	}
	return lo + (hi-lo)*ic.nextRand01()
}
