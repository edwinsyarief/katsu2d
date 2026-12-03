package katsu2d

import (
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

var (
	_ UpdateSystem = (*GrassControllerSystem)(nil)
	_ DrawSystem   = (*GrassControllerSystem)(nil)
	_ DrawSystem   = (*GrassTipHighlightSystem)(nil)
)

const (
	maxGrassVisibleLights    = 16
	maxGrassVisibleOccluders = 64
	grassTipGlowFraction     = 0.52
)

func grassLODStride(cam *ActiveCamera) uint32 {
	if cam == nil || !cam.HasCamera || cam.Zoom <= 0 {
		return 1
	}
	z := cam.Zoom
	switch {
	case z < 0.42:
		return 5
	case z < 0.50:
		return 4
	case z < 0.60:
		return 3
	case z < 0.75:
		return 2
	default:
		return 1
	}
}

type activeGustFrameData struct {
	gust               StrongWindGust
	pos                Vector
	strengthMultiplier float64
}

type grassLightFrameData struct {
	posX, posY      float64
	radius          float64
	invRadius       float64
	radiusSq        float64
	isSpot          bool
	spotDirX        float64
	spotDirY        float64
	cosOuter        float64
	cosInner        float64
	invConeSpan     float64
	r, g, b         float64
	intensity              float64
	flicker                float64
	daylightVisible        float64
	daylightShadowStrength float64
	castShadows            bool
	hasIgnoreEntity bool
	ignoreEntity    teishoku.Entity
	camDistSq       float64
}

type grassOccluderFrameData struct {
	entity       teishoku.Entity
	cx, cy       float64
	radius       float64
	opacity      float64
	shadowLength float64
}

type grassDayNightFrameData struct {
	active        bool
	daylight      float64
	timeOfDay     float64
	shadowOpacity float64
	sunAngle      float64
	sunLength     float64
	hasSunShadow  bool
	warmth        float64
	coolness      float64
}

// GrassControllerSystem simulates ambient wind, external radial forces,
// strong wind gusts, spring-damper recovery physics, real-time light-reactive
// translucency, and optional single-batch root contact shadows for all grass entities.
type GrassControllerSystem struct {
	ctrlFilter         *teishoku.Filter[GrassControllerComponent]
	grassFilter        *teishoku.Filter3[TransformComponent, SpriteComponent, GrassComponent]
	grassBuilder       *teishoku.Builder2[TransformComponent, GrassComponent]
	bladeBuilder       *teishoku.Builder3[TransformComponent, SpriteComponent, GrassComponent]
	lightFilter        *teishoku.Filter2[TransformComponent, Light2DComponent]
	occluderFilter     *teishoku.Filter2[TransformComponent, LightOccluderComponent]
	shadowLightFilter  *teishoku.Filter[ShadowLightComponent]
	camHandle          teishoku.ResourceHandle[ActiveCamera]
	ambientHandle      teishoku.ResourceHandle[AmbientLight]
	tmHandle           teishoku.ResourceHandle[TextureManager]
	controllersBuf     []*GrassControllerComponent
	activeGustsBuf     []activeGustFrameData
	lightsBuf          []grassLightFrameData
	grassOccBuf        []grassOccluderFrameData
	affectedBuf        []teishoku.Entity
	touchedGrassBuf    []teishoku.Entity
	elapsed            float64
	lastGrassCount     int
	lightsCollected    bool
	tipLightsCollected bool
	initialized        bool
}

// NewGrassControllerSystem creates a new GrassControllerSystem.
func NewGrassControllerSystem() *GrassControllerSystem {
	return &GrassControllerSystem{
		lightsBuf:   make([]grassLightFrameData, 0, maxGrassVisibleLights),
		grassOccBuf: make([]grassOccluderFrameData, 0, maxGrassVisibleOccluders),
	}
}

// Initialize caches the ECS filters, builders, and resource handles required by the system.
func (s *GrassControllerSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	res := w.Resources()
	if ok, _ := teishoku.HasResource[ActiveCamera](res); !ok {
		teishoku.AddResource(res, &ActiveCamera{})
	}
	if ok, _ := teishoku.HasResource[AmbientLight](res); !ok {
		teishoku.AddResource(res, &AmbientLight{
			Color:          color.RGBA{R: 255, G: 255, B: 255, A: 255},
			DaylightFactor: 1.0,
		})
	}
	s.camHandle = teishoku.UseResource[ActiveCamera](res)
	s.ambientHandle = teishoku.UseResource[AmbientLight](res)
	s.tmHandle = teishoku.UseResource[TextureManager](res)
	s.ctrlFilter = teishoku.NewFilter[GrassControllerComponent](w)
	s.grassFilter = teishoku.NewFilter3[TransformComponent, SpriteComponent, GrassComponent](w)
	s.grassBuilder = teishoku.NewBuilder2[TransformComponent, GrassComponent](w)
	s.bladeBuilder = teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	s.lightFilter = teishoku.NewFilter2[TransformComponent, Light2DComponent](w)
	s.occluderFilter = teishoku.NewFilter2[TransformComponent, LightOccluderComponent](w)
	s.shadowLightFilter = teishoku.NewFilter[ShadowLightComponent](w)
	if cap(s.lightsBuf) < maxGrassVisibleLights {
		s.lightsBuf = make([]grassLightFrameData, 0, maxGrassVisibleLights)
	}
	if cap(s.grassOccBuf) < maxGrassVisibleOccluders {
		s.grassOccBuf = make([]grassOccluderFrameData, 0, maxGrassVisibleOccluders)
	}
	s.initialized = true
}

// Update advances the grass wind, interaction physics, and real-time light translucency by dt seconds.
func (s *GrassControllerSystem) Update(w *teishoku.World, dt float64) {
	if !s.initialized {
		if w == nil {
			return
		}
		s.Initialize(w)
	}
	if dt < 0 {
		return
	}
	s.elapsed += dt

	s.controllersBuf = s.controllersBuf[:0]
	ctrlQuery := s.ctrlFilter.Query()
	for ctrlQuery.Next() {
		s.controllersBuf = append(s.controllersBuf, ctrlQuery.Get())
	}
	if len(s.controllersBuf) == 0 {
		return
	}

	currentGrassCount := s.grassFilter.Count()
	autoPrune := currentGrassCount < s.lastGrassCount
	s.lastGrassCount = currentGrassCount

	// Reset accumulated forces only on blades touched during the previous frame (O(touched) instead of full world).
	for _, ent := range s.touchedGrassBuf {
		if w.IsValid(ent) {
			if _, g := s.grassBuilder.Get(ent); g != nil {
				g.AccumulatedForce = 0.0
			}
		}
	}
	s.touchedGrassBuf = s.touchedGrassBuf[:0]

	cam := s.camHandle.Get()
	hasCamCull := cam != nil && cam.HasCamera
	lodStride := grassLODStride(cam)
	var camCullRect Rectangle
	var camCenter Vector
	if hasCamCull {
		const pad = 64.0
		camCullRect = Rectangle{
			Min: Vector{X: cam.ViewBounds.Min.X - pad, Y: cam.ViewBounds.Min.Y - pad},
			Max: Vector{X: cam.ViewBounds.Max.X + pad, Y: cam.ViewBounds.Max.Y + pad},
		}
		camCenter = cam.Position
	}

	s.collectVisibleLights(hasCamCull, camCullRect, camCenter)
	if len(s.lightsBuf) > 0 && (!hasCamCull || cam.Zoom >= 0.52) {
		s.collectVisibleCircleOccluders(hasCamCull, camCullRect)
	} else {
		s.grassOccBuf = s.grassOccBuf[:0]
	}
	s.lightsCollected = true
	s.tipLightsCollected = true
	dn := s.resolveSunAndDayNight()
	hasLightEntities := s.lightFilter != nil && s.lightFilter.Count() > 0

	decay := math.Pow(0.85, dt*60)
	lerpFactor := 1.0 - math.Pow(0.001, dt)
	multiCtrl := len(s.controllersBuf) > 1

	for _, controller := range s.controllersBuf {
		controller.WindTime += dt
		controller.WindPhase += dt * math.Max(0.0, controller.WindSpeed)
		scrollScale := controller.WindSpeed * dt * 62.0
		controller.WindScroll.X += controller.WindDirection.X * scrollScale
		controller.WindScroll.Y += controller.WindDirection.Y * scrollScale

		s.collectActiveGusts(controller, dt)

		hasRenderArea := !controller.RenderArea.IsEmpty()
		renderArea := controller.RenderArea

		if controller.Quadtree != nil && controller.Quadtree.root != nil {
			if autoPrune {
				if controller.skipNextAutoPrune {
					controller.skipNextAutoPrune = false
				} else {
					controller.PruneDead(w)
				}
			} else if controller.skipNextAutoPrune {
				controller.skipNextAutoPrune = false
			}
			needsPrune := s.applyExternalForceSources(w, controller, hasCamCull, camCullRect, hasRenderArea, renderArea, lodStride)
			if s.applyStrongWindGusts(w, controller, hasCamCull, camCullRect, hasRenderArea, renderArea, lodStride) {
				needsPrune = true
			}
			if needsPrune {
				controller.PruneDead(w)
			}
		}

		// Precompute frame-invariant math outside the per-blade loop.
		effectiveWindDir := controller.WindDirection.X + controller.WindDirection.Y*0.35
		windBiasScale := effectiveWindDir * controller.WindForce * 0.55
		windOscAmpScale := controller.WindForce * 0.45
		windPhase := controller.WindPhase
		springStrength := controller.SwaySpringStrength
		swayDamping := math.Pow(math.Max(0, controller.SwayDamping), dt*60)
		shadingStrength := Clamp(controller.WindShadingStrength, 0.0, 1.0)
		lightReaction := Clamp(controller.LightReactionStrength, 0.0, 2.0)
		lightTranslucency := Clamp(controller.LightTranslucency, 0.0, 2.0)

		if !multiCtrl {
			chunks := s.grassFilter.Chunks()
			for chunks.Next() {
				entities := chunks.Entities()
				transforms, sprites, grasses := chunks.Get()
				for i := range grasses {
					if lodStride > 1 && entities[i].ID%lodStride != 0 {
						continue
					}
					tr := &transforms[i]
					px, py := tr.Position.X, tr.Position.Y
					if hasCamCull && (px < camCullRect.Min.X || px > camCullRect.Max.X || py < camCullRect.Min.Y || py > camCullRect.Max.Y) {
						continue
					}
					if hasRenderArea && (px < renderArea.Min.X || px >= renderArea.Max.X || py < renderArea.Min.Y || py >= renderArea.Max.Y) {
						continue
					}
					updateGrassBlade(
						tr, &sprites[i], &grasses[i], controller,
						dt, decay, lerpFactor, effectiveWindDir, windBiasScale, windOscAmpScale,
						windPhase, springStrength, swayDamping, shadingStrength,
						lightReaction, lightTranslucency, hasLightEntities, s.lightsBuf, s.grassOccBuf, dn,
					)
				}
			}
		} else if controller.Quadtree != nil && controller.Quadtree.root != nil {
			queryRect := controller.Quadtree.Bounds()
			if hasCamCull {
				queryRect = intersectRects(queryRect, camCullRect)
			}
			if hasRenderArea {
				queryRect = intersectRects(queryRect, renderArea)
			}
			if !queryRect.IsEmpty() {
				s.affectedBuf = controller.Quadtree.QueryInto(queryRect, s.affectedBuf)
				deadFound := false
				for _, entity := range s.affectedBuf {
					if lodStride > 1 && entity.ID%lodStride != 0 {
						continue
					}
					if !w.IsValid(entity) {
						deadFound = true
						continue
					}
					tr, sp, g := s.bladeBuilder.Get(entity)
					if tr == nil || sp == nil || g == nil {
						continue
					}
					updateGrassBlade(
						tr, sp, g, controller,
						dt, decay, lerpFactor, effectiveWindDir, windBiasScale, windOscAmpScale,
						windPhase, springStrength, swayDamping, shadingStrength,
						lightReaction, lightTranslucency, hasLightEntities, s.lightsBuf, s.grassOccBuf, dn,
					)
				}
				if deadFound {
					controller.PruneDead(w)
				}
			}
		}
	}

	clear(s.controllersBuf)
	s.controllersBuf = s.controllersBuf[:0]
}

// Draw renders optional single-batch soft elliptical root shadows under visible grass blades
// for any GrassControllerComponent with ShadowEnabled set to true. Register GrassControllerSystem
// via AddDrawSystem right before OrderedSpriteSystem to enable grounded grass field shadows.
func (s *GrassControllerSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil || w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	s.controllersBuf = s.controllersBuf[:0]
	hasShadowCtrl := false
	ctrlQuery := s.ctrlFilter.Query()
	for ctrlQuery.Next() {
		c := ctrlQuery.Get()
		s.controllersBuf = append(s.controllersBuf, c)
		if c.ShadowEnabled && c.ShadowOpacity > 0.005 {
			hasShadowCtrl = true
		}
	}
	if !hasShadowCtrl {
		clear(s.controllersBuf)
		s.controllersBuf = s.controllersBuf[:0]
		s.lightsCollected = false
		return
	}

	tex := contactShadowTexture()
	if tex == nil {
		clear(s.controllersBuf)
		s.controllersBuf = s.controllersBuf[:0]
		s.lightsCollected = false
		return
	}
	tb := tex.Bounds()
	srcMinX := float32(tb.Min.X)
	srcMinY := float32(tb.Min.Y)
	srcMaxX := float32(tb.Max.X)
	srcMaxY := float32(tb.Max.Y)

	cam := s.camHandle.Get()
	hasCamCull := cam != nil && cam.HasCamera
	lodStride := grassLODStride(cam)
	var camCullRect Rectangle
	var camCenter Vector
	if hasCamCull {
		const pad = 64.0
		camCullRect = Rectangle{
			Min: Vector{X: cam.ViewBounds.Min.X - pad, Y: cam.ViewBounds.Min.Y - pad},
			Max: Vector{X: cam.ViewBounds.Max.X + pad, Y: cam.ViewBounds.Max.Y + pad},
		}
		camCenter = cam.Position
	}

	if !s.lightsCollected {
		s.collectVisibleLights(hasCamCull, camCullRect, camCenter)
	}
	s.lightsCollected = false

	dn := s.resolveSunAndDayNight()

	sunAngle := 0.25
	sunLen := 0.45
	timeOpacityMul := 1.0
	if dn.active {
		sunAngle = dn.sunAngle
		sunLen = dn.sunLength
		timeOpacityMul = Lerp(0.35, 1.0, dn.daylight)
	} else if dn.hasSunShadow {
		sunAngle = dn.sunAngle
		sunLen = dn.sunLength
		timeOpacityMul = Clamp(dn.shadowOpacity/0.40, 0.25, 1.25)
	}

	// Rich dark-olive/charcoal turf AO tint by day, shifting slightly cooler at night.
	coolShift := dn.coolness * 0.65
	baseTintR := Lerp(0.06, 0.04, coolShift)
	baseTintG := Lerp(0.10, 0.06, coolShift)
	baseTintB := Lerp(0.04, 0.10, coolShift)

	multiCtrl := len(s.controllersBuf) > 1

	for _, controller := range s.controllersBuf {
		if !controller.ShadowEnabled || controller.ShadowOpacity <= 0.005 {
			continue
		}

		ctrlOpacity := Clamp(controller.ShadowOpacity, 0.0, 1.0)
		baseAlpha := Clamp(ctrlOpacity*timeOpacityMul, 0.0, 0.85)
		if baseAlpha <= 0.004 && len(s.lightsBuf) == 0 {
			continue
		}
		baseCol := PremultiplyRGBA(baseTintR, baseTintG, baseTintB, baseAlpha)

		scaleX := controller.ShadowScale.X
		if scaleX <= 0 {
			scaleX = 1.15
		}
		scaleY := controller.ShadowScale.Y
		if scaleY <= 0 {
			scaleY = 0.42
		}

		hasRenderArea := !controller.RenderArea.IsEmpty()
		renderArea := controller.RenderArea

		if !multiCtrl {
			chunks := s.grassFilter.Chunks()
			for chunks.Next() {
				entities := chunks.Entities()
				transforms, sprites, grasses := chunks.Get()
				for i := range grasses {
					if lodStride > 1 && entities[i].ID%lodStride != 0 {
						continue
					}
					tr := &transforms[i]
					px, py := tr.Position.X, tr.Position.Y
					if hasCamCull && (px < camCullRect.Min.X || px > camCullRect.Max.X || py < camCullRect.Min.Y || py > camCullRect.Max.Y) {
						continue
					}
					if hasRenderArea && (px < renderArea.Min.X || px >= renderArea.Max.X || py < renderArea.Min.Y || py >= renderArea.Max.Y) {
						continue
					}
					drawGrassBladeShadow(
						rdr, tex, srcMinX, srcMinY, srcMaxX, srcMaxY,
						tr, &sprites[i], &grasses[i],
						scaleX, scaleY, ctrlOpacity, baseAlpha,
						baseTintR, baseTintG, baseTintB, baseCol,
						sunAngle, sunLen, s.lightsBuf,
					)
				}
			}
		} else if controller.Quadtree != nil && controller.Quadtree.root != nil {
			queryRect := controller.Quadtree.Bounds()
			if hasCamCull {
				queryRect = intersectRects(queryRect, camCullRect)
			}
			if hasRenderArea {
				queryRect = intersectRects(queryRect, renderArea)
			}
			if !queryRect.IsEmpty() {
				s.affectedBuf = controller.Quadtree.QueryInto(queryRect, s.affectedBuf)
				for _, entity := range s.affectedBuf {
					if lodStride > 1 && entity.ID%lodStride != 0 {
						continue
					}
					if !w.IsValid(entity) {
						continue
					}
					tr, sp, g := s.bladeBuilder.Get(entity)
					if tr == nil || sp == nil || g == nil {
						continue
					}
					drawGrassBladeShadow(
						rdr, tex, srcMinX, srcMinY, srcMaxX, srcMaxY,
						tr, sp, g,
						scaleX, scaleY, ctrlOpacity, baseAlpha,
						baseTintR, baseTintG, baseTintB, baseCol,
						sunAngle, sunLen, s.lightsBuf,
					)
				}
			}
		}
	}

	clear(s.controllersBuf)
	s.controllersBuf = s.controllersBuf[:0]
}

// GrassTipHighlightSystem is a lightweight DrawSystem wrapper around GrassControllerSystem.DrawTipGlow.
// Register it right after LightingSystem to render shadow-aware backlit subsurface shimmer on the
// swaying upper tips of tall wheat, reeds, and grass in a single additive GPU batch.
type GrassTipHighlightSystem struct {
	grass *GrassControllerSystem
}

// NewGrassTipHighlightSystem constructs a DrawSystem that delegates Draw to gs.DrawTipGlow.
func NewGrassTipHighlightSystem(gs *GrassControllerSystem) DrawSystem {
	return &GrassTipHighlightSystem{grass: gs}
}

// Initialize ensures the wrapped GrassControllerSystem is initialized.
func (s *GrassTipHighlightSystem) Initialize(w *teishoku.World) {
	if s == nil || s.grass == nil {
		return
	}
	s.grass.Initialize(w)
}

// Draw renders the post-lighting tall-grass tip highlight pass.
func (s *GrassTipHighlightSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil || s.grass == nil {
		return
	}
	s.grass.DrawTipGlow(w, rdr)
}

// DrawTipGlow renders opt-in, shadow-aware backlit subsurface crown shimmer on the upper 52%
// of tall swaying grass/wheat stalks using ebiten.BlendLighter in a single GPU batch per texture.
// Call this right after LightingSystem (or via NewGrassTipHighlightSystem) to give tall wheat
// genuine 3D depth under firelight and flashlights while respecting occluder shadows.
func (s *GrassControllerSystem) DrawTipGlow(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil || w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	s.controllersBuf = s.controllersBuf[:0]
	hasTipCtrl := false
	ctrlQuery := s.ctrlFilter.Query()
	for ctrlQuery.Next() {
		c := ctrlQuery.Get()
		s.controllersBuf = append(s.controllersBuf, c)
		if c.TipGlowStrength > 0.005 {
			hasTipCtrl = true
		}
	}
	if !hasTipCtrl {
		clear(s.controllersBuf)
		s.controllersBuf = s.controllersBuf[:0]
		s.tipLightsCollected = false
		return
	}

	cam := s.camHandle.Get()
	hasCamCull := cam != nil && cam.HasCamera
	lodStride := grassLODStride(cam)
	var camCullRect Rectangle
	var camCenter Vector
	if hasCamCull {
		const pad = 64.0
		camCullRect = Rectangle{
			Min: Vector{X: cam.ViewBounds.Min.X - pad, Y: cam.ViewBounds.Min.Y - pad},
			Max: Vector{X: cam.ViewBounds.Max.X + pad, Y: cam.ViewBounds.Max.Y + pad},
		}
		camCenter = cam.Position
	}

	if !s.tipLightsCollected {
		s.collectVisibleLights(hasCamCull, camCullRect, camCenter)
	}
	s.tipLightsCollected = false

	// Fast O(1) skip when no lights are active in view.
	if len(s.lightsBuf) == 0 {
		clear(s.controllersBuf)
		s.controllersBuf = s.controllersBuf[:0]
		return
	}

	s.collectVisibleCircleOccluders(hasCamCull, camCullRect)
	dn := s.resolveSunAndDayNight()

	multiCtrl := len(s.controllersBuf) > 1
	for _, controller := range s.controllersBuf {
		if controller.TipGlowStrength <= 0.005 {
			continue
		}
		tm := controller.Tm
		if tm == nil {
			tm = s.tmHandle.Get()
			if tm == nil {
				if res, _ := teishoku.GetResource[TextureManager](w.Resources()); res != nil {
					s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
					tm = res
				}
			}
		}
		if tm == nil {
			continue
		}

		tipStrength := Clamp(controller.TipGlowStrength, 0.0, 2.0)
		minHeight := float64(controller.TipGlowMinHeight)
		windPhase := controller.WindPhase
		hasRenderArea := !controller.RenderArea.IsEmpty()
		renderArea := controller.RenderArea

		if !multiCtrl {
			chunks := s.grassFilter.Chunks()
			for chunks.Next() {
				entities := chunks.Entities()
				transforms, sprites, grasses := chunks.Get()
				for i := range grasses {
					if lodStride > 1 && entities[i].ID%lodStride != 0 {
						continue
					}
					tr := &transforms[i]
					px, py := tr.Position.X, tr.Position.Y
					if hasCamCull && (px < camCullRect.Min.X || px > camCullRect.Max.X || py < camCullRect.Min.Y || py > camCullRect.Max.Y) {
						continue
					}
					if hasRenderArea && (px < renderArea.Min.X || px >= renderArea.Max.X || py < renderArea.Min.Y || py >= renderArea.Max.Y) {
						continue
					}
					drawGrassBladeTipGlow(
						rdr, tm, tr, &sprites[i], &grasses[i],
						tipStrength, minHeight, windPhase,
						s.lightsBuf, s.grassOccBuf, dn,
					)
				}
			}
		} else if controller.Quadtree != nil && controller.Quadtree.root != nil {
			queryRect := controller.Quadtree.Bounds()
			if hasCamCull {
				queryRect = intersectRects(queryRect, camCullRect)
			}
			if hasRenderArea {
				queryRect = intersectRects(queryRect, renderArea)
			}
			if !queryRect.IsEmpty() {
				s.affectedBuf = controller.Quadtree.QueryInto(queryRect, s.affectedBuf)
				for _, entity := range s.affectedBuf {
					if lodStride > 1 && entity.ID%lodStride != 0 {
						continue
					}
					if !w.IsValid(entity) {
						continue
					}
					tr, sp, g := s.bladeBuilder.Get(entity)
					if tr == nil || sp == nil || g == nil {
						continue
					}
					drawGrassBladeTipGlow(
						rdr, tm, tr, sp, g,
						tipStrength, minHeight, windPhase,
						s.lightsBuf, s.grassOccBuf, dn,
					)
				}
			}
		}
	}

	clear(s.controllersBuf)
	s.controllersBuf = s.controllersBuf[:0]
}

func (s *GrassControllerSystem) collectVisibleCircleOccluders(hasCamCull bool, camCullRect Rectangle) {
	s.grassOccBuf = s.grassOccBuf[:0]
	if s.occluderFilter == nil || len(s.lightsBuf) == 0 {
		return
	}

	// Build union AABB of all visible lights so only occluders within light range are collected.
	lMinX, lMinY := math.Inf(1), math.Inf(1)
	lMaxX, lMaxY := math.Inf(-1), math.Inf(-1)
	for i := range s.lightsBuf {
		lt := &s.lightsBuf[i]
		if !lt.castShadows {
			continue
		}
		if lt.posX-lt.radius < lMinX {
			lMinX = lt.posX - lt.radius
		}
		if lt.posX+lt.radius > lMaxX {
			lMaxX = lt.posX + lt.radius
		}
		if lt.posY-lt.radius < lMinY {
			lMinY = lt.posY - lt.radius
		}
		if lt.posY+lt.radius > lMaxY {
			lMaxY = lt.posY + lt.radius
		}
	}
	if lMinX > lMaxX {
		return
	}

	chunks := s.occluderFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		transforms, occluders := chunks.Get()
		for i := range occluders {
			if len(s.grassOccBuf) >= maxGrassVisibleOccluders {
				return
			}
			occ := &occluders[i]
			if !occ.Enabled || occ.Opacity <= 0.005 || occ.Shape != OccluderCircle {
				continue
			}
			tr := &transforms[i]
			sx, sy := tr.Scale.X, tr.Scale.Y
			if sx == 0 && sy == 0 {
				sx, sy = 1, 1
			} else {
				if sx == 0 {
					sx = 1
				}
				if sy == 0 {
					sy = 1
				}
			}
			effR := occ.Radius * math.Max(math.Abs(sx), math.Abs(sy))
			if effR <= 0.5 {
				continue
			}
			cx := tr.Position.X + occ.Offset.X
			cy := tr.Position.Y + occ.Offset.Y
			if cx+effR < lMinX || cx-effR > lMaxX || cy+effR < lMinY || cy-effR > lMaxY {
				continue
			}
			if hasCamCull {
				const occPad = 256.0
				if cx+effR+occPad < camCullRect.Min.X || cx-effR-occPad > camCullRect.Max.X ||
					cy+effR+occPad < camCullRect.Min.Y || cy-effR-occPad > camCullRect.Max.Y {
					continue
				}
			}
			s.grassOccBuf = append(s.grassOccBuf, grassOccluderFrameData{
				entity:       entities[i],
				cx:           cx,
				cy:           cy,
				radius:       effR,
				opacity:      Clamp(occ.Opacity, 0.0, 1.0),
				shadowLength: math.Max(0.0, occ.ShadowLength),
			})
		}
	}
}

