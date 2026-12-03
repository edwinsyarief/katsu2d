package katsu2d

import (
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
)

// WeatherType selects the active atmospheric weather preset simulated by WeatherSystem.
type WeatherType int

const (
	// WeatherClear disables precipitation and fades ambient fog out.
	WeatherClear WeatherType = iota
	// WeatherRain spawns 4 depth layers of wind-slanted rain streaks and ground ripples.
	WeatherRain
	// WeatherSnow spawns 3 depth layers of swaying and tumbling snowflakes.
	WeatherSnow
	// WeatherStorm spawns dense, fast wind-driven rain streaks, heavy ripples, and storm mist.
	WeatherStorm
	// WeatherBlizzard spawns dense, windswept tumbling snow and heavy cold haze.
	WeatherBlizzard
	// WeatherFog renders 3 depth layers of drifting low-alpha atmospheric mist banks without precipitation.
	WeatherFog
)

type weatherParticle struct {
	x, y      float64
	vx, vy    float64
	speed     float64
	size      float64
	length    float64
	alpha     float64
	phase     float64
	swayAmp   float64
	swayFreq  float64
	rotation  float64
	rotSpeed  float64
	drift     float64
	layer     uint8
	active    bool
}

type weatherRipple struct {
	x, y      float64
	age       float64
	life      float64
	startSize float64
	endSize   float64
	alpha     float64
	active    bool
}

type weatherFogBank struct {
	x, y       float64
	baseX      float64
	baseY      float64
	width      float64
	height     float64
	alpha      float64
	visAlpha   float64
	lifePhase  float64
	phase      float64
	speedScale float64
	layer      uint8
}

type lightningSeg struct {
	x1, y1    float64
	x2, y2    float64
	thickness float64
	alpha     float64
	isBranch  bool
}

// WeatherComponent stores atmospheric weather configuration and zero-allocation
// simulation buffers driven by WeatherSystem.
type WeatherComponent struct {
	Type            WeatherType
	TargetType      WeatherType
	Intensity       float64
	TargetIntensity float64
	TransitionSpeed float64

	FogDensity       float64
	TargetFogDensity float64
	FogColor         color.RGBA

	RainTextureID   int
	SnowTextureID   int
	FogTextureID    int
	RippleTextureID int

	MaxPrecipitation int
	MaxFogBanks      int
	MaxRipples       int

	// ZoneFilter optionally localizes weather rendering to specific world-space biomes/zones.
	// Return a weight in [0..1] for (worldX, worldY); <= 0.01 skips drawing that particle/fog bank.
	ZoneFilter func(worldX, worldY float64) float64

	// ThunderEnabled enables periodic double-peak lightning flashes and OnThunder callbacks
	// during WeatherStorm or heavy WeatherRain (Intensity >= 0.72).
	ThunderEnabled bool
	// LightningBoltsEnabled renders procedural forked lightning bolts and impact halos during strikes.
	// Defaults to true when ThunderEnabled is true.
	LightningBoltsEnabled bool
	// LightningAlpha exposes the live read-only lightning flash intensity in [0..1].
	LightningAlpha float64
	// OnThunder is invoked whenever a lightning strike fires with the strike intensity in (0..1].
	OnThunder func(intensity float64)
	// OnLightningStrike is invoked whenever a visible forked lightning bolt strikes a world position.
	OnLightningStrike func(worldPos Vector, intensity float64)

	Visible     bool
	OnUpdate    func(w *teishoku.World, entity teishoku.Entity, comp *WeatherComponent, dt float64)
	OnAfterDraw func(w *teishoku.World, entity teishoku.Entity, comp *WeatherComponent, rdr *BatchRenderer)

	// Internal zero-allocation state initialized lazily by WeatherSystem.
	precip               []weatherParticle
	ripples              []weatherRipple
	fogBanks             []weatherFogBank
	lightningSegs        []lightningSeg
	rippleAccum          float64
	elapsed              float64
	fogDriftX            float64
	fogDriftY            float64
	currentFogR          float64
	currentFogG          float64
	currentFogB          float64
	thunderCooldown      float64
	lightningAge         float64
	lightningDuration    float64
	lightningPeak        float64
	strikeX              float64
	strikeY              float64
	rngState             uint64
	seededKind           WeatherType
	lightningActive      bool
	hasStrikeBolt        bool
	lightningBoltsCustom bool
	fogColorInit         bool
	initialized          bool
	fogCustomSet         bool
}

// WeatherOption configures a WeatherComponent during construction.
type WeatherOption func(*WeatherComponent)

