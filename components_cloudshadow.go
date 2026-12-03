package katsu2d

import "image/color"

// CloudShadowComponent configures world-anchored drifting daylight cloud shadows
// rendered as a single fullscreen Kage shader pass by CloudShadowSystem.
type CloudShadowComponent struct {
	// Opacity controls the maximum shadow darkness in [0..1] (default 0.32).
	Opacity float64
	// Coverage controls how much of the world is covered by cloud shadows in [0..1] (default 0.44).
	Coverage float64
	// Scale sets the world-space pixels per macro cloud cell (default 460.0).
	Scale float64
	// Softness controls the smoothstep edge feathering of cloud silhouettes (default 0.18).
	Softness float64
	// Speed sets the base cloud shadow drift speed in world pixels per second (default 26.0).
	Speed float64
	// Direction sets the normalized world-space drift direction (default V(1.0, 0.25).Normalize()).
	Direction Vector
	// Color sets the shadow tint color (default cool slate RGB(18, 28, 48)).
	Color color.RGBA
	// SyncWithWind smoothly steers drift direction and speed from WindControllerComponent when present (default true).
	SyncWithWind bool
	// SyncWithDaylight modulates cloud shadow opacity by DaylightMultiplier (default true).
	SyncWithDaylight bool
	// DaylightMultiplier scales cloud shadow opacity when SyncWithDaylight is true (default 1.0).
	DaylightMultiplier float64
	// Enabled toggles cloud shadow rendering (default true).
	Enabled bool

	// Monotonically integrated world-space drift state (never jumps when wind changes).
	offsetX          float64
	offsetY          float64
	currentDirX      float64
	currentDirY      float64
	currentSpeed     float64
	driftInitialized bool
}

// CloudShadowOption configures a CloudShadowComponent during construction.
type CloudShadowOption func(*CloudShadowComponent)

// WithCloudShadowOpacity sets the cloud shadow opacity clamped to [0..1].
func WithCloudShadowOpacity(opacity float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.Opacity = Clamp(opacity, 0.0, 1.0)
	}
}

// WithCloudShadowCoverage sets the cloud shadow sky coverage clamped to [0..1].
func WithCloudShadowCoverage(coverage float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.Coverage = Clamp(coverage, 0.0, 1.0)
	}
}

// WithCloudShadowScale sets the world-space scale (pixels per macro cloud cell).
func WithCloudShadowScale(scale float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		if scale > 0 {
			c.Scale = scale
		}
	}
}

// WithCloudShadowSoftness sets the cloud shadow edge feathering softness.
func WithCloudShadowSoftness(softness float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		if softness > 0 {
			c.Softness = Clamp(softness, 0.001, 1.0)
		}
	}
}

// WithCloudShadowSpeed sets the base cloud drift speed in world pixels per second.
func WithCloudShadowSpeed(speed float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		if speed >= 0 {
			c.Speed = speed
		}
	}
}

// WithCloudShadowDirection sets the cloud drift direction (normalized automatically when non-zero).
func WithCloudShadowDirection(x, y float64) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		d := V(x, y)
		if !d.IsZero() {
			c.Direction = d.Normalize()
		}
	}
}

// WithCloudShadowColor sets the cloud shadow tint color.
func WithCloudShadowColor(col color.RGBA) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.Color = col
	}
}

// WithCloudShadowSyncWind enables or disables steering drift from WindControllerComponent.
func WithCloudShadowSyncWind(sync bool) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.SyncWithWind = sync
	}
}

// WithCloudShadowSyncDaylight enables or disables daylight multiplier scaling.
func WithCloudShadowSyncDaylight(sync bool) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.SyncWithDaylight = sync
	}
}

// WithCloudShadowEnabled enables or disables cloud shadow rendering.
func WithCloudShadowEnabled(enabled bool) CloudShadowOption {
	return func(c *CloudShadowComponent) {
		c.Enabled = enabled
	}
}

// NewCloudShadowComponent creates a CloudShadowComponent with daylight cumulus defaults.
func NewCloudShadowComponent(opts ...CloudShadowOption) CloudShadowComponent {
	c := CloudShadowComponent{
		Opacity:            0.32,
		Coverage:           0.44,
		Scale:              460.0,
		Softness:           0.18,
		Speed:              26.0,
		Direction:          V(1.0, 0.25).Normalize(),
		Color:              color.RGBA{R: 18, G: 28, B: 48, A: 255},
		SyncWithWind:       true,
		SyncWithDaylight:   true,
		DaylightMultiplier: 1.0,
		Enabled:            true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// SetOpacity updates the cloud shadow opacity clamped to [0..1].
func (c *CloudShadowComponent) SetOpacity(opacity float64) {
	if c == nil {
		return
	}
	c.Opacity = Clamp(opacity, 0.0, 1.0)
}

// SetCoverage updates the cloud shadow coverage clamped to [0..1].
func (c *CloudShadowComponent) SetCoverage(coverage float64) {
	if c == nil {
		return
	}
	c.Coverage = Clamp(coverage, 0.0, 1.0)
}

// SetDaylightMultiplier updates the daylight attenuation factor clamped to [0..1].
func (c *CloudShadowComponent) SetDaylightMultiplier(mult float64) {
	if c == nil {
		return
	}
	c.DaylightMultiplier = Clamp(mult, 0.0, 1.0)
}

// Offset returns the current monotonically integrated world-space cloud drift offset.
func (c *CloudShadowComponent) Offset() Vector {
	if c == nil {
		return ZeroVector
	}
	return V(c.offsetX, c.offsetY)
}
