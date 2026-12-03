package katsu2d

import (
	_ "embed"
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed internal_assets/shaders/light2d.kage
var light2DShaderSrc []byte

var (
	light2DShaderOnce sync.Once
	light2DShader     *ebiten.Shader

	lightingMultiplyBlend = ebiten.Blend{
		BlendFactorSourceRGB:        ebiten.BlendFactorDestinationColor,
		BlendFactorDestinationRGB:   ebiten.BlendFactorZero,
		BlendFactorSourceAlpha:      ebiten.BlendFactorZero,
		BlendFactorDestinationAlpha: ebiten.BlendFactorOne,
		BlendOperationRGB:           ebiten.BlendOperationAdd,
		BlendOperationAlpha:         ebiten.BlendOperationAdd,
	}
)

const (
	defaultLightingDownsample       = 0.5
	minLightingDownsample           = 0.25
	maxLightingDownsample           = 1.0
	defaultLightingBloomStrength    = 0.24
	defaultLightingMaxVisibleLights = 48
	defaultOccluderCullMargin       = 380.0
	circlePenumbraRadians           = 4.0 * math.Pi / 180.0
	polygonPenumbraRadians          = 3.5 * math.Pi / 180.0
	chainPenumbraRadians            = 3.0 * math.Pi / 180.0
	maxLightingShadowVerts          = 60000
)

func getLight2DShader() *ebiten.Shader {
	light2DShaderOnce.Do(func() {
		var err error
		light2DShader, err = ebiten.NewShader(light2DShaderSrc)
		if err != nil {
			panic("katsu2d: failed to compile light2d.kage: " + err.Error())
		}
	})
	return light2DShader
}

// LightingOption configures a LightingSystem.
type LightingOption func(*LightingSystem)

// WithLightingAmbient sets the initial ambient light color (default full daylight white).
func WithLightingAmbient(col color.RGBA) LightingOption {
	return func(s *LightingSystem) {
		col.A = 255
		s.ambientColor = col
	}
}

// WithLightingDownsample sets the offscreen lightmap resolution scale, clamped to [0.25, 1.0] (default 0.5).
func WithLightingDownsample(scale float64) LightingOption {
	return func(s *LightingSystem) {
		s.downsample = Clamp(scale, minLightingDownsample, maxLightingDownsample)
	}
}

// WithLightingSyncAmbient enables or disables automatic syncing with the world's generic
// AmbientLight resource (default true).
func WithLightingSyncAmbient(sync bool) LightingOption {
	return func(s *LightingSystem) {
		s.syncAmbient = sync
	}
}

// WithLightingBloomStrength sets the subtle additive glow strength for bright lights in [0..1] (default 0.24).
func WithLightingBloomStrength(strength float64) LightingOption {
	return func(s *LightingSystem) {
		s.bloomStrength = Clamp(strength, 0.0, 1.0)
	}
}

// WithLightingMaxVisibleLights caps the maximum number of visible lights rendered per frame (default 48).
func WithLightingMaxVisibleLights(maxLights int) LightingOption {
	return func(s *LightingSystem) {
		if maxLights < 1 {
			maxLights = 1
		}
		s.maxVisibleLights = maxLights
	}
}

type collectedOccluder struct {
	entity            teishoku.Entity
	shape             LightOccluderShape
	cx, cy            float64
	radius            float64
	opacity           float64
	selfShadowPadding float64
	shadowLength      float64
	shadowSoftness    float64
	polyStart         int
	polyCount         int
	chainStart        int
	chainCount        int
	area2             float64
}

func resolveOccluderSoftness(softness float64) float64 {
	if softness <= 0 {
		return 1.0
	}
	return Clamp(softness, 0.25, 4.0)
}

type lightmapTransform struct {
	va, vb, vc, vd float64
	vtx, vty       float64
	minX, minY     float64
	scaleX, scaleY float64
	radiusScale    float64
	lw, lh         int
}

func (m *lightmapTransform) worldToLightmap(wx, wy float64) (float32, float32) {
	sx := m.va*wx + m.vb*wy + m.vtx - m.minX
	sy := m.vc*wx + m.vd*wy + m.vty - m.minY
	return float32(sx * m.scaleX), float32(sy * m.scaleY)
}

func (m *lightmapTransform) worldDirToLightmap(dx, dy float64) (float32, float32) {
	sdx := (m.va*dx + m.vb*dy) * m.scaleX
	sdy := (m.vc*dx + m.vd*dy) * m.scaleY
	norm := math.Hypot(sdx, sdy)
	if norm <= 1e-9 {
		return 1, 0
	}
	return float32(sdx / norm), float32(sdy / norm)
}

// LightingSystem renders real-time 2D point lights and directional spotlights with
// dynamic circle, polygon, and chain shadow casting, ambient color grading,
// and daylight-visible directional beams & shadows.
type LightingSystem struct {
	lightFilter    *teishoku.Filter2[TransformComponent, Light2DComponent]
	occluderFilter *teishoku.Filter2[TransformComponent, LightOccluderComponent]
	camHandle      teishoku.ResourceHandle[ActiveCamera]
	ambientHandle  teishoku.ResourceHandle[AmbientLight]

	ambientColor       color.RGBA
	hasDaylightFactor  bool
	daylightFactor     float64
	ambientFlashBoost  float64
	ambientFlashColor  color.RGBA
	downsample         float64
	syncAmbient        bool
	bloomStrength      float64
	maxVisibleLights   int
	enabled            bool
	elapsed            float64

	// Offscreen GPU buffers (downsampled to lw x lh, except objectBuf at sw x sh).
	lightmapBuf       *ebiten.Image
	objectLightmapBuf *ebiten.Image
	objectBuf         *ebiten.Image
	singleLightBuf    *ebiten.Image
	additiveBuf       *ebiten.Image
	daylightShadowBuf *ebiten.Image

	// Split-layer rendering state (GroundPass -> ObjectPass).
	savedScreen       *ebiten.Image
	savedScreenBounds image.Rectangle
	savedVM           Matrix
	savedHasVM        bool
	splitActive       bool
	groundPass        lightingGroundPass
	objectPass        lightingObjectPass

	// Pre-allocated zero-allocation frame buffers.
	occludersBuf   []collectedOccluder
	polyVertsBuf   []Vector
	chainVertsBuf  []Vector
	chainRadiiBuf  []float64
	shadowVerts    []ebiten.Vertex
	shadowInds     []uint16
	dayShadowVerts []ebiten.Vertex
	dayShadowInds  []uint16

	lightQuadVerts [4]ebiten.Vertex
	lightQuadInds  [6]uint16

	// Reusable shader & draw options (zero allocs per frame).
	lightShaderOpts   ebiten.DrawTrianglesShaderOptions
	shadowDrawOpts    ebiten.DrawTrianglesOptions
	dayShadowDrawOpts ebiten.DrawTrianglesOptions
	imgOpts           ebiten.DrawImageOptions

	uLightPos     []float32
	uLightRadius  []float32
	uLightColor   []float32
	uIntensity    []float32
	uFalloff      []float32
	uIsSpot       []float32
	uSpotDir      []float32
	uCosHalfCone  []float32
	uCosInnerCone []float32

	initialized bool
}

// NewLightingSystem creates a new LightingSystem with pre-allocated rendering buffers.
func NewLightingSystem(opts ...LightingOption) *LightingSystem {
	s := &LightingSystem{
		ambientColor:      color.RGBA{R: 255, G: 255, B: 255, A: 255},
		ambientFlashColor: color.RGBA{R: 215, G: 230, B: 255, A: 255},
		downsample:        defaultLightingDownsample,
		syncAmbient:       true,
		bloomStrength:     defaultLightingBloomStrength,
		maxVisibleLights:  defaultLightingMaxVisibleLights,
		enabled:           true,
		occludersBuf:     make([]collectedOccluder, 0, 128),
		polyVertsBuf:     make([]Vector, 0, 512),
		chainVertsBuf:    make([]Vector, 0, 256),
		chainRadiiBuf:    make([]float64, 0, 256),
		shadowVerts:      make([]ebiten.Vertex, 0, 1024),
		shadowInds:       make([]uint16, 0, 1536),
		dayShadowVerts:   make([]ebiten.Vertex, 0, 512),
		dayShadowInds:    make([]uint16, 0, 768),
		lightQuadInds:    [6]uint16{0, 1, 2, 0, 2, 3},
		uLightPos:        make([]float32, 2),
		uLightRadius:     make([]float32, 1),
		uLightColor:      make([]float32, 3),
		uIntensity:       make([]float32, 1),
		uFalloff:         make([]float32, 1),
		uIsSpot:          make([]float32, 1),
		uSpotDir:         make([]float32, 2),
		uCosHalfCone:     make([]float32, 1),
		uCosInnerCone:    make([]float32, 1),
	}

	s.lightShaderOpts.Uniforms = map[string]any{
		"LightPos":     s.uLightPos,
		"LightRadius":  s.uLightRadius,
		"LightColor":   s.uLightColor,
		"Intensity":    s.uIntensity,
		"Falloff":      s.uFalloff,
		"IsSpot":       s.uIsSpot,
		"SpotDir":      s.uSpotDir,
		"CosHalfCone":  s.uCosHalfCone,
		"CosInnerCone": s.uCosInnerCone,
	}
	s.shadowDrawOpts.Blend = ebiten.BlendDestinationOut
	s.shadowDrawOpts.Address = ebiten.AddressUnsafe
	s.dayShadowDrawOpts.Blend = ebiten.BlendSourceOver
	s.dayShadowDrawOpts.Address = ebiten.AddressUnsafe

	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	s.groundPass.sys = s
	s.objectPass.sys = s
	return s
}

type lightingGroundPass struct {
	sys *LightingSystem
}

func (p *lightingGroundPass) Initialize(w *teishoku.World) {
	if p != nil && p.sys != nil {
		p.sys.Initialize(w)
	}
}

func (p *lightingGroundPass) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if p != nil && p.sys != nil {
		p.sys.DrawGround(w, rdr)
	}
}

type lightingObjectPass struct {
	sys *LightingSystem
}

