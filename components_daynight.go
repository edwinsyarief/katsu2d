package katsu2d

import (
	"fmt"
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
)

const (
	defaultDayNightTime           = 10.5
	defaultDayNightCycleDuration  = 120.0
	defaultDayNightTimeScale      = 1.0
	defaultDayNightDayShadowOp    = 0.40
	defaultDayNightNightShadowOp  = 0.14
)

var (
	defaultDayNightNightAmbient  = color.RGBA{R: 34, G: 50, B: 92, A: 255}
	defaultDayNightDawnAmbient   = color.RGBA{R: 255, G: 194, B: 152, A: 255}
	defaultDayNightDayAmbient    = color.RGBA{R: 255, G: 255, B: 252, A: 255}
	defaultDayNightSunsetAmbient = color.RGBA{R: 255, G: 162, B: 112, A: 255}
	defaultDayNightDuskAmbient   = color.RGBA{R: 118, G: 96, B: 158, A: 255}
)

// ActiveDayNight is an ECS world resource automatically published by DayNightSystem.
// Other systems (such as LightingSystem, CloudShadowSystem, or HUD overlays) can read
// the live time-of-day, daylight factor, ambient sky tint, and shadow opacity without
// coupling directly to DayNightSystem.
type ActiveDayNight struct {
	TimeOfDay      float64
	DaylightFactor float64
	AmbientColor   color.RGBA
	ShadowOpacity  float64
	PhaseName      string
	SyncLighting   bool
	Active         bool
}

// GetActiveDayNight retrieves the ActiveDayNight resource from the world,
// returning nil if absent or inactive.
func GetActiveDayNight(w *teishoku.World) *ActiveDayNight {
	if w == nil {
		return nil
	}
	dn, _ := teishoku.GetResource[ActiveDayNight](w.Resources())
	if dn == nil || !dn.Active {
		return nil
	}
	return dn
}

// DayNightComponent configures a 24-hour day/night cycle simulated by DayNightSystem.
type DayNightComponent struct {
	// TimeOfDay is the current hour in [0.0, 24.0) (e.g. 6.0 sunrise, 12.0 noon, 18.0 sunset, 0.0 midnight).
	TimeOfDay float64
	// CycleDuration is the number of real-time seconds per full 24-hour cycle (<= 0 behaves as paused).
	CycleDuration float64
	// TimeScale is a speed multiplier applied to cycle progression (1.0 default; 0 pauses).
	TimeScale float64
	// Paused halts time progression while still syncing ambient/shadow state.
	Paused bool

	// AutoSyncShadowLight automatically updates ShadowLightComponent entities and any bound ShadowRenderSystem.
	AutoSyncShadowLight bool
	// AutoSyncLighting automatically syncs ambient tint & daylight factor into ActiveDayNight and LightingSystem.
	AutoSyncLighting bool

	NightAmbient  color.RGBA
	DawnAmbient   color.RGBA
	DayAmbient    color.RGBA
	SunsetAmbient color.RGBA
	DuskAmbient   color.RGBA

	DayShadowOpacity   float64
	NightShadowOpacity float64
	// ShadowProjectionSign sets the vertical projection direction of SunShadowParams length:
	// -1.0 (default, also used when <= 0) projects grounded 2.5D top-down shadows upward/behind
	// caster feet & trunks; +1.0 projects shadows downward (+Y).
	ShadowProjectionSign float64

	OnPhaseChanged func(phase string, timeOfDay float64)
	OnUpdate       func(w *teishoku.World, entity teishoku.Entity, comp *DayNightComponent, dt float64)

	lastPhase string
}

// DayNightOption configures a DayNightComponent during construction.
type DayNightOption func(*DayNightComponent)

