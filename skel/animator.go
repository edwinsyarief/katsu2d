package skel

// MaxAnimLayers is the fixed number of animation mixer layers evaluated per Animator.
const MaxAnimLayers = 4

// BoneMask is a zero-allocation 128-bone bitset used for partial-body animation layering
// (e.g., upper-body tool swing layered over lower-body locomotion).
type BoneMask [2]uint64

// FullBoneMask returns a mask enabling all 128 bones.
func FullBoneMask() BoneMask {
	return BoneMask{^uint64(0), ^uint64(0)}
}

// NewBoneMask constructs a BoneMask with the specified bone indices enabled.
func NewBoneMask(indices ...int) BoneMask {
	var m BoneMask
	for _, idx := range indices {
		m.Set(idx)
	}
	return m
}

// Set enables boneIdx in the mask.
func (m *BoneMask) Set(boneIdx int) {
	if boneIdx < 0 || boneIdx >= 128 {
		return
	}
	m[boneIdx>>6] |= 1 << uint(boneIdx&63)
}

// Clear disables boneIdx in the mask.
func (m *BoneMask) Clear(boneIdx int) {
	if boneIdx < 0 || boneIdx >= 128 {
		return
	}
	m[boneIdx>>6] &^= 1 << uint(boneIdx&63)
}

// Has reports whether boneIdx is enabled in the mask.
func (m BoneMask) Has(boneIdx int) bool {
	if boneIdx < 0 || boneIdx >= 128 {
		return false
	}
	return (m[boneIdx>>6] & (1 << uint(boneIdx&63))) != 0
}

// Or returns the union of m and other.
func (m BoneMask) Or(other BoneMask) BoneMask {
	return BoneMask{m[0] | other[0], m[1] | other[1]}
}

// AnimLayer holds playback and blending state for a single Animator layer.
type AnimLayer struct {
	CurrClip     *AnimationClip
	CurrTime     float64
	PrevClip     *AnimationClip
	PrevTime     float64
	FadeElapsed  float64
	FadeDuration float64
	Speed        float64
	Weight       float64
	TargetWeight float64
	FadeOutStop  bool
	Additive     bool
	Mask         BoneMask
	HasMask      bool
	Paused       bool
	currFirst    bool
}

// Animator is a zero-allocation, multi-layer skeletal animation mixer supporting smooth
// interruptible crossfades, bone masks, additive layers, and loop-safe event dispatching.
type Animator struct {
	data    *SkeletonData
	Layers  [MaxAnimLayers]AnimLayer
	OnEvent func(EventKey)

	currPos   []Vec3
	currRot   []Quat
	currScale []Vec3
	prevPos   []Vec3
	prevRot   []Quat
	prevScale []Vec3
}

// NewAnimator allocates reusable per-bone sampling scratch buffers once for data.
func NewAnimator(data *SkeletonData) *Animator {
	n := len(data.Bones)
	a := &Animator{
		data:      data,
		currPos:   make([]Vec3, n),
		currRot:   make([]Quat, n),
		currScale: make([]Vec3, n),
		prevPos:   make([]Vec3, n),
		prevRot:   make([]Quat, n),
		prevScale: make([]Vec3, n),
	}
	for i := range a.Layers {
		a.Layers[i].Speed = 1.0
		a.Layers[i].Weight = 1.0
		a.Layers[i].TargetWeight = 1.0
	}
	return a
}

// Play transitions layer to clip over fadeDur seconds with zero snap.
// If clip is already playing as CurrClip on that layer, playback continues uninterrupted.
func (a *Animator) Play(layer int, clip *AnimationClip, fadeDur float64) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	l := &a.Layers[layer]
	if l.CurrClip == clip && !l.FadeOutStop {
		return
	}
	a.PlayForce(layer, clip, fadeDur)
}

// PlayForce transitions layer to clip from t=0 over fadeDur seconds even if clip is already active.
func (a *Animator) PlayForce(layer int, clip *AnimationClip, fadeDur float64) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	l := &a.Layers[layer]
	if clip == nil {
		a.Stop(layer, fadeDur)
		return
	}
	if fadeDur > 0 && l.CurrClip != nil {
		l.PrevClip = l.CurrClip
		l.PrevTime = l.CurrTime
		l.FadeDuration = fadeDur
		l.FadeElapsed = 0
	} else {
		l.PrevClip = nil
		l.PrevTime = 0
		l.FadeDuration = 0
		l.FadeElapsed = 0
	}
	l.CurrClip = clip
	l.CurrTime = 0
	l.FadeOutStop = false
	l.currFirst = true
	if l.Weight <= 0 {
		l.Weight = 1.0
	}
	if l.TargetWeight <= 0 {
		l.TargetWeight = 1.0
	}
}

