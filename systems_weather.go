package katsu2d

import (
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

const (
	weatherDefaultViewW = 1280.0
	weatherDefaultViewH = 720.0
	weatherWrapMargin   = 96.0
	weatherFogTileW     = 2048.0
	weatherFogTileH     = 1536.0
)

type weatherPostUpdateOp struct {
	weatherEnt    teishoku.Entity
	updateLight   bool
	lightEnabled  bool
	lightX        float64
	lightY        float64
	lightRadius   float64
	lightInt      float64
	lightDayVis   float64
	lightDayShad  float64
	lightFlickAmp float64
	lightColor    color.RGBA

	spawnBurst    bool
	burstOnWater  bool
	burstStroke   int
	burstStrength float64
	burstX        float64
	burstY        float64

	spawnSmolder bool
	smolderX     float64
	smolderY     float64
	smolderHeat  float64
}

type weatherGroundPass struct {
	sys *WeatherSystem
}

func (p *weatherGroundPass) Initialize(w *teishoku.World) {
	if p != nil && p.sys != nil {
		p.sys.Initialize(w)
	}
}

func (p *weatherGroundPass) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if p != nil && p.sys != nil {
		p.sys.DrawGround(w, rdr)
	}
}

// WeatherSystem simulates and renders multi-depth atmospheric weather (wind-slanted rain +
// ground ripples, swaying/tumbling snow, 3-depth drifting fog banks, pixelfx-style multi-stroke
// forked lightning bolts with ground scorch marks, dynamic Light2D flashes, and ParticleComponent
// fire/plasma sparks) driven automatically by WindControllerComponent when present in the world.
type WeatherSystem struct {
	weatherFilter   *teishoku.Filter[WeatherComponent]
	windFilter      *teishoku.Filter[WindControllerComponent]
	weatherBuilder  *teishoku.Builder[WeatherComponent]
	lightBuilder    *teishoku.Builder2[TransformComponent, Light2DComponent]
	particleBuilder *teishoku.Builder3[TransformComponent, SpriteComponent, ParticleComponent]
	tmHandle        teishoku.ResourceHandle[TextureManager]
	camHandle       teishoku.ResourceHandle[ActiveCamera]
	displayHandle   teishoku.ResourceHandle[HiResDisplaySize]
	pendingOps      []weatherPostUpdateOp
	groundPass      weatherGroundPass
	groundPassDrawn bool
	initialized     bool
}

// NewWeatherSystem creates a new WeatherSystem.
func NewWeatherSystem() *WeatherSystem {
	s := &WeatherSystem{
		pendingOps: make([]weatherPostUpdateOp, 0, 8),
	}
	s.groundPass.sys = s
	return s
}

// GroundPass returns a DrawSystem that renders persistent ground-level weather effects
// (burnt lightning scorch marks and glowing/cooling Lichtenberg cracks) on the terrain layer
// before LightingSystem.GroundPass() and OrderedSpriteSystem. If GroundPass is not registered,
// WeatherSystem.Draw renders them automatically as a backwards-compatible fallback.
func (s *WeatherSystem) GroundPass() DrawSystem {
	s.groundPass.sys = s
	return &s.groundPass
}

// Initialize caches the ECS filters, builders, and resource handles required by WeatherSystem.
func (s *WeatherSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.weatherFilter = teishoku.NewFilter[WeatherComponent](w)
	s.windFilter = teishoku.NewFilter[WindControllerComponent](w)
	s.weatherBuilder = teishoku.NewBuilder[WeatherComponent](w)
	s.lightBuilder = teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	s.particleBuilder = teishoku.NewBuilder3[TransformComponent, SpriteComponent, ParticleComponent](w)
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.displayHandle = teishoku.UseResource[HiResDisplaySize](w.Resources())
	s.initialized = true
}

func (s *WeatherSystem) resolveViewport(w *teishoku.World) (minX, minY, width, height, zoom float64) {
	cam := s.camHandle.Get()
	if cam == nil {
		if c := GetActiveCamera(w); c != nil {
			s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
			cam = c
		}
	}
	if cam != nil && cam.HasCamera {
		bw := cam.ViewBounds.Max.X - cam.ViewBounds.Min.X
		bh := cam.ViewBounds.Max.Y - cam.ViewBounds.Min.Y
		z := cam.Zoom
		if z <= 0 {
			z = 1.0
		}
		if bw > 0 && bh > 0 {
			return cam.ViewBounds.Min.X, cam.ViewBounds.Min.Y, bw, bh, z
		}
	}
	if disp := s.displayHandle.Get(); disp != nil && disp.Width > 0 && disp.Height > 0 {
		return 0, 0, float64(disp.Width), float64(disp.Height), 1.0
	}
	return 0, 0, weatherDefaultViewW, weatherDefaultViewH, 1.0
}

func weatherZoneWeight(c *WeatherComponent, x, y float64) float64 {
	if c.ZoneFilter == nil {
		return 1.0
	}
	return Clamp(c.ZoneFilter(x, y), 0.0, 1.0)
}

func (s *WeatherSystem) findWindController() *WindControllerComponent {
	chunks := s.windFilter.Chunks()
	for chunks.Next() {
		ctrls := chunks.Get()
		if len(ctrls) > 0 {
			return &ctrls[0]
		}
	}
	return nil
}

// Update advances weather transitions, wind-driven precipitation, ripples, drifting fog banks,
// and dynamic thunderstorm lightning (including scorch marks, pooled Light2D flashes, and
// ParticleComponent fire/plasma sparks) with zero per-frame heap allocations in steady state.
func (s *WeatherSystem) Update(w *teishoku.World, dt float64) {
	if w == nil || dt < 0 {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	s.groundPassDrawn = false
	s.pendingOps = s.pendingOps[:0]

	viewMinX, viewMinY, viewW, viewH, zoom := s.resolveViewport(w)
	center := V(viewMinX+viewW*0.5, viewMinY+viewH*0.5)
	windCtrl := s.findWindController()
	wind := V(0.22, 0.0)
	if windCtrl != nil {
		wind = windCtrl.EffectiveWindAt(center)
	}

	chunks := s.weatherFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		weathers := chunks.Get()
		for i := range entities {
			comp := &weathers[i]
			comp.elapsed += dt
			s.ensureInitialized(comp, viewMinX, viewMinY, viewW, viewH)
			s.updateTransition(comp, dt, viewMinX, viewMinY, viewW, viewH)
			s.updatePrecipitation(comp, dt, wind, windCtrl, center, viewMinX, viewMinY, viewW, viewH, zoom)
			s.updateRipples(comp, dt, viewMinX, viewMinY, viewW, viewH)
			s.updateFog(comp, dt, wind, viewMinX, viewMinY, viewW, viewH, zoom)
			s.updateThunder(comp, dt, viewMinX, viewMinY, viewW, viewH)
			hotScorchX, hotScorchY, hotScorchHeat := s.updateScorches(comp, dt)
			s.queueLightningEffects(entities[i], comp, dt, hotScorchX, hotScorchY, hotScorchHeat)

			if comp.OnUpdate != nil {
				comp.OnUpdate(w, entities[i], comp, dt)
			}
		}
	}

	if len(s.pendingOps) > 0 {
		s.applyPendingOps(w)
	}
}

func (s *WeatherSystem) ensureInitialized(c *WeatherComponent, viewMinX, viewMinY, viewW, viewH float64) {
	maxP := max(0, c.MaxPrecipitation)
	maxR := max(0, c.MaxRipples)
	maxF := max(0, c.MaxFogBanks)

	needsSeed := !c.initialized
	if len(c.precip) != maxP {
		if cap(c.precip) < maxP {
			c.precip = make([]weatherParticle, maxP)
		} else {
			c.precip = c.precip[:maxP]
		}
		needsSeed = true
	}
	if len(c.ripples) != maxR {
		if cap(c.ripples) < maxR {
			c.ripples = make([]weatherRipple, maxR)
		} else {
			c.ripples = c.ripples[:maxR]
		}
	}
	if len(c.fogBanks) != maxF {
		if cap(c.fogBanks) < maxF {
			c.fogBanks = make([]weatherFogBank, maxF)
		} else {
			c.fogBanks = c.fogBanks[:maxF]
		}
		seedFogBanks(c, viewMinX, viewMinY, viewW, viewH)
	}
	if cap(c.lightningSegs) < 64 {
		c.lightningSegs = make([]lightningSeg, 0, 64)
	}
	if !c.fogColorInit {
		const inv255 = 1.0 / 255.0
		c.currentFogR = float64(c.FogColor.R) * inv255
		c.currentFogG = float64(c.FogColor.G) * inv255
		c.currentFogB = float64(c.FogColor.B) * inv255
		c.fogColorInit = true
	}
	if needsSeed {
		seedPrecipitation(c, c.Type, viewMinX, viewMinY, viewW, viewH)
		if !c.initialized {
			seedFogBanks(c, viewMinX, viewMinY, viewW, viewH)
		}
		c.seededKind = c.Type
		c.initialized = true
	}
}

func (s *WeatherSystem) updateTransition(c *WeatherComponent, dt, viewMinX, viewMinY, viewW, viewH float64) {
	rate := c.TransitionSpeed
	if rate <= 0 {
		rate = 0.75
	}
	step := rate * dt

	if c.Type != c.TargetType {
		if c.Intensity > 0.01 {
			c.Intensity = math.Max(0.0, c.Intensity-step)
		} else {
			prevFamily := weatherPrecipFamily(c.Type)
			c.Type = c.TargetType
			c.Intensity = 0.0
			if weatherPrecipFamily(c.Type) != prevFamily || c.seededKind != c.Type {
				seedPrecipitation(c, c.Type, viewMinX, viewMinY, viewW, viewH)
				c.seededKind = c.Type
			}
		}
	} else {
		c.Intensity = moveTowardsScalar(c.Intensity, Clamp(c.TargetIntensity, 0.0, 1.0), step)
		if c.seededKind != c.Type {
			seedPrecipitation(c, c.Type, viewMinX, viewMinY, viewW, viewH)
			c.seededKind = c.Type
		}
	}

	c.FogDensity = moveTowardsScalar(c.FogDensity, Clamp(c.TargetFogDensity, 0.0, 1.0), step)

	const inv255 = 1.0 / 255.0
	targetR := float64(c.FogColor.R) * inv255
	targetG := float64(c.FogColor.G) * inv255
	targetB := float64(c.FogColor.B) * inv255
	if !c.fogColorInit {
		c.currentFogR = targetR
		c.currentFogG = targetG
		c.currentFogB = targetB
		c.fogColorInit = true
	} else {
		colorStep := Clamp(1.0-math.Exp(-rate*1.6*dt), 0.0, 1.0)
		c.currentFogR = Lerp(c.currentFogR, targetR, colorStep)
		c.currentFogG = Lerp(c.currentFogG, targetG, colorStep)
		c.currentFogB = Lerp(c.currentFogB, targetB, colorStep)
	}
}

func weatherPrecipFamily(kind WeatherType) int {
	switch kind {
	case WeatherRain, WeatherStorm:
		return 1
	case WeatherSnow, WeatherBlizzard:
		return 2
	default:
		return 0
	}
}

func moveTowardsScalar(curr, target, maxDelta float64) float64 {
	diff := target - curr
	if math.Abs(diff) <= maxDelta {
		return target
	}
	if diff > 0 {
		return curr + maxDelta
	}
	return curr - maxDelta
}