func grassLightVisibility(bx, by float64, lt *grassLightFrameData, occs []grassOccluderFrameData, swayPhase, edgeJitter float64) float64 {
	if !lt.castShadows || len(occs) == 0 {
		return 1.0
	}
	ldx := bx - lt.posX
	ldy := by - lt.posY
	bladeDistSq := ldx*ldx + ldy*ldy
	if bladeDistSq <= 1e-8 {
		return 1.0
	}
	bladeDist := math.Sqrt(bladeDistSq)
	invBladeDist := 1.0 / bladeDist
	ux := ldx * invBladeDist
	uy := ldy * invBladeDist

	vis := 1.0
	for i := range occs {
		occ := &occs[i]
		if lt.hasIgnoreEntity && occ.entity == lt.ignoreEntity {
			continue
		}
		ox := occ.cx - lt.posX
		oy := occ.cy - lt.posY
		proj := ox*ux + oy*uy
		if proj <= 0 || proj >= bladeDist {
			continue
		}
		behindDist := bladeDist - proj
		if occ.shadowLength > 0 && behindDist >= occ.shadowLength {
			continue
		}
		perp := math.Abs(ox*uy - oy*ux)
		effR := occ.radius * 1.28
		penMargin := (effR*0.38 + behindDist*0.09) * edgeJitter
		if perp >= effR+penMargin {
			continue
		}

		edgeFactor := 1.0
		if perp > effR*0.85 && penMargin > 1e-6 {
			span := effR*0.15 + penMargin
			t := Clamp((perp-effR*0.85)/span, 0.0, 1.0)
			edgeFactor = 1.0 - t*t*(3.0-2.0*t)
		}

		lenFactor := 1.0
		if occ.shadowLength > 0 {
			uLen := Clamp(behindDist/occ.shadowLength, 0.0, 1.0)
			if uLen <= 0.45 {
				lenFactor = 1.0 - (uLen/0.45)*0.38
			} else {
				lenFactor = 0.62 * (1.0 - (uLen-0.45)/0.55)
			}
		}

		block := occ.opacity * edgeFactor * lenFactor
		localVis := 1.0 - block

		// Soft dappled swaying tip shimmer peeking through the outer half of a caster's shadow
		// (dist > effR * 2.5) so tall wheat tips feel 3D instead of flatly pasted under shadow.
		obx := bx - occ.cx
		oby := by - occ.cy
		innerClear := effR * 2.5
		obDistSq := obx*obx + oby*oby
		if obDistSq > innerClear*innerClear {
			occToBladeDist := math.Sqrt(obDistSq)
			outerT := Clamp((occToBladeDist-innerClear)/math.Max(16.0, innerClear), 0.0, 1.0)
			dappleWave := 0.5 + 0.5*math.Sin(swayPhase)
			dappleFloor := outerT * (0.12 + 0.14*dappleWave)
			if dappleFloor > localVis {
				localVis = dappleFloor
			}
		}

		vis *= localVis
		if vis <= 0.01 {
			return vis
		}
	}
	return vis
}