func (p *lightingObjectPass) Initialize(w *teishoku.World) {
	if p != nil && p.sys != nil {
		p.sys.Initialize(w)
	}
}

func (p *lightingObjectPass) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if p != nil && p.sys != nil {
		p.sys.DrawObjects(w, rdr)
	}
}

// GroundPass returns a reusable zero-allocation DrawSystem adapter for DrawGround.
// Register it right BEFORE OrderedSpriteSystem (after terrain, water, and ground shadows)
// so all dynamic 2D shadows are composited strictly onto the ground layer behind objects.
func (s *LightingSystem) GroundPass() DrawSystem {
	if s == nil {
		return &lightingGroundPass{}
	}
	s.groundPass.sys = s
	return &s.groundPass
}

// ObjectPass returns a reusable zero-allocation DrawSystem adapter for DrawObjects.
// Register it right AFTER OrderedSpriteSystem so vertical sprites and meshes receive
// smooth ambient + 2D illumination without dynamic ground shadows painted over them.
func (s *LightingSystem) ObjectPass() DrawSystem {
	if s == nil {
		return &lightingObjectPass{}
	}
	s.objectPass.sys = s
	return &s.objectPass
}

// SetAmbientColor overrides the base ambient light color.
func (s *LightingSystem) SetAmbientColor(col color.RGBA) {
	if s == nil {
		return
	}
	col.A = 255
	s.ambientColor = col
}

// AmbientColor returns the current base ambient light color.
func (s *LightingSystem) AmbientColor() color.RGBA {
	if s == nil {
		return color.RGBA{R: 255, G: 255, B: 255, A: 255}
	}
	return s.ambientColor
}

// SetDaylightFactor explicitly sets the normalized daylight level in [0..1] used to scale
// night bloom and daylight beams/shadows when no active AmbientLight resource overrides it.
func (s *LightingSystem) SetDaylightFactor(factor float64) {
	if s == nil {
		return
	}
	s.daylightFactor = Clamp(factor, 0.0, 1.0)
	s.hasDaylightFactor = true
}

// SetAmbientFlash applies a transient ambient flash blend [0..1] toward col (defaults to icy
// white when col.A == 0), useful for lightning flashes, explosions, or screen-wide strobes.
func (s *LightingSystem) SetAmbientFlash(boost float64, col color.RGBA) {
	if s == nil {
		return
	}
	s.ambientFlashBoost = Clamp(boost, 0.0, 1.0)
	if col.A > 0 {
		col.A = 255
		s.ambientFlashColor = col
	}
}

// SetDownsample changes the offscreen lightmap resolution scale, clamped to [0.25, 1.0].
func (s *LightingSystem) SetDownsample(scale float64) {
	if s == nil {
		return
	}
	s.downsample = Clamp(scale, minLightingDownsample, maxLightingDownsample)
}

// SetEnabled enables or disables the LightingSystem draw pass.
func (s *LightingSystem) SetEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.enabled = enabled
}

// IsEnabled reports whether LightingSystem rendering is enabled.
func (s *LightingSystem) IsEnabled() bool {
	if s == nil {
		return false
	}
	return s.enabled
}

// Dispose releases all offscreen GPU render targets owned by LightingSystem.
func (s *LightingSystem) Dispose() {
	if s == nil {
		return
	}
	if s.lightmapBuf != nil {
		s.lightmapBuf.Deallocate()
		s.lightmapBuf = nil
	}
	if s.objectLightmapBuf != nil {
		s.objectLightmapBuf.Deallocate()
		s.objectLightmapBuf = nil
	}
	if s.objectBuf != nil {
		s.objectBuf.Deallocate()
		s.objectBuf = nil
	}
	if s.singleLightBuf != nil {
		s.singleLightBuf.Deallocate()
		s.singleLightBuf = nil
	}
	if s.additiveBuf != nil {
		s.additiveBuf.Deallocate()
		s.additiveBuf = nil
	}
	if s.daylightShadowBuf != nil {
		s.daylightShadowBuf.Deallocate()
		s.daylightShadowBuf = nil
	}
	s.savedScreen = nil
	s.splitActive = false
}

// Initialize binds the system's ECS filters and world resource handles.
func (s *LightingSystem) Initialize(w *teishoku.World) {
	if s == nil || s.initialized || w == nil {
		return
	}
	s.lightFilter = teishoku.NewFilter2[TransformComponent, Light2DComponent](w)
	s.occluderFilter = teishoku.NewFilter2[TransformComponent, LightOccluderComponent](w)
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.ambientHandle = teishoku.UseResource[AmbientLight](w.Resources())
	s.initialized = true
}

// Update advances internal animation timers (e.g. organic light flicker).
func (s *LightingSystem) Update(w *teishoku.World, dt float64) {
	if s == nil || dt <= 0 {
		return
	}
	if w != nil && !s.initialized {
		s.Initialize(w)
	}
	s.elapsed += dt
}

func (s *LightingSystem) ensureTargets(screenW, screenH int, needObjectBuffers bool) (int, int) {
	scale := Clamp(s.downsample, minLightingDownsample, maxLightingDownsample)
	lw := max(1, int(math.Round(float64(screenW)*scale)))
	lh := max(1, int(math.Round(float64(screenH)*scale)))

	s.lightmapBuf = ensureOffscreenImage(s.lightmapBuf, lw, lh)
	s.singleLightBuf = ensureOffscreenImage(s.singleLightBuf, lw, lh)
	s.additiveBuf = ensureOffscreenImage(s.additiveBuf, lw, lh)
	if needObjectBuffers {
		s.objectLightmapBuf = ensureOffscreenImage(s.objectLightmapBuf, lw, lh)
		s.objectBuf = ensureOffscreenImage(s.objectBuf, screenW, screenH)
	}
	return lw, lh
}

func newOffscreenImage(w, h int) *ebiten.Image {
	return ebiten.NewImageWithOptions(image.Rect(0, 0, w, h), &ebiten.NewImageOptions{
		Unmanaged: true,
	})
}

func ensureOffscreenImage(img *ebiten.Image, w, h int) *ebiten.Image {
	if img != nil {
		b := img.Bounds()
		if b.Dx() == w && b.Dy() == h {
			return img
		}
		img.Deallocate()
	}
	return newOffscreenImage(w, h)
}

func smoothstep01(t float64) float64 {
	t = Clamp(t, 0.0, 1.0)
	return t * t * (3.0 - 2.0*t)
}

func lerpAmbientRGBA(a, b color.RGBA, t float64) color.RGBA {
	t = Clamp(t, 0.0, 1.0)
	return color.RGBA{
		R: uint8(math.Round(float64(a.R) + (float64(b.R)-float64(a.R))*t)),
		G: uint8(math.Round(float64(a.G) + (float64(b.G)-float64(a.G))*t)),
		B: uint8(math.Round(float64(a.B) + (float64(b.B)-float64(a.B))*t)),
		A: uint8(math.Round(float64(a.A) + (float64(b.A)-float64(a.A))*t)),
	}
}

func (s *LightingSystem) resolveAmbientAndDaylight(w *teishoku.World, _ *ActiveCamera) (color.RGBA, float64) {
	ambient := s.ambientColor
	ambient.A = 255
	var daylight float64
	if s.hasDaylightFactor {
		daylight = s.daylightFactor
	} else {
		lum := (0.299*float64(ambient.R) + 0.587*float64(ambient.G) + 0.114*float64(ambient.B)) / 255.0
		daylight = Clamp((lum-0.30)/0.65, 0.0, 1.0)
	}

	flashBoost := s.ambientFlashBoost
	flashColor := s.ambientFlashColor
	if flashColor.A == 0 {
		flashColor = color.RGBA{R: 215, G: 230, B: 255, A: 255}
	}

	if s.syncAmbient {
		al := s.ambientHandle.Get()
		if al == nil && w != nil {
			if res, _ := teishoku.GetResource[AmbientLight](w.Resources()); res != nil {
				s.ambientHandle = teishoku.UseResource[AmbientLight](w.Resources())
				al = res
			}
		}
		if al != nil && al.Active {
			ambient = al.Color
			ambient.A = 255
			daylight = Clamp(al.DaylightFactor, 0.0, 1.0)
			if al.FlashBoost > flashBoost {
				flashBoost = Clamp(al.FlashBoost, 0.0, 1.0)
				if al.FlashColor.A > 0 {
					flashColor = al.FlashColor
					flashColor.A = 255
				}
			}
		}
	}

	if flashBoost > 0.005 {
		t := Clamp(flashBoost*0.72, 0.0, 0.85)
		ambient = lerpAmbientRGBA(ambient, flashColor, t)
		ambient.A = 255
	}

	return ambient, daylight
}

// collectOccluders gathers all enabled visible occluders into pre-allocated slices (zero allocs).
func (s *LightingSystem) collectOccluders(cam *ActiveCamera) {
	s.occludersBuf = s.occludersBuf[:0]
	s.polyVertsBuf = s.polyVertsBuf[:0]
	s.chainVertsBuf = s.chainVertsBuf[:0]
	s.chainRadiiBuf = s.chainRadiiBuf[:0]

	useCull := cam != nil && cam.HasCamera
	chunks := s.occluderFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		transforms, occluders := chunks.Get()
		for i := range occluders {
			occ := &occluders[i]
			if !occ.Enabled || occ.Opacity <= 0.001 {
				continue
			}
			t := &transforms[i]
			if occ.Shape == OccluderChain {
				s.appendCollectedChainOccluder(entities[i], t, occ, cam, useCull)
				continue
			}
			if useCull && !cam.IsPointVisible(V(t.Position.X+occ.Offset.X, t.Position.Y+occ.Offset.Y), defaultOccluderCullMargin+occ.Radius) {
				continue
			}
			s.appendCollectedOccluder(entities[i], t, occ)
		}
	}
}