func seedPrecipitation(c *WeatherComponent, kind WeatherType, viewMinX, viewMinY, viewW, viewH float64) {
	simMinX := viewMinX - weatherWrapMargin
	simMinY := viewMinY - weatherWrapMargin
	simW := viewW + weatherWrapMargin*2.0
	simH := viewH + weatherWrapMargin*2.0

	isSnow := kind == WeatherSnow || kind == WeatherBlizzard
	for i := range c.precip {
		p := &c.precip[i]
		p.x = simMinX + c.nextRandFloat()*simW
		p.y = simMinY + c.nextRandFloat()*simH
		p.phase = c.nextRandRange(0, 2*math.Pi)
		p.active = true
		if isSnow {
			// 3 depth layers: far specks (0), mid swaying flakes (1), near spinning snowflakes (2)
			r := c.nextRandFloat()
			switch {
			case r < 0.42:
				p.layer = 0
				p.speed = c.nextRandRange(28, 42)
				p.size = c.nextRandRange(2.0, 3.5)
				p.alpha = c.nextRandRange(0.38, 0.54)
				p.swayAmp = c.nextRandRange(8, 16)
				p.swayFreq = c.nextRandRange(0.9, 1.5)
				p.rotSpeed = c.nextRandRange(-0.8, 0.8)
			case r < 0.78:
				p.layer = 1
				p.speed = c.nextRandRange(48, 72)
				p.size = c.nextRandRange(4.0, 6.5)
				p.alpha = c.nextRandRange(0.60, 0.78)
				p.swayAmp = c.nextRandRange(18, 32)
				p.swayFreq = c.nextRandRange(1.2, 2.0)
				p.rotSpeed = c.nextRandRange(-1.6, 1.6)
			default:
				p.layer = 2
				p.speed = c.nextRandRange(74, 106)
				p.size = c.nextRandRange(7.0, 10.5)
				p.alpha = c.nextRandRange(0.80, 0.96)
				p.swayAmp = c.nextRandRange(28, 46)
				p.swayFreq = c.nextRandRange(1.4, 2.4)
				p.rotSpeed = c.nextRandRange(-2.8, 2.8)
			}
			p.length = p.size
			p.rotation = c.nextRandRange(0, 2*math.Pi)
			p.drift = c.nextRandRange(-10, 10)
		} else {
			// 4 depth layers: far dim slow (0) -> near crisp fast glinting streaks (3)
			r := c.nextRandFloat()
			switch {
			case r < 0.30:
				p.layer = 0
				p.speed = c.nextRandRange(320, 390)
				p.length = c.nextRandRange(12, 17)
				p.size = 1.3
				p.alpha = c.nextRandRange(0.34, 0.48)
			case r < 0.58:
				p.layer = 1
				p.speed = c.nextRandRange(440, 530)
				p.length = c.nextRandRange(17, 23)
				p.size = 1.65
				p.alpha = c.nextRandRange(0.48, 0.64)
			case r < 0.82:
				p.layer = 2
				p.speed = c.nextRandRange(580, 690)
				p.length = c.nextRandRange(23, 31)
				p.size = 2.05
				p.alpha = c.nextRandRange(0.64, 0.80)
			default:
				p.layer = 3
				p.speed = c.nextRandRange(760, 910)
				p.length = c.nextRandRange(30, 42)
				p.size = 2.5
				p.alpha = c.nextRandRange(0.80, 0.95)
			}
			p.drift = c.nextRandRange(-16, 16)
			p.swayAmp = 0
			p.swayFreq = 0
			p.rotation = 0
			p.rotSpeed = 0
		}
	}
}

func seedFogBanks(c *WeatherComponent, viewMinX, viewMinY, viewW, viewH float64) {
	cx := viewMinX + viewW*0.5
	cy := viewMinY + viewH*0.5

	for i := range c.fogBanks {
		b := &c.fogBanks[i]
		b.layer = uint8(i % 3)
		b.baseX = c.nextRandFloat() * weatherFogTileW
		b.baseY = c.nextRandFloat() * weatherFogTileH
		b.x = cx + wrapSigned(b.baseX-cx, weatherFogTileW)
		b.y = cy + wrapSigned(b.baseY-cy, weatherFogTileH)
		b.phase = c.nextRandRange(0, 2*math.Pi)
		b.lifePhase = c.nextRandRange(0, 2*math.Pi)
		b.visAlpha = 0.0
		switch b.layer {
		case 0:
			// Far distant atmospheric mist clouds
			b.width = c.nextRandRange(440, 680)
			b.height = c.nextRandRange(210, 320)
			b.alpha = c.nextRandRange(0.26, 0.38)
			b.speedScale = 0.55
		case 1:
			// Mid drifting mist banks
			b.width = c.nextRandRange(320, 520)
			b.height = c.nextRandRange(160, 250)
			b.alpha = c.nextRandRange(0.30, 0.46)
			b.speedScale = 1.0
		default:
			// Near foreground wisps
			b.width = c.nextRandRange(240, 400)
			b.height = c.nextRandRange(115, 190)
			b.alpha = c.nextRandRange(0.26, 0.40)
			b.speedScale = 1.55
		}
	}
}

func (s *WeatherSystem) updatePrecipitation(c *WeatherComponent, dt float64, wind Vector, windCtrl *WindControllerComponent, center Vector, viewMinX, viewMinY, viewW, viewH, zoom float64) {
	family := weatherPrecipFamily(c.Type)
	if family == 0 || c.Intensity <= 0.005 || len(c.precip) == 0 {
		return
	}

	invZoom := Clamp(1.0/math.Max(zoom, 0.2), 1.0, 2.5)
	margin := weatherWrapMargin * invZoom
	simMinX := viewMinX - margin
	simMinY := viewMinY - margin
	simW := viewW + margin*2.0
	simH := viewH + margin*2.0
	if simW <= 1 || simH <= 1 {
		return
	}

	activeRatio := c.Intensity
	if c.Type == WeatherRain || c.Type == WeatherSnow {
		activeRatio *= 0.85
	}
	activeCount := int(math.Ceil(float64(len(c.precip)) * Clamp(activeRatio, 0.0, 1.0)))
	if activeCount > len(c.precip) {
		activeCount = len(c.precip)
	}

	if family == 1 {
		// Rain / Storm
		stormMul := 1.0
		windSlantMul := 1.0
		if c.Type == WeatherStorm {
			stormMul = 1.35
			windSlantMul = 1.45
		}
		speedScale := (0.85 + 0.35*c.Intensity) * stormMul

		var localBoostFn func(float64, float64) float64
		var windDir Vector
		baseWindX, baseWindY := wind.X, wind.Y
		if windCtrl != nil && windCtrl.LocalWindBoost != nil {
			localBoostFn = windCtrl.LocalWindBoost
			windDir = windCtrl.Direction
			if windDir.IsZero() {
				windDir = V(1, 0)
			} else {
				windDir = windDir.Normalize()
			}
			centerBoost := math.Max(0.0, localBoostFn(center.X, center.Y))
			baseWindX -= windDir.X * centerBoost
			baseWindY -= windDir.Y * centerBoost
		}

		for i := range activeCount {
			p := &c.precip[i]
			layerF := float64(p.layer)
			pWindX, pWindY := wind.X, wind.Y
			pSlantMul := windSlantMul
			pFallMul := 1.0
			if localBoostFn != nil {
				lb := Clamp(localBoostFn(p.x, p.y), 0.0, 2.5)
				pWindX = baseWindX + windDir.X*lb
				pWindY = baseWindY + windDir.Y*lb
				if lb > 0 {
					pSlantMul = windSlantMul * (1.0 + lb*0.45)
					pFallMul = 1.0 + lb*0.22
				}
			}
			vx := pWindX*(175.0+layerF*85.0)*pSlantMul + p.drift
			vy := p.speed*speedScale*pFallMul + pWindY*45.0
			if vy < 80.0 {
				vy = 80.0
			}
			p.vx = vx
			p.vy = vy
			p.x = wrapCoord(p.x+vx*dt, simMinX, simW)
			p.y = wrapCoord(p.y+vy*dt, simMinY, simH)
			p.rotation = math.Atan2(vy, vx) - math.Pi*0.5
		}
	} else {
		// Snow / Blizzard
		blizFallMul := 1.0
		blizWindMul := 1.0
		blizSpinMul := 1.0
		if c.Type == WeatherBlizzard {
			blizFallMul = 1.55
			blizWindMul = 2.15
			blizSpinMul = 2.0
		}
		speedScale := (0.80 + 0.35*c.Intensity) * blizFallMul
		elapsed := c.elapsed
		for i := range activeCount {
			p := &c.precip[i]
			layerF := float64(p.layer)
			sway := math.Sin(elapsed*p.swayFreq+p.phase) * p.swayAmp
			vx := wind.X*(82.0+layerF*48.0)*blizWindMul + sway + p.drift
			vy := p.speed*speedScale + wind.Y*30.0
			if vy < 14.0 {
				vy = 14.0
			}
			p.vx = vx
			p.vy = vy
			p.x = wrapCoord(p.x+vx*dt, simMinX, simW)
			p.y = wrapCoord(p.y+vy*dt, simMinY, simH)
			p.rotation += p.rotSpeed * dt * blizSpinMul
		}
	}
}

func (s *WeatherSystem) updateRipples(c *WeatherComponent, dt, viewMinX, viewMinY, viewW, viewH float64) {
	if len(c.ripples) == 0 {
		return
	}
	for i := range c.ripples {
		r := &c.ripples[i]
		if !r.active {
			continue
		}
		r.age += dt
		if r.age >= r.life {
			r.active = false
		}
	}

	isRain := c.Type == WeatherRain || c.Type == WeatherStorm
	if !isRain || c.Intensity <= 0.02 || viewW <= 0 || viewH <= 0 {
		return
	}

	rateMul := 3.2
	if c.Type == WeatherStorm {
		rateMul = 5.4
	}
	c.rippleAccum += float64(len(c.ripples)) * c.Intensity * rateMul * dt
	toSpawn := int(c.rippleAccum)
	if toSpawn <= 0 {
		return
	}
	c.rippleAccum -= float64(toSpawn)

	for i := range c.ripples {
		if toSpawn <= 0 {
			break
		}
		if c.ripples[i].active {
			continue
		}
		rx := viewMinX + c.nextRandFloat()*viewW
		ry := viewMinY + c.nextRandFloat()*viewH
		if c.ZoneFilter != nil {
			matched := false
			for attempt := 0; attempt < 10; attempt++ {
				if weatherZoneWeight(c, rx, ry) > 0.01 {
					matched = true
					break
				}
				rx = viewMinX + c.nextRandFloat()*viewW
				ry = viewMinY + c.nextRandFloat()*viewH
			}
			if !matched {
				toSpawn--
				continue
			}
		}
		c.ripples[i] = weatherRipple{
			x:         rx,
			y:         ry,
			age:       0,
			life:      c.nextRandRange(0.32, 0.62),
			startSize: c.nextRandRange(3.5, 6.0),
			endSize:   c.nextRandRange(16.0, 28.0),
			alpha:     c.nextRandRange(0.48, 0.80) * c.Intensity,
			active:    true,
		}
		toSpawn--
	}
}

func (s *WeatherSystem) updateFog(c *WeatherComponent, dt float64, wind Vector, viewMinX, viewMinY, viewW, viewH, _ float64) {
	if len(c.fogBanks) == 0 {
		return
	}
	fadeStep := Clamp(dt*1.6, 0.0, 1.0)
	if c.FogDensity <= 0.005 {
		for i := range c.fogBanks {
			if c.fogBanks[i].visAlpha > 0.0001 {
				c.fogBanks[i].visAlpha = Lerp(c.fogBanks[i].visAlpha, 0.0, fadeStep)
			} else {
				c.fogBanks[i].visAlpha = 0.0
			}
		}
		return
	}

	windLen := wind.Length()
	dir := wind
	if windLen < 1e-4 {
		dir = V(1, 0)
		windLen = 0.2
	} else {
		dir = dir.ScaleF(1.0 / windLen)
	}
	baseSpeed := 24.0 + windLen*78.0
	c.fogDriftX += dir.X * baseSpeed * dt
	c.fogDriftY += dir.Y * baseSpeed * dt

	cx := viewMinX + viewW*0.5
	cy := viewMinY + viewH*0.5
	const halfTileW = weatherFogTileW * 0.5
	const halfTileH = weatherFogTileH * 0.5
	const invEdgeBand = 1.0 / 0.22
	elapsed := c.elapsed

	for i := range c.fogBanks {
		b := &c.fogBanks[i]
		b.lifePhase += dt * (0.30 + 0.10*float64(b.layer))
		rawX := b.baseX + c.fogDriftX*b.speedScale
		rawY := b.baseY + c.fogDriftY*b.speedScale + math.Sin(elapsed*0.38+b.phase)*18.0

		wx := cx + wrapSigned(rawX-cx, weatherFogTileW)
		wy := cy + wrapSigned(rawY-cy, weatherFogTileH)

		// If the bank wrapped across the periodic world lattice seam, reset visAlpha
		// so it smoothly fades in on the entering edge with zero sudden pop.
		if math.Abs(wx-b.x) > weatherFogTileW*0.4 || math.Abs(wy-b.y) > weatherFogTileH*0.4 {
			b.visAlpha = 0.0
		}

		dxNorm := math.Abs(wx-cx) / halfTileW
		dyNorm := math.Abs(wy-cy) / halfTileH
		fx := Clamp((1.0-dxNorm)*invEdgeBand, 0.0, 1.0)
		fy := Clamp((1.0-dyNorm)*invEdgeBand, 0.0, 1.0)
		edgeFade := (fx * fx * (3.0 - 2.0*fx)) * (fy * fy * (3.0 - 2.0*fy))

		zoneW := weatherZoneWeight(c, wx, wy)
		targetVis := zoneW * edgeFade
		b.visAlpha = Lerp(b.visAlpha, targetVis, fadeStep)
		b.x = wx
		b.y = wy
	}
}