func drawGrassBladeTipGlow(
	rdr *BatchRenderer,
	tm *TextureManager,
	tr *TransformComponent,
	sp *SpriteComponent,
	g *GrassComponent,
	tipStrength, minHeight, windPhase float64,
	lights []grassLightFrameData,
	occs []grassOccluderFrameData,
	dn grassDayNightFrameData,
) {
	if sp.Opacity <= 0.005 || sp.Width <= 0 || sp.Height <= 0 {
		return
	}

	scaleX := tr.Scale.X
	if scaleX == 0 {
		scaleX = 1.0
	}
	scaleY := tr.Scale.Y
	if scaleY == 0 {
		scaleY = 1.0
	}
	bladeH := float64(sp.Height) * math.Abs(scaleY)
	if minHeight > 0 && bladeH < minHeight {
		return
	}

	px, py := tr.Position.X, tr.Position.Y
	const invMaxSway = 2.2 / math.Pi
	swayNorm := Clamp(math.Abs(g.CurrentSway)*invMaxSway, 0.0, 1.0)
	shimmer := 0.72 + 0.28*swayNorm
	swayPhase := windPhase*1.7 + g.SwaySeed*2.9

	var glowR, glowG, glowB float64
	for li := range lights {
		lt := &lights[li]
		dx := px - lt.posX
		dy := py - lt.posY
		distSq := dx*dx + dy*dy
		if distSq >= lt.radiusSq {
			continue
		}

		dist := math.Sqrt(distSq)
		u := 1.0 - dist*lt.invRadius
		smoothAtt := u * u * (3.0 - 2.0*u)

		coneW := 1.0
		if lt.isSpot && dist > 1e-4 {
			invDist := 1.0 / dist
			cosTheta := (dx*lt.spotDirX + dy*lt.spotDirY) * invDist
			if cosTheta <= lt.cosOuter {
				continue
			}
			t := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
			coneW = t * t * (3.0 - 2.0*t)
		}

		effIntensity := lt.intensity
		if dn.active && dn.daylight > 0.45 {
			dayT := Clamp((dn.daylight-0.45)/0.55, 0.0, 1.0)
			effIntensity *= Lerp(1.0, math.Max(0.25, lt.daylightVisible), dayT)
		}

		sampleY := py - bladeH*0.28
		vis := grassLightVisibility(px, sampleY, lt, occs, swayPhase, 1.0)
		wgt := smoothAtt * coneW * effIntensity * vis * tipStrength * shimmer
		if wgt > 0.002 {
			glowR += wgt * lt.r
			glowG += wgt * lt.g * 0.92
			glowB += wgt * lt.b * 0.72
		}
	}

	if glowR <= 0.004 && glowG <= 0.004 && glowB <= 0.004 {
		return
	}

	img := tm.Get(sp.TextureID)
	if img == nil {
		return
	}

	if sp.Opacity < 0.999 {
		op := Clamp(sp.Opacity, 0.0, 1.0)
		glowR *= op
		glowG *= op
		glowB *= op
	}
	glowR = Clamp(glowR, 0.0, 1.0)
	glowG = Clamp(glowG, 0.0, 1.0)
	glowB = Clamp(glowB, 0.0, 1.0)
	maxC := math.Max(glowR, math.Max(glowG, glowB))
	col := color.RGBA{
		R: uint8(glowR*255.0 + 0.5),
		G: uint8(glowG*255.0 + 0.5),
		B: uint8(glowB*255.0 + 0.5),
		A: uint8(maxC*255.0 + 0.5),
	}

	srcMinX, srcMinY, srcMaxX, srcMaxY := resolveSpriteSourceBounds(sp, img)
	tipSrcMaxY := srcMinY + (srcMaxY-srcMinY)*grassTipGlowFraction
	tipDestH := float64(sp.Height) * grassTipGlowFraction

	rdr.AddQuadWithBlend(
		Vector(tr.Position),
		Vector(tr.Offset),
		Vector(tr.Origin),
		Vector{X: scaleX, Y: scaleY},
		tr.Rotation,
		img,
		col,
		ebiten.BlendLighter,
		srcMinX, srcMinY,
		srcMaxX, tipSrcMaxY,
		float64(sp.Width), tipDestH,
	)
}