func (s *LightingSystem) appendCollectedChainOccluder(ent teishoku.Entity, t *TransformComponent, occ *LightOccluderComponent, cam *ActiveCamera, useCull bool) {
	n := len(occ.ChainPoints)
	if n < 2 {
		return
	}

	sx, sy := t.Scale.X, t.Scale.Y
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
	rScale := 1.0
	if !occ.ChainWorldSpace {
		rScale = math.Max(math.Abs(sx), math.Abs(sy))
	}

	var sinR, cosR float64
	hasRot := !occ.ChainWorldSpace && t.Rotation != 0
	if hasRot {
		sinR, cosR = math.Sincos(t.Rotation)
	}
	baseX := occ.Offset.X
	baseY := occ.Offset.Y
	if !occ.ChainWorldSpace {
		baseX += t.Position.X
		baseY += t.Position.Y
	}

	// Compute tight bounding circle (cx, cy, boundRadius) in a single pass before committing buffers.
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	maxR := 0.0
	hasRadii := len(occ.ChainRadii)
	defaultR := math.Max(0.0, occ.Radius)

	for j := 0; j < n; j++ {
		p := occ.ChainPoints[j]
		var wx, wy float64
		if occ.ChainWorldSpace {
			wx = p.X + baseX
			wy = p.Y + baseY
		} else {
			lx := p.X * sx
			ly := p.Y * sy
			if hasRot {
				wx = baseX + lx*cosR - ly*sinR
				wy = baseY + lx*sinR + ly*cosR
			} else {
				wx = baseX + lx
				wy = baseY + ly
			}
		}
		if wx < minX {
			minX = wx
		}
		if wx > maxX {
			maxX = wx
		}
		if wy < minY {
			minY = wy
		}
		if wy > maxY {
			maxY = wy
		}
		r := defaultR
		if j < hasRadii && occ.ChainRadii[j] >= 0 {
			r = occ.ChainRadii[j]
		}
		r *= rScale
		if r > maxR {
			maxR = r
		}
	}

	cx := (minX + maxX) * 0.5
	cy := (minY + maxY) * 0.5
	boundRadius := math.Hypot(maxX-cx, maxY-cy) + maxR

	if useCull && !cam.IsPointVisible(V(cx, cy), defaultOccluderCullMargin+boundRadius) {
		return
	}

	start := len(s.chainVertsBuf)
	for j := 0; j < n; j++ {
		p := occ.ChainPoints[j]
		var wx, wy float64
		if occ.ChainWorldSpace {
			wx = p.X + baseX
			wy = p.Y + baseY
		} else {
			lx := p.X * sx
			ly := p.Y * sy
			if hasRot {
				wx = baseX + lx*cosR - ly*sinR
				wy = baseY + lx*sinR + ly*cosR
			} else {
				wx = baseX + lx
				wy = baseY + ly
			}
		}
		r := defaultR
		if j < hasRadii && occ.ChainRadii[j] >= 0 {
			r = occ.ChainRadii[j]
		}
		r *= rScale
		s.chainVertsBuf = append(s.chainVertsBuf, Vector{X: wx, Y: wy})
		s.chainRadiiBuf = append(s.chainRadiiBuf, r)
	}

	s.occludersBuf = append(s.occludersBuf, collectedOccluder{
		entity:            ent,
		shape:             OccluderChain,
		cx:                cx,
		cy:                cy,
		radius:            boundRadius,
		opacity:           Clamp(occ.Opacity, 0.0, 1.0),
		selfShadowPadding: occ.SelfShadowPadding,
		shadowLength:      math.Max(0.0, occ.ShadowLength),
		shadowSoftness:    resolveOccluderSoftness(occ.ShadowSoftness),
		chainStart:        start,
		chainCount:        n,
	})
}

func (s *LightingSystem) appendCollectedOccluder(ent teishoku.Entity, t *TransformComponent, occ *LightOccluderComponent) {
	sx, sy := t.Scale.X, t.Scale.Y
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
	baseX := t.Position.X + occ.Offset.X
	baseY := t.Position.Y + occ.Offset.Y
	opacity := Clamp(occ.Opacity, 0.0, 1.0)
	shadowLength := math.Max(0.0, occ.ShadowLength)
	shadowSoftness := resolveOccluderSoftness(occ.ShadowSoftness)

	switch occ.Shape {
	case OccluderCircle:
		effR := occ.Radius * math.Max(math.Abs(sx), math.Abs(sy))
		if effR <= 0.5 {
			return
		}
		s.occludersBuf = append(s.occludersBuf, collectedOccluder{
			entity:            ent,
			shape:             OccluderCircle,
			cx:                baseX,
			cy:                baseY,
			radius:            effR,
			opacity:           opacity,
			selfShadowPadding: occ.SelfShadowPadding,
			shadowLength:      shadowLength,
			shadowSoftness:    shadowSoftness,
		})

	case OccluderPolygon:
		n := len(occ.Vertices)
		if n < 2 {
			return
		}
		start := len(s.polyVertsBuf)
		var sinR, cosR float64
		hasRot := t.Rotation != 0
		if hasRot {
			sinR, cosR = math.Sincos(t.Rotation)
		}
		var sumX, sumY float64
		for j := 0; j < n; j++ {
			lx := occ.Vertices[j].X * sx
			ly := occ.Vertices[j].Y * sy
			var wx, wy float64
			if hasRot {
				wx = baseX + lx*cosR - ly*sinR
				wy = baseY + lx*sinR + ly*cosR
			} else {
				wx = baseX + lx
				wy = baseY + ly
			}
			s.polyVertsBuf = append(s.polyVertsBuf, Vector{X: wx, Y: wy})
			sumX += wx
			sumY += wy
		}
		invN := 1.0 / float64(n)
		cx := sumX * invN
		cy := sumY * invN

		maxDistSq := 0.0
		area2 := 0.0
		verts := s.polyVertsBuf[start : start+n]
		for j := 0; j < n; j++ {
			v := verts[j]
			dx := v.X - cx
			dy := v.Y - cy
			if d2 := dx*dx + dy*dy; d2 > maxDistSq {
				maxDistSq = d2
			}
			next := verts[(j+1)%n]
			area2 += v.X*next.Y - next.X*v.Y
		}
		s.occludersBuf = append(s.occludersBuf, collectedOccluder{
			entity:            ent,
			shape:             OccluderPolygon,
			cx:                cx,
			cy:                cy,
			radius:            math.Sqrt(maxDistSq),
			opacity:           opacity,
			selfShadowPadding: occ.SelfShadowPadding,
			shadowLength:      shadowLength,
			shadowSoftness:    shadowSoftness,
			polyStart:         start,
			polyCount:         n,
			area2:             area2,
		})

	case OccluderChain:
		s.appendCollectedChainOccluder(ent, t, occ, nil, false)
	}
}