func (s *WeatherSystem) updateThunder(c *WeatherComponent, dt, viewMinX, viewMinY, viewW, viewH float64) {
	stormActive := c.ThunderEnabled && (c.Type == WeatherStorm || (c.Type == WeatherRain && c.Intensity >= 0.72))

	if c.lightningActive {
		c.lightningAge += dt
		if c.lightningDuration <= 0 || c.lightningAge >= c.lightningDuration {
			c.lightningActive = false
			c.hasStrikeBolt = false
			c.LightningAlpha = 0
		} else {
			strokeIdx, strokeAge, strokePower, _ := c.lightningStrokeState()
			if strokeIdx > c.lightningStrokeIdx {
				c.lightningStrokeIdx = strokeIdx
				c.pendingSparkStroke = strokeIdx
				c.pendingSparkStrength = c.lightningPeak * (1.0 - 0.22*float64(strokeIdx))
			}
			if strokePower > 0.005 {
				c.LightningAlpha = strokePower
			} else if strokeIdx < 2 {
				// Faint residual ionized channel shimmer between re-strikes.
				c.LightningAlpha = Clamp(0.08*c.lightningPeak*(1.0-Clamp(strokeAge/0.24, 0, 1)), 0, 1)
			} else {
				// Cooling channel tail after final stroke.
				rem := 1.0 - Clamp((c.lightningAge-lightningStroke2Time)/math.Max(0.1, c.lightningDuration-lightningStroke2Time), 0.0, 1.0)
				c.LightningAlpha = Clamp(0.10*c.lightningPeak*rem*rem, 0.0, 1.0)
			}
		}
		return
	}

	if !stormActive {
		c.LightningAlpha = 0
		c.hasStrikeBolt = false
		if c.thunderCooldown <= 0 {
			c.thunderCooldown = c.nextRandRange(4.5, 9.5)
		}
		return
	}

	if c.thunderCooldown <= 0 {
		c.thunderCooldown = c.nextRandRange(4.5, 9.5)
	}
	c.thunderCooldown -= dt
	if c.thunderCooldown <= 0 {
		c.thunderCooldown = c.nextRandRange(4.5, 9.5)
		strikeIntensity := Clamp(c.nextRandRange(0.65, 1.0)*(0.75+0.25*c.Intensity), 0.5, 1.0)

		marginX := math.Min(64.0, viewW*0.2)
		marginY := math.Min(64.0, viewH*0.2)
		sampleMinX := viewMinX + marginX
		sampleMinY := viewMinY + marginY
		sampleW := math.Max(1.0, viewW-marginX*2.0)
		sampleH := math.Max(1.0, viewH-marginY*2.0)

		var sx, sy float64
		foundStrike := false
		for range 24 {
			candX := sampleMinX + c.nextRandFloat()*sampleW
			candY := sampleMinY + c.nextRandFloat()*sampleH
			if weatherZoneWeight(c, candX, candY) >= 0.45 {
				sx = candX
				sy = candY
				foundStrike = true
				break
			}
		}

		center := V(viewMinX+viewW*0.5, viewMinY+viewH*0.5)
		if !foundStrike {
			c.hasStrikeBolt = false
			c.LightningAlpha = 0
			centerZone := weatherZoneWeight(c, center.X, center.Y)
			if centerZone > 0.05 && c.OnThunder != nil {
				c.OnThunder(strikeIntensity * centerZone * 0.5)
			}
			return
		}

		c.lightningActive = true
		c.lightningAge = 0
		c.lightningDuration = lightningTotalDur
		c.lightningPeak = strikeIntensity
		c.lightningStrokeIdx = 0
		c.LightningAlpha = Clamp(strikeIntensity, 0.0, 1.0)
		c.strikeX = sx
		c.strikeY = sy
		c.hasStrikeBolt = true
		c.strikeOnWater = c.WaterFilter != nil && c.WaterFilter(sx, sy)
		c.pendingSparkStroke = 0
		c.pendingSparkStrength = strikeIntensity
		c.generateLightningBolt(sx, sy, strikeIntensity)
		if !c.strikeOnWater {
			c.addScorch(sx, sy, strikeIntensity)
		}

		if c.OnLightningStrike != nil {
			c.OnLightningStrike(V(sx, sy), strikeIntensity)
		}
		if c.OnThunder != nil {
			zoneMul := math.Max(weatherZoneWeight(c, center.X, center.Y), weatherZoneWeight(c, sx, sy)*0.85)
			if zoneMul > 0.01 {
				c.OnThunder(strikeIntensity * Clamp(zoneMul, 0.0, 1.0))
			}
		}
	}
}

func (s *WeatherSystem) updateScorches(c *WeatherComponent, dt float64) (hotX, hotY, maxHeat float64) {
	for i := range c.scorches {
		sc := &c.scorches[i]
		if !sc.active {
			continue
		}
		sc.age += dt
		if sc.fadeDuration <= 0 || sc.age >= sc.fadeDuration {
			sc.active = false
			continue
		}
		if sc.heatDuration > 0 && sc.age < sc.heatDuration {
			u := Clamp(1.0-sc.age/sc.heatDuration, 0.0, 1.0)
			h := sc.intensity * math.Pow(u, 1.45)
			if h > maxHeat {
				maxHeat = h
				hotX = sc.x
				hotY = sc.y
			}
		}
	}
	return hotX, hotY, maxHeat
}

func (s *WeatherSystem) queueLightningEffects(ent teishoku.Entity, c *WeatherComponent, dt, hotScorchX, hotScorchY, hotScorchHeat float64) {
	var op weatherPostUpdateOp
	op.weatherEnt = ent
	needOp := false

	// 1. Dynamic shadow-casting Katsu2D Light2DComponent (electric bolt flash -> cooling fire ember glow).
	if c.LightningLightEnabled && (c.hasLightningLight || c.hasStrikeBolt || hotScorchHeat > 0.02) {
		op.updateLight = true
		needOp = true

		var strokePower float64
		if c.hasStrikeBolt {
			_, _, strokePower, _ = c.lightningStrokeState()
		}

		switch {
		case strokePower > 0.05:
			op.lightEnabled = true
			op.lightX = c.strikeX
			op.lightY = c.strikeY - 10.0
			if c.strikeOnWater {
				op.lightRadius = 360.0 + 120.0*c.lightningPeak
				op.lightInt = (1.65 + 1.10*c.lightningPeak) * (0.48 + 0.52*strokePower)
				op.lightColor = color.RGBA{R: 132, G: 234, B: 255, A: 255}
			} else {
				op.lightRadius = 330.0 + 110.0*c.lightningPeak
				op.lightInt = (1.55 + 1.05*c.lightningPeak) * (0.45 + 0.55*strokePower)
				op.lightColor = color.RGBA{R: 165, G: 224, B: 255, A: 255}
			}
			op.lightDayVis = 1.0
			op.lightDayShad = 0.78
			op.lightFlickAmp = 0.0
		case c.hasStrikeBolt && c.strikeOnWater && c.lightningAge < 0.90:
			// Brief cooling cyan-aqua subsurface glow on water (no fiery ember light on sea/river).
			u := 1.0 - Clamp((c.lightningAge-0.20)/0.70, 0.0, 1.0)
			if u > 0.03 {
				op.lightEnabled = true
				op.lightX = c.strikeX
				op.lightY = c.strikeY - 4.0
				op.lightRadius = 110.0 + 140.0*u
				op.lightInt = 0.95 * u * u * c.lightningPeak
				op.lightDayVis = 0.35
				op.lightDayShad = 0.15
				op.lightFlickAmp = 0.08
				op.lightColor = color.RGBA{R: 112, G: 224, B: 255, A: 255}
			} else {
				op.lightEnabled = false
			}
		case hotScorchHeat > 0.025:
			// Warm molten campfire-like ember light while a land scorch mark cools.
			op.lightEnabled = true
			op.lightX = hotScorchX
			op.lightY = hotScorchY - 4.0
			op.lightRadius = 75.0 + 105.0*hotScorchHeat
			op.lightInt = 1.25 * hotScorchHeat
			op.lightDayVis = 0.45
			op.lightDayShad = 0.28
			op.lightFlickAmp = 0.14
			op.lightColor = color.RGBA{R: 255, G: 138, B: 46, A: 255}
		default:
			op.lightEnabled = false
		}
	}

	// 2. Katsu2D ParticleComponent burst (massive water splash on sea/river, fire+plasma sparks on land).
	if c.pendingSparkStroke >= 0 {
		if c.SparkTextureID >= 0 {
			op.spawnBurst = true
			op.burstOnWater = c.strikeOnWater
			op.burstStroke = c.pendingSparkStroke
			op.burstStrength = c.pendingSparkStrength
			op.burstX = c.strikeX
			op.burstY = c.strikeY
			needOp = true
		}
		c.pendingSparkStroke = -1
	}

	// 3. Occasional rising hot embers & ash wisps from fresh smoldering scorch.
	if hotScorchHeat > 0.12 && c.SparkTextureID >= 0 {
		c.scorchSmolderAccum += dt * (7.0 * hotScorchHeat)
		if c.scorchSmolderAccum >= 1.0 {
			c.scorchSmolderAccum -= 1.0
			op.spawnSmolder = true
			op.smolderX = hotScorchX
			op.smolderY = hotScorchY
			op.smolderHeat = hotScorchHeat
			needOp = true
		}
	}

	if needOp {
		s.pendingOps = append(s.pendingOps, op)
	}
}

func (s *WeatherSystem) applyPendingOps(w *teishoku.World) {
	if s.weatherBuilder == nil {
		return
	}
	if !s.tmHandle.Has() {
		s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	}
	tm := s.tmHandle.Get()

	for i := range s.pendingOps {
		op := &s.pendingOps[i]
		comp := s.weatherBuilder.Get(op.weatherEnt)
		if comp == nil {
			continue
		}

		if op.updateLight && s.lightBuilder != nil {
			if !comp.hasLightningLight && op.lightEnabled {
				lt := NewTransformComponent()
				lt.Position = Point{X: op.lightX, Y: op.lightY}
				lt.Z = 1
				l := NewPointLight2D(
					op.lightRadius,
					op.lightColor,
					WithLightIntensity(op.lightInt),
					WithLightFalloff(1.5),
					WithLightCastShadows(true),
					WithLightDaylightVisible(op.lightDayVis),
					WithLightDaylightShadowStrength(op.lightDayShad),
					WithLightFlicker(op.lightFlickAmp, 11.0, 0),
				)
				comp.lightningLightEnt = s.lightBuilder.NewEntityWith(lt, l)
				comp.hasLightningLight = true
			} else if comp.hasLightningLight {
				tr, l := s.lightBuilder.Get(comp.lightningLightEnt)
				if tr != nil && l != nil {
					l.Enabled = op.lightEnabled
					if op.lightEnabled {
						tr.Position.X = op.lightX
						tr.Position.Y = op.lightY
						l.Radius = op.lightRadius
						l.Intensity = op.lightInt
						l.Color = op.lightColor
						l.DaylightVisible = op.lightDayVis
						l.DaylightShadowStrength = op.lightDayShad
						l.FlickerAmp = op.lightFlickAmp
					}
				} else {
					comp.hasLightningLight = false
				}
			}
		}

		if op.spawnBurst && s.particleBuilder != nil && tm != nil && comp.SparkTextureID >= 0 {
			if op.burstOnWater {
				s.spawnLightningWaterSplashParticles(comp, tm, op.burstX, op.burstY, op.burstStroke, op.burstStrength)
			} else {
				s.spawnLightningImpactParticles(comp, tm, op.burstX, op.burstY, op.burstStroke, op.burstStrength)
			}
		}
		if op.spawnSmolder && s.particleBuilder != nil && tm != nil && comp.SparkTextureID >= 0 {
			s.spawnScorchSmolderParticle(comp, tm, op.smolderX, op.smolderY, op.smolderHeat)
		}
	}
}