// WithWeatherType sets both the initial and target weather type and intensity immediately
// (along with default fog density and color unless overridden by WithWeatherFog).
func WithWeatherType(kind WeatherType, intensity float64) WeatherOption {
	return func(c *WeatherComponent) {
		intensity = Clamp(intensity, 0.0, 1.0)
		c.Type = kind
		c.TargetType = kind
		c.Intensity = intensity
		c.TargetIntensity = intensity
		if !c.fogCustomSet {
			dens, col := defaultWeatherFog(kind, intensity)
			c.FogDensity = dens
			c.TargetFogDensity = dens
			c.FogColor = col
		}
	}
}

// WithWeatherTransitionSpeed sets the cross-fade transition speed (units per second).
func WithWeatherTransitionSpeed(speed float64) WeatherOption {
	return func(c *WeatherComponent) {
		if speed > 0 {
			c.TransitionSpeed = speed
		}
	}
}

// WithWeatherFog sets the initial and target fog density [0..1] and tint color.
func WithWeatherFog(density float64, col color.RGBA) WeatherOption {
	return func(c *WeatherComponent) {
		density = Clamp(density, 0.0, 1.0)
		c.FogDensity = density
		c.TargetFogDensity = density
		c.FogColor = col
		c.fogCustomSet = true
	}
}

// WithWeatherTextures assigns texture IDs for rain, snow, fog, and ground ripples (-1 falls back to whiteDot).
func WithWeatherTextures(rainID, snowID, fogID, rippleID int) WeatherOption {
	return func(c *WeatherComponent) {
		c.RainTextureID = rainID
		c.SnowTextureID = snowID
		c.FogTextureID = fogID
		c.RippleTextureID = rippleID
	}
}

// WithWeatherRainTexture assigns the TextureManager ID for rain streaks (-1 for fallback).
func WithWeatherRainTexture(id int) WeatherOption {
	return func(c *WeatherComponent) {
		c.RainTextureID = id
	}
}

// WithWeatherSnowTexture assigns the TextureManager ID for snowflakes (-1 for fallback).
func WithWeatherSnowTexture(id int) WeatherOption {
	return func(c *WeatherComponent) {
		c.SnowTextureID = id
	}
}

// WithWeatherFogTexture assigns the TextureManager ID for soft fog banks (-1 for fallback).
func WithWeatherFogTexture(id int) WeatherOption {
	return func(c *WeatherComponent) {
		c.FogTextureID = id
	}
}

// WithWeatherRippleTexture assigns the TextureManager ID for ground rain ripples (-1 for fallback).
func WithWeatherRippleTexture(id int) WeatherOption {
	return func(c *WeatherComponent) {
		c.RippleTextureID = id
	}
}

// WithWeatherLimits configures the pre-allocated capacities for precipitation, fog banks, and ripples.
func WithWeatherLimits(maxPrecip, maxFogBanks, maxRipples int) WeatherOption {
	return func(c *WeatherComponent) {
		if maxPrecip >= 0 {
			c.MaxPrecipitation = maxPrecip
		}
		if maxFogBanks >= 0 {
			c.MaxFogBanks = maxFogBanks
		}
		if maxRipples >= 0 {
			c.MaxRipples = maxRipples
		}
	}
}

// WithWeatherZoneFilter registers a world-space biome/zone localization filter returning [0..1].
func WithWeatherZoneFilter(fn func(x, y float64) float64) WeatherOption {
	return func(c *WeatherComponent) {
		c.ZoneFilter = fn
	}
}

// WithWeatherThunder enables or disables dynamic lightning flashes and thunder callbacks
// during storms and heavy rain (Intensity >= 0.72).
func WithWeatherThunder(enabled bool) WeatherOption {
	return func(c *WeatherComponent) {
		c.ThunderEnabled = enabled
		if enabled && !c.lightningBoltsCustom {
			c.LightningBoltsEnabled = true
		}
	}
}

// WithWeatherLightningBolts enables or disables procedural forked lightning bolts on storm strikes.
func WithWeatherLightningBolts(enabled bool) WeatherOption {
	return func(c *WeatherComponent) {
		c.LightningBoltsEnabled = enabled
		c.lightningBoltsCustom = true
	}
}

// WithWeatherOnThunder registers a callback invoked whenever a lightning strike triggers.
func WithWeatherOnThunder(fn func(float64)) WeatherOption {
	return func(c *WeatherComponent) {
		c.OnThunder = fn
	}
}

// WithWeatherOnLightningStrike registers a callback invoked with the world impact position
// and strike intensity whenever a forked lightning bolt strikes.
func WithWeatherOnLightningStrike(fn func(Vector, float64)) WeatherOption {
	return func(c *WeatherComponent) {
		c.OnLightningStrike = fn
	}
}

