package katsu2d

import (
	"math"

	"github.com/edwinsyarief/teishoku"
)

// WindControllerComponent centralizes global ambient wind, traveling wind gusts,
// and radial force sources in a single ECS component. When paired with WindSystem
// and AutoSync == true, it synchronizes GrassControllerComponent, FoliageControllerComponent,
// ClothComponent, and ClothSystem automatically.
type WindControllerComponent struct {
	Direction      Vector
	Strength       float64
	Speed          float64
	Turbulence     float64
	AutoSync       bool
	Gusts          []StrongWindGust
	ForceSources   []ForceSource
	LocalWindBoost func(worldX, worldY float64) float64
	ElapsedTime    float64
}

// WindOption configures a WindControllerComponent during construction.
type WindOption func(*WindControllerComponent)

// WithWindDirection sets the ambient wind direction vector (normalized automatically if non-zero).
func WithWindDirection(x, y float64) WindOption {
	return func(c *WindControllerComponent) {
		c.SetDirection(V(x, y))
	}
}

// WithWindAngle sets the ambient wind direction from an angle in radians.
func WithWindAngle(rad float64) WindOption {
	return func(c *WindControllerComponent) {
		c.SetAngle(rad)
	}
}

// WithWindStrength sets the ambient wind strength clamped to [0..2].
func WithWindStrength(strength float64) WindOption {
	return func(c *WindControllerComponent) {
		c.SetStrength(strength)
	}
}

// WithWindSpeed sets the ambient wind wave speed multiplier.
func WithWindSpeed(speed float64) WindOption {
	return func(c *WindControllerComponent) {
		if speed < 0 {
			speed = 0
		}
		c.Speed = speed
	}
}

// WithWindTurbulence sets the ambient wind turbulence factor (>= 0).
func WithWindTurbulence(turbulence float64) WindOption {
	return func(c *WindControllerComponent) {
		if turbulence < 0 {
			turbulence = 0
		}
		c.Turbulence = turbulence
	}
}

// WithWindAutoSync enables or disables automatic syncing to grass, foliage, and cloth controllers.
func WithWindAutoSync(autoSync bool) WindOption {
	return func(c *WindControllerComponent) {
		c.AutoSync = autoSync
	}
}

// WithWindLocalBoost registers a world-space callback returning extra local wind strength (>= 0)
// at (x, y) (e.g. storm or heavy-rain wind zones anchored in world space).
func WithWindLocalBoost(fn func(x, y float64) float64) WindOption {
	return func(c *WindControllerComponent) {
		c.LocalWindBoost = fn
	}
}