func (s *WeatherSystem) spawnLightningImpactParticles(c *WeatherComponent, tm *TextureManager, sx, sy float64, strokeIdx int, k float64) {
	sparkImg := tm.Get(c.SparkTextureID)
	if sparkImg == nil {
		return
	}
	sb := sparkImg.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	sBound := Bound{Max: Point{X: float64(sw), Y: float64(sh)}}

	// 1. Electric plasma sparks bursting upward in a wide fountain (pixelfx PLASMA ramp).
	plasmaCount := max(6, int(math.Round(18.0*k)))
	for range plasmaCount {
		ang := -math.Pi*0.5 + c.nextRandRange(-1.28, 1.28)
		spd := c.nextRandRange(105.0, 265.0) * (0.7 + 0.3*k)
		life := c.nextRandRange(0.20, 0.48)
		sc := c.nextRandRange(0.32, 0.65)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-3, 3), Y: sy - 2 + c.nextRandRange(-2, 1)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     color.RGBA{R: 225, G: 250, B: 255, A: 255},
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, 390),
			Velocity:      V(math.Cos(ang)*spd, math.Sin(ang)*spd),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  color.RGBA{R: 220, G: 248, B: 255, A: 255},
			TargetColor:   color.RGBA{R: 40, G: 185, B: 255, A: 0},
			InitialScale:  sc,
			TargetScale:   0.06,
			BlendMode:     ebiten.BlendLighter,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeLinear,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 2. Fiery ground fire sparks bursting out from the scorched impact (white-yellow -> orange -> ember red).
	fireCount := max(5, int(math.Round(16.0*k)))
	for range fireCount {
		ang := -math.Pi*0.5 + c.nextRandRange(-1.22, 1.22)
		spd := c.nextRandRange(65.0, 195.0) * (0.72 + 0.28*k)
		life := c.nextRandRange(0.42, 0.92)
		sc := c.nextRandRange(0.38, 0.78)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-5, 5), Y: sy - 1 + c.nextRandRange(-2, 2)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     color.RGBA{R: 255, G: 235, B: 145, A: 255},
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, 290),
			Velocity:      V(math.Cos(ang)*spd, math.Sin(ang)*spd),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  color.RGBA{R: 255, G: 226, B: 120, A: 255},
			TargetColor:   color.RGBA{R: 235, G: 68, B: 16, A: 0},
			InitialScale:  sc,
			TargetScale:   0.10,
			BlendMode:     ebiten.BlendLighter,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeLinear,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 3. Slow rising glowing fire embers drifting up from the burnt ground.
	emberCount := max(3, int(math.Round(6.0*k)))
	for range emberCount {
		life := c.nextRandRange(0.85, 1.55)
		sc := c.nextRandRange(0.28, 0.52)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-10, 10), Y: sy + c.nextRandRange(-3, 3)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     color.RGBA{R: 255, G: 175, B: 60, A: 240},
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, -36),
			Velocity:      V(c.nextRandRange(-26, 26), c.nextRandRange(-55, -22)),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  color.RGBA{R: 255, G: 186, B: 68, A: 240},
			TargetColor:   color.RGBA{R: 215, G: 52, B: 12, A: 0},
			InitialScale:  sc,
			TargetScale:   0.08,
			NoiseOffsetX:  c.nextRandFloat() * 500,
			NoiseOffsetY:  c.nextRandFloat() * 500,
			NoiseFactor:   1.8,
			BlendMode:     ebiten.BlendLighter,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeNoise,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 4. Rising scorch smoke puffs on main & secondary strikes (reusing FogTextureID if set).
	if strokeIdx <= 1 && c.FogTextureID >= 0 {
		if fogImg := tm.Get(c.FogTextureID); fogImg != nil {
			fb := fogImg.Bounds()
			fw, fh := fb.Dx(), fb.Dy()
			fBound := Bound{Max: Point{X: float64(fw), Y: float64(fh)}}
			smokeCount := 3
			if strokeIdx == 0 {
				smokeCount = 5
			}
			for range smokeCount {
				life := c.nextRandRange(1.0, 1.7)
				sc := c.nextRandRange(0.18, 0.34)
				pt := TransformComponent{
					Position: Point{X: sx + c.nextRandRange(-10, 10), Y: sy - 4 + c.nextRandRange(-3, 2)},
					Scale:    Point{X: sc, Y: sc},
					Offset:   Point{X: float64(fw) * 0.5, Y: float64(fh) * 0.5},
					Z:        2,
				}
				ps := SpriteComponent{
					TextureID: c.FogTextureID,
					Width:     fw,
					Height:    fh,
					Bound:     fBound,
					Color:     color.RGBA{R: 84, G: 78, B: 98, A: 115},
					Opacity:   1.0,
				}
				pd := ParticleComponent{
					Gravity:       V(0, -14),
					Velocity:      V(c.nextRandRange(-16, 16), c.nextRandRange(-26, -10)),
					Lifetime:      life,
					TotalLifetime: life,
					InitialColor:  color.RGBA{R: 88, G: 82, B: 102, A: 115},
					TargetColor:   color.RGBA{R: 55, G: 52, B: 64, A: 0},
					InitialScale:  sc,
					TargetScale:   sc * 1.9,
					NoiseOffsetX:  c.nextRandFloat() * 500,
					NoiseOffsetY:  c.nextRandFloat() * 500,
					NoiseFactor:   0.8,
					BlendMode:     ebiten.BlendSourceOver,
					FadeMode:      ParticleFadeModeFadeOut,
					ScaleMode:     ParticleScaleModeScaleOut,
					DirectionMode: ParticleDirectionModeNoise,
				}
				s.particleBuilder.NewEntityWith(pt, ps, pd)
			}
		}
	}
}

func (s *WeatherSystem) spawnScorchSmolderParticle(c *WeatherComponent, tm *TextureManager, sx, sy, heat float64) {
	sparkImg := tm.Get(c.SparkTextureID)
	if sparkImg == nil {
		return
	}
	sb := sparkImg.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	life := c.nextRandRange(0.75, 1.35)
	sc := c.nextRandRange(0.22, 0.42) * (0.6 + 0.4*heat)
	pt := TransformComponent{
		Position: Point{X: sx + c.nextRandRange(-12, 12), Y: sy + c.nextRandRange(-4, 4)},
		Scale:    Point{X: sc, Y: sc},
		Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
		Z:        2,
	}
	ps := SpriteComponent{
		TextureID: c.SparkTextureID,
		Width:     sw,
		Height:    sh,
		Bound:     Bound{Max: Point{X: float64(sw), Y: float64(sh)}},
		Color:     color.RGBA{R: 255, G: 158, B: 46, A: uint8(190 * Clamp(heat, 0.2, 1.0))},
		Opacity:   1.0,
	}
	pd := ParticleComponent{
		Gravity:       V(0, -24),
		Velocity:      V(c.nextRandRange(-12, 12), c.nextRandRange(-30, -14)),
		Lifetime:      life,
		TotalLifetime: life,
		InitialColor:  ps.Color,
		TargetColor:   color.RGBA{R: 195, G: 44, B: 10, A: 0},
		InitialScale:  sc,
		TargetScale:   0.06,
		NoiseOffsetX:  c.nextRandFloat() * 500,
		NoiseOffsetY:  c.nextRandFloat() * 500,
		NoiseFactor:   1.5,
		BlendMode:     ebiten.BlendLighter,
		FadeMode:      ParticleFadeModeFadeOut,
		ScaleMode:     ParticleScaleModeScaleOut,
		DirectionMode: ParticleDirectionModeNoise,
	}
	s.particleBuilder.NewEntityWith(pt, ps, pd)
}

func (s *WeatherSystem) spawnLightningWaterSplashParticles(c *WeatherComponent, tm *TextureManager, sx, sy float64, strokeIdx int, k float64) {
	sparkImg := tm.Get(c.SparkTextureID)
	if sparkImg == nil {
		return
	}
	sb := sparkImg.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	sBound := Bound{Max: Point{X: float64(sw), Y: float64(sh)}}

	// 1. Tall central whitewater geyser droplets shooting high upward from the impact cavity.
	geyserCount := max(10, int(math.Round(24.0*k)))
	if strokeIdx > 0 {
		geyserCount = max(5, geyserCount/2)
	}
	for range geyserCount {
		ang := -math.Pi*0.5 + c.nextRandRange(-0.40, 0.40)
		spd := c.nextRandRange(165.0, 340.0) * (0.72 + 0.28*k)
		life := c.nextRandRange(0.46, 0.94)
		sc := c.nextRandRange(0.50, 1.05)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-8, 8), Y: sy - 2 + c.nextRandRange(-3, 2)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		initCol := color.RGBA{R: 238, G: 251, B: 255, A: 245}
		if c.nextRandFloat() < 0.42 {
			initCol = color.RGBA{R: 158, G: 232, B: 255, A: 235}
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     initCol,
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, 440),
			Velocity:      V(math.Cos(ang)*spd, math.Sin(ang)*spd),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  initCol,
			TargetColor:   color.RGBA{R: 120, G: 214, B: 248, A: 0},
			InitialScale:  sc,
			TargetScale:   0.22,
			BlendMode:     ebiten.BlendSourceOver,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeLinear,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 2. Wide arching sea-spray crown & foam curtains flinging outward across the water surface.
	sprayCount := max(12, int(math.Round(30.0*k)))
	if strokeIdx > 0 {
		sprayCount = max(6, sprayCount/2)
	}
	for range sprayCount {
		ang := -math.Pi*0.5 + c.nextRandRange(-1.26, 1.26)
		spd := c.nextRandRange(85.0, 240.0) * (0.72 + 0.28*k)
		life := c.nextRandRange(0.36, 0.82)
		sc := c.nextRandRange(0.38, 0.85)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-14, 14), Y: sy + c.nextRandRange(-4, 4)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		initCol := color.RGBA{R: 225, G: 248, B: 255, A: 230}
		if c.nextRandFloat() < 0.45 {
			initCol = color.RGBA{R: 126, G: 218, B: 248, A: 220}
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     initCol,
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, 360),
			Velocity:      V(math.Cos(ang)*spd, math.Sin(ang)*spd),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  initCol,
			TargetColor:   color.RGBA{R: 92, G: 196, B: 236, A: 0},
			InitialScale:  sc,
			TargetScale:   0.14,
			BlendMode:     ebiten.BlendSourceOver,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeLinear,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 3. Electric cyan surface crackle droplets shimmering over the splash (additive).
	crackleCount := max(6, int(math.Round(14.0*k)))
	for range crackleCount {
		ang := -math.Pi*0.5 + c.nextRandRange(-1.38, 1.38)
		spd := c.nextRandRange(110.0, 245.0) * (0.7 + 0.3*k)
		life := c.nextRandRange(0.18, 0.44)
		sc := c.nextRandRange(0.32, 0.65)
		pt := TransformComponent{
			Position: Point{X: sx + c.nextRandRange(-10, 10), Y: sy - 2 + c.nextRandRange(-3, 2)},
			Scale:    Point{X: sc, Y: sc},
			Offset:   Point{X: float64(sw) * 0.5, Y: float64(sh) * 0.5},
			Z:        2,
		}
		ps := SpriteComponent{
			TextureID: c.SparkTextureID,
			Width:     sw,
			Height:    sh,
			Bound:     sBound,
			Color:     color.RGBA{R: 200, G: 248, B: 255, A: 255},
			Opacity:   1.0,
		}
		pd := ParticleComponent{
			Gravity:       V(0, 320),
			Velocity:      V(math.Cos(ang)*spd, math.Sin(ang)*spd),
			Lifetime:      life,
			TotalLifetime: life,
			InitialColor:  color.RGBA{R: 215, G: 252, B: 255, A: 255},
			TargetColor:   color.RGBA{R: 48, G: 200, B: 255, A: 0},
			InitialScale:  sc,
			TargetScale:   0.08,
			BlendMode:     ebiten.BlendLighter,
			FadeMode:      ParticleFadeModeFadeOut,
			ScaleMode:     ParticleScaleModeScaleOut,
			DirectionMode: ParticleDirectionModeLinear,
		}
		s.particleBuilder.NewEntityWith(pt, ps, pd)
	}

	// 4. Flash-boiled billowing white steam cloud rising from the superheated water impact.
	if strokeIdx <= 1 && c.FogTextureID >= 0 {
		if fogImg := tm.Get(c.FogTextureID); fogImg != nil {
			fb := fogImg.Bounds()
			fw, fh := fb.Dx(), fb.Dy()
			fBound := Bound{Max: Point{X: float64(fw), Y: float64(fh)}}
			steamCount := 4
			if strokeIdx == 0 {
				steamCount = 8
			}
			for range steamCount {
				life := c.nextRandRange(1.15, 2.05)
				sc := c.nextRandRange(0.24, 0.44)
				pt := TransformComponent{
					Position: Point{X: sx + c.nextRandRange(-16, 16), Y: sy - 6 + c.nextRandRange(-5, 3)},
					Scale:    Point{X: sc, Y: sc},
					Offset:   Point{X: float64(fw) * 0.5, Y: float64(fh) * 0.5},
					Z:        2,
				}
				ps := SpriteComponent{
					TextureID: c.FogTextureID,
					Width:     fw,
					Height:    fh,
					Bound:     fBound,
					Color:     color.RGBA{R: 230, G: 245, B: 255, A: 135},
					Opacity:   1.0,
				}
				pd := ParticleComponent{
					Gravity:       V(0, -18),
					Velocity:      V(c.nextRandRange(-26, 26), c.nextRandRange(-38, -14)),
					Lifetime:      life,
					TotalLifetime: life,
					InitialColor:  color.RGBA{R: 232, G: 246, B: 255, A: 135},
					TargetColor:   color.RGBA{R: 210, G: 234, B: 250, A: 0},
					InitialScale:  sc,
					TargetScale:   sc * 2.15,
					NoiseOffsetX:  c.nextRandFloat() * 500,
					NoiseOffsetY:  c.nextRandFloat() * 500,
					NoiseFactor:   0.9,
					BlendMode:     ebiten.BlendSourceOver,
					FadeMode:      ParticleFadeModeFadeOut,
					ScaleMode:     ParticleScaleModeScaleOut,
					DirectionMode: ParticleDirectionModeNoise,
				}
				s.particleBuilder.NewEntityWith(pt, ps, pd)
			}
		}
	}
}

