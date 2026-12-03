package katsu2d

import (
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

// WeatherSystem simulates and renders multi-depth atmospheric weather (wind-slanted rain +
// ground ripples, swaying/tumbling snow, and 3-depth drifting fog banks) driven automatically
// by WindControllerComponent when present in the world.
type WeatherSystem struct {
	weatherFilter *teishoku.Filter[WeatherComponent]
	windFilter    *teishoku.Filter[WindControllerComponent]
	tmHandle      teishoku.ResourceHandle[TextureManager]
	camHandle     teishoku.ResourceHandle[ActiveCamera]
	displayHandle teishoku.ResourceHandle[HiResDisplaySize]
	initialized   bool
}

// NewWeatherSystem creates a new WeatherSystem.
func NewWeatherSystem() *WeatherSystem {
	return &WeatherSystem{}
}

// Initialize caches the ECS filters and resource handles required by WeatherSystem.
func (s *WeatherSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.weatherFilter = teishoku.NewFilter[WeatherComponent](w)
	s.windFilter = teishoku.NewFilter[WindControllerComponent](w)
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
// and dynamic thunderstorm lightning with zero per-frame heap allocations in steady state.
func (s *WeatherSystem) Update(w *teishoku.World, dt float64) {
	if w == nil || dt < 0 {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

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

			if comp.OnUpdate != nil {
				comp.OnUpdate(w, entities[i], comp, dt)
			}
		}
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
			u := c.lightningAge / c.lightningDuration
			var env float64
			switch {
			case u < 0.08:
				// Crisp primary flash surge
				env = u / 0.08
			case u < 0.30:
				// Rapid initial decay
				t := (u - 0.08) / 0.22
				env = 1.0 - 0.82*t
			case u < 0.44:
				// Secondary lightning flicker
				t := (u - 0.30) / 0.14
				env = 0.18 + 0.60*t
			default:
				// Smooth atmospheric fade-out
				t := (u - 0.44) / 0.56
				rem := 1.0 - t
				env = 0.78 * rem * rem
			}
			c.LightningAlpha = Clamp(env*c.lightningPeak, 0.0, 1.0)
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
		c.lightningDuration = c.nextRandRange(0.52, 0.72)
		c.lightningPeak = strikeIntensity
		c.LightningAlpha = Clamp(strikeIntensity*0.85, 0.0, 1.0)
		c.strikeX = sx
		c.strikeY = sy
		c.hasStrikeBolt = true
		c.generateLightningBolt(sx, sy, strikeIntensity)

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

func wrapCoord(val, minVal, span float64) float64 {
	rel := val - minVal
	rel -= math.Floor(rel/span) * span
	return minVal + rel
}

func wrapSigned(delta, period float64) float64 {
	return delta - math.Round(delta/period)*period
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
			if comp.LightningAlpha > 0.01 && comp.hasStrikeBolt && comp.LightningBoltsEnabled && len(comp.lightningSegs) > 0 {
				s.drawLightningBolt(comp, tm, fallback, rdr)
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

func (s *WeatherSystem) drawLightningBolt(c *WeatherComponent, tm *TextureManager, fallback *ebiten.Image, rdr *BatchRenderer) {
	fb := fallback.Bounds()
	fbMinX, fbMinY := float32(fb.Min.X), float32(fb.Min.Y)
	fbMaxX, fbMaxY := float32(fb.Max.X), float32(fb.Max.Y)
	scaleVec := V(1, 1)

	type boltPass struct {
		thickMul float64
		alphaMul float64
		r, g, b  float64
	}
	passes := [3]boltPass{
		// 1. Wide soft electric violet-blue outer aura
		{thickMul: 5.2, alphaMul: 0.28, r: 0.48, g: 0.54, b: 1.0},
		// 2. Bright cyan-blue mid glow
		{thickMul: 2.4, alphaMul: 0.58, r: 0.60, g: 0.88, b: 1.0},
		// 3. Crisp blazing white core
		{thickMul: 1.0, alphaMul: 0.98, r: 0.98, g: 0.99, b: 1.0},
	}

	boltAlpha := Clamp(c.LightningAlpha, 0.0, 1.0)
	for _, pass := range passes {
		for i := range c.lightningSegs {
			seg := &c.lightningSegs[i]
			dx := seg.x2 - seg.x1
			dy := seg.y2 - seg.y1
			segLen := math.Hypot(dx, dy)
			if segLen <= 0.5 {
				continue
			}
			thick := seg.thickness * pass.thickMul
			drawLen := segLen + thick*0.42
			alpha := Clamp(boltAlpha*seg.alpha*pass.alphaMul, 0.0, 1.0)
			if alpha <= 0.004 {
				continue
			}
			col := PremultiplyRGBA(pass.r, pass.g, pass.b, alpha)
			mid := V((seg.x1+seg.x2)*0.5, (seg.y1+seg.y2)*0.5)
			angle := math.Atan2(dy, dx)
			rdr.AddQuadWithBlend(
				mid,
				V(drawLen*0.5, thick*0.5),
				ZeroVector,
				scaleVec,
				angle,
				fallback, col, ebiten.BlendLighter,
				fbMinX, fbMinY, fbMaxX, fbMaxY,
				drawLen, thick,
			)
		}
	}

	// Radial impact flash halo at ground strike point.
	haloImg, hMinX, hMinY, hMaxX, hMaxY := resolveWeatherTexture(tm, c.FogTextureID, fallback)
	impactPos := V(c.strikeX, c.strikeY)
	outerHaloSize := (150.0 + 90.0*boltAlpha)
	outerCol := PremultiplyRGBA(0.55, 0.80, 1.0, Clamp(boltAlpha*0.62, 0.0, 0.75))
	rdr.AddQuadWithBlend(
		impactPos,
		V(outerHaloSize*0.5, outerHaloSize*0.5),
		ZeroVector,
		scaleVec,
		0,
		haloImg, outerCol, ebiten.BlendLighter,
		hMinX, hMinY, hMaxX, hMaxY,
		outerHaloSize, outerHaloSize,
	)

	coreHaloSize := (52.0 + 36.0*boltAlpha)
	coreCol := PremultiplyRGBA(0.96, 0.99, 1.0, Clamp(boltAlpha*0.90, 0.0, 0.95))
	rdr.AddQuadWithBlend(
		impactPos,
		V(coreHaloSize*0.5, coreHaloSize*0.5),
		ZeroVector,
		scaleVec,
		0,
		haloImg, coreCol, ebiten.BlendLighter,
		hMinX, hMinY, hMaxX, hMaxY,
		coreHaloSize, coreHaloSize,
	)

	// Expanding electric ground impact ring.
	var ringU float64
	if c.lightningDuration > 0 {
		ringU = Clamp(c.lightningAge/c.lightningDuration, 0.0, 1.0)
	}
	easeOut := 1.0 - (1.0-ringU)*(1.0-ringU)
	ringAlpha := Clamp((1.0-ringU)*(1.0-ringU)*c.lightningPeak*0.85, 0.0, 0.9)
	if ringAlpha > 0.005 {
		ringImg, rMinX, rMinY, rMaxX, rMaxY := resolveWeatherTexture(tm, c.RippleTextureID, fallback)
		hasRingTex := c.RippleTextureID >= 0 && ringImg != fallback
		ringRad := Lerp(16.0, 96.0, easeOut)
		ringCol := PremultiplyRGBA(0.72, 0.92, 1.0, ringAlpha)
		if hasRingTex {
			rw := ringRad * 2.0
			rh := ringRad * 1.15
			rdr.AddQuadWithBlend(
				impactPos,
				V(rw*0.5, rh*0.5),
				ZeroVector,
				scaleVec,
				0,
				ringImg, ringCol, ebiten.BlendLighter,
				rMinX, rMinY, rMaxX, rMaxY,
				rw, rh,
			)
		} else {
			const segs = 12
			step := (2.0 * math.Pi) / float64(segs)
			rx := ringRad
			ry := ringRad * 0.56
			thick := Lerp(3.2, 1.2, ringU)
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
					ZeroVector,
					scaleVec,
					ang,
					fallback, ringCol, ebiten.BlendLighter,
					fbMinX, fbMinY, fbMaxX, fbMaxY,
					segLen, thick,
				)
			}
		}
	}
}