// Stop fades a layer's active clip out over fadeDur seconds (or clears immediately if fadeDur <= 0).
func (a *Animator) Stop(layer int, fadeDur float64) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	l := &a.Layers[layer]
	if fadeDur <= 0 || l.CurrClip == nil {
		l.CurrClip = nil
		l.PrevClip = nil
		l.CurrTime = 0
		l.PrevTime = 0
		l.FadeDuration = 0
		l.FadeElapsed = 0
		l.FadeOutStop = false
		return
	}
	l.FadeDuration = fadeDur
	l.FadeElapsed = 0
	l.FadeOutStop = true
}

// SetLayerWeight sets the blend weight (0..1) of layer.
func (a *Animator) SetLayerWeight(layer int, weight float64) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	w := Clamp(weight, 0, 1)
	a.Layers[layer].Weight = w
	a.Layers[layer].TargetWeight = w
}

// SetLayerSpeed sets playback speed multiplier for layer.
func (a *Animator) SetLayerSpeed(layer int, speed float64) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	a.Layers[layer].Speed = speed
}

// SetLayerMask restricts layer to only influence bones enabled in mask.
func (a *Animator) SetLayerMask(layer int, mask BoneMask) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	a.Layers[layer].Mask = mask
	a.Layers[layer].HasMask = true
}

// ClearLayerMask allows layer to affect all bones.
func (a *Animator) ClearLayerMask(layer int) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	a.Layers[layer].HasMask = false
}

// SetLayerAdditive toggles additive blending relative to bind pose on layer.
func (a *Animator) SetLayerAdditive(layer int, additive bool) {
	if a == nil || layer < 0 || layer >= MaxAnimLayers {
		return
	}
	a.Layers[layer].Additive = additive
}

// Update advances all active layers, dispatches crossed animation events, and writes the
// blended local bone pose into inst with strictly zero heap allocations.
func (a *Animator) Update(inst *SkeletonInstance, dt float64) {
	if a == nil || inst == nil {
		return
	}
	bones := a.data.Bones
	nBones := len(bones)

	inst.ResetToBindPose()

	for li := 0; li < MaxAnimLayers; li++ {
		l := &a.Layers[li]
		if l.CurrClip == nil && l.PrevClip == nil {
			continue
		}

		// Advance layer time and crossfade state.
		if dt > 0 && !l.Paused {
			step := dt * l.Speed
			if l.CurrClip != nil {
				oldT := l.CurrTime
				newT := oldT + step
				if l.CurrClip.Duration > 0 {
					if l.CurrClip.Loop {
						newT = modPositive(newT, l.CurrClip.Duration)
					} else {
						newT = Clamp(newT, 0, l.CurrClip.Duration)
					}
				}
				if a.OnEvent != nil && !l.FadeOutStop {
					a.fireEvents(l.CurrClip, oldT, oldT+step, l.currFirst)
				}
				l.CurrTime = newT
				l.currFirst = false
			}
			if l.PrevClip != nil {
				prevNew := l.PrevTime + step
				if l.PrevClip.Duration > 0 {
					if l.PrevClip.Loop {
						prevNew = modPositive(prevNew, l.PrevClip.Duration)
					} else {
						prevNew = Clamp(prevNew, 0, l.PrevClip.Duration)
					}
				}
				l.PrevTime = prevNew
			}
			if l.FadeDuration > 0 {
				l.FadeElapsed += dt
				if l.FadeElapsed >= l.FadeDuration {
					l.FadeElapsed = l.FadeDuration
					l.FadeDuration = 0
					l.PrevClip = nil
					if l.FadeOutStop {
						l.CurrClip = nil
						l.FadeOutStop = false
						continue
					}
				}
			}
		} else if a.OnEvent != nil && l.CurrClip != nil && l.currFirst && !l.FadeOutStop {
			a.fireEvents(l.CurrClip, 0, 0, true)
			l.currFirst = false
		}

		// Compute effective layer weight and crossfade alpha.
		layerW := Clamp(l.Weight, 0, 1)
		fadeT := 1.0
		if l.FadeDuration > 0 {
			fadeT = Clamp(l.FadeElapsed/l.FadeDuration, 0, 1)
			fadeT = fadeT * fadeT * (3.0 - 2.0*fadeT) // SmoothStep fade curve.
		}
		if l.FadeOutStop {
			layerW *= (1.0 - fadeT)
		}
		if layerW <= 1e-6 || l.CurrClip == nil {
			continue
		}

		// Initialize scratch buffers to bind pose before sampling.
		for bi := 0; bi < nBones; bi++ {
			a.currPos[bi] = bones[bi].BindPos
			a.currRot[bi] = bones[bi].BindRot
			a.currScale[bi] = bones[bi].BindScale
		}
		l.CurrClip.SamplePose(l.CurrTime, a.currPos, a.currRot, a.currScale)

		if l.PrevClip != nil && l.FadeDuration > 0 && fadeT < 1.0 {
			for bi := 0; bi < nBones; bi++ {
				a.prevPos[bi] = bones[bi].BindPos
				a.prevRot[bi] = bones[bi].BindRot
				a.prevScale[bi] = bones[bi].BindScale
			}
			l.PrevClip.SamplePose(l.PrevTime, a.prevPos, a.prevRot, a.prevScale)
			for bi := 0; bi < nBones; bi++ {
				a.currPos[bi] = a.prevPos[bi].Lerp(a.currPos[bi], fadeT)
				a.currRot[bi] = a.prevRot[bi].Nlerp(a.currRot[bi], fadeT)
				a.currScale[bi] = a.prevScale[bi].Lerp(a.currScale[bi], fadeT)
			}
		}

		// Blend layer onto inst.Local* honoring bone mask and additive mode.
		for bi := 0; bi < nBones; bi++ {
			if l.HasMask && !l.Mask.Has(bi) {
				continue
			}
			if l.Additive {
				dp := a.currPos[bi].Sub(bones[bi].BindPos).Scale(layerW)
				dr := bones[bi].BindRot.Conjugate().Mul(a.currRot[bi]).Normalize()
				dr = QuatIdentity().Nlerp(dr, layerW)
				ds := Vec3{
					X: Lerp(1.0, safeDivOne(a.currScale[bi].X, bones[bi].BindScale.X), layerW),
					Y: Lerp(1.0, safeDivOne(a.currScale[bi].Y, bones[bi].BindScale.Y), layerW),
					Z: Lerp(1.0, safeDivOne(a.currScale[bi].Z, bones[bi].BindScale.Z), layerW),
				}
				inst.LocalPos[bi] = inst.LocalPos[bi].Add(dp)
				inst.LocalRot[bi] = inst.LocalRot[bi].Mul(dr).Normalize()
				inst.LocalScale[bi] = inst.LocalScale[bi].Mul(ds)
			} else if layerW >= 1.0-1e-6 {
				inst.LocalPos[bi] = a.currPos[bi]
				inst.LocalRot[bi] = a.currRot[bi]
				inst.LocalScale[bi] = a.currScale[bi]
			} else {
				inst.LocalPos[bi] = inst.LocalPos[bi].Lerp(a.currPos[bi], layerW)
				inst.LocalRot[bi] = inst.LocalRot[bi].Nlerp(a.currRot[bi], layerW)
				inst.LocalScale[bi] = inst.LocalScale[bi].Lerp(a.currScale[bi], layerW)
			}
		}
	}
}