// NewWindControllerComponent creates a WindControllerComponent with default settings
// (Direction: (1, 0), Strength: 0.45, Speed: 1.0, Turbulence: 0.25, AutoSync: true).
func NewWindControllerComponent(opts ...WindOption) WindControllerComponent {
	c := WindControllerComponent{
		Direction:  V(1, 0),
		Strength:   0.45,
		Speed:      1.0,
		Turbulence: 0.25,
		AutoSync:   true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// SetDirection updates the unit wind direction vector when dir is non-zero.
func (c *WindControllerComponent) SetDirection(dir Vector) {
	if !dir.IsZero() {
		c.Direction = dir.Normalize()
	}
}

// SetAngle sets the wind direction unit vector from an angle in radians.
func (c *WindControllerComponent) SetAngle(rad float64) {
	sin, cos := math.Sincos(rad)
	c.Direction = V(cos, sin)
}

// Angle returns the current wind direction angle in radians.
func (c *WindControllerComponent) Angle() float64 {
	return math.Atan2(c.Direction.Y, c.Direction.X)
}

// SetStrength sets the ambient wind strength, clamped to [0..2].
func (c *WindControllerComponent) SetStrength(strength float64) {
	c.Strength = Clamp(strength, 0.0, 2.0)
}

// SetLocalWindBoost sets or clears the world-space local wind boost callback.
func (c *WindControllerComponent) SetLocalWindBoost(fn func(worldX, worldY float64) float64) {
	c.LocalWindBoost = fn
}

// AddGust normalizes the gust direction (deriving it from EndPos - StartPos if zero),
// marks it active, and appends it to Gusts.
func (c *WindControllerComponent) AddGust(gust StrongWindGust) {
	if gust.Direction.IsZero() {
		diff := gust.EndPos.Sub(gust.StartPos)
		if !diff.IsZero() {
			gust.Direction = diff.Normalize()
		}
	} else {
		gust.Direction = gust.Direction.Normalize()
	}
	gust.Active = true
	c.Gusts = append(c.Gusts, gust)
}

// SetForceSources replaces the active radial force sources while reusing slice capacity.
func (c *WindControllerComponent) SetForceSources(sources ...ForceSource) {
	c.ForceSources = append(c.ForceSources[:0], sources...)
}

// AddForceSource appends a radial force source to ForceSources.
func (c *WindControllerComponent) AddForceSource(source ForceSource) {
	c.ForceSources = append(c.ForceSources, source)
}

// ClearForceSources removes all radial force sources while retaining slice capacity.
func (c *WindControllerComponent) ClearForceSources() {
	c.ForceSources = c.ForceSources[:0]
}

// EffectiveWind returns the current global wind vector combining Direction, Strength,
// and time-varying Turbulence modulation.
func (c *WindControllerComponent) EffectiveWind() Vector {
	if c == nil {
		return Vector{}
	}
	dir := c.Direction
	if dir.IsZero() {
		dir = V(1, 0)
	} else {
		dir = dir.Normalize()
	}
	turb := 0.0
	if c.Turbulence > 0 {
		t := c.ElapsedTime * math.Max(0.1, c.Speed)
		turb = (math.Sin(t*1.7)*0.6 + math.Sin(t*3.1+1.3)*0.4) * c.Turbulence * 0.35
	}
	mag := math.Max(0.0, c.Strength*(1.0+turb))
	return dir.ScaleF(mag)
}

// EffectiveWindAt returns the wind vector at a world position, combining EffectiveWind
// with local world-space boosts and contributions from any active traveling gusts covering pos.
func (c *WindControllerComponent) EffectiveWindAt(pos Vector) Vector {
	if c == nil {
		return Vector{}
	}
	wind := c.EffectiveWind()
	dir := c.Direction
	if dir.IsZero() {
		dir = V(1, 0)
	} else {
		dir = dir.Normalize()
	}
	if c.Turbulence > 0 {
		t := c.ElapsedTime * math.Max(0.1, c.Speed)
		spatial := math.Sin(pos.X*0.0045+pos.Y*0.003-t*1.9) * c.Turbulence * 0.18 * c.Strength
		wind.X += dir.X * spatial
		wind.Y += dir.Y * spatial
	}
	if c.LocalWindBoost != nil {
		localBoost := math.Max(0.0, c.LocalWindBoost(pos.X, pos.Y))
		if localBoost > 0 {
			wind.X += dir.X * localBoost
			wind.Y += dir.Y * localBoost
		}
	}
	for i := range c.Gusts {
		g := &c.Gusts[i]
		if !g.Active || g.Duration <= 0 || g.ElapsedTime >= g.Duration {
			continue
		}
		halfLen := g.Length * 0.5
		halfW := g.Width * 0.5
		if halfLen <= 0 || halfW <= 0 {
			continue
		}
		mul := 1.0
		if g.FadeInDuration > 0 && g.ElapsedTime < g.FadeInDuration {
			mul = g.ElapsedTime / g.FadeInDuration
		} else if g.FadeOutDuration > 0 && g.ElapsedTime > g.Duration-g.FadeOutDuration {
			mul = (g.Duration - g.ElapsedTime) / g.FadeOutDuration
		}
		mul = Clamp(mul, 0.0, 1.0)

		progress := Clamp(g.ElapsedTime/g.Duration, 0.0, 1.0)
		gPos := g.StartPos.Add(g.EndPos.Sub(g.StartPos).ScaleF(progress))
		relX := pos.X - gPos.X
		relY := pos.Y - gPos.Y
		distAlong := math.Abs(relX*g.Direction.X + relY*g.Direction.Y)
		perpDist := math.Abs(relX*g.Direction.Y - relY*g.Direction.X)
		if perpDist >= halfW || distAlong >= halfLen {
			continue
		}
		wSmooth := 1.0 - perpDist/halfW
		lSmooth := 1.0 - distAlong/halfLen
		falloff := (wSmooth * wSmooth) * (lSmooth * lSmooth)
		boost := g.Strength * mul * falloff
		wind.X += g.Direction.X * boost
		wind.Y += g.Direction.Y * boost
	}
	return wind
}

// GetWindController returns the first WindControllerComponent present in world, or nil if none exists.
func GetWindController(w *teishoku.World) *WindControllerComponent {
	if w == nil {
		return nil
	}
	var found *WindControllerComponent
	filter := teishoku.NewFilter[WindControllerComponent](w)
	q := filter.Query()
	if q.Next() {
		found = q.Get()
	}
	return found
}