// NewDayNightComponent constructs a DayNightComponent with physically-grounded defaults.
func NewDayNightComponent(opts ...DayNightOption) DayNightComponent {
	c := DayNightComponent{
		TimeOfDay:            defaultDayNightTime,
		CycleDuration:        defaultDayNightCycleDuration,
		TimeScale:            defaultDayNightTimeScale,
		Paused:               false,
		AutoSyncShadowLight:  true,
		AutoSyncLighting:     true,
		NightAmbient:         defaultDayNightNightAmbient,
		DawnAmbient:          defaultDayNightDawnAmbient,
		DayAmbient:           defaultDayNightDayAmbient,
		SunsetAmbient:        defaultDayNightSunsetAmbient,
		DuskAmbient:          defaultDayNightDuskAmbient,
		DayShadowOpacity:     defaultDayNightDayShadowOp,
		NightShadowOpacity:   defaultDayNightNightShadowOp,
		ShadowProjectionSign: -1.0,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	c.TimeOfDay = wrapHours(c.TimeOfDay)
	c.lastPhase = c.PhaseName()
	return c
}

// WithDayNightTime sets the initial TimeOfDay in hours, wrapped into [0.0, 24.0).
func WithDayNightTime(hours float64) DayNightOption {
	return func(c *DayNightComponent) {
		c.TimeOfDay = wrapHours(hours)
	}
}

// WithDayNightCycleDuration sets the real-time seconds per full 24-hour cycle.
func WithDayNightCycleDuration(seconds float64) DayNightOption {
	return func(c *DayNightComponent) {
		c.CycleDuration = seconds
	}
}

// WithDayNightSpeed sets the TimeScale speed multiplier.
func WithDayNightSpeed(scale float64) DayNightOption {
	return func(c *DayNightComponent) {
		c.TimeScale = scale
	}
}

// WithDayNightPaused sets whether the cycle starts paused.
func WithDayNightPaused(paused bool) DayNightOption {
	return func(c *DayNightComponent) {
		c.Paused = paused
	}
}

// WithDayNightAutoSyncShadows enables or disables automatic syncing to ShadowLightComponent / ShadowRenderSystem.
func WithDayNightAutoSyncShadows(enabled bool) DayNightOption {
	return func(c *DayNightComponent) {
		c.AutoSyncShadowLight = enabled
	}
}

// WithDayNightAutoSyncLighting enables or disables automatic syncing of ambient color to LightingSystem.
func WithDayNightAutoSyncLighting(enabled bool) DayNightOption {
	return func(c *DayNightComponent) {
		c.AutoSyncLighting = enabled
	}
}

// WithDayNightNightAmbient overrides the night ambient color tint.
func WithDayNightNightAmbient(col color.RGBA) DayNightOption {
	return func(c *DayNightComponent) {
		c.NightAmbient = col
	}
}

// WithDayNightShadowOpacity configures the peak daytime and nighttime directional shadow opacities.
func WithDayNightShadowOpacity(dayOpacity, nightOpacity float64) DayNightOption {
	return func(c *DayNightComponent) {
		c.DayShadowOpacity = Clamp(dayOpacity, 0.0, 1.0)
		c.NightShadowOpacity = Clamp(nightOpacity, 0.0, 1.0)
	}
}

// WithDayNightShadowProjectionSign sets the vertical projection sign returned by SunShadowParams:
// values <= 0 use -1.0 (grounded upward/behind shadows in top-down 2.5D); values > 0 use +1.0 (downward +Y).
func WithDayNightShadowProjectionSign(sign float64) DayNightOption {
	return func(c *DayNightComponent) {
		if sign > 0 {
			c.ShadowProjectionSign = 1.0
		} else {
			c.ShadowProjectionSign = -1.0
		}
	}
}

// WithDayNightOnPhaseChanged sets a callback invoked whenever PhaseName() transitions.
func WithDayNightOnPhaseChanged(fn func(phase string, timeOfDay float64)) DayNightOption {
	return func(c *DayNightComponent) {
		c.OnPhaseChanged = fn
	}
}

// SetTimeOfDay updates TimeOfDay, wrapping cleanly into [0.0, 24.0).
func (c *DayNightComponent) SetTimeOfDay(hours float64) {
	if c == nil {
		return
	}
	c.TimeOfDay = wrapHours(hours)
}

// SetCycleDuration sets the real seconds per full 24-hour cycle.
func (c *DayNightComponent) SetCycleDuration(seconds float64) {
	if c == nil {
		return
	}
	c.CycleDuration = seconds
}

// SetSpeed sets the TimeScale speed multiplier.
func (c *DayNightComponent) SetSpeed(scale float64) {
	if c == nil {
		return
	}
	c.TimeScale = scale
}

// SetPaused pauses or resumes cycle progression.
func (c *DayNightComponent) SetPaused(paused bool) {
	if c == nil {
		return
	}
	c.Paused = paused
}

// PhaseName returns the human-readable time-of-day phase for the current TimeOfDay.
func (c *DayNightComponent) PhaseName() string {
	if c == nil {
		return "Midnight"
	}
	h := wrapHours(c.TimeOfDay)
	switch {
	case h < 4.5 || h >= 23.0:
		return "Midnight"
	case h < 7.0:
		return "Dawn"
	case h < 11.0:
		return "Morning"
	case h < 14.0:
		return "Midday"
	case h < 17.0:
		return "Afternoon"
	case h < 19.5:
		return "Sunset"
	case h < 21.0:
		return "Twilight"
	default:
		return "Night"
	}
}

// FormattedClock formats TimeOfDay as a 24-hour "HH:MM" clock string.
func (c *DayNightComponent) FormattedClock() string {
	if c == nil {
		return "00:00"
	}
	h := wrapHours(c.TimeOfDay)
	totalMinutes := int(math.Floor(h*60.0+1e-9)) % (24 * 60)
	if totalMinutes < 0 {
		totalMinutes += 24 * 60
	}
	return fmt.Sprintf("%02d:%02d", totalMinutes/60, totalMinutes%60)
}

// DaylightFactor returns a smooth S-curve daylight intensity in [0.0, 1.0]:
// 0.0 during deep night, ramping smoothly over dawn (5:00..8:00), 1.0 during full day
// (8:00..16:30), and ramping smoothly back to 0.0 over sunset/dusk (16:30..20:30).
func (c *DayNightComponent) DaylightFactor() float64 {
	if c == nil {
		return 1.0
	}
	h := wrapHours(c.TimeOfDay)
	switch {
	case h < 5.0 || h >= 20.5:
		return 0.0
	case h < 8.0:
		return smoothstep01((h - 5.0) / 3.0)
	case h < 16.5:
		return 1.0
	default:
		return 1.0 - smoothstep01((h-16.5)/4.0)
	}
}

// AmbientColor returns the smoothly interpolated ambient sky tint for the current TimeOfDay.
func (c *DayNightComponent) AmbientColor() color.RGBA {
	if c == nil {
		return defaultDayNightDayAmbient
	}
	h := wrapHours(c.TimeOfDay)

	nightCol := c.NightAmbient
	dawnCol := c.DawnAmbient
	dayCol := c.DayAmbient
	sunsetCol := c.SunsetAmbient
	duskCol := c.DuskAmbient

	switch {
	case h < 4.5:
		return nightCol
	case h < 6.2:
		return lerpRGBASmooth(nightCol, dawnCol, (h-4.5)/(6.2-4.5))
	case h < 8.5:
		return lerpRGBASmooth(dawnCol, dayCol, (h-6.2)/(8.5-6.2))
	case h < 15.5:
		return dayCol
	case h < 17.8:
		return lerpRGBASmooth(dayCol, sunsetCol, (h-15.5)/(17.8-15.5))
	case h < 19.4:
		return lerpRGBASmooth(sunsetCol, duskCol, (h-17.8)/(19.4-17.8))
	case h < 21.0:
		return lerpRGBASmooth(duskCol, nightCol, (h-19.4)/(21.0-19.4))
	default:
		return nightCol
	}
}

// SunShadowParams computes the physically-grounded directional shadow skew angle,
// projection length, and opacity for the current TimeOfDay.
// During daytime (5:30..19:00), the sun sweeps east-to-west casting long morning/evening
// shadows and compact midday shadows. During nighttime, a gentle moon arc casts soft
// moonlight shadows, with a smooth zero-opacity dip at horizon handoffs so shadows never snap.
func (c *DayNightComponent) SunShadowParams() (angle, length, opacity float64) {
	sign := -1.0
	if c != nil && c.ShadowProjectionSign > 0 {
		sign = 1.0
	}
	if c == nil {
		return 0.0, 0.45 * sign, defaultDayNightDayShadowOp
	}
	h := wrapHours(c.TimeOfDay)
	const (
		sunriseH  = 5.5
		sunsetH   = 19.0
		daySpan   = sunsetH - sunriseH // 13.5 hours
		nightSpan = 24.0 - daySpan     // 10.5 hours
	)

	if h >= sunriseH && h < sunsetH {
		u := (h - sunriseH) / daySpan
		sunElev := math.Sin(u * math.Pi)
		angle = -math.Cos(u*math.Pi) * 0.90
		length = (0.36 + (1.0-sunElev)*0.42) * sign
		fade := smoothstep01(sunElev / 0.22)
		opacity = Clamp(c.DayShadowOpacity, 0.0, 1.0) * fade
		return angle, length, opacity
	}

	var nh float64
	if h >= sunsetH {
		nh = h - sunsetH
	} else {
		nh = h + (24.0 - sunsetH)
	}
	u := Clamp(nh/nightSpan, 0.0, 1.0)
	moonElev := math.Sin(u * math.Pi)
	angle = -math.Cos(u*math.Pi) * 0.65
	length = (0.42 + (1.0-moonElev)*0.28) * sign
	fade := smoothstep01(moonElev / 0.25)
	opacity = Clamp(c.NightShadowOpacity, 0.0, 1.0) * fade
	return angle, length, opacity
}

func wrapHours(hours float64) float64 {
	if math.IsNaN(hours) || math.IsInf(hours, 0) {
		return 0.0
	}
	h := math.Mod(hours, 24.0)
	if h < 0 {
		h += 24.0
	}
	if h >= 24.0 {
		h = 0.0
	}
	return h
}

func smoothstep01(t float64) float64 {
	t = Clamp(t, 0.0, 1.0)
	return t * t * (3.0 - 2.0*t)
}

func lerpRGBASmooth(a, b color.RGBA, t float64) color.RGBA {
	s := smoothstep01(t)
	return color.RGBA{
		R: uint8(math.Round(float64(a.R) + (float64(b.R)-float64(a.R))*s)),
		G: uint8(math.Round(float64(a.G) + (float64(b.G)-float64(a.G))*s)),
		B: uint8(math.Round(float64(a.B) + (float64(b.B)-float64(a.B))*s)),
		A: uint8(math.Round(float64(a.A) + (float64(b.A)-float64(a.A))*s)),
	}
}