func (a *Animator) fireEvents(clip *AnimationClip, oldT, rawNewT float64, includeStart bool) {
	if len(clip.Events) == 0 {
		return
	}
	dur := clip.Duration
	if dur <= 0 {
		if includeStart {
			for i := range clip.Events {
				a.OnEvent(clip.Events[i])
			}
		}
		return
	}
	if includeStart {
		for i := range clip.Events {
			ev := clip.Events[i]
			if ev.Time == 0 {
				a.OnEvent(ev)
			}
		}
	}
	if rawNewT <= oldT {
		return
	}
	if !clip.Loop {
		endT := Clamp(rawNewT, 0, dur)
		for i := range clip.Events {
			ev := clip.Events[i]
			if ev.Time > oldT && ev.Time <= endT {
				a.OnEvent(ev)
			}
		}
		return
	}
	// Handle looping including wrap-around and dt >= dur.
	delta := rawNewT - oldT
	if delta >= dur {
		for i := range clip.Events {
			a.OnEvent(clip.Events[i])
		}
		return
	}
	wrappedNew := modPositive(rawNewT, dur)
	if wrappedNew >= oldT {
		for i := range clip.Events {
			ev := clip.Events[i]
			if ev.Time > oldT && ev.Time <= wrappedNew {
				a.OnEvent(ev)
			}
		}
	} else {
		for i := range clip.Events {
			ev := clip.Events[i]
			if ev.Time > oldT && ev.Time <= dur {
				a.OnEvent(ev)
			}
		}
		for i := range clip.Events {
			ev := clip.Events[i]
			if ev.Time >= 0 && ev.Time <= wrappedNew {
				a.OnEvent(ev)
			}
		}
	}
}

func safeDivOne(num, den float64) float64 {
	if den <= mathEps && den >= -mathEps {
		return 1.0
	}
	return num / den
}
