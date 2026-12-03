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

const (
	weatherMaxScorches      = 8
	weatherMaxCrackSegments = 48
	defaultScorchDuration   = 12.0
)

type lightningSeg struct {
	x1, y1      float64
	x2, y2      float64
	thickness   float64
	alpha       float64
	crumbleTime float64
	depth       uint8
	isBranch    bool
}

type lightningCrackSeg struct {
	x1, y1   float64
	x2, y2   float64
	distNorm float64
	width    float64
}

type lightningScorch struct {
	active       bool
	x, y         float64
	age          float64
	fadeDuration float64
	heatDuration float64
	intensity    float64
	seed         uint64
	crackCount   int
	cracks       [weatherMaxCrackSegments]lightningCrackSeg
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
	// SparkTextureID optionally assigns a TextureManager ID used by WeatherSystem to spawn
	// Katsu2D ParticleComponent fire sparks, electric plasma sparks, and rising embers on lightning impact.
	SparkTextureID int

	MaxPrecipitation int
	MaxFogBanks      int
	MaxRipples       int

	// ZoneFilter optionally localizes weather rendering to specific world-space biomes/zones.
	// Return a weight in [0..1] for (worldX, worldY); <= 0.01 skips drawing that particle/fog bank.
	ZoneFilter func(worldX, worldY float64) float64
	// WaterFilter optionally identifies world positions over water (ocean, lake, river).
	// When WaterFilter(x, y) returns true for a lightning strike, WeatherSystem suppresses
	// burnt scorch marks and fire sparks and instead triggers a massive water splash plume,
	// expanding splash crown, flash-boiled steam, and electric aqua water flash.
	WaterFilter func(worldX, worldY float64) bool

	// ThunderEnabled enables periodic double-peak lightning flashes and OnThunder callbacks
	// during WeatherStorm or heavy WeatherRain (Intensity >= 0.72).
	ThunderEnabled bool
	// LightningBoltsEnabled renders procedural forked lightning bolts and impact halos during strikes.
	// Defaults to true when ThunderEnabled is true.
	LightningBoltsEnabled bool
	// LightningLightEnabled automatically drives a pooled shadow-casting Katsu2D Light2DComponent
	// at the lightning impact position (electric flash + cooling ember afterglow). Defaults to true.
	LightningLightEnabled bool
	// ScorchDuration sets how long burnt ground scorch marks and Lichtenberg cracks persist
	// before fading out completely (in seconds; default 12.0). Set <= 0 to disable scorch marks.
	ScorchDuration float64
	// OrderableLightning delegates forked lightning bolt and impact-ring rendering to
	// OrderedSpriteSystem sorted by (LightningZ, strikeY) so foreground trees, pillars,
	// and characters naturally occlude bolts that strike behind them.
	OrderableLightning bool
	// LightningZ is the Z layer used by OrderedSpriteSystem when OrderableLightning is true.
	LightningZ float64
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
	scorches             [weatherMaxScorches]lightningScorch
	scorchNextSlot       int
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
	lightningStrokeIdx   int
	lightningTopY        float64
	pendingSparkStroke   int
	pendingSparkStrength float64
	scorchSmolderAccum   float64
	strikeX              float64
	strikeY              float64
	lightningLightEnt    teishoku.Entity
	hasLightningLight    bool
	rngState             uint64
	seededKind           WeatherType
	lightningActive      bool
	hasStrikeBolt        bool
	strikeOnWater        bool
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

// WithWeatherWaterFilter registers a world-space predicate reporting whether (x, y) is over water.
// Lightning bolts striking water suppress burnt scorch marks and fire embers, instead producing a
// realistic rising water splash plume, expanding water crown, flash-boiled steam, and electric aqua light.
func WithWeatherWaterFilter(fn func(x, y float64) bool) WeatherOption {
	return func(c *WeatherComponent) {
		c.WaterFilter = fn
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

// WithWeatherOrderableLightning delegates forked lightning bolt and ground impact-ring
// rendering to OrderedSpriteSystem sorted by (z, strikeY) so foreground trees, pillars,
// and characters naturally occlude bolts that strike behind them.
func WithWeatherOrderableLightning(z float64) WeatherOption {
	return func(c *WeatherComponent) {
		c.OrderableLightning = true
		c.LightningZ = z
	}
}

// WithWeatherLightningSparkTexture assigns the TextureManager ID used to emit Katsu2D
// ParticleComponent fire sparks, electric plasma sparks, and rising embers on lightning impacts.
func WithWeatherLightningSparkTexture(id int) WeatherOption {
	return func(c *WeatherComponent) {
		c.SparkTextureID = id
	}
}

// WithWeatherLightningLight enables or disables the automatic shadow-casting Light2DComponent
// flashed at lightning strike positions (default true).
func WithWeatherLightningLight(enabled bool) WeatherOption {
	return func(c *WeatherComponent) {
		c.LightningLightEnabled = enabled
	}
}

// WithWeatherScorchDuration sets how long burnt ground scorch marks and Lichtenberg cracks
// remain visible before fading out completely (in seconds; default 12.0; <= 0 disables scorches).
func WithWeatherScorchDuration(seconds float64) WeatherOption {
	return func(c *WeatherComponent) {
		c.ScorchDuration = seconds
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
		Type:                  WeatherClear,
		TargetType:            WeatherClear,
		TransitionSpeed:       0.75,
		FogColor:              color.RGBA{R: 205, G: 218, B: 230, A: 255},
		RainTextureID:         -1,
		SnowTextureID:         -1,
		FogTextureID:          -1,
		RippleTextureID:       -1,
		SparkTextureID:        -1,
		MaxPrecipitation:      280,
		MaxFogBanks:           18,
		MaxRipples:            48,
		LightningBoltsEnabled: true,
		LightningLightEnabled: true,
		ScorchDuration:        defaultScorchDuration,
		Visible:               true,
		pendingSparkStroke:    -1,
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

const (
	lightningStroke1Time = 0.24
	lightningStroke2Time = 0.44
	lightningTotalDur    = 1.42
)

var pixelfxFlickerTable = [7]float64{1.0, 0.72, 0.30, 0.95, 0.50, 0.80, 0.22}

// lightningStrokeState evaluates the active pixelfx-style 3-stroke flicker cadence:
// strokeIdx (0..2), strokeAge (seconds since that stroke started), strokePower (0..1 flicker),
// and driftX (subtle wind drift of the ionized channel across re-strikes).
func (c *WeatherComponent) lightningStrokeState() (strokeIdx int, strokeAge, strokePower, driftX float64) {
	t := c.lightningAge
	switch {
	case t >= lightningStroke2Time:
		strokeIdx = 2
		strokeAge = t - lightningStroke2Time
		driftX = 4.5
	case t >= lightningStroke1Time:
		strokeIdx = 1
		strokeAge = t - lightningStroke1Time
		driftX = 2.0
	default:
		strokeIdx = 0
		strokeAge = t
		driftX = 0.0
	}

	var strokeScale float64
	switch strokeIdx {
	case 0:
		strokeScale = 1.0
	case 1:
		strokeScale = 0.82
	default:
		strokeScale = 0.58
	}

	frame := int(math.Floor(strokeAge*30.0 + 1e-4))
	if frame >= 0 && frame < len(pixelfxFlickerTable) {
		strokePower = pixelfxFlickerTable[frame] * strokeScale * c.lightningPeak
	}
	return strokeIdx, strokeAge, Clamp(strokePower, 0.0, 1.0), driftX
}

// TriggerLightning triggers a dramatic pixelfx-style forked lightning bolt striking worldPos
// with multi-stroke re-strike flicker, persistent ground scorch/cracks, dynamic light, and sparks.
// It reuses pre-allocated storage with zero heap allocations after warm-up and invokes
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
	c.lightningDuration = lightningTotalDur
	c.lightningPeak = intensity
	c.lightningStrokeIdx = 0
	c.LightningAlpha = Clamp(intensity, 0.0, 1.0)
	c.strikeX = worldPos.X
	c.strikeY = worldPos.Y
	c.hasStrikeBolt = true
	c.strikeOnWater = c.WaterFilter != nil && c.WaterFilter(worldPos.X, worldPos.Y)
	c.pendingSparkStroke = 0
	c.pendingSparkStrength = intensity
	c.generateLightningBolt(worldPos.X, worldPos.Y, intensity)
	if !c.strikeOnWater {
		c.addScorch(worldPos.X, worldPos.Y, intensity)
	}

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
	const segCap = 96
	if cap(c.lightningSegs) < segCap {
		c.lightningSegs = make([]lightningSeg, 0, segCap)
	} else {
		c.lightningSegs = c.lightningSegs[:0]
	}

	// Pixel-crisp midpoint-displacement zigzag trunk (16 segments, adapted from pixelfx's zigzag).
	startX := sx + c.nextRandRange(-36.0, 36.0)
	startY := sy - c.nextRandRange(300.0, 390.0)
	c.lightningTopY = startY

	const trunkSteps = 16
	var nodes [trunkSteps + 1]Vector
	nodes[0] = V(math.Round(startX), math.Round(startY))
	nodes[trunkSteps] = V(math.Round(sx), math.Round(sy))

	// Recursive 4-level midpoint subdivision on fixed stack array (0 -> 16).
	spanLen := math.Hypot(sx-startX, sy-startY)
	off := spanLen * 0.17
	for step := trunkSteps; step >= 2; step >>= 1 {
		half := step >> 1
		for i := 0; i < trunkSteps; i += step {
			a := nodes[i]
			b := nodes[i+step]
			dx, dy := b.X-a.X, b.Y-a.Y
			l := math.Hypot(dx, dy)
			if l < 1 {
				l = 1
			}
			nx, ny := -dy/l, dx/l
			disp := c.nextRandRange(-off, off)
			nodes[i+half] = V(
				math.Round((a.X+b.X)*0.5+nx*disp),
				math.Round((a.Y+b.Y)*0.5+ny*disp),
			)
		}
		off *= 0.52
	}

	thickScale := 0.85 + 0.25*intensity
	spanY := math.Max(1.0, sy-startY)
	for k := 0; k < trunkSteps; k++ {
		t := float64(k) / float64(trunkSteps)
		midY := (nodes[k].Y + nodes[k+1].Y) * 0.5
		topFrac := Clamp((midY-startY)/spanY, 0.0, 1.0)
		// Top-down randomized channel breakup after final stroke (pixelfx style).
		crumble := lightningStroke2Time + 0.24 + 0.70*(0.52*c.nextRandFloat()+0.48*topFrac)
		c.lightningSegs = append(c.lightningSegs, lightningSeg{
			x1:          nodes[k].X,
			y1:          nodes[k].Y,
			x2:          nodes[k+1].X,
			y2:          nodes[k+1].Y,
			thickness:   Lerp(3.6, 2.2, t) * thickScale,
			alpha:       1.0,
			crumbleTime: crumble,
			depth:       0,
			isBranch:    false,
		})
	}

	// Level-1 & Level-2 branching forks thinning as they split.
	numBranches := 3 + int(c.nextRandFloat()*3.0) // 3..5 primary forks
	if numBranches > 5 {
		numBranches = 5
	}
	sideFlip := 0
	if c.nextRandFloat() < 0.5 {
		sideFlip = 1
	}
	spanNodes := trunkSteps - 5
	for b := 0; b < numBranches; b++ {
		nodeIdx := 2 + (b*spanNodes)/numBranches
		if c.nextRandFloat() < 0.5 && nodeIdx+1 <= trunkSteps-3 {
			nodeIdx++
		}
		side := 1.0
		if (b+sideFlip)&1 == 1 {
			side = -1.0
		}
		dir := V(side*c.nextRandRange(0.45, 0.95), c.nextRandRange(0.55, 1.05)).Normalize()
		bx, by := nodes[nodeIdx].X, nodes[nodeIdx].Y

		branchSteps := 4 + int(c.nextRandFloat()*3.0) // 4..6 segments
		if branchSteps > 6 {
			branchSteps = 6
		}
		for s := 0; s < branchSteps; s++ {
			if len(c.lightningSegs) >= cap(c.lightningSegs) {
				break
			}
			u := float64(s) / float64(branchSteps)
			stepLen := c.nextRandRange(18.0, 32.0) * (1.0 - 0.30*u)
			nx := math.Round(bx + dir.X*stepLen + c.nextRandRange(-9.0, 9.0))
			ny := math.Round(by + dir.Y*stepLen + c.nextRandRange(-3.0, 8.0))
			if ny > sy-4 {
				ny = math.Round(sy - 4)
			}
			c.lightningSegs = append(c.lightningSegs, lightningSeg{
				x1:          bx,
				y1:          by,
				x2:          nx,
				y2:          ny,
				thickness:   Lerp(2.1, 1.0, u) * thickScale,
				alpha:       Lerp(0.92, 0.42, u),
				crumbleTime: lightningStroke2Time + 0.16,
				depth:       1,
				isBranch:    true,
			})

			// Occasional level-2 sub-twig split off mid-fork.
			if s == 1 && c.nextRandFloat() < 0.65 && len(c.lightningSegs)+2 < cap(c.lightningSegs) {
				twigDir := V(dir.X*0.6+side*c.nextRandRange(0.4, 0.8), dir.Y*0.8+0.2).Normalize()
				tx, ty := nx, ny
				for ts := 0; ts < 2; ts++ {
					tnx := math.Round(tx + twigDir.X*c.nextRandRange(12.0, 20.0) + c.nextRandRange(-5.0, 5.0))
					tny := math.Round(ty + twigDir.Y*c.nextRandRange(12.0, 20.0) + c.nextRandRange(-2.0, 5.0))
					if tny > sy-4 {
						tny = math.Round(sy - 4)
					}
					c.lightningSegs = append(c.lightningSegs, lightningSeg{
						x1:          tx,
						y1:          ty,
						x2:          tnx,
						y2:          tny,
						thickness:   Lerp(1.3, 0.8, float64(ts)*0.5) * thickScale,
						alpha:       Lerp(0.75, 0.35, float64(ts)*0.5),
						crumbleTime: lightningStroke2Time + 0.12,
						depth:       2,
						isBranch:    true,
					})
					tx, ty = tnx, tny
				}
			}

			bx, by = nx, ny
		}
	}
}

func (c *WeatherComponent) addScorch(sx, sy, intensity float64) {
	if c.ScorchDuration <= 0 {
		return
	}
	slot := c.scorchNextSlot
	c.scorchNextSlot = (c.scorchNextSlot + 1) % weatherMaxScorches

	sc := &c.scorches[slot]
	sc.active = true
	sc.x = math.Round(sx)
	sc.y = math.Round(sy)
	sc.age = 0
	sc.fadeDuration = c.ScorchDuration
	sc.heatDuration = math.Min(2.8, c.ScorchDuration*0.45)
	sc.intensity = intensity
	sc.seed = c.rngState ^ uint64(int64(sx)*73856093) ^ uint64(int64(sy)*19349663)
	sc.crackCount = 0

	// Generate 6 radiating Lichtenberg ground cracks lying flat in perspective ellipse (sy ~ 0.45).
	const reach = 42.0
	const crackStep = 5.5
	for i := 0; i < 6; i++ {
		var baseAng float64
		if i%2 == 0 {
			baseAng = c.nextRandRange(-0.55, 0.65)
		} else {
			baseAng = math.Pi + c.nextRandRange(-0.65, 0.55)
		}
		branchLen := reach * c.nextRandRange(0.55, 1.0)
		ang := baseAng
		cx := sc.x + c.nextRandRange(-2.0, 2.0)
		cy := sc.y + c.nextRandRange(-1.0, 2.0)
		dist := 0.0
		for dist < branchLen && sc.crackCount < weatherMaxCrackSegments {
			ang += c.nextRandRange(-0.36, 0.36)
			nx := cx + math.Cos(ang)*crackStep
			ny := cy + math.Sin(ang)*crackStep*0.46
			dist += crackStep
			sc.cracks[sc.crackCount] = lightningCrackSeg{
				x1:       cx,
				y1:       cy,
				x2:       nx,
				y2:       ny,
				distNorm: Clamp(dist/reach, 0.0, 1.0),
				width:    Lerp(2.4, 1.0, Clamp(dist/reach, 0.0, 1.0)),
			}
			sc.crackCount++

			// Sub-crack fork
			if dist > 10 && dist < branchLen*0.75 && c.nextRandFloat() < 0.28 && sc.crackCount+2 < weatherMaxCrackSegments {
				subSide := 1.0
				if c.nextRandFloat() < 0.5 {
					subSide = -1.0
				}
				subAng := ang + subSide*c.nextRandRange(0.55, 1.15)
				fx, fy := nx, ny
				fd := dist
				for sub := 0; sub < 2 && sc.crackCount < weatherMaxCrackSegments; sub++ {
					subAng += c.nextRandRange(-0.25, 0.25)
					fnx := fx + math.Cos(subAng)*(crackStep*0.85)
					fny := fy + math.Sin(subAng)*(crackStep*0.85)*0.46
					fd += crackStep * 0.85
					sc.cracks[sc.crackCount] = lightningCrackSeg{
						x1:       fx,
						y1:       fy,
						x2:       fnx,
						y2:       fny,
						distNorm: Clamp(fd/reach, 0.0, 1.0),
						width:    1.1,
					}
					sc.crackCount++
					fx, fy = fnx, fny
				}
			}
			cx, cy = nx, ny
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