func (s *GrassControllerSystem) collectVisibleLights(hasCamCull bool, camCullRect Rectangle, camCenter Vector) {
	s.lightsBuf = s.lightsBuf[:0]
	if s.lightFilter == nil {
		return
	}

	const inv255 = 1.0 / 255.0
	chunks := s.lightFilter.Chunks()
	for chunks.Next() {
		transforms, lights := chunks.Get()
		for i := range lights {
			l := &lights[i]
			if !l.Enabled || l.Radius <= 0.5 || l.Intensity <= 0.001 {
				continue
			}

			posX := transforms[i].Position.X + l.Offset.X
			posY := transforms[i].Position.Y + l.Offset.Y
			r := l.Radius
			if hasCamCull && (posX+r < camCullRect.Min.X || posX-r > camCullRect.Max.X || posY+r < camCullRect.Min.Y || posY-r > camCullRect.Max.Y) {
				continue
			}

			cdx := posX - camCenter.X
			cdy := posY - camCenter.Y
			camDistSq := cdx*cdx + cdy*cdy

			replaceIdx := -1
			if len(s.lightsBuf) >= maxGrassVisibleLights {
				if !hasCamCull {
					continue
				}
				farthestIdx := 0
				farthestDist := s.lightsBuf[0].camDistSq
				for j := 1; j < len(s.lightsBuf); j++ {
					if s.lightsBuf[j].camDistSq > farthestDist {
						farthestDist = s.lightsBuf[j].camDistSq
						farthestIdx = j
					}
				}
				if camDistSq >= farthestDist {
					continue
				}
				replaceIdx = farthestIdx
			}

			flicker := 1.0
			if l.FlickerAmp > 0 && l.FlickerSpeed > 0 {
				ph := s.elapsed*l.FlickerSpeed + l.FlickerPhase
				mod := 1.0 + l.FlickerAmp*(0.6*math.Sin(ph)+0.4*math.Sin(ph*2.37+l.FlickerPhase*1.7))
				flicker = math.Max(0.05, mod)
			}

			ca := float64(l.Color.A) * inv255
			if l.Color.A == 0 {
				ca = 1.0
			}

			isSpot := l.Kind == Light2DSpot
			var spotDirX, spotDirY, cosOuter, cosInner, invConeSpan float64
			if isSpot {
				sinD, cosD := math.Sincos(l.Direction)
				spotDirX, spotDirY = cosD, sinD
				cone := l.ConeAngle
				if cone <= 0 {
					cone = defaultLightConeAngle
				}
				halfCone := Clamp(cone, 0.05, math.Pi*2.0) * 0.5
				cosOuter = math.Cos(halfCone)
				innerHalf := halfCone * (1.0 - Clamp(l.SoftEdge, 0.0, 0.98))
				cosInner = math.Cos(innerHalf)
				if cosInner < cosOuter+0.001 {
					cosInner = cosOuter + 0.001
				}
				invConeSpan = 1.0 / (cosInner - cosOuter)
			}

			entry := grassLightFrameData{
				posX:            posX,
				posY:            posY,
				radius:          r,
				invRadius:       1.0 / r,
				radiusSq:        r * r,
				isSpot:          isSpot,
				spotDirX:        spotDirX,
				spotDirY:        spotDirY,
				cosOuter:        cosOuter,
				cosInner:        cosInner,
				invConeSpan:     invConeSpan,
				r:               float64(l.Color.R) * inv255 * ca,
				g:               float64(l.Color.G) * inv255 * ca,
				b:               float64(l.Color.B) * inv255 * ca,
				intensity:              l.Intensity * flicker,
				flicker:                flicker,
				daylightVisible:        Clamp(l.DaylightVisible, 0.0, 1.0),
				daylightShadowStrength: Clamp(l.DaylightShadowStrength, 0.0, 1.0),
				castShadows:            l.CastShadows,
				hasIgnoreEntity: l.HasIgnoreEntity,
				ignoreEntity:    l.IgnoreEntity,
				camDistSq:       camDistSq,
			}
			if replaceIdx >= 0 {
				s.lightsBuf[replaceIdx] = entry
			} else {
				s.lightsBuf = append(s.lightsBuf, entry)
			}
		}
	}
}