// WithWeatherVisible sets whether the weather effect is rendered.
func WithWeatherVisible(visible bool) WeatherOption {
	return func(c *WeatherComponent) {
		c.Visible = visible
	}
}

// WithWeatherOnUpdate registers a callback invoked during WeatherSystem.Update.
func WithWeatherOnUpdate(fn func(w *teishoku.World, entity teishoku.Entity, comp *WeatherComponent, dt float64)) WeatherOption {
	return func(c *WeatherComponent) {
		c.OnUpdate = fn
	}
}

// WithWeatherOnAfterDraw registers a callback invoked immediately after WeatherSystem finishes drawing this entity.
func WithWeatherOnAfterDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *WeatherComponent, rdr *BatchRenderer)) WeatherOption {
	return func(c *WeatherComponent) {
		c.OnAfterDraw = fn
	}
}

// NewWeatherComponent creates a WeatherComponent with sensible defaults
// (MaxPrecipitation: 280, MaxFogBanks: 18, MaxRipples: 48, Visible: true, texture IDs: -1).
func NewWeatherComponent(opts ...WeatherOption) WeatherComponent {
	c := WeatherComponent{
		Type:             WeatherClear,
		TargetType:       WeatherClear,
		TransitionSpeed:  0.75,
		FogColor:         color.RGBA{R: 205, G: 218, B: 230, A: 255},
		RainTextureID:    -1,
		SnowTextureID:    -1,
		FogTextureID:     -1,
		RippleTextureID:  -1,
		MaxPrecipitation:      280,
		MaxFogBanks:           18,
		MaxRipples:            48,
		LightningBoltsEnabled: true,
		Visible:               true,
		rngState:              0x9e3779b97f4a7c15,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// SetWeather smoothly cross-fades the weather to kind at the given intensity [0..1],
// automatically configuring an appropriate target fog density and tint unless SetFog is called afterward.
func (c *WeatherComponent) SetWeather(kind WeatherType, intensity float64) {
	intensity = Clamp(intensity, 0.0, 1.0)
	c.TargetType = kind
	c.TargetIntensity = intensity
	dens, col := defaultWeatherFog(kind, intensity)
	c.TargetFogDensity = dens
	c.FogColor = col
	c.fogCustomSet = false
}

// SetFog sets the target fog density [0..1] and tint color, overriding automatic weather fog defaults.
func (c *WeatherComponent) SetFog(density float64, col color.RGBA) {
	c.TargetFogDensity = Clamp(density, 0.0, 1.0)
	c.FogColor = col
	c.fogCustomSet = true
}

// TriggerLightning triggers a dramatic forked lightning bolt striking worldPos with the given intensity (0..1].
// It reuses pre-allocated segment storage with zero heap allocations after warm-up and invokes
// OnLightningStrike and OnThunder callbacks when registered.
func (c *WeatherComponent) TriggerLightning(worldPos Vector, intensity float64) {
	if c == nil {
		return
	}
	if intensity <= 0 {
		intensity = 0.85
	}
	intensity = Clamp(intensity, 0.2, 1.0)
	c.lightningActive = true
	c.lightningAge = 0
	c.lightningDuration = c.nextRandRange(0.48, 0.70)
	c.lightningPeak = intensity
	c.LightningAlpha = Clamp(intensity*0.92, 0.0, 1.0)
	c.strikeX = worldPos.X
	c.strikeY = worldPos.Y
	c.hasStrikeBolt = true
	c.generateLightningBolt(worldPos.X, worldPos.Y, intensity)

	if c.OnLightningStrike != nil {
		c.OnLightningStrike(worldPos, intensity)
	}
	if c.OnThunder != nil {
		c.OnThunder(intensity)
	}
}

// LastStrikePos returns the world-space impact position of the current/last lightning strike
// and whether a lightning strike bolt is currently active.
func (c *WeatherComponent) LastStrikePos() (Vector, bool) {
	if c == nil || !c.hasStrikeBolt {
		return ZeroVector, false
	}
	return V(c.strikeX, c.strikeY), true
}

func (c *WeatherComponent) generateLightningBolt(sx, sy, intensity float64) {
	const segCap = 64
	if cap(c.lightningSegs) < segCap {
		c.lightningSegs = make([]lightningSeg, 0, segCap)
	} else {
		c.lightningSegs = c.lightningSegs[:0]
	}

	startX := sx + c.nextRandRange(-55.0, 55.0)
	startY := sy - c.nextRandRange(280.0, 420.0)
	trunkSteps := 10 + int(c.nextRandFloat()*5.0) // 10..14 trunk segments
	if trunkSteps > 14 {
		trunkSteps = 14
	}

	var nodes [16]Vector
	nodes[0] = V(startX, startY)
	nodes[trunkSteps] = V(sx, sy)

	lat := 0.0
	for k := 1; k < trunkSteps; k++ {
		t := float64(k) / float64(trunkSteps)
		env := math.Sin(t * math.Pi)
		lat = lat*0.48 + c.nextRandRange(-26.0, 26.0)
		nx := Lerp(startX, sx, t) + lat*(0.35+0.65*env)
		ny := Lerp(startY, sy, t) + c.nextRandRange(-6.0, 6.0)*env
		nodes[k] = V(nx, ny)
	}

	thickScale := 0.8 + 0.3*intensity
	for k := 0; k < trunkSteps; k++ {
		t := float64(k) / float64(trunkSteps)
		c.lightningSegs = append(c.lightningSegs, lightningSeg{
			x1:        nodes[k].X,
			y1:        nodes[k].Y,
			x2:        nodes[k+1].X,
			y2:        nodes[k+1].Y,
			thickness: Lerp(3.5, 2.0, t) * thickScale,
			alpha:     1.0,
			isBranch:  false,
		})
	}

	numBranches := 2 + int(c.nextRandFloat()*3.0) // 2..4 diagonal branches
	if numBranches > 4 {
		numBranches = 4
	}
	sideFlip := 0
	if c.nextRandFloat() < 0.5 {
		sideFlip = 1
	}
	spanNodes := trunkSteps - 4
	if spanNodes < 1 {
		spanNodes = 1
	}

	for b := 0; b < numBranches; b++ {
		nodeIdx := 2 + (b*spanNodes)/numBranches
		if c.nextRandFloat() < 0.5 && nodeIdx+1 <= trunkSteps-2 {
			nodeIdx++
		}
		if nodeIdx > trunkSteps-2 {
			nodeIdx = trunkSteps - 2
		}

		side := 1.0
		if (b+sideFlip)&1 == 1 {
			side = -1.0
		}
		dir := V(side*c.nextRandRange(0.45, 0.95), c.nextRandRange(0.55, 1.05)).Normalize()
		bx, by := nodes[nodeIdx].X, nodes[nodeIdx].Y

		branchSteps := 3 + int(c.nextRandFloat()*3.0) // 3..5 segments per branch
		if branchSteps > 5 {
			branchSteps = 5
		}
		for s := 0; s < branchSteps; s++ {
			if len(c.lightningSegs) >= cap(c.lightningSegs) {
				break
			}
			u := float64(s) / float64(branchSteps)
			stepLen := c.nextRandRange(22.0, 38.0) * (1.0 - 0.35*u)
			nx := bx + dir.X*stepLen + c.nextRandRange(-10.0, 10.0)
			ny := by + dir.Y*stepLen + c.nextRandRange(-4.0, 9.0)
			c.lightningSegs = append(c.lightningSegs, lightningSeg{
				x1:        bx,
				y1:        by,
				x2:        nx,
				y2:        ny,
				thickness: Lerp(2.1, 0.9, u) * thickScale,
				alpha:     Lerp(0.84, 0.34, u),
				isBranch:  true,
			})
			bx, by = nx, ny
		}
	}
}

func defaultWeatherFog(kind WeatherType, intensity float64) (float64, color.RGBA) {
	switch kind {
	case WeatherRain:
		return 0.36 * intensity, color.RGBA{R: 165, G: 185, B: 205, A: 255}
	case WeatherStorm:
		return 0.62 * intensity, color.RGBA{R: 122, G: 142, B: 168, A: 255}
	case WeatherSnow:
		return 0.38 * intensity, color.RGBA{R: 215, G: 228, B: 242, A: 255}
	case WeatherBlizzard:
		return 0.72 * intensity, color.RGBA{R: 205, G: 220, B: 238, A: 255}
	case WeatherFog:
		return Clamp(0.85*intensity, 0.0, 1.0), color.RGBA{R: 196, G: 212, B: 224, A: 255}
	default:
		return 0.0, color.RGBA{R: 205, G: 218, B: 230, A: 255}
	}
}

func (c *WeatherComponent) nextRandFloat() float64 {
	x := c.rngState
	if x == 0 {
		x = 0x9e3779b97f4a7c15
	}
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	c.rngState = x
	return float64((x*2685821657736338717)>>11) * (1.0 / (1 << 53))
}

func (c *WeatherComponent) nextRandRange(lo, hi float64) float64 {
	return lo + c.nextRandFloat()*(hi-lo)
}