func wrapCoord(val, minVal, span float64) float64 {
	rel := val - minVal
	rel -= math.Floor(rel/span) * span
	return minVal + rel
}

func wrapSigned(delta, period float64) float64 {
	return delta - math.Round(delta/period)*period
}

// DrawGround renders persistent ground-level weather effects (burnt lightning scorch marks
// and glowing/cooling Lichtenberg ground cracks) directly onto the terrain layer before
// LightingSystem.GroundPass() and OrderedSpriteSystem.
func (s *WeatherSystem) DrawGround(w *teishoku.World, rdr *BatchRenderer) {
	if w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	if !s.tmHandle.Has() {
		s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	}
	s.groundPassDrawn = true
	tm := s.tmHandle.Get()
	fallback := defaultWhiteImage()

	chunks := s.weatherFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		weathers := chunks.Get()
		for i := range entities {
			comp := &weathers[i]
			if !comp.Visible || !comp.initialized {
				continue
			}
			drawLightningScorches(comp, tm, fallback, rdr)
		}
	}
}

// Draw renders active ground rain ripples, world-space atmospheric mist veil, drifting 3-depth
// fog banks, multi-depth rain/snow precipitation, and dynamic lightning flashes through BatchRenderer.
func (s *WeatherSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	if !s.tmHandle.Has() {
		s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	}
	tm := s.tmHandle.Get()
	fallback := defaultWhiteImage()
	viewMinX, viewMinY, viewW, viewH, zoom := s.resolveViewport(w)
	invZoom := Clamp(1.0/math.Max(zoom, 0.25), 1.0, 2.2)
	precipScale := 1.0 + (invZoom-1.0)*0.75
	fogScale := 1.0 + (invZoom-1.0)*0.45

	chunks := s.weatherFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		weathers := chunks.Get()
		for i := range entities {
			comp := &weathers[i]
			if !comp.Visible || !comp.initialized {
				continue
			}

			// 0. Fallback ground scorch marks when WeatherSystem.GroundPass() was not registered.
			if !s.groundPassDrawn {
				drawLightningScorches(comp, tm, fallback, rdr)
			}

			// 1. Soft world-space atmospheric mist veil + far/mid fog banks (layers 0 and 1).
			if comp.FogDensity > 0.005 {
				s.drawMistVeil(comp, tm, fallback, rdr, viewMinX, viewMinY, viewW, viewH, zoom)
				s.drawFogLayers(comp, tm, fallback, rdr, 0, 1, fogScale)
			}

			// 2. Ground ripples & droplet splash crowns (drawn above mist veil so splashes read crisply).
			s.drawRipples(comp, tm, fallback, rdr, precipScale)

			// 3. Multi-depth precipitation (far -> near).
			s.drawPrecipitation(comp, tm, fallback, rdr, precipScale)

			// 4. Foreground fog wisps (layer 2).
			if comp.FogDensity > 0.005 {
				s.drawFogLayers(comp, tm, fallback, rdr, 2, 2, fogScale)
			}

			// 5. Dynamic atmospheric lightning flash & forked lightning bolts.
			if comp.LightningAlpha > 0.005 {
				s.drawLightningFlash(comp, tm, fallback, rdr, viewMinX, viewMinY, viewW, viewH)
			}
			if !comp.OrderableLightning && comp.hasStrikeBolt && comp.LightningBoltsEnabled && len(comp.lightningSegs) > 0 {
				drawWeatherLightningBolt(comp, tm, fallback, rdr)
			}

			if comp.OnAfterDraw != nil {
				comp.OnAfterDraw(w, entities[i], comp, rdr)
			}
		}
	}
}

func resolveWeatherTexture(tm *TextureManager, id int, fallback *ebiten.Image) (*ebiten.Image, float32, float32, float32, float32) {
	img := fallback
	if id >= 0 && tm != nil {
		if tex := tm.Get(id); tex != nil {
			img = tex
		}
	}
	b := img.Bounds()
	return img, float32(b.Min.X), float32(b.Min.Y), float32(b.Max.X), float32(b.Max.Y)
}

func (s *WeatherSystem) drawRipples(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer, sizeScale float64) {
	img, sMinX, sMinY, sMaxX, sMaxY := resolveWeatherTexture(tm, c.RippleTextureID, fallback)
	hasTex := c.RippleTextureID >= 0 && img != fallback
	scaleVec := V(1, 1)

	// Pass 1: Expanding elliptical ground ripple rings.
	hasSplashCrowns := false
	for i := range c.ripples {
		r := &c.ripples[i]
		if !r.active || r.life <= 0 {
			continue
		}
		zoneW := weatherZoneWeight(c, r.x, r.y)
		if zoneW <= 0.01 {
			continue
		}
		t := Clamp(r.age/r.life, 0.0, 1.0)
		if t < 0.35 {
			hasSplashCrowns = true
		}
		easeOut := 1.0 - (1.0-t)*(1.0-t)
		rad := Lerp(r.startSize, r.endSize, easeOut) * sizeScale
		fade := Clamp((1.0-t)*(1.0-t)*r.alpha*zoneW, 0.0, 0.95)
		if fade <= 0.004 {
			continue
		}
		col := PremultiplyRGBA(0.84, 0.93, 1.0, fade)
		w := rad * 2.0
		h := rad * 0.9
		if hasTex {
			rdr.AddQuad(V(r.x, r.y), V(w*0.5, h*0.5), ZeroVector, scaleVec, 0, img, col, sMinX, sMinY, sMaxX, sMaxY, w, h)
		} else {
			// Crisp thin horizontal splash ellipse fallback using whiteDot.
			fh := 2.2 * sizeScale
			rdr.AddQuad(V(r.x, r.y), V(w*0.5, fh*0.5), ZeroVector, scaleVec, 0, img, col, sMinX, sMinY, sMaxX, sMaxY, w, fh)
		}
	}

	// Pass 2: Crisp V-droplet rebound splash crowns on fresh raindrop impacts (single fallback batch).
	if !hasSplashCrowns {
		return
	}
	fb := fallback.Bounds()
	fbMinX, fbMinY := float32(fb.Min.X), float32(fb.Min.Y)
	fbMaxX, fbMaxY := float32(fb.Max.X), float32(fb.Max.Y)
	for i := range c.ripples {
		r := &c.ripples[i]
		if !r.active || r.life <= 0 {
			continue
		}
		t := Clamp(r.age/r.life, 0.0, 1.0)
		if t >= 0.35 {
			continue
		}
		zoneW := weatherZoneWeight(c, r.x, r.y)
		if zoneW <= 0.01 {
			continue
		}
		u := t / 0.35
		arc := 4.0 * u * (1.0 - u)
		crownAlpha := Clamp((1.0-u)*r.alpha*zoneW*1.15, 0.0, 0.95)
		if crownAlpha <= 0.005 {
			continue
		}
		bounce := (4.5 + r.startSize*1.2) * arc * sizeScale
		spread := (1.5 + u*5.5) * sizeScale
		dw := 1.8 * sizeScale
		dh := (4.2 - 1.8*u) * sizeScale
		col := PremultiplyRGBA(0.92, 0.97, 1.0, crownAlpha)

		// Left and right V-droplet rebound streaks.
		rdr.AddQuad(V(r.x-spread, r.y-bounce), V(dw*0.5, dh*0.5), ZeroVector, scaleVec, -0.42, fallback, col, fbMinX, fbMinY, fbMaxX, fbMaxY, dw, dh)
		rdr.AddQuad(V(r.x+spread, r.y-bounce), V(dw*0.5, dh*0.5), ZeroVector, scaleVec, 0.42, fallback, col, fbMinX, fbMinY, fbMaxX, fbMaxY, dw, dh)
		if u < 0.55 {
			// Crisp vertical central rebound glint.
			cw := 1.6 * sizeScale
			ch := (3.6 - 2.0*u) * sizeScale
			rdr.AddQuad(V(r.x, r.y-bounce*0.65), V(cw*0.5, ch*0.5), ZeroVector, scaleVec, 0, fallback, col, fbMinX, fbMinY, fbMaxX, fbMaxY, cw, ch)
		}
	}
}

func (s *WeatherSystem) drawPrecipitation(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer, sizeScale float64) {
	family := weatherPrecipFamily(c.Type)
	if family == 0 || c.Intensity <= 0.005 || len(c.precip) == 0 {
		return
	}

	activeRatio := c.Intensity
	if c.Type == WeatherRain || c.Type == WeatherSnow {
		activeRatio *= 0.85
	}
	activeCount := int(math.Ceil(float64(len(c.precip)) * Clamp(activeRatio, 0.0, 1.0)))
	if activeCount > len(c.precip) {
		activeCount = len(c.precip)
	}

	scaleVec := V(1, 1)
	if family == 1 {
		img, sMinX, sMinY, sMaxX, sMaxY := resolveWeatherTexture(tm, c.RainTextureID, fallback)
		for layer := uint8(0); layer < 4; layer++ {
			for i := range activeCount {
				p := &c.precip[i]
				if p.layer != layer {
					continue
				}
				zoneW := weatherZoneWeight(c, p.x, p.y)
				if zoneW <= 0.01 {
					continue
				}
				alpha := Clamp(p.alpha*(0.65+0.35*c.Intensity)*zoneW, 0.0, 0.96)
				if alpha <= 0.003 {
					continue
				}
				// Crisp silver-blue-white sheen so raindrops read clearly over dark canopy and sunlit terrain.
				bright := math.Min(1.0, 0.84+float64(layer)*0.06)
				col := PremultiplyRGBA(bright*0.88, bright*0.95, bright, alpha)
				pw := p.size * sizeScale
				ph := p.length * sizeScale
				rdr.AddQuad(
					V(p.x, p.y),
					V(pw*0.5, ph*0.5),
					ZeroVector,
					scaleVec,
					p.rotation,
					img, col,
					sMinX, sMinY, sMaxX, sMaxY,
					pw, ph,
				)
			}
		}
	} else {
		img, sMinX, sMinY, sMaxX, sMaxY := resolveWeatherTexture(tm, c.SnowTextureID, fallback)
		for layer := uint8(0); layer < 3; layer++ {
			for i := range activeCount {
				p := &c.precip[i]
				if p.layer != layer {
					continue
				}
				zoneW := weatherZoneWeight(c, p.x, p.y)
				if zoneW <= 0.01 {
					continue
				}
				alpha := Clamp(p.alpha*(0.50+0.50*c.Intensity)*zoneW, 0.0, 0.98)
				if alpha <= 0.003 {
					continue
				}
				bright := 0.86 + float64(layer)*0.07
				col := PremultiplyRGBA(bright*0.95, bright*0.98, bright, alpha)
				ps := p.size * sizeScale
				rdr.AddQuad(
					V(p.x, p.y),
					V(ps*0.5, ps*0.5),
					ZeroVector,
					scaleVec,
					p.rotation,
					img, col,
					sMinX, sMinY, sMaxX, sMaxY,
					ps, ps,
				)
			}
		}
	}
}

func weatherCurrentFogRGB(c *WeatherComponent) (float64, float64, float64) {
	if c.fogColorInit {
		return c.currentFogR, c.currentFogG, c.currentFogB
	}
	const inv255 = 1.0 / 255.0
	return float64(c.FogColor.R) * inv255, float64(c.FogColor.G) * inv255, float64(c.FogColor.B) * inv255
}