// buildLightShadows populates s.shadowVerts/s.shadowInds (and optionally s.dayShadowVerts/s.dayShadowInds)
// for a single light against all collected occluders with zero heap allocations.
func (s *LightingSystem) buildLightShadows(
	lightPos Vector,
	light *Light2DComponent,
	spotDir Vector,
	halfCone float64,
	lm *lightmapTransform,
	buildDaylight bool,
	daylightFactor float64,
) {
	s.shadowVerts = s.shadowVerts[:0]
	s.shadowInds = s.shadowInds[:0]
	if buildDaylight {
		s.dayShadowVerts = s.dayShadowVerts[:0]
		s.dayShadowInds = s.dayShadowInds[:0]
	}

	lightRadius := light.Radius
	if lightRadius <= 0.5 || len(s.occludersBuf) == 0 {
		return
	}

	isSpot := light.Kind == Light2DSpot && halfCone < math.Pi-0.01
	cosOuterCone := math.Cos(halfCone)
	innerHalf := halfCone * (1.0 - Clamp(light.SoftEdge, 0.0, 0.98))
	cosInnerCone := math.Cos(innerHalf)
	if cosInnerCone < cosOuterCone+0.001 {
		cosInnerCone = cosOuterCone + 0.001
	}

	dayBaseStrength := 0.0
	if buildDaylight {
		dayBaseStrength = Clamp(light.DaylightShadowStrength, 0.0, 1.0) *
			Clamp(light.DaylightVisible, 0.0, 1.0) *
			Clamp(daylightFactor, 0.0, 1.0) * 0.55
	}

	for i := range s.occludersBuf {
		if len(s.shadowVerts)+16 > maxLightingShadowVerts {
			break
		}
		occ := &s.occludersBuf[i]
		if light.HasIgnoreEntity && occ.entity == light.IgnoreEntity {
			continue
		}
		dx := occ.cx - lightPos.X
		dy := occ.cy - lightPos.Y
		distSq := dx*dx + dy*dy
		maxReach := lightRadius + occ.radius
		if distSq >= maxReach*maxReach {
			continue
		}
		dist := math.Sqrt(distSq)

		if isSpot && dist > occ.radius {
			angR := math.Asin(Clamp(occ.radius/dist, 0.0, 1.0))
			maxAng := halfCone + angR + 0.12
			if maxAng < math.Pi {
				cosCenter := (dx*spotDir.X + dy*spotDir.Y) / dist
				if cosCenter < math.Cos(maxAng) {
					continue
				}
			}
		}

		extrudeLen := math.Max(lightRadius*1.45, dist+occ.radius+lightRadius*0.5)

		switch occ.shape {
		case OccluderCircle:
			if dist <= occ.radius*0.5 {
				continue
			}
			invDist := 1.0 / dist
			ux := dx * invDist
			uy := dy * invDist
			px := -uy
			py := ux

			pad := occ.selfShadowPadding * occ.radius
			t1x := occ.cx + px*occ.radius + ux*pad
			t1y := occ.cy + py*occ.radius + uy*pad
			t2x := occ.cx - px*occ.radius + ux*pad
			t2y := occ.cy - py*occ.radius + uy*pad

			r1x, r1y := normalize2D(t1x-lightPos.X, t1y-lightPos.Y)
			r2x, r2y := normalize2D(t2x-lightPos.X, t2y-lightPos.Y)

			penAng := circlePenumbraRadians * resolveOccluderSoftness(occ.shadowSoftness)
			sinP, cosP := math.Sincos(penAng)

			// Outward penumbra rays (+penAng on t1/+p side, -penAng on t2/-p side).
			p1rx := r1x*cosP - r1y*sinP
			p1ry := r1x*sinP + r1y*cosP
			p2rx := r2x*cosP + r2y*sinP
			p2ry := -r2x*sinP + r2y*cosP

			vt1x, vt1y := lm.worldToLightmap(t1x, t1y)
			vt2x, vt2y := lm.worldToLightmap(t2x, t2y)
			op := float32(occ.opacity)

			if occ.shadowLength > 0 {
				effLen := math.Min(extrudeLen, dist+occ.shadowLength)
				dRim := math.Hypot(t1x-lightPos.X, t1y-lightPos.Y)
				if effLen < dRim {
					effLen = dRim
				}
				e1x := lightPos.X + r1x*effLen
				e1y := lightPos.Y + r1y*effLen
				e2x := lightPos.X + r2x*effLen
				e2y := lightPos.Y + r2y*effLen

				m1x := t1x + (e1x-t1x)*0.45
				m1y := t1y + (e1y-t1y)*0.45
				m2x := t2x + (e2x-t2x)*0.45
				m2y := t2y + (e2y-t2y)*0.45

				p1x := lightPos.X + p1rx*effLen
				p1y := lightPos.Y + p1ry*effLen
				p2x := lightPos.X + p2rx*effLen
				p2y := lightPos.Y + p2ry*effLen

				pm1x := t1x + (p1x-t1x)*0.45
				pm1y := t1y + (p1y-t1y)*0.45
				pm2x := t2x + (p2x-t2x)*0.45
				pm2y := t2y + (p2y-t2y)*0.45

				vm2x, vm2y := lm.worldToLightmap(m2x, m2y)
				vm1x, vm1y := lm.worldToLightmap(m1x, m1y)
				ve2x, ve2y := lm.worldToLightmap(e2x, e2y)
				ve1x, ve1y := lm.worldToLightmap(e1x, e1y)
				vpm1x, vpm1y := lm.worldToLightmap(pm1x, pm1y)
				vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
				vpm2x, vpm2y := lm.worldToLightmap(pm2x, pm2y)
				vp2x, vp2y := lm.worldToLightmap(p2x, p2y)

				midOp := op * 0.62
				base := uint16(len(s.shadowVerts))
				s.shadowVerts = append(s.shadowVerts,
					ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: vm2x, DstY: vm2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
					ebiten.Vertex{DstX: vm1x, DstY: vm1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
					ebiten.Vertex{DstX: ve2x, DstY: ve2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: ve1x, DstY: ve1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: vpm1x, DstY: vpm1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: vpm2x, DstY: vpm2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				)
				s.shadowInds = append(s.shadowInds,
					base, base+1, base+2,
					base, base+2, base+3,
					base+3, base+2, base+4,
					base+3, base+4, base+5,
					base, base+3, base+6,
					base+3, base+5, base+7,
					base+3, base+7, base+6,
					base+1, base+8, base+2,
					base+2, base+8, base+9,
					base+2, base+9, base+4,
				)
			} else {
				e1x := lightPos.X + r1x*extrudeLen
				e1y := lightPos.Y + r1y*extrudeLen
				e2x := lightPos.X + r2x*extrudeLen
				e2y := lightPos.Y + r2y*extrudeLen

				p1x := lightPos.X + p1rx*extrudeLen
				p1y := lightPos.Y + p1ry*extrudeLen
				p2x := lightPos.X + p2rx*extrudeLen
				p2y := lightPos.Y + p2ry*extrudeLen

				ve2x, ve2y := lm.worldToLightmap(e2x, e2y)
				ve1x, ve1y := lm.worldToLightmap(e1x, e1y)
				vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
				vp2x, vp2y := lm.worldToLightmap(p2x, p2y)

				base := uint16(len(s.shadowVerts))
				s.shadowVerts = append(s.shadowVerts,
					ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: ve2x, DstY: ve2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: ve1x, DstY: ve1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
					ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				)
				s.shadowInds = append(s.shadowInds,
					base, base+1, base+2,
					base, base+2, base+3,
					base, base+3, base+4,
					base+1, base+5, base+2,
				)
			}

			if buildDaylight && dayBaseStrength > 0.002 && dist < lightRadius {
				coneW := 1.0
				if isSpot {
					cosC := (dx*spotDir.X + dy*spotDir.Y) * invDist
					coneW = smoothstep01((cosC - cosOuterCone) / math.Max(0.001, cosInnerCone-cosOuterCone))
				}
				u := Clamp(1.0-dist/lightRadius, 0.0, 1.0)
				distW := u * (2.0 - u)
				alpha := dayBaseStrength * occ.opacity * coneW * distW
				if alpha > 0.004 && len(s.dayShadowVerts)+6 <= maxLightingShadowVerts {
					dayLen := math.Min(lightRadius, dist+occ.radius*4.5+lightRadius*0.35)
					da := float32(Clamp(alpha, 0.0, 0.75))
					if occ.shadowLength > 0 {
						dayLen = math.Min(dayLen, dist+occ.shadowLength)
						dRim := math.Hypot(t1x-lightPos.X, t1y-lightPos.Y)
						if dayLen < dRim {
							dayLen = dRim
						}
						de1wx, de1wy := lightPos.X+r1x*dayLen, lightPos.Y+r1y*dayLen
						de2wx, de2wy := lightPos.X+r2x*dayLen, lightPos.Y+r2y*dayLen
						dm1x, dm1y := lm.worldToLightmap(t1x+(de1wx-t1x)*0.45, t1y+(de1wy-t1y)*0.45)
						dm2x, dm2y := lm.worldToLightmap(t2x+(de2wx-t2x)*0.45, t2y+(de2wy-t2y)*0.45)
						de1x, de1y := lm.worldToLightmap(de1wx, de1wy)
						de2x, de2y := lm.worldToLightmap(de2wx, de2wy)
						midDa := da * 0.62
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: dm2x, DstY: dm2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: dm1x, DstY: dm1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: de2x, DstY: de2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: de1x, DstY: de1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
							dbase+3, dbase+2, dbase+4,
							dbase+3, dbase+4, dbase+5,
						)
					} else {
						de1x, de1y := lm.worldToLightmap(lightPos.X+r1x*dayLen, lightPos.Y+r1y*dayLen)
						de2x, de2y := lm.worldToLightmap(lightPos.X+r2x*dayLen, lightPos.Y+r2y*dayLen)
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: de2x, DstY: de2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: de1x, DstY: de1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
						)
					}
				}
			}

		case OccluderPolygon:
			s.appendPolygonShadows(occ, lightPos, lightRadius, extrudeLen, lm, isSpot, spotDir, cosOuterCone, cosInnerCone, buildDaylight, dayBaseStrength)

		case OccluderChain:
			s.appendChainShadows(occ, lightPos, lightRadius, extrudeLen, lm, isSpot, spotDir, cosOuterCone, cosInnerCone, buildDaylight, dayBaseStrength)
		}
	}
}

