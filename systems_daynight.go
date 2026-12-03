package katsu2d

import (
	"image/color"

	"github.com/edwinsyarief/teishoku"
)

// DayNightSystemOption configures a DayNightSystem.
type DayNightSystemOption func(*DayNightSystem)

// WithDayNightShadowSystem binds a ShadowRenderSystem so DayNightSystem keeps its
// composited global shadow opacity synchronized with the sun/moon elevation arc.
func WithDayNightShadowSystem(ss *ShadowRenderSystem) DayNightSystemOption {
	return func(s *DayNightSystem) {
		s.shadowSystem = ss
	}
}

// WithDayNightLightingSystem optionally binds a LightingSystem directly.
// Even without binding, LightingSystem automatically reads the ActiveDayNight ECS resource.
func WithDayNightLightingSystem(ls *LightingSystem) DayNightSystemOption {
	return func(s *DayNightSystem) {
		s.lightingSystem = ls
	}
}

// DayNightSystem advances DayNightComponent entities, fires phase-change callbacks,
// publishes the ActiveDayNight world resource, and synchronizes ShadowLightComponents
// (and any bound ShadowRenderSystem / LightingSystem).
type DayNightSystem struct {
	dayNightFilter    *teishoku.Filter[DayNightComponent]
	shadowLightFilter *teishoku.Filter[ShadowLightComponent]
	activeHandle      teishoku.ResourceHandle[ActiveDayNight]

	shadowSystem   *ShadowRenderSystem
	lightingSystem *LightingSystem
	initialized    bool
}

// NewDayNightSystem creates a new DayNightSystem configured with any provided options.
func NewDayNightSystem(opts ...DayNightSystemOption) *DayNightSystem {
	s := &DayNightSystem{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// SetShadowSystem binds or replaces the ShadowRenderSystem synchronized by DayNightSystem.
func (s *DayNightSystem) SetShadowSystem(ss *ShadowRenderSystem) {
	if s == nil {
		return
	}
	s.shadowSystem = ss
}

// SetLightingSystem binds or replaces the LightingSystem synchronized by DayNightSystem.
func (s *DayNightSystem) SetLightingSystem(ls *LightingSystem) {
	if s == nil {
		return
	}
	s.lightingSystem = ls
}

// Initialize prepares the ECS filters and registers the ActiveDayNight world resource.
func (s *DayNightSystem) Initialize(w *teishoku.World) {
	if s == nil || s.initialized || w == nil {
		return
	}
	res := w.Resources()
	if ok, _ := teishoku.HasResource[ActiveDayNight](res); !ok {
		teishoku.AddResource(res, &ActiveDayNight{})
	}
	s.activeHandle = teishoku.UseResource[ActiveDayNight](res)
	s.dayNightFilter = teishoku.NewFilter[DayNightComponent](w)
	s.shadowLightFilter = teishoku.NewFilter[ShadowLightComponent](w)
	s.initialized = true
}

// Update advances all DayNightComponents by dt seconds and syncs downstream systems.
func (s *DayNightSystem) Update(w *teishoku.World, dt float64) {
	if s == nil || w == nil || dt < 0 {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	var primary *DayNightComponent

	chunks := s.dayNightFilter.Chunks()
	for chunks.Next() {
		ents := chunks.Entities()
		comps := chunks.Get()
		for i := range comps {
			c := &comps[i]
			if !c.Paused && c.CycleDuration > 0 && c.TimeScale != 0 && dt > 0 {
				deltaHours := (dt * c.TimeScale / c.CycleDuration) * 24.0
				c.SetTimeOfDay(c.TimeOfDay + deltaHours)
			} else {
				c.TimeOfDay = wrapHours(c.TimeOfDay)
			}

			phase := c.PhaseName()
			if c.lastPhase != "" && phase != c.lastPhase && c.OnPhaseChanged != nil {
				c.OnPhaseChanged(phase, c.TimeOfDay)
			}
			c.lastPhase = phase

			if c.OnUpdate != nil {
				c.OnUpdate(w, ents[i], c, dt)
			}

			if primary == nil {
				primary = c
			}
		}
	}

	active := s.activeHandle.Get()
	if primary == nil {
		if active != nil {
			active.Active = false
			active.SyncLighting = false
		}
		return
	}

	angle, length, shadowOpacity := primary.SunShadowParams()
	daylight := primary.DaylightFactor()
	ambient := primary.AmbientColor()
	phase := primary.PhaseName()

	if active != nil {
		active.TimeOfDay = primary.TimeOfDay
		active.DaylightFactor = daylight
		active.AmbientColor = ambient
		active.ShadowOpacity = shadowOpacity
		active.PhaseName = phase
		active.SyncLighting = primary.AutoSyncLighting
		active.Active = true
	}

	if primary.AutoSyncLighting && s.lightingSystem != nil {
		s.lightingSystem.SetAmbientColor(ambient)
	}

	if primary.AutoSyncShadowLight {
		// Cool deep-indigo tint under moonlight, neutral dark under sunlight.
		shadowTint := lerpRGBASmooth(
			color.RGBA{R: 10, G: 16, B: 34, A: 255},
			color.RGBA{R: 0, G: 0, B: 0, A: 255},
			daylight,
		)
		s.shadowLightFilter.EachChunk(func(lights []ShadowLightComponent) {
			for i := range lights {
				l := &lights[i]
				if !l.Enabled {
					continue
				}
				l.Angle = angle
				l.Length = length
				l.Opacity = shadowOpacity
				l.Color = shadowTint
			}
		})
		if s.shadowSystem != nil {
			s.shadowSystem.SetGlobalOpacity(shadowOpacity)
		}
	}
}