func (s *WeatherSystem) drawMistVeil(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer, viewMinX, viewMinY, viewW, viewH, zoom float64) {
	if viewW <= 0 || viewH <= 0 {
		return
	}
	img, sMinX, sMinY, sMaxX, sMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
	hasTex := c.FogTextureID >= 0 && img != fallback

	baseR, baseG, baseB := weatherCurrentFogRGB(c)

	veilStrength := 0.16
	if c.Type == WeatherStorm || c.Type == WeatherBlizzard || c.Type == WeatherFog {
		veilStrength = 0.24
	}
	if !hasTex {
		veilStrength *= 0.55
	}

	// Snap mist veil tiles to fixed world-space cells so mist sits anchored in world space.
	stepMul := 1.0
	if zoom < 0.65 {
		stepMul = 2.0
	}
	cellW := 240.0 * stepMul
	cellH := 180.0 * stepMul

	startX := math.Floor(viewMinX/cellW) * cellW
	startY := math.Floor(viewMinY/cellH) * cellH
	endX := viewMinX + viewW + cellW
	endY := viewMinY + viewH + cellH

	quadW, quadH := cellW, cellH
	if hasTex {
		quadW = cellW * 1.85
		quadH = cellH * 1.85
	}
	scaleVec := V(1, 1)
	dxSample := cellW * 0.35
	dySample := cellH * 0.35

	for y := startY; y < endY; y += cellH {
		cy := y + cellH*0.5
		for x := startX; x < endX; x += cellW {
			cx := x + cellW*0.5
			var zoneW float64
			if c.ZoneFilter == nil {
				zoneW = 1.0
			} else {
				// Soft 5-point kernel blends zone boundaries smoothly without hard tile edges.
				zoneW = weatherZoneWeight(c, cx, cy)*0.40 +
					weatherZoneWeight(c, cx-dxSample, cy)*0.15 +
					weatherZoneWeight(c, cx+dxSample, cy)*0.15 +
					weatherZoneWeight(c, cx, cy-dySample)*0.15 +
					weatherZoneWeight(c, cx, cy+dySample)*0.15
			}
			if zoneW <= 0.01 {
				continue
			}
			alpha := Clamp(c.FogDensity*veilStrength*zoneW, 0.0, 0.32)
			if alpha <= 0.003 {
				continue
			}
			col := PremultiplyRGBA(baseR, baseG, baseB, alpha)
			rdr.AddQuad(
				V(cx, cy),
				V(quadW*0.5, quadH*0.5),
				ZeroVector,
				scaleVec,
				0,
				img, col,
				sMinX, sMinY, sMaxX, sMaxY,
				quadW, quadH,
			)
		}
	}
}

func (s *WeatherSystem) drawFogLayers(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer, minLayer, maxLayer uint8, sizeScale float64) {
	if len(c.fogBanks) == 0 {
		return
	}
	img, sMinX, sMinY, sMaxX, sMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
	baseR, baseG, baseB := weatherCurrentFogRGB(c)
	scaleVec := V(1, 1)
	maxAlpha := Clamp(0.58*c.FogDensity, 0.0, 0.58)

	for layer := minLayer; layer <= maxLayer; layer++ {
		for i := range c.fogBanks {
			b := &c.fogBanks[i]
			if b.layer != layer {
				continue
			}
			if b.visAlpha <= 0.004 {
				continue
			}
			breath := 0.88 + 0.12*math.Sin(b.lifePhase)
			alpha := Clamp(b.alpha*c.FogDensity*1.15*breath, 0.0, maxAlpha) * b.visAlpha
			if alpha <= 0.003 {
				continue
			}
			col := PremultiplyRGBA(baseR, baseG, baseB, alpha)
			bw := b.width * sizeScale
			bh := b.height * sizeScale
			rdr.AddQuad(
				V(b.x, b.y),
				V(bw*0.5, bh*0.5),
				ZeroVector,
				scaleVec,
				0,
				img, col,
				sMinX, sMinY, sMaxX, sMaxY,
				bw, bh,
			)
		}
	}
}

func (s *WeatherSystem) drawLightningFlash(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer, viewMinX, viewMinY, viewW, viewH float64) {
	if viewW <= 0 || viewH <= 0 {
		return
	}
	cx := viewMinX + viewW*0.5
	cy := viewMinY + viewH*0.5
	zoneMul := weatherZoneWeight(c, cx, cy)
	if c.hasStrikeBolt {
		zoneMul = math.Max(zoneMul, weatherZoneWeight(c, c.strikeX, c.strikeY)*0.85)
	}
	if zoneMul <= 0.01 {
		return
	}
	flashAlpha := Clamp(c.LightningAlpha*0.32*zoneMul, 0.0, 0.42)
	if flashAlpha > 0.003 {
		b := fallback.Bounds()
		col := PremultiplyRGBA(0.84, 0.91, 1.0, flashAlpha)
		w := viewW + 128.0
		h := viewH + 128.0
		rdr.AddQuad(
			V(cx, cy),
			V(w*0.5, h*0.5),
			ZeroVector,
			V(1, 1),
			0,
			fallback, col,
			float32(b.Min.X), float32(b.Min.Y), float32(b.Max.X), float32(b.Max.Y),
			w, h,
		)
	}

	// Localized sky illumination halo above the strike area.
	if c.hasStrikeBolt {
		haloImg, hMinX, hMinY, hMaxX, hMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
		haloAlpha := Clamp(c.LightningAlpha*0.44*zoneMul, 0.0, 0.55)
		if haloAlpha > 0.004 {
			haloW := 620.0
			haloH := 480.0
			col := PremultiplyRGBA(0.76, 0.88, 1.0, haloAlpha)
			rdr.AddQuadWithBlend(
				V(c.strikeX, c.strikeY-160.0),
				V(haloW*0.5, haloH*0.5),
				ZeroVector,
				V(1, 1),
				0,
				haloImg, col, ebiten.BlendLighter,
				hMinX, hMinY, hMaxX, hMaxY,
				haloW, haloH,
			)
		}
	}
}

// emissiveRGBA returns a zero-alpha premultiplied RGB color for true additive BlendLighter
// rendering both directly on screen and inside transparent offscreen buffers (like LightingSystem's
// objectBuf) without darkening bright ground when later composited with BlendSourceOver.
func emissiveRGBA(r, g, b, alpha float64) color.RGBA {
	a := Clamp(alpha, 0.0, 1.0)
	return color.RGBA{
		R: uint8(Clamp(r*a*255.0+0.5, 0.0, 255.0)),
		G: uint8(Clamp(g*a*255.0+0.5, 0.0, 255.0)),
		B: uint8(Clamp(b*a*255.0+0.5, 0.0, 255.0)),
		A: 0,
	}
}

// fireRampColor maps normalized heat T in (0..1] across a pixel-art fire/ember ramp
// (white-hot -> yellow -> molten orange -> glowing ember red -> deep charcoal red).
func fireRampColor(heat, alpha float64) color.RGBA {
	h := Clamp(heat, 0.0, 1.0)
	var r, g, b float64
	switch {
	case h > 0.80:
		u := (h - 0.80) / 0.20
		r, g, b = 1.0, Lerp(0.92, 1.0, u), Lerp(0.55, 0.96, u)
	case h > 0.52:
		u := (h - 0.52) / 0.28
		r, g, b = 1.0, Lerp(0.52, 0.92, u), Lerp(0.12, 0.55, u)
	case h > 0.24:
		u := (h - 0.24) / 0.28
		r, g, b = Lerp(0.72, 1.0, u), Lerp(0.16, 0.52, u), Lerp(0.05, 0.12, u)
	default:
		u := h / 0.24
		r, g, b = Lerp(0.28, 0.72, u), Lerp(0.08, 0.16, u), Lerp(0.07, 0.05, u)
	}
	return PremultiplyRGBA(r, g, b, alpha)
}

func drawLightningScorches(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer) {
	fb := fallback.Bounds()
	fbMinX, fbMinY := float32(fb.Min.X), float32(fb.Min.Y)
	fbMaxX, fbMaxY := float32(fb.Max.X), float32(fb.Max.Y)
	haloImg, hMinX, hMinY, hMaxX, hMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
	hasSoftTex := c.FogTextureID >= 0 && haloImg != fallback
	scaleVec := V(1, 1)

	for i := range c.scorches {
		sc := &c.scorches[i]
		if !sc.active || sc.fadeDuration <= 0 {
			continue
		}
		// Smooth fade-out over the final 45% of the scorch lifetime.
		fadeStart := sc.fadeDuration * 0.55
		fade := 1.0
		if sc.age > fadeStart {
			u := Clamp((sc.age-fadeStart)/math.Max(0.1, sc.fadeDuration-fadeStart), 0.0, 1.0)
			fade = 1.0 - u*u*(3.0-2.0*u)
		}
		if fade <= 0.005 {
			continue
		}

		// Thermal cooling curve T0 (1.0 fresh white-hot -> 0.0 cold soot).
		var heatT0 float64
		if sc.heatDuration > 0 && sc.age < sc.heatDuration {
			u := Clamp(1.0-sc.age/sc.heatDuration, 0.0, 1.0)
			heatT0 = sc.intensity * math.Pow(u, 1.4)
		}

		// Electric crack race during the initial impact and subsequent re-strikes.
		var elec float64
		if c.hasStrikeBolt && math.Abs(c.strikeX-sc.x) < 2.0 && math.Abs(c.strikeY-sc.y) < 2.0 {
			_, strokeAge, strokePower, _ := c.lightningStrokeState()
			if strokeAge < 0.16 && strokePower > 0.1 {
				elec = strokePower * (1.0 - strokeAge/0.16)
			}
		}

		// 1. Charred burnt ground mark (layered dark soot oval + crisp pixel scorch core).
		pos := V(sc.x, sc.y)
		if hasSoftTex {
			// Outer ash/soot halo
			outerW := 56.0 * (0.85 + 0.25*sc.intensity)
			outerH := 26.0 * (0.85 + 0.25*sc.intensity)
			sootOuter := PremultiplyRGBA(0.07, 0.05, 0.09, 0.62*fade)
			rdr.AddQuad(
				pos, V(outerW*0.5, outerH*0.5), ZeroVector, scaleVec, 0,
				haloImg, sootOuter, hMinX, hMinY, hMaxX, hMaxY, outerW, outerH,
			)
			// Inner deep charred crater
			innerW := 28.0 * (0.85 + 0.25*sc.intensity)
			innerH := 13.0 * (0.85 + 0.25*sc.intensity)
			sootInner := PremultiplyRGBA(0.05, 0.03, 0.07, 0.85*fade)
			rdr.AddQuad(
				pos, V(innerW*0.5, innerH*0.5), ZeroVector, scaleVec, 0,
				haloImg, sootInner, hMinX, hMinY, hMaxX, hMaxY, innerW, innerH,
			)
		} else {
			// Fallback pixel-stepped charred ellipse
			sootOuter := PremultiplyRGBA(0.08, 0.06, 0.10, 0.70*fade)
			rdr.AddQuad(
				pos, V(18, 8), ZeroVector, scaleVec, 0,
				fallback, sootOuter, fbMinX, fbMinY, fbMaxX, fbMaxY, 36, 16,
			)
			sootInner := PremultiplyRGBA(0.05, 0.03, 0.07, 0.88*fade)
			rdr.AddQuad(
				pos, V(11, 4.5), ZeroVector, scaleVec, 0,
				fallback, sootInner, fbMinX, fbMinY, fbMaxX, fbMaxY, 22, 9,
			)
		}

		// 2. Radiating Lichtenberg cracks (racing electric arcs -> molten glowing fissures -> dark soot).
		growU := Clamp(sc.age/0.30, 0.0, 1.0)
		front := 1.0 - (1.0-growU)*(1.0-growU)*(1.0-growU)
		for k := 0; k < sc.crackCount; k++ {
			seg := &sc.cracks[k]
			if seg.distNorm > front {
				continue
			}
			dx := seg.x2 - seg.x1
			dy := seg.y2 - seg.y1
			segLen := math.Hypot(dx, dy)
			if segLen < 0.5 {
				continue
			}
			ang := math.Atan2(dy, dx)
			drawLen := segLen + 1.0
			mid := V((seg.x1+seg.x2)*0.5, (seg.y1+seg.y2)*0.5)

			// Soot shadow trench underneath the crack.
			sootCol := PremultiplyRGBA(0.07, 0.05, 0.09, 0.82*fade)
			rdr.AddQuad(
				V(mid.X, mid.Y+1.0), V(drawLen*0.5, (seg.width+0.8)*0.5), ZeroVector, scaleVec, ang,
				fallback, sootCol, fbMinX, fbMinY, fbMaxX, fbMaxY, drawLen, seg.width+0.8,
			)

			// Crack fill: fresh arc head / active re-strike -> molten heat -> dark soot2.
			freshHead := seg.distNorm > front-0.18 && front < 0.98
			localHeat := heatT0*(1.18-seg.distNorm*0.95) - 0.06*float64(k&3)
			var fillCol color.RGBA
			if freshHead || (elec > 0.25 && ((k + int(sc.age*30))%3 != 0)) {
				if seg.distNorm < 0.45 {
					fillCol = PremultiplyRGBA(1.0, 1.0, 1.0, 0.96*fade)
				} else {
					fillCol = PremultiplyRGBA(0.62, 0.85, 1.0, 0.92*fade)
				}
				// Electric crackle glow along fresh arc
				if k&1 == 0 {
					glowCol := emissiveRGBA(0.42, 0.78, 1.0, 0.45*math.Max(elec, 0.65)*fade)
					rdr.AddQuadWithBlend(
						mid, V(7, 7), ZeroVector, scaleVec, 0,
						haloImg, glowCol, ebiten.BlendLighter, hMinX, hMinY, hMaxX, hMaxY, 14, 14,
					)
				}
			} else if localHeat > 0.06 {
				fillCol = fireRampColor(localHeat, 0.95*fade)
				if k&1 == 0 && localHeat > 0.25 {
					glowCol := emissiveRGBA(1.0, 0.46, 0.12, 0.26*localHeat*fade)
					rdr.AddQuadWithBlend(
						mid, V(6, 6), ZeroVector, scaleVec, 0,
						haloImg, glowCol, ebiten.BlendLighter, hMinX, hMinY, hMaxX, hMaxY, 12, 12,
					)
				}
			} else {
				fillCol = PremultiplyRGBA(0.11, 0.08, 0.14, 0.76*fade)
			}

			rdr.AddQuad(
				mid, V(drawLen*0.5, seg.width*0.5), ZeroVector, scaleVec, ang,
				fallback, fillCol, fbMinX, fbMinY, fbMaxX, fbMaxY, drawLen, seg.width,
			)
		}

		// 3. Molten cooling crater core + warm smoldering ember glow at the impact center.
		if heatT0 > 0.06 {
			emberW := Lerp(10.0, 22.0, Clamp(heatT0, 0, 1))
			emberH := emberW * 0.44
			emberCol := fireRampColor(heatT0*1.1, 0.92*fade)
			if hasSoftTex {
				rdr.AddQuad(
					pos, V(emberW*0.5, emberH*0.5), ZeroVector, scaleVec, 0,
					haloImg, emberCol, hMinX, hMinY, hMaxX, hMaxY, emberW, emberH,
				)
				glowSize := 44.0 + 36.0*heatT0
				glowCol := emissiveRGBA(1.0, 0.48, 0.12, 0.42*heatT0*fade)
				rdr.AddQuadWithBlend(
					pos, V(glowSize*0.5, glowSize*0.28), ZeroVector, scaleVec, 0,
					haloImg, glowCol, ebiten.BlendLighter, hMinX, hMinY, hMaxX, hMaxY, glowSize, glowSize*0.56,
				)
			} else {
				rdr.AddQuad(
					pos, V(emberW*0.5, emberH*0.5), ZeroVector, scaleVec, 0,
					fallback, emberCol, fbMinX, fbMinY, fbMaxX, fbMaxY, emberW, emberH,
				)
			}
		}
	}
}

