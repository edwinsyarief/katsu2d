package katsu2d

import (
	"math"

	"github.com/edwinsyarief/teishoku"
)

// WindSystemOption configures a WindSystem.
type WindSystemOption func(*WindSystem)

// WithWindClothSystem binds a ClothSystem so WindSystem automatically synchronizes
// global ForceSources and traveling Gusts into it.
func WithWindClothSystem(cs *ClothSystem) WindSystemOption {
	return func(s *WindSystem) {
		s.clothSystem = cs
	}
}

// WindSystem advances WindControllerComponent timers and gusts in a single place and,
// when AutoSync is enabled, synchronizes direction, calibrated wind force/speed,
// active gusts, and force sources into GrassControllerComponent, FoliageControllerComponent,
// ClothComponent, and any bound ClothSystem.
type WindSystem struct {
	windFilter    *teishoku.Filter[WindControllerComponent]
	grassFilter   *teishoku.Filter[GrassControllerComponent]
	foliageFilter *teishoku.Filter[FoliageControllerComponent]
	clothFilter   *teishoku.Filter[ClothComponent]
	clothSystem   *ClothSystem
	initialized   bool
}

// NewWindSystem creates a new WindSystem configured with any provided options.
func NewWindSystem(opts ...WindSystemOption) *WindSystem {
	s := &WindSystem{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// SetClothSystem binds or replaces the ClothSystem synchronized by WindSystem.
func (s *WindSystem) SetClothSystem(cs *ClothSystem) {
	s.clothSystem = cs
}

// Initialize caches the ECS filters required by WindSystem.
func (s *WindSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.windFilter = teishoku.NewFilter[WindControllerComponent](w)
	s.grassFilter = teishoku.NewFilter[GrassControllerComponent](w)
	s.foliageFilter = teishoku.NewFilter[FoliageControllerComponent](w)
	s.clothFilter = teishoku.NewFilter[ClothComponent](w)
	s.initialized = true
}

// Update advances all WindControllerComponents by dt seconds and syncs downstream
// vegetation and cloth controllers when AutoSync is true.
func (s *WindSystem) Update(w *teishoku.World, dt float64) {
	if w == nil || dt < 0 {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	var syncCtrl *WindControllerComponent
	s.windFilter.EachChunk(func(ctrls []WindControllerComponent) {
		for i := range ctrls {
			c := &ctrls[i]
			c.ElapsedTime += dt
			advanceWindControllerGusts(c, dt)
			if c.AutoSync {
				syncCtrl = c
			}
		}
	})

	if syncCtrl == nil {
		return
	}

	dir := syncCtrl.Direction
	if dir.IsZero() {
		dir = V(1, 0)
	} else {
		dir = dir.Normalize()
	}
	strength := Clamp(syncCtrl.Strength, 0.0, 2.0)
	speed := math.Max(0.0, syncCtrl.Speed)
	turb := math.Max(0.0, syncCtrl.Turbulence)

	grassForce := 0.0
	if strength > 0.01 {
		grassForce = Clamp(0.28+strength*0.72, 0.0, 1.65)
	}
	grassSpeed := math.Max(0.25, speed*(1.45+strength*1.35))
	s.grassFilter.EachChunk(func(ctrls []GrassControllerComponent) {
		for i := range ctrls {
			gc := &ctrls[i]
			gc.WindDirection = dir
			gc.WindForce = grassForce
			gc.WindSpeed = grassSpeed
			gc.LocalWindBoost = syncCtrl.LocalWindBoost
			gc.ExternalForceSources = append(gc.ExternalForceSources[:0], syncCtrl.ForceSources...)
			gc.StrongWindGusts = append(gc.StrongWindGusts[:0], syncCtrl.Gusts...)
		}
	})

	foliageForce := strength * 26.0
	foliageSpeed := math.Max(0.25, speed*(1.35+strength*1.10))
	foliageRipple := 0.6 + turb*1.6
	s.foliageFilter.EachChunk(func(ctrls []FoliageControllerComponent) {
		for i := range ctrls {
			fc := &ctrls[i]
			fc.WindDirection = dir
			fc.WindForce = foliageForce
			fc.WindSpeed = foliageSpeed
			fc.RippleStrength = foliageRipple
			fc.LocalWindBoost = syncCtrl.LocalWindBoost
			fc.ExternalForceSources = append(fc.ExternalForceSources[:0], syncCtrl.ForceSources...)
			fc.StrongWindGusts = append(fc.StrongWindGusts[:0], syncCtrl.Gusts...)
		}
	})

	clothForce := strength * 300.0
	clothSpeed := math.Max(0.45, speed*(2.0+strength*1.15))
	clothTurb := (175.0 + turb*310.0) * math.Max(0.50, strength)
	s.clothFilter.EachChunk(func(cloths []ClothComponent) {
		for i := range cloths {
			cc := &cloths[i]
			if cc.IgnoreGlobalWind {
				continue
			}
			cc.WindDirection = dir
			cc.WindForce = clothForce
			cc.WindSpeed = clothSpeed
			cc.WindTurbulence = clothTurb
		}
	})

	if s.clothSystem != nil {
		s.clothSystem.SetForceSources(syncCtrl.ForceSources...)
		s.clothSystem.windGusts = append(s.clothSystem.windGusts[:0], syncCtrl.Gusts...)
	}
}

func advanceWindControllerGusts(c *WindControllerComponent, dt float64) {
	if len(c.Gusts) == 0 {
		return
	}
	n := 0
	gusts := c.Gusts
	for i := range gusts {
		g := &gusts[i]
		if !g.Active {
			continue
		}
		g.ElapsedTime += dt
		if g.Duration <= 0 || g.ElapsedTime >= g.Duration {
			g.Active = false
			continue
		}
		gusts[n] = *g
		n++
	}
	c.Gusts = gusts[:n]
}