func (s *GrassControllerSystem) resolveSunAndDayNight() grassDayNightFrameData {
	var out grassDayNightFrameData
	al := s.ambientHandle.Get()
	if al != nil && al.Active {
		out.active = true
		out.daylight = Clamp(al.DaylightFactor, 0.0, 1.0)
		out.shadowOpacity = Clamp(al.ShadowOpacity, 0.0, 1.0)

		const inv255 = 1.0 / 255.0
		ambR := float64(al.Color.R) * inv255
		ambB := float64(al.Color.B) * inv255
		out.warmth = Clamp((ambR-ambB)*1.35, 0.0, 1.0) * (0.35 + 0.65*out.daylight)
		out.coolness = Clamp(1.0-out.daylight, 0.0, 1.0)
	}

	if s.shadowLightFilter != nil {
		chunks := s.shadowLightFilter.Chunks()
		for chunks.Next() {
			lights := chunks.Get()
			for i := range lights {
				l := &lights[i]
				if !l.Enabled {
					continue
				}
				out.sunAngle = l.Angle
				out.sunLength = l.Length
				if !out.active || out.shadowOpacity <= 0 {
					out.shadowOpacity = Clamp(l.Opacity, 0.0, 1.0)
				}
				out.hasSunShadow = true
				return out
			}
		}
	}

	return out
}