func drawWeatherLightningBolt(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer) {
	fb := fallback.Bounds()
	fbMinX, fbMinY := float32(fb.Min.X), float32(fb.Min.Y)
	fbMaxX, fbMaxY := float32(fb.Max.X), float32(fb.Max.Y)
	scaleVec := V(1, 1)

	strokeIdx, strokeAge, strokePower, driftX := c.lightningStrokeState()
	spanY := math.Max(1.0, c.strikeY-c.lightningTopY)
	hero := strokeIdx == 0 && strokeAge < 0.045

	segDriftedEndpoints := func(seg *lightningSeg) (x1, y1, x2, y2 float64) {
		if driftX == 0 || seg.isBranch {
			return seg.x1, seg.y1, seg.x2, seg.y2
		}
		f1 := Clamp((seg.y1-c.lightningTopY)/spanY, 0.0, 1.0)
		f2 := Clamp((seg.y2-c.lightningTopY)/spanY, 0.0, 1.0)
		return seg.x1 + driftX*math.Sin(math.Pi*f1), seg.y1,
			seg.x2 + driftX*math.Sin(math.Pi*f2), seg.y2
	}

	// Case A: Active blazing stroke (pixelfx VOLT opaque ink + pure-emissive zero-alpha glow).
	if strokePower > 0.05 {
		// Pass 0: Pure-emissive (A=0) electric cyan-violet glow aura (zero darkening on bright sand!).
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			if strokeIdx > 0 && seg.depth >= 2 {
				continue
			}
			x1, y1, x2, y2 := segDriftedEndpoints(seg)
			dx, dy := x2-x1, y2-y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			thick := seg.thickness * 4.4
			if hero && !seg.isBranch {
				thick *= 1.25
			}
			drawLen := segLen + thick*0.35
			glowCol := emissiveRGBA(0.36, 0.62, 1.0, Clamp(strokePower*seg.alpha*0.42, 0.0, 0.65))
			rdr.AddQuadWithBlend(
				V((x1+x2)*0.5, (y1+y2)*0.5),
				V(drawLen*0.5, thick*0.5),
				ZeroVector, scaleVec, math.Atan2(dy, dx),
				fallback, glowCol, ebiten.BlendLighter,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, thick,
			)
		}

		// Pass 1: Crisp opaque deep electric violet-indigo outline (pixelfx VOLT[2]/VOLT[3]).
		var outlineCol color.RGBA
		if hero {
			outlineCol = color.RGBA{R: 90, G: 98, B: 240, A: 255} // VOLT[3] #5a62f0
		} else {
			outlineCol = color.RGBA{R: 70, G: 48, B: 192, A: 255} // VOLT[2] #4630c0
		}
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			if strokeIdx > 0 && seg.isBranch && (strokeIdx >= 2 || seg.depth >= 2) {
				continue
			}
			x1, y1, x2, y2 := segDriftedEndpoints(seg)
			dx, dy := x2-x1, y2-y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			w := seg.thickness + 3.8
			if hero && !seg.isBranch {
				w += 2.2
			} else if seg.isBranch {
				w = seg.thickness + 2.2
			}
			drawLen := segLen + w*0.45
			rdr.AddQuad(
				V((x1+x2)*0.5, (y1+y2)*0.5),
				V(drawLen*0.5, w*0.5),
				ZeroVector, scaleVec, math.Atan2(dy, dx),
				fallback, outlineCol,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, w,
			)
		}

		// Pass 2: Crisp opaque vivid electric sky-blue body (pixelfx VOLT[4]/VOLT[5]).
		trunkBodyCol := color.RGBA{R: 158, G: 216, B: 255, A: 255} // VOLT[5] #9ed8ff
		forkBodyCol := color.RGBA{R: 88, G: 166, B: 255, A: 255}   // VOLT[4] #58a6ff
		if hero {
			trunkBodyCol = color.RGBA{R: 228, G: 246, B: 255, A: 255} // VOLT[6] #e4f6ff
			forkBodyCol = color.RGBA{R: 158, G: 216, B: 255, A: 255}
		}
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			if strokeIdx > 0 && seg.isBranch && (strokeIdx >= 2 || seg.depth >= 2) {
				continue
			}
			x1, y1, x2, y2 := segDriftedEndpoints(seg)
			dx, dy := x2-x1, y2-y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			col := trunkBodyCol
			w := seg.thickness + 1.2
			if seg.isBranch {
				col = forkBodyCol
				w = math.Max(1.4, seg.thickness+0.4)
			} else if hero {
				w += 1.4
			}
			drawLen := segLen + w*0.40
			rdr.AddQuad(
				V((x1+x2)*0.5, (y1+y2)*0.5),
				V(drawLen*0.5, w*0.5),
				ZeroVector, scaleVec, math.Atan2(dy, dx),
				fallback, col,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, w,
			)
		}

		// Pass 3: Blazing pure-white core along the main trunk (pixelfx VOLT[7] #ffffff).
		whiteCore := color.RGBA{R: 255, G: 255, B: 255, A: 255}
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			if seg.isBranch && !(hero && seg.depth == 1) {
				continue
			}
			x1, y1, x2, y2 := segDriftedEndpoints(seg)
			dx, dy := x2-x1, y2-y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			w := math.Max(1.6, seg.thickness*0.62)
			if hero && !seg.isBranch {
				w += 1.0
			} else if seg.isBranch {
				w = 1.2
			}
			drawLen := segLen + w*0.35
			rdr.AddQuad(
				V((x1+x2)*0.5, (y1+y2)*0.5),
				V(drawLen*0.5, w*0.5),
				ZeroVector, scaleVec, math.Atan2(dy, dx),
				fallback, whiteCore,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, w,
			)
		}

		// Pass 4: Pure-emissive (A=0) radial impact flash + crisp pixel-art impact burst core.
		haloImg, hMinX, hMinY, hMaxX, hMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
		impactPos := V(c.strikeX, c.strikeY)
		outerHaloSize := 155.0 + 95.0*strokePower
		outerCol := emissiveRGBA(0.45, 0.78, 1.0, Clamp(strokePower*0.72, 0.0, 0.85))
		rdr.AddQuadWithBlend(
			impactPos, V(outerHaloSize*0.5, outerHaloSize*0.5), ZeroVector, scaleVec, 0,
			haloImg, outerCol, ebiten.BlendLighter,
			hMinX, hMinY, hMaxX, hMaxY,
			outerHaloSize, outerHaloSize,
		)

		coreHaloSize := 56.0 + 40.0*strokePower
		coreCol := emissiveRGBA(0.95, 0.99, 1.0, Clamp(strokePower*0.95, 0.0, 1.0))
		rdr.AddQuadWithBlend(
			impactPos, V(coreHaloSize*0.5, coreHaloSize*0.5), ZeroVector, scaleVec, 0,
			haloImg, coreCol, ebiten.BlendLighter,
			hMinX, hMinY, hMaxX, hMaxY,
			coreHaloSize, coreHaloSize,
		)

		// Crisp pixel-art impact diamonds/discs (pixelfx concentric VOLT[2] -> VOLT[5] -> WHITE).
		r := (6.0 + 4.5*strokePower)
		rdr.AddQuad(impactPos, V(r+3, (r+3)*0.6), ZeroVector, scaleVec, 0,
			fallback, outlineCol, fbMinX, fbMinY, fbMaxX, fbMaxY, (r+3)*2, (r+3)*1.2)
		rdr.AddQuad(impactPos, V(r+1, (r+1)*0.55), ZeroVector, scaleVec, 0,
			fallback, trunkBodyCol, fbMinX, fbMinY, fbMaxX, fbMaxY, (r+1)*2, (r+1)*1.1)
		rdr.AddQuad(impactPos, V(r*0.65, r*0.38), ZeroVector, scaleVec, 0,
			fallback, whiteCore, fbMinX, fbMinY, fbMaxX, fbMaxY, r*1.3, r*0.76)

		// Crisp cross-star sparkle flash on the first frames of each stroke.
		if strokeAge < 0.08 {
			spK := (1.0 - strokeAge/0.08) * strokePower
			armH := (22.0 + 26.0*spK)
			armV := (12.0 + 16.0*spK)
			rdr.AddQuad(impactPos, V(armH*0.5, 1.5), ZeroVector, scaleVec, 0,
				fallback, whiteCore, fbMinX, fbMinY, fbMaxX, fbMaxY, armH, 3.0)
			rdr.AddQuad(impactPos, V(1.5, armV*0.5), ZeroVector, scaleVec, 0,
				fallback, whiteCore, fbMinX, fbMinY, fbMaxX, fbMaxY, 3.0, armV)
		}
	} else {
		// Case B: Cooling & top-down crumbling ionized channel tail (pixelfx style!).
		crumblePhase := strokeIdx >= 2
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			if seg.isBranch {
				continue
			}
			if crumblePhase && c.lightningAge >= seg.crumbleTime {
				continue
			}
			var coolH float64
			if crumblePhase {
				coolStart := lightningStroke2Time + 0.22
				coolH = 1.0 - Clamp((c.lightningAge-coolStart)/math.Max(0.08, seg.crumbleTime-coolStart), 0.0, 1.0)
			} else {
				coolH = 1.0 - Clamp((strokeAge-0.20)/0.22, 0.0, 1.0)
			}
			if coolH <= 0.03 {
				continue
			}
			x1, y1, x2, y2 := segDriftedEndpoints(seg)
			dx, dy := x2-x1, y2-y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			var col color.RGBA
			switch {
			case coolH > 0.70:
				col = PremultiplyRGBA(0.62, 0.85, 1.0, 0.92) // VOLT[5]
			case coolH > 0.40:
				col = PremultiplyRGBA(0.35, 0.65, 1.0, 0.86) // VOLT[4]
			case coolH > 0.16:
				col = PremultiplyRGBA(0.35, 0.38, 0.94, 0.78) // VOLT[3]
			default:
				col = PremultiplyRGBA(0.27, 0.19, 0.75, 0.68) // VOLT[2]
			}
			w := math.Max(1.4, seg.thickness*0.62*coolH+0.8)
			drawLen := segLen + w*0.35
			rdr.AddQuad(
				V((x1+x2)*0.5, (y1+y2)*0.5),
				V(drawLen*0.5, w*0.5),
				ZeroVector, scaleVec, math.Atan2(dy, dx),
				fallback, col,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, w,
			)
			if coolH > 0.30 {
				glowCol := emissiveRGBA(0.35, 0.65, 1.0, 0.22*coolH)
				rdr.AddQuadWithBlend(
					V((x1+x2)*0.5, (y1+y2)*0.5),
					V(drawLen*0.5, (w*3.2)*0.5),
					ZeroVector, scaleVec, math.Atan2(dy, dx),
					fallback, glowCol, ebiten.BlendLighter,
					fbMinX, fbMinY, fbMaxX, fbMaxY,
					drawLen, w*3.2,
				)
			}
		}
	}

	// Water impact: realistic rising pixel-art water geyser plume, broadening splash crown,
	// and multi-ring concentric splash shockwaves (Y-sorted cleanly with trees, snakes, & player).
	if c.strikeOnWater {
		drawLightningWaterSplashCrown(c, tm, fallback, rdr)
		return
	}

	// Expanding pure-emissive (A=0) electric shockwave ring on dry ground during the first 0.55s.
	ringU := Clamp(c.lightningAge/0.55, 0.0, 1.0)
	if ringU < 1.0 {
		easeOut := 1.0 - (1.0-ringU)*(1.0-ringU)
		ringAlpha := Clamp((1.0-ringU)*(1.0-ringU)*c.lightningPeak*0.88, 0.0, 0.92)
		if ringAlpha > 0.005 {
			ringImg, rMinX, rMinY, rMaxX, rMaxY := resolveWeatherTexture(tm, c.RippleTextureID, fallback)
			hasRingTex := c.RippleTextureID >= 0 && ringImg != fallback
			ringRad := Lerp(16.0, 96.0, easeOut)
			ringCol := emissiveRGBA(0.68, 0.90, 1.0, ringAlpha)
			impactPos := V(c.strikeX, c.strikeY)
			if hasRingTex {
				rw := ringRad * 2.0
				rh := ringRad * 1.10
				rdr.AddQuadWithBlend(
					impactPos, V(rw*0.5, rh*0.5), ZeroVector, scaleVec, 0,
					ringImg, ringCol, ebiten.BlendLighter,
					rMinX, rMinY, rMaxX, rMaxY,
					rw, rh,
				)
			} else {
				const segs = 12
				step := (2.0 * math.Pi) / float64(segs)
				rx := ringRad
				ry := ringRad * 0.54
				thick := Lerp(3.0, 1.2, ringU)
				for i := range segs {
					a0 := float64(i) * step
					a1 := float64(i+1) * step
					x0, y0 := c.strikeX+math.Cos(a0)*rx, c.strikeY+math.Sin(a0)*ry
					x1, y1 := c.strikeX+math.Cos(a1)*rx, c.strikeY+math.Sin(a1)*ry
					segLen := math.Hypot(x1-x0, y1-y0) + thick*0.4
					ang := math.Atan2(y1-y0, x1-x0)
					rdr.AddQuadWithBlend(
						V((x0+x1)*0.5, (y0+y1)*0.5),
						V(segLen*0.5, thick*0.5),
						ZeroVector, scaleVec, ang,
						fallback, ringCol, ebiten.BlendLighter,
						fbMinX, fbMinY, fbMaxX, fbMaxY,
						segLen, thick,
					)
				}
			}
		}
	}
}