func (s *LightingSystem) appendChainShadows(
	occ *collectedOccluder,
	lightPos Vector,
	lightRadius, extrudeLen float64,
	lm *lightmapTransform,
	isSpot bool,
	spotDir Vector,
	cosOuterCone, cosInnerCone float64,
	buildDaylight bool,
	dayBaseStrength float64,
) {
	n := occ.chainCount
	if n < 2 {
		return
	}
	pts := s.chainVertsBuf[occ.chainStart : occ.chainStart+n]
	radii := s.chainRadiiBuf[occ.chainStart : occ.chainStart+n]
	op := float32(occ.opacity)
	midOp := op * 0.62
	finiteShadow := occ.shadowLength > 0
	penAng := chainPenumbraRadians * resolveOccluderSoftness(occ.shadowSoftness)
	sinP, cosP := math.Sincos(penAng)

	// 1. Emit continuous, gap-free umbra quads for every consecutive spine segment (pts[k] -> pts[k+1]).
	// Because each endpoint's self-shadow padded start point (p') and extruded tip (e) depend only on
	// (p, r, lightPos), consecutive quads share exact joint edges with zero gaps at any curve bend.
	for k := 0; k < n-1; k++ {
		if finiteShadow {
			if len(s.shadowVerts)+6 > maxLightingShadowVerts {
				return
			}
		} else if len(s.shadowVerts)+4 > maxLightingShadowVerts {
			return
		}
		a := pts[k]
		b := pts[k+1]
		ra := radii[k]
		rb := radii[k+1]

		dAx := a.X - lightPos.X
		dAy := a.Y - lightPos.Y
		dBx := b.X - lightPos.X
		dBy := b.Y - lightPos.Y
		distA := math.Hypot(dAx, dAy)
		distB := math.Hypot(dBx, dBy)
		if distA <= 1e-4 || distB <= 1e-4 {
			continue
		}
		if distA > lightRadius+ra && distB > lightRadius+rb {
			continue
		}

		invA := 1.0 / distA
		rAx, rAy := dAx*invA, dAy*invA
		invB := 1.0 / distB
		rBx, rBy := dBx*invB, dBy*invB

		padA := occ.selfShadowPadding * ra
		padB := occ.selfShadowPadding * rb
		ax := a.X + rAx*padA
		ay := a.Y + rAy*padA
		bx := b.X + rBx*padB
		by := b.Y + rBy*padB

		vax, vay := lm.worldToLightmap(ax, ay)
		vbx, vby := lm.worldToLightmap(bx, by)

		if finiteShadow {
			effLenA := math.Min(extrudeLen, distA+occ.shadowLength)
			effLenB := math.Min(extrudeLen, distB+occ.shadowLength)
			if effLenA < distA+padA {
				effLenA = distA + padA
			}
			if effLenB < distB+padB {
				effLenB = distB + padB
			}
			eAx := lightPos.X + rAx*effLenA
			eAy := lightPos.Y + rAy*effLenA
			eBx := lightPos.X + rBx*effLenB
			eBy := lightPos.Y + rBy*effLenB

			mAx := ax + (eAx-ax)*0.45
			mAy := ay + (eAy-ay)*0.45
			mBx := bx + (eBx-bx)*0.45
			mBy := by + (eBy-by)*0.45

			vmbx, vmby := lm.worldToLightmap(mBx, mBy)
			vmax, vmay := lm.worldToLightmap(mAx, mAy)
			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vmbx, DstY: vmby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: vmax, DstY: vmay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
			)
		} else {
			eAx := lightPos.X + rAx*extrudeLen
			eAy := lightPos.Y + rAy*extrudeLen
			eBx := lightPos.X + rBx*extrudeLen
			eBy := lightPos.Y + rBy*extrudeLen

			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
			)
		}

		if buildDaylight && dayBaseStrength > 0.002 && len(s.dayShadowVerts)+6 <= maxLightingShadowVerts {
			midX := (a.X + b.X) * 0.5
			midY := (a.Y + b.Y) * 0.5
			mdx := midX - lightPos.X
			mdy := midY - lightPos.Y
			mdist := math.Hypot(mdx, mdy)
			if mdist > 1e-4 && mdist < lightRadius {
				coneW := 1.0
				if isSpot {
					cosC := (mdx*spotDir.X + mdy*spotDir.Y) / mdist
					coneW = smoothstep01((cosC - cosOuterCone) / math.Max(0.001, cosInnerCone-cosOuterCone))
				}
				u := Clamp(1.0-mdist/lightRadius, 0.0, 1.0)
				distW := u * (2.0 - u)
				alpha := dayBaseStrength * occ.opacity * coneW * distW
				if alpha > 0.004 {
					avgR := (ra + rb) * 0.5
					dayLen := math.Min(lightRadius, mdist+avgR*4.5+lightRadius*0.35)
					da := float32(Clamp(alpha, 0.0, 0.75))
					if finiteShadow {
						dayLenA := math.Min(dayLen, distA+occ.shadowLength)
						dayLenB := math.Min(dayLen, distB+occ.shadowLength)
						if dayLenA < distA+padA {
							dayLenA = distA + padA
						}
						if dayLenB < distB+padB {
							dayLenB = distB + padB
						}
						deAwx, deAwy := lightPos.X+rAx*dayLenA, lightPos.Y+rAy*dayLenA
						deBwx, deBwy := lightPos.X+rBx*dayLenB, lightPos.Y+rBy*dayLenB
						dmAx, dmAy := lm.worldToLightmap(ax+(deAwx-ax)*0.45, ay+(deAwy-ay)*0.45)
						dmBx, dmBy := lm.worldToLightmap(bx+(deBwx-bx)*0.45, by+(deBwy-by)*0.45)
						deAx, deAy := lm.worldToLightmap(deAwx, deAwy)
						deBx, deBy := lm.worldToLightmap(deBwx, deBwy)
						midDa := da * 0.62
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: dmBx, DstY: dmBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: dmAx, DstY: dmAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
							dbase+3, dbase+2, dbase+4,
							dbase+3, dbase+4, dbase+5,
						)
					} else {
						deAx, deAy := lm.worldToLightmap(lightPos.X+rAx*dayLen, lightPos.Y+rAy*dayLen)
						deBx, deBy := lm.worldToLightmap(lightPos.X+rBx*dayLen, lightPos.Y+rBy*dayLen)
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
						)
					}
				}
			}
		}
	}

	// 2. Emit soft rounded tangent end-caps + penumbras at head (0), tail (n-1),
	// and any interior bend knee where both neighboring segments lie on the same side of the light ray.
	for j := 0; j < n; j++ {
		if finiteShadow {
			if len(s.shadowVerts)+10 > maxLightingShadowVerts {
				return
			}
		} else if len(s.shadowVerts)+6 > maxLightingShadowVerts {
			return
		}
		r := radii[j]
		if r <= 0.5 {
			continue
		}
		pt := pts[j]
		dx := pt.X - lightPos.X
		dy := pt.Y - lightPos.Y
		dist := math.Hypot(dx, dy)
		if dist <= r*0.5 || dist >= lightRadius+r {
			continue
		}
		invDist := 1.0 / dist
		ux := dx * invDist
		uy := dy * invDist

		isEnd := j == 0 || j == n-1
		emitCap := isEnd
		emitDayCap := false
		if !isEnd {
			prev := pts[j-1]
			next := pts[j+1]
			cPrev := ux*(prev.Y-pt.Y) - uy*(prev.X-pt.X)
			cNext := ux*(next.Y-pt.Y) - uy*(next.X-pt.X)
			if cPrev*cNext >= 0 {
				emitCap = true
			}
		} else if buildDaylight && dayBaseStrength > 0.002 && dist < lightRadius {
			// Emit daylight end-cap when the terminal segment points nearly along the light ray
			// so head-on ribbons still cast a full-width daylight shadow without polka-dot overlap.
			other := pts[1]
			if j == n-1 {
				other = pts[n-2]
			}
			sdx, sdy := normalize2D(other.X-pt.X, other.Y-pt.Y)
			if math.Abs(ux*sdy-uy*sdx) < 0.35 {
				emitDayCap = true
			}
		}

		if !emitCap {
			continue
		}

		px := -uy
		py := ux
		pad := occ.selfShadowPadding * r
		t1x := pt.X + px*r + ux*pad
		t1y := pt.Y + py*r + uy*pad
		t2x := pt.X - px*r + ux*pad
		t2y := pt.Y - py*r + uy*pad

		r1x, r1y := normalize2D(t1x-lightPos.X, t1y-lightPos.Y)
		r2x, r2y := normalize2D(t2x-lightPos.X, t2y-lightPos.Y)

		p1rx := r1x*cosP - r1y*sinP
		p1ry := r1x*sinP + r1y*cosP
		p2rx := r2x*cosP + r2y*sinP
		p2ry := -r2x*sinP + r2y*cosP

		vt1x, vt1y := lm.worldToLightmap(t1x, t1y)
		vt2x, vt2y := lm.worldToLightmap(t2x, t2y)

		if finiteShadow {
			effLen := math.Min(extrudeLen, dist+occ.shadowLength)
			dRim := math.Hypot(t1x-lightPos.X, t1y-lightPos.Y)
			if effLen < dRim {
				effLen = dRim
			}
			e1x := lightPos.X + r1x*effLen
			e1y := lightPos.Y + r1y*effLen
			e2x := lightPos.X + r2x*effLen
			e2y := lightPos.Y + r2y*effLen

			m1x := t1x + (e1x-t1x)*0.45
			m1y := t1y + (e1y-t1y)*0.45
			m2x := t2x + (e2x-t2x)*0.45
			m2y := t2y + (e2y-t2y)*0.45

			p1x := lightPos.X + p1rx*effLen
			p1y := lightPos.Y + p1ry*effLen
			p2x := lightPos.X + p2rx*effLen
			p2y := lightPos.Y + p2ry*effLen

			pm1x := t1x + (p1x-t1x)*0.45
			pm1y := t1y + (p1y-t1y)*0.45
			pm2x := t2x + (p2x-t2x)*0.45
			pm2y := t2y + (p2y-t2y)*0.45

			vm2x, vm2y := lm.worldToLightmap(m2x, m2y)
			vm1x, vm1y := lm.worldToLightmap(m1x, m1y)
			ve2x, ve2y := lm.worldToLightmap(e2x, e2y)
			ve1x, ve1y := lm.worldToLightmap(e1x, e1y)
			vpm1x, vpm1y := lm.worldToLightmap(pm1x, pm1y)
			vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
			vpm2x, vpm2y := lm.worldToLightmap(pm2x, pm2y)
			vp2x, vp2y := lm.worldToLightmap(p2x, p2y)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vm2x, DstY: vm2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: vm1x, DstY: vm1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: ve2x, DstY: ve2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: ve1x, DstY: ve1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vpm1x, DstY: vpm1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vpm2x, DstY: vpm2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
				base, base+3, base+6,
				base+3, base+5, base+7,
				base+3, base+7, base+6,
				base+1, base+8, base+2,
				base+2, base+8, base+9,
				base+2, base+9, base+4,
			)
		} else {
			e1x := lightPos.X + r1x*extrudeLen
			e1y := lightPos.Y + r1y*extrudeLen
			e2x := lightPos.X + r2x*extrudeLen
			e2y := lightPos.Y + r2y*extrudeLen

			p1x := lightPos.X + p1rx*extrudeLen
			p1y := lightPos.Y + p1ry*extrudeLen
			p2x := lightPos.X + p2rx*extrudeLen
			p2y := lightPos.Y + p2ry*extrudeLen

			ve2x, ve2y := lm.worldToLightmap(e2x, e2y)
			ve1x, ve1y := lm.worldToLightmap(e1x, e1y)
			vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
			vp2x, vp2y := lm.worldToLightmap(p2x, p2y)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: ve2x, DstY: ve2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: ve1x, DstY: ve1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base, base+3, base+4,
				base+1, base+5, base+2,
			)
		}

		if emitDayCap && len(s.dayShadowVerts)+6 <= maxLightingShadowVerts {
			coneW := 1.0
			if isSpot {
				cosC := (dx*spotDir.X + dy*spotDir.Y) * invDist
				coneW = smoothstep01((cosC - cosOuterCone) / math.Max(0.001, cosInnerCone-cosOuterCone))
			}
			u := Clamp(1.0-dist/lightRadius, 0.0, 1.0)
			distW := u * (2.0 - u)
			alpha := dayBaseStrength * occ.opacity * coneW * distW
			if alpha > 0.004 {
				dayLen := math.Min(lightRadius, dist+r*4.5+lightRadius*0.35)
				da := float32(Clamp(alpha, 0.0, 0.75))
				if finiteShadow {
					dayLen = math.Min(dayLen, dist+occ.shadowLength)
					dRim := math.Hypot(t1x-lightPos.X, t1y-lightPos.Y)
					if dayLen < dRim {
						dayLen = dRim
					}
					de1wx, de1wy := lightPos.X+r1x*dayLen, lightPos.Y+r1y*dayLen
					de2wx, de2wy := lightPos.X+r2x*dayLen, lightPos.Y+r2y*dayLen
					dm1x, dm1y := lm.worldToLightmap(t1x+(de1wx-t1x)*0.45, t1y+(de1wy-t1y)*0.45)
					dm2x, dm2y := lm.worldToLightmap(t2x+(de2wx-t2x)*0.45, t2y+(de2wy-t2y)*0.45)
					de1x, de1y := lm.worldToLightmap(de1wx, de1wy)
					de2x, de2y := lm.worldToLightmap(de2wx, de2wy)
					midDa := da * 0.62
					dbase := uint16(len(s.dayShadowVerts))
					s.dayShadowVerts = append(s.dayShadowVerts,
						ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: dm2x, DstY: dm2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
						ebiten.Vertex{DstX: dm1x, DstY: dm1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
						ebiten.Vertex{DstX: de2x, DstY: de2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						ebiten.Vertex{DstX: de1x, DstY: de1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
					)
					s.dayShadowInds = append(s.dayShadowInds,
						dbase, dbase+1, dbase+2,
						dbase, dbase+2, dbase+3,
						dbase+3, dbase+2, dbase+4,
						dbase+3, dbase+4, dbase+5,
					)
				} else {
					de1x, de1y := lm.worldToLightmap(lightPos.X+r1x*dayLen, lightPos.Y+r1y*dayLen)
					de2x, de2y := lm.worldToLightmap(lightPos.X+r2x*dayLen, lightPos.Y+r2y*dayLen)
					dbase := uint16(len(s.dayShadowVerts))
					s.dayShadowVerts = append(s.dayShadowVerts,
						ebiten.Vertex{DstX: vt1x, DstY: vt1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: vt2x, DstY: vt2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: de2x, DstY: de2y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						ebiten.Vertex{DstX: de1x, DstY: de1y, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
					)
					s.dayShadowInds = append(s.dayShadowInds,
						dbase, dbase+1, dbase+2,
						dbase, dbase+2, dbase+3,
					)
				}
			}
		}
	}
}

func (s *LightingSystem) appendPolygonShadows(
	occ *collectedOccluder,
	lightPos Vector,
	lightRadius, extrudeLen float64,
	lm *lightmapTransform,
	isSpot bool,
	spotDir Vector,
	cosOuterCone, cosInnerCone float64,
	buildDaylight bool,
	dayBaseStrength float64,
) {
	n := occ.polyCount
	if n < 2 {
		return
	}
	verts := s.polyVertsBuf[occ.polyStart : occ.polyStart+n]
	op := float32(occ.opacity)
	midOp := op * 0.62
	finiteShadow := occ.shadowLength > 0
	penAng := polygonPenumbraRadians * resolveOccluderSoftness(occ.shadowSoftness)
	sinP, cosP := math.Sincos(penAng)

	for j := 0; j < n; j++ {
		if len(s.shadowVerts)+16 > maxLightingShadowVerts {
			return
		}
		a := verts[j]
		b := verts[(j+1)%n]
		if !polygonEdgeBackFacing(a, b, occ.area2, lightPos) {
			continue
		}

		dAx := a.X - lightPos.X
		dAy := a.Y - lightPos.Y
		dBx := b.X - lightPos.X
		dBy := b.Y - lightPos.Y
		distA := math.Hypot(dAx, dAy)
		distB := math.Hypot(dBx, dBy)
		rAx, rAy := normalize2D(dAx, dAy)
		rBx, rBy := normalize2D(dBx, dBy)

		vax, vay := lm.worldToLightmap(a.X, a.Y)
		vbx, vby := lm.worldToLightmap(b.X, b.Y)

		if finiteShadow {
			effLenA := math.Min(extrudeLen, distA+occ.shadowLength)
			effLenB := math.Min(extrudeLen, distB+occ.shadowLength)
			eAx := lightPos.X + rAx*effLenA
			eAy := lightPos.Y + rAy*effLenA
			eBx := lightPos.X + rBx*effLenB
			eBy := lightPos.Y + rBy*effLenB

			mAx := a.X + (eAx-a.X)*0.45
			mAy := a.Y + (eAy-a.Y)*0.45
			mBx := b.X + (eBx-b.X)*0.45
			mBy := b.Y + (eBy-b.Y)*0.45

			vmbx, vmby := lm.worldToLightmap(mBx, mBy)
			vmax, vmay := lm.worldToLightmap(mAx, mAy)
			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vmbx, DstY: vmby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: vmax, DstY: vmay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midOp},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
			)

			// Emit 2-band soft penumbra wings at silhouette vertices where a back-facing edge meets a front-facing edge.
			if n >= 3 && occ.area2 != 0 {
				prev := verts[(j+n-1)%n]
				if !polygonEdgeBackFacing(prev, a, occ.area2, lightPos) {
					cross := rAx*(prev.Y-a.Y) - rAy*(prev.X-a.X)
					var prx, pry float64
					if cross >= 0 {
						prx = rAx*cosP - rAy*sinP
						pry = rAx*sinP + rAy*cosP
					} else {
						prx = rAx*cosP + rAy*sinP
						pry = -rAx*sinP + rAy*cosP
					}
					pAx := lightPos.X + prx*effLenA
					pAy := lightPos.Y + pry*effLenA
					pmAx := a.X + (pAx-a.X)*0.45
					pmAy := a.Y + (pAy-a.Y)*0.45
					vpmx, vpmy := lm.worldToLightmap(pmAx, pmAy)
					vpx, vpy := lm.worldToLightmap(pAx, pAy)
					pbase := uint16(len(s.shadowVerts))
					s.shadowVerts = append(s.shadowVerts,
						ebiten.Vertex{DstX: vpmx, DstY: vpmy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					s.shadowInds = append(s.shadowInds,
						base, base+3, pbase,
						base+3, base+5, pbase+1,
						base+3, pbase+1, pbase,
					)
				}

				next := verts[(j+2)%n]
				if !polygonEdgeBackFacing(b, next, occ.area2, lightPos) {
					cross := rBx*(next.Y-b.Y) - rBy*(next.X-b.X)
					var prx, pry float64
					if cross >= 0 {
						prx = rBx*cosP - rBy*sinP
						pry = rBx*sinP + rBy*cosP
					} else {
						prx = rBx*cosP + rBy*sinP
						pry = -rBx*sinP + rBy*cosP
					}
					pBx := lightPos.X + prx*effLenB
					pBy := lightPos.Y + pry*effLenB
					pmBx := b.X + (pBx-b.X)*0.45
					pmBy := b.Y + (pBy-b.Y)*0.45
					vpmx, vpmy := lm.worldToLightmap(pmBx, pmBy)
					vpx, vpy := lm.worldToLightmap(pBx, pBy)
					pbase := uint16(len(s.shadowVerts))
					s.shadowVerts = append(s.shadowVerts,
						ebiten.Vertex{DstX: vpmx, DstY: vpmy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					s.shadowInds = append(s.shadowInds,
						base+1, pbase, base+2,
						base+2, pbase, pbase+1,
						base+2, pbase+1, base+4,
					)
				}
			}
		} else {
			eAx := lightPos.X + rAx*extrudeLen
			eAy := lightPos.Y + rAy*extrudeLen
			eBx := lightPos.X + rBx*extrudeLen
			eBy := lightPos.Y + rBy*extrudeLen

			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(s.shadowVerts))
			s.shadowVerts = append(s.shadowVerts,
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
			)
			s.shadowInds = append(s.shadowInds,
				base, base+1, base+2,
				base, base+2, base+3,
			)

			// Emit soft penumbra wings at silhouette vertices where a back-facing edge meets a front-facing edge.
			if n >= 3 && occ.area2 != 0 {
				prev := verts[(j+n-1)%n]
				if !polygonEdgeBackFacing(prev, a, occ.area2, lightPos) {
					// Vertex 'a' is a silhouette transition toward 'prev'.
					cross := rAx*(prev.Y-a.Y) - rAy*(prev.X-a.X)
					var prx, pry float64
					if cross >= 0 {
						prx = rAx*cosP - rAy*sinP
						pry = rAx*sinP + rAy*cosP
					} else {
						prx = rAx*cosP + rAy*sinP
						pry = -rAx*sinP + rAy*cosP
					}
					vpx, vpy := lm.worldToLightmap(lightPos.X+prx*extrudeLen, lightPos.Y+pry*extrudeLen)
					pbase := uint16(len(s.shadowVerts))
					s.shadowVerts = append(s.shadowVerts,
						ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
						ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					s.shadowInds = append(s.shadowInds, pbase, pbase+1, pbase+2)
				}

				next := verts[(j+2)%n]
				if !polygonEdgeBackFacing(b, next, occ.area2, lightPos) {
					// Vertex 'b' is a silhouette transition toward 'next'.
					cross := rBx*(next.Y-b.Y) - rBy*(next.X-b.X)
					var prx, pry float64
					if cross >= 0 {
						prx = rBx*cosP - rBy*sinP
						pry = rBx*sinP + rBy*cosP
					} else {
						prx = rBx*cosP + rBy*sinP
						pry = -rBx*sinP + rBy*cosP
					}
					vpx, vpy := lm.worldToLightmap(lightPos.X+prx*extrudeLen, lightPos.Y+pry*extrudeLen)
					pbase := uint16(len(s.shadowVerts))
					s.shadowVerts = append(s.shadowVerts,
						ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
						ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					s.shadowInds = append(s.shadowInds, pbase, pbase+1, pbase+2)
				}
			}
		}

		if buildDaylight && dayBaseStrength > 0.002 && len(s.dayShadowVerts)+6 <= maxLightingShadowVerts {
			midX := (a.X + b.X) * 0.5
			midY := (a.Y + b.Y) * 0.5
			mdx := midX - lightPos.X
			mdy := midY - lightPos.Y
			mdist := math.Hypot(mdx, mdy)
			if mdist > 1e-4 && mdist < lightRadius {
				coneW := 1.0
				if isSpot {
					cosC := (mdx*spotDir.X + mdy*spotDir.Y) / mdist
					coneW = smoothstep01((cosC - cosOuterCone) / math.Max(0.001, cosInnerCone-cosOuterCone))
				}
				u := Clamp(1.0-mdist/lightRadius, 0.0, 1.0)
				distW := u * (2.0 - u)
				alpha := dayBaseStrength * occ.opacity * coneW * distW
				if alpha > 0.004 {
					dayLen := math.Min(lightRadius, mdist+occ.radius*3.2+lightRadius*0.32)
					da := float32(Clamp(alpha, 0.0, 0.75))
					if finiteShadow {
						dayLenA := math.Min(dayLen, distA+occ.shadowLength)
						dayLenB := math.Min(dayLen, distB+occ.shadowLength)
						deAwx, deAwy := lightPos.X+rAx*dayLenA, lightPos.Y+rAy*dayLenA
						deBwx, deBwy := lightPos.X+rBx*dayLenB, lightPos.Y+rBy*dayLenB
						dmAx, dmAy := lm.worldToLightmap(a.X+(deAwx-a.X)*0.45, a.Y+(deAwy-a.Y)*0.45)
						dmBx, dmBy := lm.worldToLightmap(b.X+(deBwx-b.X)*0.45, b.Y+(deBwy-b.Y)*0.45)
						deAx, deAy := lm.worldToLightmap(deAwx, deAwy)
						deBx, deBy := lm.worldToLightmap(deBwx, deBwy)
						midDa := da * 0.62
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: dmBx, DstY: dmBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: dmAx, DstY: dmAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: midDa},
							ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
							dbase+3, dbase+2, dbase+4,
							dbase+3, dbase+4, dbase+5,
						)
					} else {
						deAx, deAy := lm.worldToLightmap(lightPos.X+rAx*dayLen, lightPos.Y+rAy*dayLen)
						deBx, deBy := lm.worldToLightmap(lightPos.X+rBx*dayLen, lightPos.Y+rBy*dayLen)
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
						)
					}
				}
			}
		}
	}
}

func polygonEdgeBackFacing(a, b Vector, area2 float64, lightPos Vector) bool {
	if area2 == 0 {
		return true
	}
	ex := b.X - a.X
	ey := b.Y - a.Y
	var nx, ny float64
	if area2 > 0 {
		nx, ny = ey, -ex
	} else {
		nx, ny = -ey, ex
	}
	midX := (a.X + b.X) * 0.5
	midY := (a.Y + b.Y) * 0.5
	return nx*(lightPos.X-midX)+ny*(lightPos.Y-midY) < 0
}

func normalize2D(x, y float64) (float64, float64) {
	length := math.Hypot(x, y)
	if length <= 1e-9 {
		return 1.0, 0.0
	}
	inv := 1.0 / length
	return x * inv, y * inv
}

func (s *LightingSystem) resolveCameraAndView(w *teishoku.World, rdr *BatchRenderer) (*ActiveCamera, Matrix) {
	cam := s.camHandle.Get()
	if cam == nil {
		if c := GetActiveCamera(w); c != nil {
			s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
			cam = c
		}
	}

	var viewM Matrix
	if vm, hasVM := rdr.GetViewMatrix(); hasVM {
		viewM = vm
	} else if cam != nil && cam.HasCamera {
		viewM = cam.ViewMatrix
	}
	return cam, viewM
}

// renderLightmaps renders all visible lights in a single shared shader pass per light,
// populating s.lightmapBuf (shadowed ground lightmap), optionally s.objectLightmapBuf
// (smooth unshadowed object lightmap, composited BEFORE shadow carving), s.additiveBuf,
// and s.daylightShadowBuf.
func (s *LightingSystem) renderLightmaps(
	w *teishoku.World,
	screenBounds image.Rectangle,
	cam *ActiveCamera,
	viewM Matrix,
	buildObjectLightmap bool,
) (lw, lh int, hasDaylightShadows, hasAdditive bool) {
	sw, sh := screenBounds.Dx(), screenBounds.Dy()
	ambient, daylightFactor := s.resolveAmbientAndDaylight(w, cam)
	lw, lh = s.ensureTargets(sw, sh, buildObjectLightmap)

	lm := lightmapTransform{
		va:     viewM.Element(0, 0),
		vb:     viewM.Element(0, 1),
		vtx:    viewM.Element(0, 2),
		vc:     viewM.Element(1, 0),
		vd:     viewM.Element(1, 1),
		vty:    viewM.Element(1, 2),
		minX:   float64(screenBounds.Min.X),
		minY:   float64(screenBounds.Min.Y),
		scaleX: float64(lw) / float64(sw),
		scaleY: float64(lh) / float64(sh),
		lw:     lw,
		lh:     lh,
	}
	camScaleX := math.Hypot(lm.va, lm.vc)
	camScaleY := math.Hypot(lm.vb, lm.vd)
	lm.radiusScale = 0.5 * (camScaleX*lm.scaleX + camScaleY*lm.scaleY)
	if lm.radiusScale <= 1e-6 {
		lm.radiusScale = 0.5 * (lm.scaleX + lm.scaleY)
	}

	s.lightmapBuf.Fill(ambient)
	if buildObjectLightmap {
		s.objectLightmapBuf.Fill(ambient)
	}
	s.collectOccluders(cam)

	shader := getLight2DShader()
	whiteDot := defaultWhiteImage()
	useCull := cam != nil && cam.HasCamera

	renderedLights := 0

	chunks := s.lightFilter.Chunks()
	for chunks.Next() {
		if renderedLights >= s.maxVisibleLights {
			break
		}
		transforms, lights := chunks.Get()
		for i := range lights {
			if renderedLights >= s.maxVisibleLights {
				break
			}
			l := &lights[i]
			if !l.Enabled || l.Radius <= 0.5 || l.Intensity <= 0.001 {
				continue
			}

			t := &transforms[i]
			lightPos := V(t.Position.X+l.Offset.X, t.Position.Y+l.Offset.Y)
			if useCull && !cam.IsPointVisible(lightPos, l.Radius+16.0) {
				continue
			}

			lmX, lmY := lm.worldToLightmap(lightPos.X, lightPos.Y)
			lmRadius := float32(l.Radius * lm.radiusScale)
			if lmRadius < 1.0 {
				continue
			}

			// Clip quad to lightmap bounds.
			rx0 := float32(math.Floor(float64(lmX - lmRadius - 1.0)))
			ry0 := float32(math.Floor(float64(lmY - lmRadius - 1.0)))
			rx1 := float32(math.Ceil(float64(lmX + lmRadius + 1.0)))
			ry1 := float32(math.Ceil(float64(lmY + lmRadius + 1.0)))
			if rx0 < 0 {
				rx0 = 0
			}
			if ry0 < 0 {
				ry0 = 0
			}
			if rx1 > float32(lw) {
				rx1 = float32(lw)
			}
			if ry1 > float32(lh) {
				ry1 = float32(lh)
			}
			if rx1 <= rx0 || ry1 <= ry0 {
				continue
			}

			renderedLights++

			// Compute organic flicker modulation.
			intensity := l.Intensity
			if l.FlickerAmp > 0 && l.FlickerSpeed > 0 {
				ph := s.elapsed*l.FlickerSpeed + l.FlickerPhase
				mod := 1.0 + l.FlickerAmp*(0.6*math.Sin(ph)+0.4*math.Sin(ph*2.37+l.FlickerPhase*1.7))
				intensity *= math.Max(0.05, mod)
			}

			const inv255 = float32(1.0 / 255.0)
			ca := float32(l.Color.A) * inv255
			if l.Color.A == 0 {
				ca = 1.0
			}
			s.uLightPos[0] = lmX
			s.uLightPos[1] = lmY
			s.uLightRadius[0] = lmRadius
			s.uLightColor[0] = float32(l.Color.R) * inv255 * ca
			s.uLightColor[1] = float32(l.Color.G) * inv255 * ca
			s.uLightColor[2] = float32(l.Color.B) * inv255 * ca
			s.uIntensity[0] = float32(intensity)
			falloff := l.Falloff
			if falloff <= 0.05 {
				falloff = defaultLightFalloff
			}
			s.uFalloff[0] = float32(falloff)

			var spotDir Vector
			var halfCone float64
			if l.Kind == Light2DSpot {
				s.uIsSpot[0] = 1.0
				sinD, cosD := math.Sincos(l.Direction)
				spotDir = V(cosD, sinD)
				sdx, sdy := lm.worldDirToLightmap(cosD, sinD)
				s.uSpotDir[0] = sdx
				s.uSpotDir[1] = sdy

				cone := l.ConeAngle
				if cone <= 0 {
					cone = defaultLightConeAngle
				}
				halfCone = Clamp(cone, 0.05, math.Pi*2.0) * 0.5
				cosHalf := math.Cos(halfCone)
				innerHalf := halfCone * (1.0 - Clamp(l.SoftEdge, 0.0, 0.98))
				cosInner := math.Cos(innerHalf)
				if cosInner < cosHalf+0.001 {
					cosInner = cosHalf + 0.001
				}
				s.uCosHalfCone[0] = float32(cosHalf)
				s.uCosInnerCone[0] = float32(cosInner)
			} else {
				s.uIsSpot[0] = 0.0
				s.uSpotDir[0] = 1.0
				s.uSpotDir[1] = 0.0
				s.uCosHalfCone[0] = -1.0
				s.uCosInnerCone[0] = 0.0
				halfCone = math.Pi
			}

			s.lightQuadVerts[0] = ebiten.Vertex{DstX: rx0, DstY: ry0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.lightQuadVerts[1] = ebiten.Vertex{DstX: rx1, DstY: ry0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.lightQuadVerts[2] = ebiten.Vertex{DstX: rx1, DstY: ry1, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.lightQuadVerts[3] = ebiten.Vertex{DstX: rx0, DstY: ry1, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}

			// 1. Render smooth radial/spotlight cone onto singleLightBuf.
			s.singleLightBuf.Clear()
			s.singleLightBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)

			// 2. When running split-layer lighting, accumulate unshadowed light onto
			// objectLightmapBuf BEFORE carving dynamic 2D shadows out of singleLightBuf.
			if buildObjectLightmap {
				s.imgOpts.GeoM.Reset()
				s.imgOpts.ColorScale.Reset()
				s.imgOpts.Blend = ebiten.BlendLighter
				s.imgOpts.Filter = ebiten.FilterNearest
				s.objectLightmapBuf.DrawImage(s.singleLightBuf, &s.imgOpts)
			}

			// 3. Carve dynamic 2D shadows from collected occluders in 1 DrawTriangles call.
			wantDaylightBeam := daylightFactor > 0.25 && l.DaylightVisible > 0.01
			wantDaylightShadow := wantDaylightBeam && l.CastShadows && l.DaylightShadowStrength > 0.01
			if l.CastShadows && len(s.occludersBuf) > 0 {
				s.buildLightShadows(lightPos, l, spotDir, halfCone, &lm, wantDaylightShadow, daylightFactor)
				if len(s.shadowInds) > 0 {
					s.singleLightBuf.DrawTriangles(s.shadowVerts, s.shadowInds, whiteDot, &s.shadowDrawOpts)
				}
				if wantDaylightShadow && len(s.dayShadowInds) > 0 {
					s.daylightShadowBuf = ensureOffscreenImage(s.daylightShadowBuf, lw, lh)
					if !hasDaylightShadows {
						s.daylightShadowBuf.Clear()
						hasDaylightShadows = true
					}
					s.daylightShadowBuf.DrawTriangles(s.dayShadowVerts, s.dayShadowInds, whiteDot, &s.dayShadowDrawOpts)
				}
			}

			// 4. Accumulate shadowed light onto lightmapBuf via additive BlendLighter.
			s.imgOpts.GeoM.Reset()
			s.imgOpts.ColorScale.Reset()
			s.imgOpts.Blend = ebiten.BlendLighter
			s.imgOpts.Filter = ebiten.FilterNearest
			s.lightmapBuf.DrawImage(s.singleLightBuf, &s.imgOpts)

			// 5. Accumulate optional night luminous bloom and/or daylight beam glow (shadows already carved).
			nightBloom := s.bloomStrength * (1.0 - daylightFactor*0.85) * 0.45
			dayBeam := 0.0
			if wantDaylightBeam {
				dayBeam = l.DaylightVisible * daylightFactor * 0.22 * Clamp(intensity, 0.5, 2.4)
			}
			addWeight := float32(math.Max(nightBloom, dayBeam))
			if addWeight > 0.004 {
				if !hasAdditive {
					s.additiveBuf.Clear()
					hasAdditive = true
				}
				s.imgOpts.GeoM.Reset()
				s.imgOpts.ColorScale.Reset()
				s.imgOpts.ColorScale.Scale(addWeight, addWeight, addWeight, addWeight)
				s.imgOpts.Blend = ebiten.BlendLighter
				s.imgOpts.Filter = ebiten.FilterNearest
				s.additiveBuf.DrawImage(s.singleLightBuf, &s.imgOpts)
			}
		}
	}

	return lw, lh, hasDaylightShadows, hasAdditive
}

func (s *LightingSystem) compositeGroundPass(
	dst *ebiten.Image,
	dstBounds image.Rectangle,
	lw, lh int,
	hasDaylightShadows, hasAdditive bool,
) {
	sw, sh := dstBounds.Dx(), dstBounds.Dy()
	scaleUpX := float64(sw) / float64(lw)
	scaleUpY := float64(sh) / float64(lh)

	s.imgOpts.GeoM.Reset()
	s.imgOpts.GeoM.Scale(scaleUpX, scaleUpY)
	if dstBounds.Min.X != 0 || dstBounds.Min.Y != 0 {
		s.imgOpts.GeoM.Translate(float64(dstBounds.Min.X), float64(dstBounds.Min.Y))
	}
	s.imgOpts.ColorScale.Reset()
	s.imgOpts.Blend = lightingMultiplyBlend
	s.imgOpts.Filter = ebiten.FilterLinear
	dst.DrawImage(s.lightmapBuf, &s.imgOpts)

	// Composite daylight directional shadows if any daylight-visible shadow casters fired.
	if hasDaylightShadows && s.daylightShadowBuf != nil {
		s.imgOpts.Blend = ebiten.BlendSourceOver
		s.imgOpts.Filter = ebiten.FilterLinear
		dst.DrawImage(s.daylightShadowBuf, &s.imgOpts)
	}

	// Composite subtle additive highlight/bloom pass for warm campfires & bright beams.
	if hasAdditive {
		s.imgOpts.Blend = ebiten.BlendLighter
		s.imgOpts.Filter = ebiten.FilterLinear
		dst.DrawImage(s.additiveBuf, &s.imgOpts)
	}
}

// Draw composites the legacy single-pass multi-light dynamic 2D lighting and shadow pass
// onto rdr's screen target. Preserved for 100% backwards compatibility; for top-down worlds
// where dynamic shadows must remain strictly behind vertical sprites/objects, register
// GroundPass() before OrderedSpriteSystem and ObjectPass() after OrderedSpriteSystem.
func (s *LightingSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil || !s.enabled || w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	rdr.Flush()

	screen := rdr.GetScreen()
	if screen == nil {
		return
	}
	screenBounds := screen.Bounds()
	if screenBounds.Dx() <= 0 || screenBounds.Dy() <= 0 {
		return
	}

	cam, viewM := s.resolveCameraAndView(w, rdr)
	lw, lh, hasDaylightShadows, hasAdditive := s.renderLightmaps(w, screenBounds, cam, viewM, false)
	s.compositeGroundPass(screen, screenBounds, lw, lh, hasDaylightShadows, hasAdditive)
}

// DrawGround executes the first half of split-layer 2D lighting (GroundPass).
// Run right BEFORE OrderedSpriteSystem (after terrain, water, and flat ground shadows):
// it populates both the shadowed ground lightmap and the unshadowed object lightmap
// in a single shared shader pass, composites ambient + lights + ALL dynamic 2D shadows
// strictly onto the ground screen target, and redirects rdr to an offscreen object buffer
// so all subsequent vertical sprites/meshes render cleanly above every dynamic shadow.
func (s *LightingSystem) DrawGround(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil {
		return
	}
	s.splitActive = false
	s.savedScreen = nil
	if !s.enabled || w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	rdr.Flush()

	screen := rdr.GetScreen()
	if screen == nil {
		return
	}
	screenBounds := screen.Bounds()
	if screenBounds.Dx() <= 0 || screenBounds.Dy() <= 0 {
		return
	}

	s.savedScreen = screen
	s.savedScreenBounds = screenBounds
	s.savedVM, s.savedHasVM = rdr.GetViewMatrix()

	cam, viewM := s.resolveCameraAndView(w, rdr)
	lw, lh, hasDaylightShadows, hasAdditive := s.renderLightmaps(w, screenBounds, cam, viewM, true)

	// Composite all shadowed ground lighting strictly onto the ground layer.
	s.compositeGroundPass(screen, screenBounds, lw, lh, hasDaylightShadows, hasAdditive)

	// Prepare offscreen object buffer and redirect rdr into it.
	s.objectBuf.Clear()
	rdr.Begin(s.objectBuf)
	if s.savedHasVM {
		vm := s.savedVM
		if screenBounds.Min.X != 0 || screenBounds.Min.Y != 0 {
			vm.Translate(-float64(screenBounds.Min.X), -float64(screenBounds.Min.Y))
		}
		rdr.SetViewMatrix(vm)
	} else if screenBounds.Min.X != 0 || screenBounds.Min.Y != 0 {
		var offsetVM Matrix
		offsetVM.Translate(-float64(screenBounds.Min.X), -float64(screenBounds.Min.Y))
		rdr.SetViewMatrix(offsetVM)
	}

	s.splitActive = true
}

// DrawObjects executes the second half of split-layer 2D lighting (ObjectPass).
// Run right AFTER OrderedSpriteSystem: it flushes all vertical sprites/meshes drawn
// into the offscreen object buffer, modulates them in-place by the smooth unshadowed
// object lightmap (zero ground double-darkening, zero shadows painted over characters
// or canopies), composites the lit objects over the shadowed ground, and restores rdr.
func (s *LightingSystem) DrawObjects(w *teishoku.World, rdr *BatchRenderer) {
	if s == nil || !s.splitActive || rdr == nil {
		return
	}
	s.splitActive = false
	savedScreen := s.savedScreen
	s.savedScreen = nil
	if savedScreen == nil || s.objectBuf == nil {
		return
	}

	// Finish all vertical sprites/meshes/3D lines drawn into s.objectBuf.
	rdr.Flush()

	// Multiply s.objectBuf in-place by s.objectLightmapBuf using lightingMultiplyBlend.
	if s.objectLightmapBuf != nil {
		ob := s.objectBuf.Bounds()
		lb := s.objectLightmapBuf.Bounds()
		if ob.Dx() > 0 && ob.Dy() > 0 && lb.Dx() > 0 && lb.Dy() > 0 {
			s.imgOpts.GeoM.Reset()
			s.imgOpts.GeoM.Scale(float64(ob.Dx())/float64(lb.Dx()), float64(ob.Dy())/float64(lb.Dy()))
			s.imgOpts.ColorScale.Reset()
			s.imgOpts.Blend = lightingMultiplyBlend
			s.imgOpts.Filter = ebiten.FilterLinear
			s.objectBuf.DrawImage(s.objectLightmapBuf, &s.imgOpts)
		}
	}

	// Composite lit objects cleanly over the shadowed ground layer.
	s.imgOpts.GeoM.Reset()
	if s.savedScreenBounds.Min.X != 0 || s.savedScreenBounds.Min.Y != 0 {
		s.imgOpts.GeoM.Translate(float64(s.savedScreenBounds.Min.X), float64(s.savedScreenBounds.Min.Y))
	}
	s.imgOpts.ColorScale.Reset()
	s.imgOpts.Blend = ebiten.BlendSourceOver
	s.imgOpts.Filter = ebiten.FilterNearest
	savedScreen.DrawImage(s.objectBuf, &s.imgOpts)

	// Restore BatchRenderer target and exact ViewMatrix.
	rdr.Begin(savedScreen)
	if s.savedHasVM {
		rdr.SetViewMatrix(s.savedVM)
	}
}