func drawGrassBladeShadow(
	rdr *BatchRenderer,
	tex *ebiten.Image,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	tr *TransformComponent,
	sp *SpriteComponent,
	g *GrassComponent,
	scaleX, scaleY float64,
	ctrlOpacity, baseAlpha float64,
	baseTintR, baseTintG, baseTintB float64,
	baseCol color.RGBA,
	sunAngle, sunLen float64,
	lights []grassLightFrameData,
) {
	if sp.Opacity <= 0.005 {
		return
	}

	sx := math.Abs(tr.Scale.X)
	if sx == 0 {
		sx = 1.0
	}
	sy := math.Abs(tr.Scale.Y)
	if sy == 0 {
		sy = 1.0
	}
	bladeW := float64(sp.Width) * sx
	if bladeW <= 0 {
		bladeW = 12.0 * sx
	}
	bladeH := float64(sp.Height) * sy
	if bladeH <= 0 {
		bladeH = bladeW * 1.5
	}

	px, py := tr.Position.X, tr.Position.Y
	sway := g.CurrentSway
	absSway := math.Abs(sway)

	shadowOffX := sunAngle*bladeH*0.18*math.Abs(sunLen) + sway*bladeW*0.16
	shadowOffY := bladeW*0.06 + sunLen*bladeH*0.04
	alpha := baseAlpha
	alphaChanged := false

	if len(lights) > 0 {
		for li := range lights {
			lt := &lights[li]
			dx := px - lt.posX
			dy := py - lt.posY
			distSq := dx*dx + dy*dy
			if distSq >= lt.radiusSq {
				continue
			}

			dist := math.Sqrt(distSq)
			u := 1.0 - dist*lt.invRadius
			smoothAtt := u * u * (3.0 - 2.0*u)

			coneW := 1.0
			if lt.isSpot {
				if dist > 1e-4 {
					invDist := 1.0 / dist
					cosTheta := (dx*lt.spotDirX + dy*lt.spotDirY) * invDist
					if cosTheta <= lt.cosOuter {
						continue
					}
					t := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
					coneW = t * t * (3.0 - 2.0*t)
				}
			}

			wgt := smoothAtt * coneW * Clamp(lt.intensity, 0.0, 2.0) * 0.5
			if wgt > 0.002 {
				if dist > 1e-4 {
					invDist := 1.0 / dist
					push := bladeW * 0.28 * wgt
					shadowOffX += dx * invDist * push
					shadowOffY += dy * invDist * push * 0.45
				}
				alpha += ctrlOpacity * 0.45 * wgt
				alphaChanged = true
			}
		}
	}

	if sp.Opacity < 0.999 {
		alpha *= Clamp(sp.Opacity, 0.0, 1.0)
		alphaChanged = true
	}
	if alpha <= 0.004 {
		return
	}

	col := baseCol
	if alphaChanged {
		col = PremultiplyRGBA(baseTintR, baseTintG, baseTintB, Clamp(alpha, 0.0, 0.85))
	}

	w := bladeW * scaleX * (1.0 + absSway*0.35 + math.Abs(sunAngle)*0.18)
	h := bladeW * scaleY

	rdr.AddQuad(
		Vector{X: px + shadowOffX, Y: py + shadowOffY},
		Vector{X: w * 0.5, Y: h * 0.5},
		Vector{},
		Vector{X: 1, Y: 1},
		0,
		tex,
		col,
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		w, h,
	)
}

func (s *GrassControllerSystem) collectActiveGusts(controller *GrassControllerComponent, dt float64) {
	s.activeGustsBuf = s.activeGustsBuf[:0]
	n := 0
	gusts := controller.StrongWindGusts
	for i := range gusts {
		gust := &gusts[i]
		if !gust.Active {
			continue
		}

		gust.ElapsedTime += dt
		if gust.Duration <= 0 || gust.ElapsedTime >= gust.Duration {
			gust.Active = false
			continue
		}

		strengthMultiplier := 1.0
		if gust.FadeInDuration > 0 && gust.ElapsedTime < gust.FadeInDuration {
			strengthMultiplier = gust.ElapsedTime / gust.FadeInDuration
		} else if gust.FadeOutDuration > 0 && gust.ElapsedTime > gust.Duration-gust.FadeOutDuration {
			strengthMultiplier = (gust.Duration - gust.ElapsedTime) / gust.FadeOutDuration
		}
		strengthMultiplier = Clamp(strengthMultiplier, 0.0, 1.0)

		progress := gust.ElapsedTime / gust.Duration
		currentPos := gust.StartPos.Add(gust.EndPos.Sub(gust.StartPos).ScaleF(progress))

		s.activeGustsBuf = append(s.activeGustsBuf, activeGustFrameData{
			gust:               *gust,
			pos:                currentPos,
			strengthMultiplier: strengthMultiplier,
		})

		gusts[n] = *gust
		n++
	}
	controller.StrongWindGusts = gusts[:n]
}