func drawLightningWaterSplashCrown(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer) {
	fb := fallback.Bounds()
	fbMinX, fbMinY := float32(fb.Min.X), float32(fb.Min.Y)
	fbMaxX, fbMaxY := float32(fb.Max.X), float32(fb.Max.Y)
	haloImg, hMinX, hMinY, hMaxX, hMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
	ringImg, rMinX, rMinY, rMaxX, rMaxY := resolveWeatherTexture(tm, c.RippleTextureID, fallback)
	hasRingTex := c.RippleTextureID >= 0 && ringImg != fallback
	scaleVec := V(1, 1)

	impactPos := V(c.strikeX, c.strikeY)
	age := c.lightningAge
	peak := Clamp(c.lightningPeak, 0.4, 1.0)

	// 1. Three staggered expanding water-impact shockwave rings (0.00..1.20s).
	ringDelays := [3]float64{0.0, 0.16, 0.34}
	ringDurs := [3]float64{0.78, 0.86, 0.90}
	for idx := range 3 {
		ra := age - ringDelays[idx]
		if ra < 0 || ra >= ringDurs[idx] {
			continue
		}
		u := Clamp(ra/ringDurs[idx], 0.0, 1.0)
		easeOut := 1.0 - (1.0-u)*(1.0-u)
		alpha := Clamp((1.0-u)*(1.0-u)*peak*(0.88-0.18*float64(idx)), 0.0, 0.92)
		if alpha <= 0.006 {
			continue
		}
		rad := Lerp(16.0+float64(idx)*4.0, 128.0+float64(idx)*26.0, easeOut)
		ringCol := emissiveRGBA(0.76, 0.95, 1.0, alpha)
		if hasRingTex {
			rw := rad * 2.0
			rh := rad * 1.02
			rdr.AddQuadWithBlend(
				impactPos, V(rw*0.5, rh*0.5), ZeroVector, scaleVec, 0,
				ringImg, ringCol, ebiten.BlendLighter,
				rMinX, rMinY, rMaxX, rMaxY,
				rw, rh,
			)
		} else {
			const segs = 14
			step := (2.0 * math.Pi) / float64(segs)
			rx, ry := rad, rad*0.50
			thick := Lerp(3.6, 1.2, u)
			for i := range segs {
				a0 := float64(i) * step
				a1 := float64(i+1) * step
				x0, y0 := c.strikeX+math.Cos(a0)*rx, c.strikeY+math.Sin(a0)*ry
				x1, y1 := c.strikeX+math.Cos(a1)*rx, c.strikeY+math.Sin(a1)*ry
				segLen := math.Hypot(x1-x0, y1-y0) + thick*0.4
				ang := math.Atan2(y1-y0, x1-x0)
				rdr.AddQuadWithBlend(
					V((x0+x1)*0.5, (y0+y1)*0.5),
					V(segLen*0.5, thick*0.5),
					ZeroVector, scaleVec, ang,
					fallback, ringCol, ebiten.BlendLighter,
					fbMinX, fbMinY, fbMaxX, fbMaxY,
					segLen, thick,
				)
			}
		}
	}

	// 2. Real-world rising & collapsing water geyser plume + 7-plume broadening splash crown (0.00..0.92s).
	const splashDur = 0.92
	if age >= splashDur {
		return
	}
	u := Clamp(age/splashDur, 0.0, 1.0)
	// Fast ballistic rise to peak at u~0.24, then graceful gravity collapse.
	riseU := math.Pow(u, 0.54)
	heightEnv := math.Sin(riseU * math.Pi)
	if heightEnv <= 0.01 {
		return
	}
	fade := 1.0 - Clamp((u-0.55)/0.45, 0.0, 1.0)
	fade = fade * fade
	spread := Lerp(0.32, 1.48, 1.0-(1.0-u)*(1.0-u))

	// Base churning whitewater foam collar right on the water surface.
	baseW := (34.0 + 36.0*spread) * (0.85 + 0.20*peak)
	baseH := baseW * 0.36
	collarCol := PremultiplyRGBA(0.62, 0.90, 0.99, 0.72*fade)
	rdr.AddQuad(
		impactPos, V(baseW*0.5, baseH*0.5), ZeroVector, scaleVec, 0,
		haloImg, collarCol, hMinX, hMinY, hMaxX, hMaxY, baseW, baseH,
	)
	foamCol := PremultiplyRGBA(0.95, 0.99, 1.0, 0.88*fade)
	rdr.AddQuad(
		V(c.strikeX, c.strikeY-1.0), V(baseW*0.36, baseH*0.34), ZeroVector, scaleVec, 0,
		haloImg, foamCol, hMinX, hMinY, hMaxX, hMaxY, baseW*0.72, baseH*0.68,
	)

	// 7 angled leaping water sheets forming a dramatic hollow crown + tall central geyser jet.
	// Symmetric-yet-organic fan angles & relative heights.
	plumeAngles := [7]float64{-0.76, -0.50, -0.24, 0.0, 0.24, 0.50, 0.76}
	plumeHeights := [7]float64{0.56, 0.78, 0.92, 1.15, 0.90, 0.76, 0.54}
	plumeWidths := [7]float64{5.5, 6.8, 7.6, 10.0, 7.6, 6.8, 5.5}
	maxPlumeH := (54.0 + 24.0*peak) * heightEnv

	deepAqua := PremultiplyRGBA(0.24, 0.68, 0.88, 0.88*fade)
	midAqua := PremultiplyRGBA(0.62, 0.91, 1.0, 0.92*fade)
	whiteFoam := PremultiplyRGBA(0.96, 0.99, 1.0, 0.95*fade)

	for i := range 7 {
		tilt := plumeAngles[i] * (0.65 + 0.55*spread)
		h := maxPlumeH * plumeHeights[i]
		if h < 3.0 {
			continue
		}
		w := plumeWidths[i] * (0.75 + 0.35*(1.0-u*0.5))
		baseOffX := plumeAngles[i] * 18.0 * spread
		baseOffY := math.Abs(plumeAngles[i]) * 3.5

		sinT, cosT := math.Sincos(tilt)
		tipX := c.strikeX + baseOffX + sinT*h
		tipY := c.strikeY + baseOffY - cosT*h
		midX := (c.strikeX + baseOffX + tipX) * 0.5
		midY := (c.strikeY + baseOffY + tipY) * 0.5

		// Outer aqua water body
		rdr.AddQuad(
			V(midX, midY), V(w*0.5, h*0.5), ZeroVector, scaleVec, tilt,
			fallback, deepAqua, fbMinX, fbMinY, fbMaxX, fbMaxY, w, h,
		)
		// Bright surf-aqua inner sheet
		rdr.AddQuad(
			V(midX, midY-1.0), V(w*0.34, h*0.46), ZeroVector, scaleVec, tilt,
			fallback, midAqua, fbMinX, fbMinY, fbMaxX, fbMaxY, w*0.68, h*0.92,
		)
		// Frothy whitewater crest along upper half & breaking tip
		upperX := Lerp(c.strikeX+baseOffX, tipX, 0.72)
		upperY := Lerp(c.strikeY+baseOffY, tipY, 0.72)
		rdr.AddQuad(
			V(upperX, upperY), V(w*0.30, h*0.28), ZeroVector, scaleVec, tilt,
			fallback, whiteFoam, fbMinX, fbMinY, fbMaxX, fbMaxY, w*0.60, h*0.56,
		)
	}

	// Soft pure-emissive (A=0) electric-aqua mist shimmer enveloping the rising spray column.
	if age < 0.65 {
		shimmer := (1.0 - age/0.65) * peak
		mistW := 78.0 + 44.0*spread
		mistH := 62.0 + 42.0*heightEnv
		mistCol := emissiveRGBA(0.55, 0.92, 1.0, 0.44*shimmer)
		rdr.AddQuadWithBlend(
			V(c.strikeX, c.strikeY-maxPlumeH*0.38), V(mistW*0.5, mistH*0.5), ZeroVector, scaleVec, 0,
			haloImg, mistCol, ebiten.BlendLighter, hMinX, hMinY, hMaxX, hMaxY, mistW, mistH,
		)
	}
}