func updateGrassBlade(
	tr *TransformComponent,
	sp *SpriteComponent,
	g *GrassComponent,
	controller *GrassControllerComponent,
	dt, decay, lerpFactor float64,
	effectiveWindDir, windBiasScale, windOscAmpScale, windPhase float64,
	springStrength, swayDamping, shadingStrength float64,
	lightReaction, lightTranslucency float64,
	hasLightEntities bool,
	lights []grassLightFrameData,
	occs []grassOccluderFrameData,
	dn grassDayNightFrameData,
) {
	const maxSway = math.Pi / 2.2
	const invMaxSway = 1.0 / maxSway

	accumForce := g.AccumulatedForce

	springForce := -g.InteractionSway * springStrength
	totalForce := accumForce + springForce

	g.SwayVelocity += totalForce * dt
	g.SwayVelocity *= swayDamping
	g.InteractionSway += g.SwayVelocity * dt
	g.InteractionSway *= decay

	if math.Abs(g.InteractionSway) < 0.0001 {
		g.InteractionSway = 0.0
		g.SwayVelocity = 0.0
	}

	ambientWeight := Clamp(1.0-math.Abs(accumForce)*0.02, 0.15, 1.0)
	px, py := tr.Position.X, tr.Position.Y
	n1 := controller.getWindForceAt(px, py)
	n2 := controller.getWindForceAt(px*2.15+137.0, py*2.15+89.0)
	rawNoise := n1*0.72 + n2*0.28
	waveNorm := Clamp((rawNoise-0.20)*(1.0/0.60), 0.0, 1.0)
	waveEnv := 0.25 + waveNorm*1.20

	localBoost := 0.0
	if controller.LocalWindBoost != nil {
		localBoost = Clamp(controller.LocalWindBoost(px, py), 0.0, 2.5)
	}
	boostMul := 1.0 + localBoost*0.95
	directionalSwayBias := (windBiasScale*waveEnv*boostMul + effectiveWindDir*localBoost*0.24*waveEnv) * ambientWeight
	oscillationSway := math.Sin(windPhase+g.SwaySeed) * (windOscAmpScale * waveEnv * boostMul) * ambientWeight
	if localBoost > 0 {
		oscillationSway += math.Sin(windPhase*1.85+g.SwaySeed*2.3) * localBoost * 0.28 * ambientWeight
	}

	totalSway := Clamp(directionalSwayBias+oscillationSway+g.InteractionSway, -maxSway, maxSway)
	g.CurrentSway = Lerp(g.CurrentSway, totalSway, lerpFactor)
	tr.Rotation = g.CurrentSway

	hasLightEffect := lightReaction > 0 && (len(lights) > 0 || dn.active || hasLightEntities)
	if shadingStrength > 0 || hasLightEffect {
		swayNorm := math.Abs(g.CurrentSway) * invMaxSway
		var rMul, gMul, bMul float64
		if shadingStrength > 0 {
			crest := Clamp(waveNorm*0.55+swayNorm*0.45-0.35, -1.0, 1.0)
			mid := 1.0 - shadingStrength*0.3
			rMul = Clamp(mid+crest*shadingStrength*0.95, 0.3, 1.0)
			gMul = Clamp(mid+crest*shadingStrength*0.85, 0.3, 1.0)
			bMul = Clamp(mid+crest*shadingStrength*0.45-math.Max(0, crest)*shadingStrength*0.35, 0.3, 1.0)
		} else {
			rMul, gMul, bMul = 1.0, 1.0, 1.0
		}

		if hasLightEffect {
			reactClamped := Clamp(lightReaction, 0.0, 1.0)

			// 1. Subtle day/night sunlit crest warmth or moonlit rim sheen.
			if dn.active {
				crestCatch := 0.35 + 0.65*Clamp(waveNorm*0.6+swayNorm*0.4, 0.0, 1.0)
				if dn.warmth > 0.01 {
					// Golden hour (dawn/sunset): honey-gold sunlit wheat crests.
					w := dn.warmth * reactClamped * crestCatch
					rMul += w * 0.14
					gMul += w * 0.04
					bMul -= w * 0.14
				} else if dn.daylight > 0.65 {
					// Midday: crisp sunlit gold crest rim.
					sunRim := (dn.daylight - 0.65) * (1.0 / 0.35) * reactClamped * crestCatch
					rMul += sunRim * 0.04
					gMul += sunRim * 0.03
					bMul -= sunRim * 0.04
				}
				if dn.coolness > 0.01 {
					// Twilight/night: deeper turf base with subtle cool moonlight crest tint
					// so flashlight and campfire beams glow vividly with golden translucency.
					c := dn.coolness * reactClamped
					dim := 1.0 - c*0.18
					rMul *= dim
					gMul *= dim + c*0.02
					bMul *= dim + c*0.07*crestCatch
				}
			}

			// 2. Consistent contrast headroom whenever Light2DComponents exist in the world
			// so lit blades visibly pop above unlit neighbors without global flashing on toggle.
			if hasLightEntities {
				headroom := 1.0 - 0.14*reactClamped
				if dn.active {
					headroom = Lerp(1.0, headroom, dn.daylight)
				}
				rMul *= headroom
				gMul *= headroom
				bMul *= headroom
			}

			// 3. Real-time backlit subsurface translucency & organic per-blade occluder shadow darkening
			// from visible Light2DComponents (so blades behind the player/trees/boulders darken individually).
			if len(lights) > 0 {
				var addR, addG, addB float64
				var maxGlow float64
				var occDarken float64
				var shimmer, microShimmer, seedJitter, swayPhase, sampleY float64
				lightVarsReady := false

				for li := range lights {
					lt := &lights[li]
					dx := px - lt.posX
					dy := py - lt.posY
					distSq := dx*dx + dy*dy
					if distSq >= lt.radiusSq {
						continue
					}

					dist := math.Sqrt(distSq)
					u := 1.0 - dist*lt.invRadius
					smoothAtt := u * u * (3.0 - 2.0*u)

					coneW := 1.0
					if lt.isSpot {
						if dist > 1e-4 {
							invDist := 1.0 / dist
							cosTheta := (dx*lt.spotDirX + dy*lt.spotDirY) * invDist
							if cosTheta <= lt.cosOuter {
								continue
							}
							t := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
							coneW = t * t * (3.0 - 2.0*t)
						}
					}

					if !lightVarsReady {
						shimmer = 0.65 + 0.35*swayNorm
						microShimmer = 1.0 + 0.06*math.Sin(windPhase*2.4+g.SwaySeed*3.1)*swayNorm
						seedJitter = 0.85 + 0.30*math.Sin(g.SwaySeed*3.1+g.CurrentSway*2.0)
						swayPhase = windPhase*1.7 + g.SwaySeed*2.9
						scaleY := math.Abs(tr.Scale.Y)
						if scaleY == 0 {
							scaleY = 1.0
						}
						sampleY = py - float64(sp.Height)*0.28*scaleY
						lightVarsReady = true
					}

					vis := 1.0
					if lt.castShadows && len(occs) > 0 {
						vis = grassLightVisibility(px, sampleY, lt, occs, swayPhase, seedJitter)
					}

					if vis < 0.999 {
						dayShadowWeight := 1.0
						if dn.active {
							dayShadowWeight = Lerp(1.0, lt.daylightShadowStrength, dn.daylight)
						}
						occFactor := (1.0 - vis) * Clamp(lt.intensity, 0.4, 1.8) * math.Sqrt(smoothAtt) * coneW * 1.35 * dayShadowWeight
						occDarken += occFactor
					}

					if lightTranslucency > 0 && vis > 0.001 {
						effIntensity := lt.intensity
						if dn.active && dn.daylight > 0.5 {
							dayScale := Lerp(1.0, math.Max(0.45, lt.daylightVisible), (dn.daylight-0.5)*2.0)
							effIntensity *= dayScale
						}

						glow := smoothAtt * coneW * effIntensity * lightReaction * lightTranslucency * shimmer * microShimmer * vis
						if glow > 0.001 {
							addR += glow * (lt.r*0.58 + 0.10)
							addG += glow * (lt.g*0.52 + 0.06)
							addB += glow * (lt.b * 0.36)
							if glow > maxGlow {
								maxGlow = glow
							}
						}
					}
				}

				if occDarken > 0.005 {
					tOcc := Clamp(occDarken, 0.0, 1.0)
					shadeMul := Lerp(1.0, 0.34, tOcc)
					rMul *= shadeMul
					gMul *= shadeMul
					bMul *= Lerp(1.0, 0.46, tOcc)
				}

				if maxGlow > 0.001 {
					rMul += addR
					gMul += addG
					bMul += addB
				}
			}

			rMul = Clamp(rMul, 0.20, 1.0)
			gMul = Clamp(gMul, 0.20, 1.0)
			bMul = Clamp(bMul, 0.20, 1.0)
		}

		sp.Color.R = uint8(rMul*255.0 + 0.5)
		sp.Color.G = uint8(gMul*255.0 + 0.5)
		sp.Color.B = uint8(bMul*255.0 + 0.5)
	}
}

func intersectRects(a, b Rectangle) Rectangle {
	return Rectangle{
		Min: Vector{X: math.Max(a.Min.X, b.Min.X), Y: math.Max(a.Min.Y, b.Min.Y)},
		Max: Vector{X: math.Min(a.Max.X, b.Max.X), Y: math.Min(a.Max.Y, b.Max.Y)},
	}
}

func tangentialPushDirection(dx, dy, swaySeed float64) float64 {
	seedSign := 1.0
	if math.Sin(swaySeed) < 0 {
		seedSign = -1.0
	}
	tangential := seedSign*0.65 + Clamp(dy, -1.0, 1.0)*0.35
	blend := Clamp(1.0-math.Abs(dx)*2.0, 0.0, 1.0)
	return dx*(1.0-blend) + tangential*blend
}

func (s *GrassControllerSystem) applyExternalForceSources(
	w *teishoku.World,
	controller *GrassControllerComponent,
	hasCamCull bool,
	camCullRect Rectangle,
	hasRenderArea bool,
	renderArea Rectangle,
	lodStride uint32,
) bool {
	baseForceScale := controller.ForceBaseAcceleration * 2.5
	deadFound := false
	for i := range controller.ExternalForceSources {
		fs := controller.ExternalForceSources[i]
		if fs.Radius <= 0 {
			continue
		}
		if hasCamCull && (fs.Position.X+fs.Radius < camCullRect.Min.X || fs.Position.X-fs.Radius > camCullRect.Max.X ||
			fs.Position.Y+fs.Radius < camCullRect.Min.Y || fs.Position.Y-fs.Radius > camCullRect.Max.Y) {
			continue
		}
		if hasRenderArea && (fs.Position.X+fs.Radius < renderArea.Min.X || fs.Position.X-fs.Radius > renderArea.Max.X ||
			fs.Position.Y+fs.Radius < renderArea.Min.Y || fs.Position.Y-fs.Radius > renderArea.Max.Y) {
			continue
		}

		radiusSq := fs.Radius * fs.Radius
		invRadius := 1.0 / fs.Radius
		forceScale := fs.Strength * baseForceScale
		s.affectedBuf = controller.Quadtree.QueryCircleInto(fs.Position, fs.Radius, s.affectedBuf)

		for _, entity := range s.affectedBuf {
			if lodStride > 1 && entity.ID%lodStride != 0 {
				continue
			}
			if !w.IsValid(entity) {
				deadFound = true
				continue
			}
			transform, grass := s.grassBuilder.Get(entity)
			if transform == nil || grass == nil {
				continue
			}
			px, py := transform.Position.X, transform.Position.Y
			if hasCamCull && (px < camCullRect.Min.X || px > camCullRect.Max.X || py < camCullRect.Min.Y || py > camCullRect.Max.Y) {
				continue
			}
			if hasRenderArea && (px < renderArea.Min.X || px >= renderArea.Max.X || py < renderArea.Min.Y || py >= renderArea.Max.Y) {
				continue
			}

			dx := px - fs.Position.X
			dy := py - fs.Position.Y
			distSq := dx*dx + dy*dy

			if distSq < radiusSq {
				dist := math.Sqrt(distSq)
				smoothFalloff := 1.0 - dist*invRadius
				falloff := smoothFalloff * smoothFalloff * smoothFalloff

				var dirX, dirY float64
				if dist > 0.0001 {
					invDist := 1.0 / dist
					dirX = dx * invDist
					dirY = dy * invDist
				}

				direction := tangentialPushDirection(dirX, dirY, grass.SwaySeed)
				delta := direction * falloff * forceScale
				if delta != 0 {
					if grass.AccumulatedForce == 0 {
						s.touchedGrassBuf = append(s.touchedGrassBuf, entity)
					}
					grass.AccumulatedForce += delta
				}
			}
		}
	}
	return deadFound
}

func (s *GrassControllerSystem) applyStrongWindGusts(
	w *teishoku.World,
	controller *GrassControllerComponent,
	hasCamCull bool,
	camCullRect Rectangle,
	hasRenderArea bool,
	renderArea Rectangle,
	lodStride uint32,
) bool {
	baseForceScale := controller.ForceBaseAcceleration * 2.5
	deadFound := false
	for i := range s.activeGustsBuf {
		gustData := &s.activeGustsBuf[i]
		gust := &gustData.gust
		halfLength := gust.Length * 0.5
		halfWidth := gust.Width * 0.5
		if halfLength <= 0 || halfWidth <= 0 {
			continue
		}

		currentGustPos := gustData.pos
		perp := Vector{X: -gust.Direction.Y, Y: gust.Direction.X}.Normalize()
		alongHalf := gust.Direction.ScaleF(halfLength)
		perpHalf := perp.ScaleF(halfWidth)

		c1 := currentGustPos.Add(alongHalf).Add(perpHalf)
		c2 := currentGustPos.Add(alongHalf).Sub(perpHalf)
		c3 := currentGustPos.Sub(alongHalf).Add(perpHalf)
		c4 := currentGustPos.Sub(alongHalf).Sub(perpHalf)

		gustRect := Rectangle{
			Min: Vector{
				X: min(c1.X, c2.X, c3.X, c4.X),
				Y: min(c1.Y, c2.Y, c3.Y, c4.Y),
			},
			Max: Vector{
				X: max(c1.X, c2.X, c3.X, c4.X),
				Y: max(c1.Y, c2.Y, c3.Y, c4.Y),
			},
		}
		if hasCamCull && !gustRect.Intersects(camCullRect) {
			continue
		}
		if hasRenderArea && !gustRect.Intersects(renderArea) {
			continue
		}

		gustForceBase := gust.Strength * gustData.strengthMultiplier * baseForceScale
		s.affectedBuf = controller.Quadtree.QueryInto(gustRect, s.affectedBuf)

		for _, entity := range s.affectedBuf {
			if lodStride > 1 && entity.ID%lodStride != 0 {
				continue
			}
			if !w.IsValid(entity) {
				deadFound = true
				continue
			}
			transform, grass := s.grassBuilder.Get(entity)
			if transform == nil || grass == nil {
				continue
			}
			px, py := transform.Position.X, transform.Position.Y
			if hasCamCull && (px < camCullRect.Min.X || px > camCullRect.Max.X || py < camCullRect.Min.Y || py > camCullRect.Max.Y) {
				continue
			}
			if hasRenderArea && (px < renderArea.Min.X || px >= renderArea.Max.X || py < renderArea.Min.Y || py >= renderArea.Max.Y) {
				continue
			}

			grassToGust := Vector{X: px - currentGustPos.X, Y: py - currentGustPos.Y}
			signedAlong := grassToGust.Dot(gust.Direction)
			distAlong := math.Abs(signedAlong)
			perpDist := math.Abs(grassToGust.X*gust.Direction.Y - grassToGust.Y*gust.Direction.X)

			if perpDist >= halfWidth || distAlong >= halfLength {
				continue
			}

			widthSmooth := 1.0 - perpDist/halfWidth
			t := (halfLength - signedAlong) / (2.0 * halfLength)
			var lengthSmooth float64
			if t < 0.3 {
				u := t / 0.3
				lengthSmooth = u * u * (3.0 - 2.0*u)
			} else {
				u := (1.0 - t) / 0.7
				lengthSmooth = u * u
			}

			combinedFalloff := (widthSmooth * widthSmooth) * lengthSmooth
			if combinedFalloff > 0 {
				pushDir := tangentialPushDirection(gust.Direction.X, gust.Direction.Y, grass.SwaySeed)
				delta := pushDir * gustForceBase * combinedFalloff
				if delta != 0 {
					if grass.AccumulatedForce == 0 {
						s.touchedGrassBuf = append(s.touchedGrassBuf, entity)
					}
					grass.AccumulatedForce += delta
				}
			}
		}
	}
	return deadFound
}
