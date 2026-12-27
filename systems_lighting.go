package katsu2d

import (
	_ "embed"
	"image"
	"image/color"
	"math"
	"math/bits"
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
	chainOccluderBlockSize          = 16
	groundOccPenSlope               = 0.09
	groundOccRadiusExtraMul         = 1.28*1.38 - 1.0
	groundOccMinPad                 = 2.5
	groundOccPadEps                 = 1e-3
	lightSectorCount                = 32
	lightSectorMaskWords            = 4
	maxSectorMaskOccs               = lightSectorMaskWords * 64 // 256
	lightSectorTan11_25             = 0.198912367379658         // math.Tan(math.Pi / 16)
	lightSectorTan22_5              = 0.41421356237309503       // math.Tan(math.Pi / 8)
	lightSectorTan33_75             = 0.6681786379192989        // math.Tan(3 * math.Pi / 16)
	lightSectorTan56_25             = 1.496605762665489         // math.Tan(5 * math.Pi / 16)
	lightSectorTan67_5              = 2.414213562373095         // math.Tan(3 * math.Pi / 8)
	lightSectorTan78_75             = 5.027339492125848         // math.Tan(7 * math.Pi / 16)
	invLightSectorRad               = 32.0 / (2.0 * math.Pi)    // 16.0 / math.Pi
	shadowViewportCullMargin        = 32.0
	circlePenumbraRadians           = 3.2 * math.Pi / 180.0
	polygonPenumbraRadians          = 3.4 * math.Pi / 180.0
	chainPenumbraRadians            = 3.2 * math.Pi / 180.0
	shadowBand1Frac                 = 0.34
	shadowBand1Alpha                = 0.65
	shadowBand2Frac                 = 0.68
	shadowBand2Alpha                = 0.31
	shadowMidPenFrac                = 0.48
	shadowMidPenAlpha               = 0.42
	circleShadowArcSteps            = 4
	maxLightingShadowVerts          = 60000
)

var (
	// Precomputed unit semicircle samples (+90°, +45°, 0°, -45°, -90°) for zero-alloc rounded shadow roots.
	circleArcSin = [circleShadowArcSteps + 1]float64{1.0, math.Sqrt2 * 0.5, 0.0, -math.Sqrt2 * 0.5, -1.0}
	circleArcCos = [circleShadowArcSteps + 1]float64{0.0, math.Sqrt2 * 0.5, 1.0, math.Sqrt2 * 0.5, 0.0}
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

// CanopyMaskDrawer carves dynamic foreground tree/foliage canopies (typically
// using ebiten.BlendDestinationOut) directly out of target (the clipped
// per-light buffer mapped from world space by camGeoM) for YSorted lights
// before they accumulate into objectLightmapBuf. Returns true if any mask was drawn.
type CanopyMaskDrawer func(
	w *teishoku.World,
	target *ebiten.Image,
	camGeoM ebiten.GeoM,
	tm *TextureManager,
	lightPos Vector,
	lightRadius float64,
	viewBounds Rectangle,
) bool

// EntityLuminousDrawer renders additive/emissive visuals anchored to a Y-sorted entity
// directly onto the lit world target immediately after that entity is composited, so
// foreground entities with a larger Y sort order naturally occlude the emissive effect.
type EntityLuminousDrawer func(w *teishoku.World, rdr *BatchRenderer)

type entityLuminousEntry struct {
	entity teishoku.Entity
	draw   EntityLuminousDrawer
}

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

// ShadowLightBounds holds the tight world-space axis-aligned bounding box of an
// active shadow-casting light (clamped to its radius and, for spotlights, its outer cone).
type ShadowLightBounds struct {
	MinX, MinY, MaxX, MaxY float64
}

type chainBlockAABB struct {
	minX, minY    float64
	maxX, maxY    float64
	shadowPadBase float64
	segStart      int
	segEnd        int
}

func groundOccPadBase(maxR float64) float64 {
	base := groundOccMinPad
	if maxR > 0.5 {
		if extra := maxR * groundOccRadiusExtraMul; extra > base {
			base = extra
		}
	}
	return base + groundOccPadEps
}

type collectedOccluder struct {
	entity            teishoku.Entity
	shape             LightOccluderShape
	cx, cy            float64
	baseY             float64
	minX, minY        float64
	maxX, maxY        float64
	shadowPadBase     float64
	radius            float64
	opacity           float64
	selfShadowPadding float64
	shadowLength      float64
	shadowSoftness    float64
	maxElevation      float64
	height            float64
	polyStart         int
	polyCount         int
	chainStart        int
	chainCount        int
	chainBlockStart   int
	chainBlockCount   int
	area2             float64
	canopyOccluder    bool
	blocksObjectLight bool
}

type hidingCanopyEntry struct {
	entity teishoku.Entity
	alpha  float32
}

type cachedShadowLight struct {
	posX, posY         float64
	anchorY            float64
	aabbMinX, aabbMinY float64
	aabbMaxX, aabbMaxY float64
	radius             float64
	invRadius          float64
	radiusSq           float64
	intensity          float64
	falloff            float64
	falloffExp         float64
	elevation          float64
	isSpot             bool
	ySorted            bool
	spotDirX           float64
	spotDirY           float64
	cosOuter           float64
	cosPadOuter        float64
	invPadOuterMargin  float64
	cosInner           float64
	invConeSpan        float64
	hasIgnoreEntity    bool
	ignoreEntity       teishoku.Entity
	occStart           int
	occCount           int
	sectorMask         [lightSectorCount][lightSectorMaskWords]uint64
	sectorWordCount    uint8
	useSectorMask      bool
}

// lightSector32 maps a non-zero direction (ux, uy) to its 11.25-degree angular sector index
// in [0..31] matching [s*pi/16, (s+1)*pi/16) CCW from +X without atan2.
func lightSector32(ux, uy float64) int {
	ax := ux
	if ax < 0 {
		ax = -ax
	}
	ay := uy
	if ay < 0 {
		ay = -ay
	}
	var sub int
	if ay <= ax {
		if ay < ax*lightSectorTan22_5 {
			if ay >= ax*lightSectorTan11_25 {
				sub = 1
			}
		} else {
			if ay < ax*lightSectorTan33_75 {
				sub = 2
			} else {
				sub = 3
			}
		}
	} else {
		if ay < ax*lightSectorTan67_5 {
			if ay < ax*lightSectorTan56_25 {
				sub = 4
			} else {
				sub = 5
			}
		} else {
			if ay < ax*lightSectorTan78_75 {
				sub = 6
			} else {
				sub = 7
			}
		}
	}
	if uy >= 0 {
		if ux >= 0 {
			return sub
		}
		return 15 - sub
	}
	if ux < 0 {
		return 16 + sub
	}
	return 31 - sub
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
	tsBuilder      *teishoku.Builder2[TransformComponent, SpriteComponent]
	occAccess      *teishoku.Builder[LightOccluderComponent]
	orderBuilder   *teishoku.Builder[OrderableComponent]
	tmHandle       teishoku.ResourceHandle[TextureManager]
	camHandle      teishoku.ResourceHandle[ActiveCamera]
	ambientHandle  teishoku.ResourceHandle[AmbientLight]

	ambientColor               color.RGBA
	hasDaylightFactor          bool
	daylightFactor             float64
	ambientFlashBoost          float64
	ambientFlashColor          color.RGBA
	downsample                 float64
	syncAmbient                bool
	bloomStrength              float64
	backlightStrength          float64
	ySortedFullCanopyOcclusion bool
	minObjectAmbient           color.RGBA
	minPointShadowFactor       float64
	maxVisibleLights           int
	enabled                    bool
	elapsed                    float64

	// Offscreen GPU buffers (downsampled to lw x lh, except objectBuf at sw x sh).
	lightmapBuf       *ebiten.Image
	objectLightmapBuf *ebiten.Image
	casterLightmapBuf *ebiten.Image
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
	hasCasterSplit    bool
	casterSplitEnt    teishoku.Entity
	casterSplitDone   bool
	groundPass        lightingGroundPass
	objectPass        lightingObjectPass

	// Pre-allocated zero-allocation frame buffers.
	occludersBuf       []collectedOccluder
	hasCanopyOccluders bool
	hidingCanopies     []hidingCanopyEntry
	canopyMaskDrawers    []CanopyMaskDrawer
	entityLuminous       []entityLuminousEntry
	frameShadowLights    []cachedShadowLight
	exportedShadowLights []ShadowLightInfo
	lightOccIndices      []int
	frameAmbientLum      float64
	frameDaylightFactor  float64
	lightFrameValid      bool
	clipWorldMinX        float64
	clipWorldMinY        float64
	clipWorldMaxX        float64
	clipWorldMaxY        float64
	hasClipWorld         bool
	polyVertsBuf         []Vector
	chainVertsBuf        []Vector
	chainRadiiBuf        []float64
	chainBlocksBuf       []chainBlockAABB
	shadowVerts        []ebiten.Vertex
	shadowInds         []uint16
	objShadowVerts     []ebiten.Vertex
	objShadowInds      []uint16
	dayShadowVerts     []ebiten.Vertex
	dayShadowInds      []uint16

	lightQuadVerts [4]ebiten.Vertex
	lightQuadInds  [6]uint16

	// Reusable shader & draw options (zero allocs per frame).
	lightShaderOpts   ebiten.DrawTrianglesShaderOptions
	shadowDrawOpts    ebiten.DrawTrianglesOptions
	dayShadowDrawOpts ebiten.DrawTrianglesOptions
	canopyCarveOpts   ebiten.DrawImageOptions
	spriteCarveOpts   ebiten.DrawTrianglesOptions
	imgOpts           ebiten.DrawImageOptions

	spriteCarveVerts    [4]ebiten.Vertex
	lastCasterCarves    int
	lastObjShadowCarves int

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
		occludersBuf:         make([]collectedOccluder, 0, 128),
		frameShadowLights:    make([]cachedShadowLight, 0, 16),
		exportedShadowLights: make([]ShadowLightInfo, 0, 16),
		lightOccIndices:      make([]int, 0, 256),
		polyVertsBuf:         make([]Vector, 0, 512),
		chainVertsBuf:        make([]Vector, 0, 256),
		chainRadiiBuf:        make([]float64, 0, 256),
		chainBlocksBuf:       make([]chainBlockAABB, 0, 64),
		shadowVerts:       make([]ebiten.Vertex, 0, 1024),
		shadowInds:        make([]uint16, 0, 1536),
		objShadowVerts:    make([]ebiten.Vertex, 0, 512),
		objShadowInds:     make([]uint16, 0, 768),
		dayShadowVerts:    make([]ebiten.Vertex, 0, 512),
		dayShadowInds:     make([]uint16, 0, 768),
		lightQuadInds:     [6]uint16{0, 1, 2, 0, 2, 3},
		uLightPos:         make([]float32, 2),
		uLightRadius:      make([]float32, 1),
		uLightColor:       make([]float32, 3),
		uIntensity:        make([]float32, 1),
		uFalloff:          make([]float32, 1),
		uIsSpot:           make([]float32, 1),
		uSpotDir:          make([]float32, 2),
		uCosHalfCone:      make([]float32, 1),
		uCosInnerCone:     make([]float32, 1),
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
	s.spriteCarveOpts.Blend = ebiten.BlendDestinationOut
	s.spriteCarveOpts.Address = ebiten.AddressUnsafe
	s.spriteCarveOpts.Filter = ebiten.FilterNearest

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

// ObjectBuffer returns the offscreen object-pass buffer used for composited entity rendering.
func (s *LightingSystem) ObjectBuffer() *ebiten.Image {
	if s == nil {
		return nil
	}
	return s.objectBuf
}

// AddCanopyMaskDrawer registers a custom canopy occlusion drawer invoked on
// YSorted lights during split-layer rendering so multi-part or procedural
// canopies standing in front of a light can carve shadows out of objectLightmapBuf.
func (s *LightingSystem) AddCanopyMaskDrawer(fn CanopyMaskDrawer) {
	if s == nil || fn == nil {
		return
	}
	s.canopyMaskDrawers = append(s.canopyMaskDrawers, fn)
}

// ClearCanopyMaskDrawers removes all registered CanopyMaskDrawer callbacks.
func (s *LightingSystem) ClearCanopyMaskDrawers() {
	if s == nil {
		return
	}
	s.canopyMaskDrawers = s.canopyMaskDrawers[:0]
}

// SetEntityLuminousDrawer registers or replaces an EntityLuminousDrawer callback for ent.
// Passing fn == nil removes any existing callback for ent.
func (s *LightingSystem) SetEntityLuminousDrawer(ent teishoku.Entity, fn EntityLuminousDrawer) {
	if s == nil {
		return
	}
	if fn == nil {
		s.RemoveEntityLuminousDrawer(ent)
		return
	}
	for i := range s.entityLuminous {
		if s.entityLuminous[i].entity == ent {
			s.entityLuminous[i].draw = fn
			return
		}
	}
	s.entityLuminous = append(s.entityLuminous, entityLuminousEntry{entity: ent, draw: fn})
}

// RemoveEntityLuminousDrawer removes the EntityLuminousDrawer registered for ent, if any.
func (s *LightingSystem) RemoveEntityLuminousDrawer(ent teishoku.Entity) {
	if s == nil {
		return
	}
	for i := range s.entityLuminous {
		if s.entityLuminous[i].entity == ent {
			last := len(s.entityLuminous) - 1
			s.entityLuminous[i] = s.entityLuminous[last]
			s.entityLuminous[last] = entityLuminousEntry{}
			s.entityLuminous = s.entityLuminous[:last]
			return
		}
	}
}

// ClearEntityLuminousDrawers removes all registered EntityLuminousDrawer callbacks.
func (s *LightingSystem) ClearEntityLuminousDrawers() {
	if s == nil {
		return
	}
	clear(s.entityLuminous)
	s.entityLuminous = s.entityLuminous[:0]
}

// HasEntityLuminousDrawers reports whether split-layer rendering is active and at least
// one entity luminous drawer is registered.
func (s *LightingSystem) HasEntityLuminousDrawers() bool {
	return s != nil && s.splitActive && len(s.entityLuminous) > 0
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

// SetBacklightShadeStrength configures opt-in 2.5D directional backlighting shade
// applied by OrderedSpriteSystem when an active point or spotlight sits behind (above)
// a sprite. Strength is clamped to [0.0, 0.65]; 0.0 disables the effect (default).
func (s *LightingSystem) SetBacklightShadeStrength(strength float64) {
	if s == nil {
		return
	}
	s.backlightStrength = Clamp(strength, 0.0, 0.65)
}

// BacklightShadeStrength returns the configured directional backlighting shade strength.
func (s *LightingSystem) BacklightShadeStrength() float64 {
	if s == nil {
		return 0.0
	}
	return s.backlightStrength
}

// SetYSortedFullCanopyOcclusion toggles full-radius foreground CanopyOccluder
// carving for YSorted lights. Defaults to false (18px proximity fade margin).
func (s *LightingSystem) SetYSortedFullCanopyOcclusion(enabled bool) {
	if s == nil {
		return
	}
	s.ySortedFullCanopyOcclusion = enabled
}

// YSortedFullCanopyOcclusion reports whether full-radius foreground CanopyOccluder
// carving is enabled for YSorted lights.
func (s *LightingSystem) YSortedFullCanopyOcclusion() bool {
	if s == nil {
		return false
	}
	return s.ySortedFullCanopyOcclusion
}

// SetMinObjectAmbient sets an optional per-channel minimum ambient color floor for
// split-layer vertical objects (objectLightmapBuf and casterLightmapBuf equally).
// Zero (default) uses the scene ambient unmodified. Has no effect when scene ambient
// already exceeds the floor (e.g., dawn/day/sunset) and incurs zero extra GPU draws.
func (s *LightingSystem) SetMinObjectAmbient(col color.RGBA) {
	if s == nil {
		return
	}
	s.minObjectAmbient = col
}

// MinObjectAmbient returns the configured minimum ambient color floor for
// split-layer vertical objects.
func (s *LightingSystem) MinObjectAmbient() color.RGBA {
	if s == nil {
		return color.RGBA{}
	}
	return s.minObjectAmbient
}

func maxAmbientRGBA(base, floor color.RGBA) color.RGBA {
	if floor.R > base.R {
		base.R = floor.R
	}
	if floor.G > base.G {
		base.G = floor.G
	}
	if floor.B > base.B {
		base.B = floor.B
	}
	base.A = 255
	return base
}

// SetMinPointLightShadowFactor sets an optional minimum light multiplier [0.0..0.60]
// returned by PointLightShadowFactor / PointLightShadowFactorAtHeight when an entity
// sits inside a point/spot light's shadow at night, preventing occluded sprites from
// crushing to pitch black. Default 0.0 preserves full legacy shadow depth.
func (s *LightingSystem) SetMinPointLightShadowFactor(minFactor float64) {
	if s == nil {
		return
	}
	s.minPointShadowFactor = Clamp(minFactor, 0.0, 0.60)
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
	if s.casterLightmapBuf != nil {
		s.casterLightmapBuf.Deallocate()
		s.casterLightmapBuf = nil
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
	s.hasCasterSplit = false
	s.casterSplitEnt = teishoku.Entity{}
	s.casterSplitDone = false
	s.lightFrameValid = false
	s.frameShadowLights = s.frameShadowLights[:0]
	s.exportedShadowLights = s.exportedShadowLights[:0]
	s.lightOccIndices = s.lightOccIndices[:0]
	s.chainBlocksBuf = s.chainBlocksBuf[:0]
	s.ClearEntityLuminousDrawers()
}

// Initialize binds the system's ECS filters and world resource handles.
func (s *LightingSystem) Initialize(w *teishoku.World) {
	if s == nil || s.initialized || w == nil {
		return
	}
	s.lightFilter = teishoku.NewFilter2[TransformComponent, Light2DComponent](w)
	s.occluderFilter = teishoku.NewFilter2[TransformComponent, LightOccluderComponent](w)
	s.tsBuilder = teishoku.NewBuilder2[TransformComponent, SpriteComponent](w)
	s.occAccess = teishoku.NewBuilder[LightOccluderComponent](w)
	s.orderBuilder = teishoku.NewBuilder[OrderableComponent](w)
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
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
	s.lightFrameValid = false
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
		s.casterLightmapBuf = ensureOffscreenImage(s.casterLightmapBuf, lw, lh)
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
	if w <= 0 || h <= 0 {
		return img
	}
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

func (s *LightingSystem) resolveAmbientAndDaylight(w *teishoku.World, cam *ActiveCamera) (color.RGBA, float64) {
	ambient, daylight, _ := s.resolveAmbientAndDaylightWithFlash(w, cam)
	return ambient, daylight
}

func (s *LightingSystem) resolveAmbientAndDaylightWithFlash(w *teishoku.World, _ *ActiveCamera) (color.RGBA, float64, float64) {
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

	return ambient, daylight, flashBoost
}

// collectOccluders gathers all enabled visible occluders into pre-allocated slices (zero allocs).
func (s *LightingSystem) collectOccluders(cam *ActiveCamera) {
	s.occludersBuf = s.occludersBuf[:0]
	s.hasCanopyOccluders = false
	s.polyVertsBuf = s.polyVertsBuf[:0]
	s.chainVertsBuf = s.chainVertsBuf[:0]
	s.chainRadiiBuf = s.chainRadiiBuf[:0]
	s.chainBlocksBuf = s.chainBlocksBuf[:0]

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

	// Compute tight world AABB (including per-vertex radii) and bounding circle before committing buffers.
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	aabbMinX, aabbMinY := math.Inf(1), math.Inf(1)
	aabbMaxX, aabbMaxY := math.Inf(-1), math.Inf(-1)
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
		if wx-r < aabbMinX {
			aabbMinX = wx - r
		}
		if wx+r > aabbMaxX {
			aabbMaxX = wx + r
		}
		if wy-r < aabbMinY {
			aabbMinY = wy - r
		}
		if wy+r > aabbMaxY {
			aabbMaxY = wy + r
		}
	}

	if useCull {
		vb := cam.ViewBounds
		if aabbMaxX < vb.Min.X-defaultOccluderCullMargin ||
			aabbMinX > vb.Max.X+defaultOccluderCullMargin ||
			aabbMaxY < vb.Min.Y-defaultOccluderCullMargin ||
			aabbMinY > vb.Max.Y+defaultOccluderCullMargin {
			return
		}
	}

	cx := (minX + maxX) * 0.5
	cy := (minY + maxY) * 0.5
	boundRadius := math.Hypot(maxX-cx, maxY-cy) + maxR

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

	blockStart := len(s.chainBlocksBuf)
	pts := s.chainVertsBuf[start : start+n]
	radii := s.chainRadiiBuf[start : start+n]
	for segStart := 0; segStart < n-1; segStart += chainOccluderBlockSize {
		segEnd := segStart + chainOccluderBlockSize
		if segEnd > n-1 {
			segEnd = n - 1
		}
		bMinX, bMinY := math.Inf(1), math.Inf(1)
		bMaxX, bMaxY := math.Inf(-1), math.Inf(-1)
		bMaxR := 0.0
		for k := segStart; k <= segEnd; k++ {
			p := pts[k]
			r := radii[k]
			if p.X-r < bMinX {
				bMinX = p.X - r
			}
			if p.X+r > bMaxX {
				bMaxX = p.X + r
			}
			if p.Y-r < bMinY {
				bMinY = p.Y - r
			}
			if p.Y+r > bMaxY {
				bMaxY = p.Y + r
			}
			if r > bMaxR {
				bMaxR = r
			}
		}
		s.chainBlocksBuf = append(s.chainBlocksBuf, chainBlockAABB{
			minX:          bMinX,
			minY:          bMinY,
			maxX:          bMaxX,
			maxY:          bMaxY,
			shadowPadBase: groundOccPadBase(bMaxR),
			segStart:      segStart,
			segEnd:        segEnd,
		})
	}
	blockCount := len(s.chainBlocksBuf) - blockStart

	s.occludersBuf = append(s.occludersBuf, collectedOccluder{
		entity:            ent,
		shape:             OccluderChain,
		cx:                cx,
		cy:                cy,
		minX:              aabbMinX,
		minY:              aabbMinY,
		maxX:              aabbMaxX,
		maxY:              aabbMaxY,
		shadowPadBase:     groundOccPadBase(maxR),
		radius:            boundRadius,
		opacity:           Clamp(occ.Opacity, 0.0, 1.0),
		selfShadowPadding: occ.SelfShadowPadding,
		shadowLength:      math.Max(0.0, occ.ShadowLength),
		shadowSoftness:    resolveOccluderSoftness(occ.ShadowSoftness),
		maxElevation:      math.Max(0.0, occ.MaxElevation),
		height:            math.Max(0.0, occ.Height),
		chainStart:        start,
		chainCount:        n,
		chainBlockStart:   blockStart,
		chainBlockCount:   blockCount,
		blocksObjectLight: occ.BlocksObjectLight,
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
	maxElevation := math.Max(0.0, occ.MaxElevation)
	height := math.Max(0.0, occ.Height)

	switch occ.Shape {
	case OccluderCircle:
		effR := occ.Radius * math.Max(math.Abs(sx), math.Abs(sy))
		if effR <= 0.5 {
			return
		}
		if occ.CanopyOccluder {
			s.hasCanopyOccluders = true
		}
		s.occludersBuf = append(s.occludersBuf, collectedOccluder{
			entity:            ent,
			shape:             OccluderCircle,
			cx:                baseX,
			cy:                baseY,
			baseY:             t.Position.Y,
			minX:              baseX - effR,
			minY:              baseY - effR,
			maxX:              baseX + effR,
			maxY:              baseY + effR,
			shadowPadBase:     groundOccPadBase(effR),
			radius:            effR,
			opacity:           opacity,
			selfShadowPadding: occ.SelfShadowPadding,
			shadowLength:      shadowLength,
			shadowSoftness:    shadowSoftness,
			maxElevation:      maxElevation,
			height:            height,
			canopyOccluder:    occ.CanopyOccluder,
			blocksObjectLight: occ.BlocksObjectLight,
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
		minX, minY := math.Inf(1), math.Inf(1)
		maxX, maxY := math.Inf(-1), math.Inf(-1)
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
		if occ.CanopyOccluder {
			s.hasCanopyOccluders = true
		}
		s.occludersBuf = append(s.occludersBuf, collectedOccluder{
			entity:            ent,
			shape:             OccluderPolygon,
			cx:                cx,
			cy:                cy,
			baseY:             t.Position.Y,
			minX:              minX,
			minY:              minY,
			maxX:              maxX,
			maxY:              maxY,
			shadowPadBase:     groundOccPadBase(0),
			radius:            math.Sqrt(maxDistSq),
			opacity:           opacity,
			selfShadowPadding: occ.SelfShadowPadding,
			shadowLength:      shadowLength,
			shadowSoftness:    shadowSoftness,
			maxElevation:      maxElevation,
			height:            height,
			polyStart:         start,
			polyCount:         n,
			area2:             area2,
			canopyOccluder:    occ.CanopyOccluder,
			blocksObjectLight: occ.BlocksObjectLight,
		})

	case OccluderChain:
		s.appendCollectedChainOccluder(ent, t, occ, nil, false)
	}
}

func circleShadowRootMetrics(r, soft, dist, pad, shadowLength float64, finiteShadow bool) (capBulge, rootFeather, sideFeather float64) {
	capBulge = r * 0.24
	rootFeather = r * Clamp(0.28+0.14*soft, 0.24, 0.56)
	if finiteShadow && rootFeather > shadowLength*0.45 {
		rootFeather = shadowLength * 0.45
	}
	maxForward := math.Max(0.0, dist*0.52-r*0.20)
	if capBulge+rootFeather-pad > maxForward {
		excess := (capBulge + rootFeather - pad) - maxForward
		rootFeather = math.Max(1.0, rootFeather-excess*0.75)
		capBulge = math.Max(0.5, capBulge-excess*0.25)
	}
	sideFeather = r * Clamp(0.18+0.08*soft, 0.16, 0.42)
	return capBulge, rootFeather, sideFeather
}

func clampFiniteShadowReach(dist, r, shadowLength, lightRadius, extrudeLen float64) float64 {
	maxLightReach := dist + math.Max(r*3.5, (lightRadius-dist)*0.84)
	return math.Min(extrudeLen, math.Min(dist+shadowLength, maxLightReach))
}

func isCircleShadowOutsideViewport(
	occ *collectedOccluder,
	lightPos Vector,
	dx, dy, dist, extrudeLen float64,
	clipMinX, clipMinY, clipMaxX, clipMaxY float64,
) bool {
	if occ.radius <= 0.5 || dist <= occ.radius*0.5 {
		return true
	}
	soft := resolveOccluderSoftness(occ.shadowSoftness)
	pad := occ.selfShadowPadding * occ.radius
	absPad := math.Abs(pad)
	capBulge, rootFeather, sideFeather := circleShadowRootMetrics(occ.radius, soft, dist, pad, occ.shadowLength, occ.shadowLength > 0)
	rootReach := occ.radius + sideFeather + absPad + capBulge + rootFeather
	dRimMin := dist + pad - capBulge
	if dRimMin <= occ.radius*1.5 {
		return false
	}
	maxFar := extrudeLen
	if occ.shadowLength > 0 {
		if f := dist + occ.shadowLength; f < maxFar {
			maxFar = f
		}
	}
	if minFar := dist + rootReach + 1.0; maxFar < minFar {
		maxFar = minFar
	}
	penAng := circlePenumbraRadians * soft
	sinMax := occ.radius/dRimMin + penAng
	if sinMax >= 1.0 {
		return false
	}
	rOuter := occ.radius + sideFeather
	latPad := rOuter + (maxFar-dRimMin)*sinMax
	boxPad := math.Max(rootReach, latPad)
	invDist := 1.0 / dist
	endX := lightPos.X + dx*invDist*maxFar
	endY := lightPos.Y + dy*invDist*maxFar
	sMinX := math.Min(occ.cx, endX) - boxPad
	sMinY := math.Min(occ.cy, endY) - boxPad
	sMaxX := math.Max(occ.cx, endX) + boxPad
	sMaxY := math.Max(occ.cy, endY) + boxPad
	return sMaxX < clipMinX || sMinX > clipMaxX || sMaxY < clipMinY || sMinY > clipMaxY
}

// buildLightShadows populates s.shadowVerts/s.shadowInds (ground-only occluders),
// s.objShadowVerts/s.objShadowInds (solid-wall BlocksObjectLight occluders), and optionally
// s.dayShadowVerts/s.dayShadowInds for a single light with zero heap allocations.
func (s *LightingSystem) buildLightShadows(
	lightPos Vector,
	lightAnchorY float64,
	light *Light2DComponent,
	spotDir Vector,
	halfCone float64,
	lm *lightmapTransform,
	buildDaylight bool,
	daylightFactor float64,
) {
	s.shadowVerts = s.shadowVerts[:0]
	s.shadowInds = s.shadowInds[:0]
	s.objShadowVerts = s.objShadowVerts[:0]
	s.objShadowInds = s.objShadowInds[:0]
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

	useViewportCull := s.hasClipWorld && s.clipWorldMaxX > s.clipWorldMinX && s.clipWorldMaxY > s.clipWorldMinY
	clipMinX := s.clipWorldMinX - shadowViewportCullMargin
	clipMinY := s.clipWorldMinY - shadowViewportCullMargin
	clipMaxX := s.clipWorldMaxX + shadowViewportCullMargin
	clipMaxY := s.clipWorldMaxY + shadowViewportCullMargin

	for i := range s.occludersBuf {
		occ := &s.occludersBuf[i]
		if light.HasIgnoreEntity && occ.entity == light.IgnoreEntity {
			continue
		}
		if occ.maxElevation > 0 && light.Elevation >= occ.maxElevation {
			continue
		}
		dstVerts := &s.shadowVerts
		dstInds := &s.shadowInds
		if occ.blocksObjectLight {
			dstVerts = &s.objShadowVerts
			dstInds = &s.objShadowInds
		}
		if len(*dstVerts)+44 > maxLightingShadowVerts {
			continue
		}
		dx := occ.cx - lightPos.X
		dy := occ.cy - lightPos.Y
		maxReach := lightRadius + occ.radius
		if math.Abs(dx) >= maxReach || math.Abs(dy) >= maxReach {
			continue
		}
		distSq := dx*dx + dy*dy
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
			if useViewportCull && isCircleShadowOutsideViewport(occ, lightPos, dx, dy, dist, extrudeLen, clipMinX, clipMinY, clipMaxX, clipMaxY) {
				continue
			}
			s.appendCircleShadow(
				dstVerts, dstInds,
				occ.cx, occ.cy, occ.radius,
				occ.opacity, occ.selfShadowPadding, occ.shadowLength, occ.shadowSoftness,
				circlePenumbraRadians,
				lightPos, lightRadius, extrudeLen, lm,
				isSpot, spotDir, cosOuterCone, cosInnerCone,
				buildDaylight, dayBaseStrength,
			)

		case OccluderPolygon:
			s.appendPolygonShadows(dstVerts, dstInds, occ, lightPos, light.YSorted, lightAnchorY, lightRadius, extrudeLen, lm, isSpot, spotDir, cosOuterCone, cosInnerCone, buildDaylight, dayBaseStrength)

		case OccluderChain:
			s.appendChainShadows(dstVerts, dstInds, occ, lightPos, lightRadius, extrudeLen, lm, isSpot, spotDir, cosOuterCone, cosInnerCone, buildDaylight, dayBaseStrength)
		}
	}
}

func ambientLuminanceFloor(ambient color.RGBA) float64 {
	lum := (0.299*float64(ambient.R) + 0.587*float64(ambient.G) + 0.114*float64(ambient.B)) / 255.0
	if lum < 0.06 {
		return 0.06
	}
	return lum
}

func resolveLightIntensityAndFalloff(l *Light2DComponent, elapsed float64) (intensity, falloff float64) {
	intensity = l.Intensity
	if l.FlickerAmp > 0 && l.FlickerSpeed > 0 {
		ph := elapsed*l.FlickerSpeed + l.FlickerPhase
		mod := 1.0 + l.FlickerAmp*(0.6*math.Sin(ph)+0.4*math.Sin(ph*2.37+l.FlickerPhase*1.7))
		intensity *= math.Max(0.05, mod)
	}
	falloff = l.Falloff
	if falloff <= 0.05 {
		falloff = defaultLightFalloff
	}
	return intensity, falloff
}

func resolveSpotConeParams(l *Light2DComponent) (isSpot bool, spotDirX, spotDirY, cosOuter, cosInner, invConeSpan float64) {
	spotDirX, spotDirY = 1.0, 0.0
	cosOuter, cosInner, invConeSpan = -1.0, 0.0, 1.0
	if l.Kind != Light2DSpot {
		return false, spotDirX, spotDirY, cosOuter, cosInner, invConeSpan
	}
	cone := l.ConeAngle
	if cone <= 0 {
		cone = defaultLightConeAngle
	}
	halfCone := Clamp(cone, 0.05, math.Pi*2.0) * 0.5
	if halfCone >= math.Pi-0.01 {
		return false, spotDirX, spotDirY, cosOuter, cosInner, invConeSpan
	}
	isSpot = true
	sinD, cosD := math.Sincos(l.Direction)
	spotDirX, spotDirY = cosD, sinD
	cosOuter = math.Cos(halfCone)
	innerHalf := halfCone * (1.0 - Clamp(l.SoftEdge, 0.0, 0.98))
	cosInner = math.Cos(innerHalf)
	if cosInner < cosOuter+0.001 {
		cosInner = cosOuter + 0.001
	}
	invConeSpan = 1.0 / (cosInner - cosOuter)
	return isSpot, spotDirX, spotDirY, cosOuter, cosInner, invConeSpan
}

func buildShadowLightInfo(
	lightPos Vector,
	l *Light2DComponent,
	intensity, falloff float64,
	isSpot bool,
	spotDirX, spotDirY, cosOuter float64,
) ShadowLightInfo {
	var ignoreEnt teishoku.Entity
	if l.HasIgnoreEntity {
		ignoreEnt = l.IgnoreEntity
	}
	return ShadowLightInfo{
		Pos:                    lightPos,
		Radius:                 l.Radius,
		Intensity:              intensity,
		Falloff:                falloff,
		IsSpot:                 isSpot,
		SpotDir:                Vector{X: spotDirX, Y: spotDirY},
		CosHalfCone:            cosOuter,
		DaylightVisible:        Clamp(l.DaylightVisible, 0.0, 1.0),
		DaylightShadowStrength:    Clamp(l.DaylightShadowStrength, 0.0, 1.0),
		IgnoreEntity:              ignoreEnt,
		SkipRadialProjectedShadow: l.SkipRadialProjectedShadow,
	}
}

func computeShadowLightAABB(posX, posY, radius float64, isSpot bool, spotDirX, spotDirY, cosOuter float64) (minX, minY, maxX, maxY float64) {
	if !isSpot {
		return posX - radius, posY - radius, posX + radius, posY + radius
	}
	minX, maxX = posX, posX
	minY, maxY = posY, posY
	sinHalf := math.Sqrt(math.Max(0.0, 1.0-cosOuter*cosOuter))
	// Cone edge unit vectors: spotDir rotated by +halfCone and -halfCone.
	e1x := spotDirX*cosOuter - spotDirY*sinHalf
	e1y := spotDirX*sinHalf + spotDirY*cosOuter
	e2x := spotDirX*cosOuter + spotDirY*sinHalf
	e2y := -spotDirX*sinHalf + spotDirY*cosOuter
	x1, y1 := posX+e1x*radius, posY+e1y*radius
	x2, y2 := posX+e2x*radius, posY+e2y*radius
	if x1 < minX {
		minX = x1
	} else if x1 > maxX {
		maxX = x1
	}
	if y1 < minY {
		minY = y1
	} else if y1 > maxY {
		maxY = y1
	}
	if x2 < minX {
		minX = x2
	} else if x2 > maxX {
		maxX = x2
	}
	if y2 < minY {
		minY = y2
	} else if y2 > maxY {
		maxY = y2
	}
	if spotDirX >= cosOuter {
		maxX = posX + radius
	}
	if -spotDirX >= cosOuter {
		minX = posX - radius
	}
	if spotDirY >= cosOuter {
		maxY = posY + radius
	}
	if -spotDirY >= cosOuter {
		minY = posY - radius
	}
	return minX, minY, maxX, maxY
}

func (s *LightingSystem) appendCachedShadowLight(lightPos Vector, anchorY float64, l *Light2DComponent, intensity, falloff float64) {
	if l == nil || !l.Enabled || !l.CastShadows || l.Radius <= 0.5 || intensity <= 0.001 {
		return
	}
	radius := l.Radius
	isSpot, spotDirX, spotDirY, cosOuter, cosInner, invConeSpan := resolveSpotConeParams(l)
	cosPadOuter := -1.0
	invPadOuterMargin := 0.0
	if isSpot {
		cone := l.ConeAngle
		if cone <= 0 {
			cone = defaultLightConeAngle
		}
		halfCone := Clamp(cone, 0.05, math.Pi*2.0) * 0.5
		cosPadOuter = math.Cos(math.Min(math.Pi, halfCone+0.38))
		invPadOuterMargin = 1.0 / math.Max(0.05, cosOuter-cosPadOuter)
	}
	if l.SkipAnalyticalShadows {
		s.exportedShadowLights = append(s.exportedShadowLights, buildShadowLightInfo(
			lightPos, l, intensity, falloff, isSpot, spotDirX, spotDirY, cosOuter,
		))
		return
	}
	invRadius := 1.0 / radius
	aabbMinX, aabbMinY, aabbMaxX, aabbMaxY := computeShadowLightAABB(
		lightPos.X, lightPos.Y, radius, isSpot, spotDirX, spotDirY, cosOuter,
	)

	occStart := len(s.lightOccIndices)
	var sectorMask [lightSectorCount][lightSectorMaskWords]uint64
	const aabbEps = 1e-4
	ltMinX, ltMinY := aabbMinX-aabbEps, aabbMinY-aabbEps
	ltMaxX, ltMaxY := aabbMaxX+aabbEps, aabbMaxY+aabbEps
	for i := range s.occludersBuf {
		occ := &s.occludersBuf[i]
		if l.HasIgnoreEntity && occ.entity == l.IgnoreEntity {
			continue
		}
		if occ.maxElevation > 0 && l.Elevation >= occ.maxElevation {
			continue
		}
		bMax := radius
		if occ.shadowLength > 0 && occ.shadowLength < bMax {
			bMax = occ.shadowLength
		}
		pad := occ.shadowPadBase + bMax*groundOccPenSlope
		if occ.maxX+pad < ltMinX || occ.minX-pad > ltMaxX || occ.maxY+pad < ltMinY || occ.minY-pad > ltMaxY {
			continue
		}
		toX := occ.cx - lightPos.X
		toY := occ.cy - lightPos.Y
		distSq := toX*toX + toY*toY
		br := occ.radius + pad
		centerDist := 0.0
		if isSpot {
			if distSq > br*br {
				centerDist = math.Sqrt(distSq)
				cosT := (toX*spotDirX + toY*spotDirY) / centerDist
				if cosT < cosOuter {
					sinA := br / centerDist
					cosA := math.Sqrt(math.Max(0.0, 1.0-sinA*sinA))
					if cosT < cosA {
						sinT := math.Sqrt(math.Max(0.0, 1.0-cosT*cosT))
						if cosT*cosA+sinT*sinA < cosOuter-1e-9 {
							continue
						}
					}
				}
			}
		}
		k := len(s.lightOccIndices) - occStart
		s.lightOccIndices = append(s.lightOccIndices, i)
		if k < maxSectorMaskOccs {
			word := k >> 6
			bit := uint64(1) << uint(k&63)
			if distSq <= br*br {
				for sec := 0; sec < lightSectorCount; sec++ {
					sectorMask[sec][word] |= bit
				}
			} else {
				if centerDist == 0 {
					centerDist = math.Sqrt(distSq)
				}
				centerAng := math.Atan2(toY, toX)
				halfSpan := math.Asin(math.Min(1.0, br/centerDist)) + 1e-3
				if halfSpan >= math.Pi {
					for sec := 0; sec < lightSectorCount; sec++ {
						sectorMask[sec][word] |= bit
					}
				} else {
					s0 := int(math.Floor((centerAng - halfSpan) * invLightSectorRad))
					s1 := int(math.Floor((centerAng + halfSpan) * invLightSectorRad))
					if s1-s0 >= lightSectorCount-1 {
						for sec := 0; sec < lightSectorCount; sec++ {
							sectorMask[sec][word] |= bit
						}
					} else {
						for sec := s0; sec <= s1; sec++ {
							sectorMask[sec&(lightSectorCount-1)][word] |= bit
						}
					}
				}
			}
		}
	}
	occCount := len(s.lightOccIndices) - occStart
	useSectorMask := occCount > 0 && occCount <= maxSectorMaskOccs
	var sectorWordCount uint8
	if useSectorMask {
		sectorWordCount = uint8((occCount + 63) >> 6)
	} else {
		sectorMask = [lightSectorCount][lightSectorMaskWords]uint64{}
	}

	var falloffExp float64
	if falloff > 1.05 {
		falloffExp = math.Min(falloff*0.75, 2.2)
	}

	s.frameShadowLights = append(s.frameShadowLights, cachedShadowLight{
		posX:              lightPos.X,
		posY:              lightPos.Y,
		anchorY:           anchorY,
		aabbMinX:          aabbMinX,
		aabbMinY:          aabbMinY,
		aabbMaxX:          aabbMaxX,
		aabbMaxY:          aabbMaxY,
		radius:            radius,
		invRadius:         invRadius,
		radiusSq:          radius * radius,
		intensity:         intensity,
		falloff:           falloff,
		falloffExp:        falloffExp,
		elevation:         l.Elevation,
		isSpot:            isSpot,
		ySorted:           l.YSorted,
		spotDirX:          spotDirX,
		spotDirY:          spotDirY,
		cosOuter:          cosOuter,
		cosPadOuter:       cosPadOuter,
		invPadOuterMargin: invPadOuterMargin,
		cosInner:          cosInner,
		invConeSpan:       invConeSpan,
		hasIgnoreEntity: l.HasIgnoreEntity,
		ignoreEntity:    l.IgnoreEntity,
		occStart:        occStart,
		occCount:        occCount,
		sectorMask:      sectorMask,
		sectorWordCount: sectorWordCount,
		useSectorMask:   useSectorMask,
	})
	s.exportedShadowLights = append(s.exportedShadowLights, buildShadowLightInfo(
		lightPos, l, intensity, falloff, isSpot, spotDirX, spotDirY, cosOuter,
	))
}

func (s *LightingSystem) collectFrameShadowLights(cam *ActiveCamera) {
	s.frameShadowLights = s.frameShadowLights[:0]
	s.exportedShadowLights = s.exportedShadowLights[:0]
	s.lightOccIndices = s.lightOccIndices[:0]
	if s.lightFilter == nil {
		return
	}
	useCull := cam != nil && cam.HasCamera
	chunks := s.lightFilter.Chunks()
	for chunks.Next() {
		transforms, lights := chunks.Get()
		for i := range lights {
			l := &lights[i]
			if !l.Enabled || !l.CastShadows || l.Radius <= 0.5 || l.Intensity <= 0.001 {
				continue
			}
			t := &transforms[i]
			lightPos := V(t.Position.X+l.Offset.X, t.Position.Y+l.Offset.Y)
			if useCull && !cam.IsPointVisible(lightPos, l.Radius+16.0) {
				continue
			}
			intensity, falloff := resolveLightIntensityAndFalloff(l, s.elapsed)
			lightAnchorY := math.Max(lightPos.Y, s.resolveEntitySortY(l.IgnoreEntity, t.Position.Y))
			s.appendCachedShadowLight(lightPos, lightAnchorY, l, intensity, falloff)
		}
	}
}

// CollectFrameShadowLights gathers all enabled, visible shadow-casting 2D lights into
// a pre-allocated slice (zero heap allocations after warmup) so ShadowRenderSystem can align
// projected shadows with live point/spot lights even before LightingSystem draws.
func (s *LightingSystem) CollectFrameShadowLights(w *teishoku.World, cam *ActiveCamera) []ShadowLightInfo {
	if s == nil || !s.enabled {
		return nil
	}
	if !s.initialized && w != nil {
		s.Initialize(w)
	}
	s.exportedShadowLights = s.exportedShadowLights[:0]
	if s.lightFilter == nil {
		return s.exportedShadowLights
	}
	if cam == nil {
		cam = s.camHandle.Get()
		if cam == nil && w != nil {
			if c := GetActiveCamera(w); c != nil {
				s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
				cam = c
			}
		}
	}
	useCull := cam != nil && cam.HasCamera
	chunks := s.lightFilter.Chunks()
	for chunks.Next() {
		transforms, lights := chunks.Get()
		for i := range lights {
			l := &lights[i]
			if !l.Enabled || !l.CastShadows || l.Radius <= 0.5 || l.Intensity <= 0.001 {
				continue
			}
			t := &transforms[i]
			lightPos := V(t.Position.X+l.Offset.X, t.Position.Y+l.Offset.Y)
			if useCull && !cam.IsPointVisible(lightPos, l.Radius+16.0) {
				continue
			}
			intensity, falloff := resolveLightIntensityAndFalloff(l, s.elapsed)
			if intensity <= 0.001 {
				continue
			}
			isSpot, spotDirX, spotDirY, cosOuter, _, _ := resolveSpotConeParams(l)
			s.exportedShadowLights = append(s.exportedShadowLights, buildShadowLightInfo(
				lightPos, l, intensity, falloff, isSpot, spotDirX, spotDirY, cosOuter,
			))
		}
	}
	return s.exportedShadowLights
}

// CachedShadowLights returns the shadow-casting lights collected by the most recent
// CollectFrameShadowLights or renderLightmaps call without re-scanning ECS chunks.
func (s *LightingSystem) CachedShadowLights() []ShadowLightInfo {
	if s == nil {
		return nil
	}
	return s.exportedShadowLights
}

func (s *LightingSystem) ensureLightFrameValid(w *teishoku.World) bool {
	if s.lightFrameValid {
		return true
	}
	if w == nil {
		return false
	}
	if !s.initialized {
		s.Initialize(w)
	}
	cam := s.camHandle.Get()
	if cam == nil {
		if c := GetActiveCamera(w); c != nil {
			s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
			cam = c
		}
	}
	ambient, daylight := s.resolveAmbientAndDaylight(w, cam)
	s.frameAmbientLum = ambientLuminanceFloor(ambient)
	s.frameDaylightFactor = daylight
	s.collectOccluders(cam)
	s.collectFrameShadowLights(cam)
	s.lightFrameValid = true
	return true
}

// ActiveShadowLightBounds appends the tight world-space AABB of each active shadow-casting
// light for the current frame into dst[:0] with zero heap allocations.
func (s *LightingSystem) ActiveShadowLightBounds(w *teishoku.World, dst []ShadowLightBounds) []ShadowLightBounds {
	dst = dst[:0]
	if s == nil || !s.enabled {
		return dst
	}
	if !s.ensureLightFrameValid(w) {
		return dst
	}
	for i := range s.frameShadowLights {
		lt := &s.frameShadowLights[i]
		dst = append(dst, ShadowLightBounds{
			MinX: lt.aabbMinX,
			MinY: lt.aabbMinY,
			MaxX: lt.aabbMaxX,
			MaxY: lt.aabbMaxY,
		})
	}
	return dst
}

// PointLightShadowFactor evaluates 2.5D ground-root point/spot shadow occlusion at ground position
// (rx, ry), tracing the 2D ground ray from each active shadow-casting light -> (rx, ry) and skipping
// ignoreEntity plus each light's IgnoreEntity. Returns 1.0 when unshadowed, or
// Clamp((ambient + sum(lit*vis)) / (ambient + sum(lit)), 0.0, 1.0) when occluded. Zero allocations.
func (s *LightingSystem) PointLightShadowFactor(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry float64) float64 {
	return s.PointLightShadowFactorAtHeight(w, ignoreEntity, rx, ry, 0.0)
}

// PointLightShadowFactorAtHeight evaluates 2.5D point/spot shadow occlusion at world position
// (rx, ry) and vertical height receiverHeight (in world pixels), tracing the 2D ground ray from
// each active shadow-casting light -> (rx, ry) and skipping ignoreEntity plus each light's
// IgnoreEntity. When receiverHeight > 0, occluders with Height > 0 and Height < receiverHeight
// are skipped; occluders with Height == 0 remain unbounded and always occlude. Zero allocations.
func (s *LightingSystem) PointLightShadowFactorAtHeight(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry, receiverHeight float64) float64 {
	return s.pointLightShadowFactorAtHeight(w, ignoreEntity, rx, ry, receiverHeight, false)
}

// PointLightShadowFactorForCanopy evaluates 2.5D ground-root point/spot shadow occlusion
// for canopy or tall foreground sprites. When YSortedFullCanopyOcclusion is active,
// YSorted lights whose Y-sort anchor sits behind the sprite (ry > anchorY) are skipped
// because those sprites are already 100% carved out of the light's objectLightmapBuf,
// preventing double-darkening. Zero allocations.
func (s *LightingSystem) PointLightShadowFactorForCanopy(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry float64) float64 {
	return s.pointLightShadowFactorAtHeight(w, ignoreEntity, rx, ry, 0.0, true)
}

// pointLightShadowFactorForSprite evaluates 2.5D point/spot shadow occlusion for a sprite
// entity, automatically routing CanopyOccluder sprites through PointLightShadowFactorForCanopy
// so carved foreground tall stones/gates/props never double-darken. Zero allocations.
func (s *LightingSystem) pointLightShadowFactorForSprite(w *teishoku.World, entity teishoku.Entity, rx, ry float64) float64 {
	if s == nil || !s.enabled {
		return 1.0
	}
	if w != nil && !s.initialized {
		s.Initialize(w)
	}
	if s.occAccess != nil && entity != (teishoku.Entity{}) {
		if occ := s.occAccess.Get(entity); occ != nil && occ.Enabled && occ.CanopyOccluder {
			return s.PointLightShadowFactorForCanopy(w, entity, rx, ry)
		}
	}
	return s.PointLightShadowFactor(w, entity, rx, ry)
}

func (s *LightingSystem) pointLightShadowFactorAtHeight(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry, receiverHeight float64, forCanopy bool) float64 {
	if s == nil || !s.enabled {
		return 1.0
	}
	if !s.ensureLightFrameValid(w) {
		return 1.0
	}

	if len(s.frameShadowLights) == 0 {
		return 1.0
	}

	daylight := Clamp(s.frameDaylightFactor, 0.0, 1.0)
	spotDayScale := smoothstep01((0.72 - daylight) / 0.52)

	const aabbEps = 1e-4
	var totalLit, visibleLit float64
	for li := range s.frameShadowLights {
		lt := &s.frameShadowLights[li]
		if lt.isSpot && spotDayScale <= 0.001 {
			continue
		}
		if forCanopy && s.ySortedFullCanopyOcclusion && lt.ySorted && ry > lt.anchorY {
			continue
		}
		if rx < lt.aabbMinX-aabbEps || rx > lt.aabbMaxX+aabbEps || ry < lt.aabbMinY-aabbEps || ry > lt.aabbMaxY+aabbEps {
			continue
		}
		ldx := rx - lt.posX
		ldy := ry - lt.posY
		distSq := ldx*ldx + ldy*ldy
		if distSq >= lt.radiusSq {
			continue
		}
		dist := math.Sqrt(distSq)
		u := 1.0 - dist*lt.invRadius
		if u <= 0 {
			continue
		}
		coneW := 1.0
		if lt.isSpot && dist > 1e-4 {
			invDist := 1.0 / dist
			cosTheta := (ldx*lt.spotDirX + ldy*lt.spotDirY) * invDist
			if cosTheta <= lt.cosOuter {
				continue
			}
			t := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
			coneW = t * t * (3.0 - 2.0*t)
		}
		att := u * u * (3.0 - 2.0*u)
		if exp := lt.falloffExp; exp > 0 {
			if exp == 1.5 {
				att = att * math.Sqrt(att)
			} else if exp == 2.0 {
				att = att * att
			} else if exp != 1.0 {
				att = math.Pow(att, exp)
			}
		}
		lit := lt.intensity * att * coneW
		if lt.isSpot {
			lit *= spotDayScale
		}
		if lit <= 0.001 {
			continue
		}
		vis := 1.0
		if lt.occCount > 0 {
			vis = s.evalGroundRayVisibility(lt, ignoreEntity, rx, ry, ldx, ldy, dist, receiverHeight)
		}
		totalLit += lit
		visibleLit += lit * vis
	}
	if totalLit <= 0.001 {
		return 1.0
	}
	ambLum := s.frameAmbientLum
	return Clamp((ambLum+visibleLit)/(ambLum+totalLit), s.minPointShadowFactor, 1.0)
}

// DirectionalBacklightFactor evaluates opt-in 2.5D directional backlighting shade at
// world position (rx, ry). When an active point or spotlight sits behind (above, dy < 0)
// the receiver, returns a soft darkening multiplier scaled by time-of-day daylight and
// ambient fill; returns 1.0 when disabled (default), unlit, side-lit, or front-lit.
// Lights whose IgnoreEntity matches ignoreEntity are skipped so a character's own
// flashlight never back-lights itself. Zero allocations.
func (s *LightingSystem) DirectionalBacklightFactor(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry float64) float64 {
	return s.directionalBacklightFactor(w, ignoreEntity, rx, ry, false)
}

// DirectionalBacklightFactorForCanopy evaluates directional backlighting shade for
// canopy sprites. YSorted lights whose Y-sort anchor sits behind the canopy
// (ry > anchorY) are skipped whenever canopy occlusion (canopyMaskDrawers or canopy
// occluders) is active so carved foreground trees stay at readable ambient and are
// never double-darkened. Zero allocations.
func (s *LightingSystem) DirectionalBacklightFactorForCanopy(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry float64) float64 {
	return s.directionalBacklightFactor(w, ignoreEntity, rx, ry, true)
}

// directionalBacklightFactorForSprite evaluates directional backlighting for a sprite entity,
// automatically routing CanopyOccluder sprites through DirectionalBacklightFactorForCanopy so
// carved foreground tall stones/gates/props never double-darken below ambient.
func (s *LightingSystem) directionalBacklightFactorForSprite(w *teishoku.World, entity teishoku.Entity, rx, ry float64) float64 {
	if s == nil || !s.enabled || s.backlightStrength <= 0.001 {
		return 1.0
	}
	if w != nil && !s.initialized {
		s.Initialize(w)
	}
	if s.occAccess != nil && entity != (teishoku.Entity{}) {
		if occ := s.occAccess.Get(entity); occ != nil && occ.Enabled && occ.CanopyOccluder {
			return s.DirectionalBacklightFactorForCanopy(w, entity, rx, ry)
		}
	}
	return s.DirectionalBacklightFactor(w, entity, rx, ry)
}

func (s *LightingSystem) directionalBacklightFactor(w *teishoku.World, ignoreEntity teishoku.Entity, rx, ry float64, forCanopy bool) float64 {
	if s == nil || !s.enabled || s.backlightStrength <= 0.001 {
		return 1.0
	}
	if !s.ensureLightFrameValid(w) || len(s.frameShadowLights) == 0 {
		return 1.0
	}

	daylight := Clamp(s.frameDaylightFactor, 0.0, 1.0)
	pointTodScale := 1.0 - daylight*0.60
	spotTodScale := smoothstep01((0.72 - daylight) / 0.52)
	baseStrength := Clamp(s.backlightStrength, 0.0, 0.65)
	maxDropPoint := baseStrength * pointTodScale
	maxDropSpot := baseStrength * spotTodScale
	maxDropClamp := math.Max(maxDropPoint, maxDropSpot)
	if maxDropClamp <= 0.001 {
		return 1.0
	}

	const aabbEps = 1e-4
	var zeroEnt teishoku.Entity
	hasIgnoreArg := ignoreEntity != zeroEnt
	skipYSortedCanopy := forCanopy && (len(s.canopyMaskDrawers) > 0 || s.hasCanopyOccluders)
	var totalLit, visibleLit float64
	for li := range s.frameShadowLights {
		lt := &s.frameShadowLights[li]
		if lt.isSpot && maxDropSpot <= 0.001 {
			continue
		}
		if hasIgnoreArg && lt.hasIgnoreEntity && lt.ignoreEntity == ignoreEntity {
			continue
		}
		if lt.isSpot {
			// Use full radial AABB for spotlights so entities inside the padded outer cone
			// (cosPadOuter .. cosOuter) are not rejected by the tighter cosOuter AABB.
			if rx < lt.posX-lt.radius-aabbEps || rx > lt.posX+lt.radius+aabbEps || ry < lt.posY-lt.radius-aabbEps || ry > lt.posY+lt.radius+aabbEps {
				continue
			}
		} else if rx < lt.aabbMinX-aabbEps || rx > lt.aabbMaxX+aabbEps || ry < lt.aabbMinY-aabbEps || ry > lt.aabbMaxY+aabbEps {
			continue
		}
		dx := lt.posX - rx
		dy := lt.posY - ry
		dyAnchor := lt.anchorY - ry
		if skipYSortedCanopy && lt.ySorted && ry > lt.anchorY {
			continue
		}
		distSq := dx*dx + dy*dy
		if distSq >= lt.radiusSq {
			continue
		}
		dist := math.Sqrt(distSq)
		if dist <= 1e-4 {
			continue
		}
		u := 1.0 - dist*lt.invRadius
		if u <= 0 {
			continue
		}
		coneW := 1.0
		aimAlign := 1.0
		if lt.isSpot {
			invDist := 1.0 / dist
			cosTheta := (-dx*lt.spotDirX - dy*lt.spotDirY) * invDist
			if cosTheta <= lt.cosPadOuter {
				continue
			}
			if cosTheta >= lt.cosOuter {
				coneW = 1.0
			} else {
				tp := Clamp((cosTheta-lt.cosPadOuter)*lt.invPadOuterMargin, 0.0, 1.0)
				coneW = tp * tp * (3.0 - 2.0*tp)
			}
			ta := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
			aimAlign = ta * ta * (3.0 - 2.0*ta)
		}
		att := u * u * (3.0 - 2.0*u)
		if exp := lt.falloffExp; exp > 0 {
			if exp == 1.5 {
				att = att * math.Sqrt(att)
			} else if exp == 2.0 {
				att = att * att
			} else if exp != 1.0 {
				att = math.Pow(att, exp)
			}
		}
		lit := lt.intensity * att * coneW
		if lt.isSpot {
			lit *= spotTodScale
		}
		if lit <= 0.001 {
			continue
		}
		vis := 1.0
		if lt.isSpot {
			spanY := Clamp(44.0+dist*0.20, 44.0, 96.0)
			tBack := Clamp(1.0-dyAnchor/spanY, 0.0, 1.0)
			backW := tBack * tBack * (3.0 - 2.0*tBack)
			aimDim := (1.0 - aimAlign) * 0.38
			shadeW := math.Max(backW, aimDim)
			if shadeW > 0 {
				vis = 1.0 - shadeW*maxDropSpot
			}
		} else if dyAnchor < 0 {
			sinY := dyAnchor / dist
			tBack := Clamp(-sinY/0.55, 0.0, 1.0)
			backW := tBack * tBack * (3.0 - 2.0*tBack)
			vis = 1.0 - backW*maxDropPoint
		}
		totalLit += lit
		visibleLit += lit * vis
	}
	if totalLit <= 0.001 {
		return 1.0
	}
	effAmb := math.Max(0.12, math.Min(s.frameAmbientLum, 0.35+daylight*0.55))
	return Clamp((effAmb+visibleLit)/(effAmb+totalLit), 1.0-maxDropClamp, 1.0)
}

func (s *LightingSystem) evalGroundRayVisibility(
	lt *cachedShadowLight,
	ignoreEntity teishoku.Entity,
	rx, ry, ldx, ldy, dist, minOccluderHeight float64,
) float64 {
	if dist <= 1e-4 || lt.occCount == 0 {
		return 1.0
	}
	invDist := 1.0 / dist
	ux := ldx * invDist
	uy := ldy * invDist
	var zeroEnt teishoku.Entity
	hasIgnoreArg := ignoreEntity != zeroEnt

	rayMinX, rayMaxX := lt.posX, rx
	if rayMaxX < rayMinX {
		rayMinX, rayMaxX = rayMaxX, rayMinX
	}
	rayMinY, rayMaxY := lt.posY, ry
	if rayMaxY < rayMinY {
		rayMinY, rayMaxY = rayMaxY, rayMinY
	}

	vis := 1.0
	var words *[lightSectorMaskWords]uint64
	var mask uint64
	var wIdx uint8
	wc := lt.sectorWordCount
	var occIndices []int
	base := lt.occStart
	if lt.useSectorMask {
		words = &lt.sectorMask[lightSector32(ux, uy)]
		var orAll uint64
		for i := uint8(0); i < wc; i++ {
			orAll |= words[i]
		}
		if orAll == 0 {
			return 1.0
		}
		mask = words[0]
	} else {
		occIndices = s.lightOccIndices[base : base+lt.occCount]
	}
	idx := 0
	for {
		var occIdx int
		if lt.useSectorMask {
			for mask == 0 {
				wIdx++
				if wIdx >= wc {
					return vis
				}
				mask = words[wIdx]
			}
			k := (int(wIdx) << 6) + bits.TrailingZeros64(mask)
			mask &= mask - 1
			occIdx = s.lightOccIndices[base+k]
		} else {
			if idx >= len(occIndices) {
				break
			}
			occIdx = occIndices[idx]
			idx++
		}
		occ := &s.occludersBuf[occIdx]
		if hasIgnoreArg && occ.entity == ignoreEntity {
			continue
		}
		if minOccluderHeight > 0 && occ.height > 0 && occ.height < minOccluderHeight {
			continue
		}
		bMax := dist
		if occ.shadowLength > 0 && occ.shadowLength < bMax {
			bMax = occ.shadowLength
		}
		pad := occ.shadowPadBase + bMax*groundOccPenSlope
		if occ.maxX+pad < rayMinX || occ.minX-pad > rayMaxX || occ.maxY+pad < rayMinY || occ.minY-pad > rayMaxY {
			continue
		}

		localVis := 1.0
		switch occ.shape {
		case OccluderCircle:
			ox := occ.cx - lt.posX
			oy := occ.cy - lt.posY
			proj := ox*ux + oy*uy
			if proj <= 0 || proj >= dist {
				continue
			}
			behindDist := dist - proj
			if occ.shadowLength > 0 && behindDist >= occ.shadowLength {
				continue
			}
			perp := math.Abs(ox*uy - oy*ux)
			localVis = evalGroundOccBlock(perp, occ.radius, behindDist, occ.shadowLength, occ.opacity)

		case OccluderPolygon:
			n := occ.polyCount
			if n < 2 {
				continue
			}
			verts := s.polyVertsBuf[occ.polyStart : occ.polyStart+n]
			rayPos, ok := resolvePolygonLightOrigin(verts, occ.area2, V(lt.posX, lt.posY), lt.ySorted, lt.anchorY)
			if !ok {
				continue
			}
			rayUX, rayUY, rayDist := ux, uy, dist
			if rayPos.Y != lt.posY {
				adx := rx - rayPos.X
				ady := ry - rayPos.Y
				rayDist = math.Hypot(adx, ady)
				if rayDist <= 1e-4 {
					continue
				}
				rayUX = adx / rayDist
				rayUY = ady / rayDist
			}
			for j := 0; j < n; j++ {
				a := verts[j]
				b := verts[(j+1)%n]
				segVis := evalGroundRaySegmentVis(
					rayPos.X, rayPos.Y, rayUX, rayUY, rayDist,
					a.X, a.Y, b.X, b.Y, 0, 0,
					occ.shadowLength, occ.opacity,
				)
				if segVis < localVis {
					localVis = segVis
				}
			}

		case OccluderChain:
			n := occ.chainCount
			if n < 2 {
				continue
			}
			pts := s.chainVertsBuf[occ.chainStart : occ.chainStart+n]
			radii := s.chainRadiiBuf[occ.chainStart : occ.chainStart+n]
			blocks := s.chainBlocksBuf[occ.chainBlockStart : occ.chainBlockStart+occ.chainBlockCount]
			for bi := range blocks {
				blk := &blocks[bi]
				blkPad := blk.shadowPadBase + bMax*groundOccPenSlope
				if blk.maxX+blkPad < rayMinX || blk.minX-blkPad > rayMaxX || blk.maxY+blkPad < rayMinY || blk.minY-blkPad > rayMaxY {
					continue
				}
				for k := blk.segStart; k < blk.segEnd; k++ {
					a := pts[k]
					b := pts[k+1]
					segVis := evalGroundRaySegmentVis(
						lt.posX, lt.posY, ux, uy, dist,
						a.X, a.Y, b.X, b.Y, radii[k], radii[k+1],
						occ.shadowLength, occ.opacity,
					)
					if segVis < localVis {
						localVis = segVis
					}
				}
			}
		}

		vis *= localVis
		if vis <= 0.01 {
			return 0.0
		}
	}
	return vis
}

func evalGroundRaySegmentVis(
	lx, ly, ux, uy, dist float64,
	ax, ay, bx, by, ra, rb float64,
	shadowLength, opacity float64,
) float64 {
	d0x := ax - lx
	d0y := ay - ly
	segX := bx - ax
	segY := by - ay

	proj0 := d0x*ux + d0y*uy
	segProj := segX*ux + segY*uy
	sMin, sMax := 0.0, 1.0
	if math.Abs(segProj) < 1e-9 {
		if proj0 <= 0 || proj0 >= dist {
			return 1.0
		}
	} else if segProj > 0 {
		if proj0+segProj <= 0 || proj0 >= dist {
			return 1.0
		}
		if sLow := -proj0 / segProj; sLow > sMin {
			sMin = sLow
		}
		if sHigh := (dist - proj0) / segProj; sHigh < sMax {
			sMax = sHigh
		}
		if sMin >= sMax {
			return 1.0
		}
	} else {
		if proj0 <= 0 || proj0+segProj >= dist {
			return 1.0
		}
		if sLow := (dist - proj0) / segProj; sLow > sMin {
			sMin = sLow
		}
		if sHigh := -proj0 / segProj; sHigh < sMax {
			sMax = sHigh
		}
		if sMin >= sMax {
			return 1.0
		}
	}

	perp0 := d0x*uy - d0y*ux
	segPerp := segX*uy - segY*ux
	var sBest float64
	if math.Abs(segPerp) > 1e-9 {
		sBest = Clamp(-perp0/segPerp, sMin, sMax)
	} else {
		rMin := ra + sMin*(rb-ra)
		rMax := ra + sMax*(rb-ra)
		if rMin >= rMax {
			sBest = sMin
		} else {
			sBest = sMax
		}
	}

	proj := proj0 + sBest*segProj
	if proj <= 0 || proj >= dist {
		return 1.0
	}
	behindDist := dist - proj
	if shadowLength > 0 && behindDist >= shadowLength {
		return 1.0
	}
	occR := ra + sBest*(rb-ra)
	perp := math.Abs(perp0 + sBest*segPerp)
	return evalGroundOccBlock(perp, occR, behindDist, shadowLength, opacity)
}

func evalGroundOccBlock(perp, occR, behindDist, shadowLength, opacity float64) float64 {
	effR := occR * 1.28
	var penMargin float64
	if occR > 0.5 {
		penMargin = effR*0.38 + behindDist*0.09
	} else {
		effR = 0.0
		penMargin = 2.5 + behindDist*0.06
	}
	if perp >= effR+penMargin {
		return 1.0
	}
	edgeFactor := 1.0
	if effR > 0 && perp > effR*0.85 && penMargin > 1e-6 {
		span := effR*0.15 + penMargin
		t := Clamp((perp-effR*0.85)/span, 0.0, 1.0)
		edgeFactor = 1.0 - t*t*(3.0-2.0*t)
	} else if effR == 0 && perp > 0 && penMargin > 1e-6 {
		t := Clamp(perp/penMargin, 0.0, 1.0)
		edgeFactor = 1.0 - t*t*(3.0-2.0*t)
	}
	lenFactor := 1.0
	if shadowLength > 0 {
		uLen := Clamp(behindDist/shadowLength, 0.0, 1.0)
		if uLen <= shadowBand1Frac {
			lenFactor = 1.0 - (uLen/shadowBand1Frac)*(1.0-shadowBand1Alpha)
		} else if uLen <= shadowBand2Frac {
			t := (uLen - shadowBand1Frac) / (shadowBand2Frac - shadowBand1Frac)
			lenFactor = shadowBand1Alpha + (shadowBand2Alpha-shadowBand1Alpha)*t
		} else {
			lenFactor = shadowBand2Alpha * (1.0 - (uLen-shadowBand2Frac)/(1.0-shadowBand2Frac))
		}
	}
	return 1.0 - Clamp(opacity*edgeFactor*lenFactor, 0.0, 1.0)
}

func appendCircleFiniteShadowMesh(
	dstVerts *[]ebiten.Vertex,
	dstInds *[]uint16,
	fx, fy, umx, umy, rx, ry *[circleShadowArcSteps + 1]float64,
	vfx, vfy, vux, vuy *[circleShadowArcSteps + 1]float32,
	p1rx, p1ry, p2rx, p2ry float64,
	lightPos Vector,
	reachLen float64,
	lm *lightmapTransform,
	rgb, op float32,
) {
	const (
		arcPts    = circleShadowArcSteps + 1
		last      = arcPts - 1
		halfSteps = circleShadowArcSteps / 2
		fOff      = 0
		uOff      = arcPts
		b1Off     = arcPts * 2
		b2Off     = arcPts * 3
		eOff      = arcPts * 4
	)

	var b1wx, b1wy, b2wx, b2wy, ewx, ewy [arcPts]float64
	var vb1x, vb1y, vb2x, vb2y, vex, vey [arcPts]float32
	var rayLen0, rayLenLast float64
	for k := 0; k < arcPts; k++ {
		dRim := math.Hypot(umx[k]-lightPos.X, umy[k]-lightPos.Y)
		effLen := reachLen
		if effLen < dRim+1.0 {
			effLen = dRim + 1.0
		}
		ex := lightPos.X + rx[k]*effLen
		ey := lightPos.Y + ry[k]*effLen
		ewx[k], ewy[k] = ex, ey
		if k == 0 {
			rayLen0 = math.Hypot(ex-umx[0], ey-umy[0])
		} else if k == last {
			rayLenLast = math.Hypot(ex-umx[last], ey-umy[last])
		}
		b1x := umx[k] + (ex-umx[k])*shadowBand1Frac
		b1y := umy[k] + (ey-umy[k])*shadowBand1Frac
		b2x := umx[k] + (ex-umx[k])*shadowBand2Frac
		b2y := umy[k] + (ey-umy[k])*shadowBand2Frac
		b1wx[k], b1wy[k] = b1x, b1y
		b2wx[k], b2wy[k] = b2x, b2y
		vb1x[k], vb1y[k] = lm.worldToLightmap(b1x, b1y)
		vb2x[k], vb2y[k] = lm.worldToLightmap(b2x, b2y)
		vex[k], vey[k] = lm.worldToLightmap(ex, ey)
	}

	b1Op := op * shadowBand1Alpha
	b2Op := op * shadowBand2Alpha
	m0Op := op * shadowMidPenAlpha
	m1Op := b1Op * shadowMidPenAlpha
	m2Op := b2Op * shadowMidPenAlpha

	base := uint16(len(*dstVerts))
	// Layout: [0..4]=F (0), [5..9]=U (op), [10..14]=B1 (b1Op), [15..19]=B2 (b2Op), [20..24]=E (0),
	//         [25..31]=left wing (M0, M1, M2, ME, P1, P2, PE),
	//         [32..38]=right wing (M0, M1, M2, ME, P1, P2, PE).
	for k := 0; k < arcPts; k++ {
		*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vfx[k], DstY: vfy[k], ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0})
	}
	for k := 0; k < arcPts; k++ {
		*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vux[k], DstY: vuy[k], ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: op})
	}
	for k := 0; k < arcPts; k++ {
		*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vb1x[k], DstY: vb1y[k], ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: b1Op})
	}
	for k := 0; k < arcPts; k++ {
		*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vb2x[k], DstY: vb2y[k], ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: b2Op})
	}
	for k := 0; k < arcPts; k++ {
		*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vex[k], DstY: vey[k], ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0})
	}

	sideIdx := [2]int{0, last}
	prx := [2]float64{p1rx, p2rx}
	pry := [2]float64{p1ry, p2ry}
	rLen := [2]float64{rayLen0, rayLenLast}
	for s := 0; s < 2; s++ {
		k := sideIdx[s]
		// Extrude outer penumbra directly from F[k] along pr[s] so outer edges stay laser-straight.
		px := fx[k] + prx[s]*rLen[s]
		py := fy[k] + pry[s]*rLen[s]
		p1x := fx[k] + (px-fx[k])*shadowBand1Frac
		p1y := fy[k] + (py-fy[k])*shadowBand1Frac
		p2x := fx[k] + (px-fx[k])*shadowBand2Frac
		p2y := fy[k] + (py-fy[k])*shadowBand2Frac

		m0x := umx[k] + (fx[k]-umx[k])*shadowMidPenFrac
		m0y := umy[k] + (fy[k]-umy[k])*shadowMidPenFrac
		m1x := b1wx[k] + (p1x-b1wx[k])*shadowMidPenFrac
		m1y := b1wy[k] + (p1y-b1wy[k])*shadowMidPenFrac
		m2x := b2wx[k] + (p2x-b2wx[k])*shadowMidPenFrac
		m2y := b2wy[k] + (p2y-b2wy[k])*shadowMidPenFrac
		mex := ewx[k] + (px-ewx[k])*shadowMidPenFrac
		mey := ewy[k] + (py-ewy[k])*shadowMidPenFrac

		vm0x, vm0y := lm.worldToLightmap(m0x, m0y)
		vm1x, vm1y := lm.worldToLightmap(m1x, m1y)
		vm2x, vm2y := lm.worldToLightmap(m2x, m2y)
		vmex, vmey := lm.worldToLightmap(mex, mey)
		vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
		vp2x, vp2y := lm.worldToLightmap(p2x, p2y)
		vpex, vpey := lm.worldToLightmap(px, py)

		*dstVerts = append(*dstVerts,
			ebiten.Vertex{DstX: vm0x, DstY: vm0y, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: m0Op},
			ebiten.Vertex{DstX: vm1x, DstY: vm1y, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: m1Op},
			ebiten.Vertex{DstX: vm2x, DstY: vm2y, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: m2Op},
			ebiten.Vertex{DstX: vmex, DstY: vmey, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0},
			ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0},
			ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0},
			ebiten.Vertex{DstX: vpex, DstY: vpey, ColorR: rgb, ColorG: rgb, ColorB: rgb, ColorA: 0},
		)
	}

	lBase := base + arcPts*5
	rBase := lBase + 7

	// Rounded root cap F->U split along F[0]->M0L->U[0] and F[last]->M0R->U[last] for zero T-junctions.
	for k := 0; k < circleShadowArcSteps; k++ {
		kk := uint16(k)
		if k == 0 {
			*dstInds = append(*dstInds,
				base+fOff, base+fOff+1, base+uOff+1,
				base+fOff, base+uOff+1, lBase,
				lBase, base+uOff+1, base+uOff,
			)
		} else if k < halfSteps {
			*dstInds = append(*dstInds,
				base+fOff+kk, base+fOff+kk+1, base+uOff+kk+1,
				base+fOff+kk, base+uOff+kk+1, base+uOff+kk,
			)
		} else if k == circleShadowArcSteps-1 {
			*dstInds = append(*dstInds,
				base+fOff+kk, base+fOff+kk+1, base+uOff+kk,
				base+fOff+kk+1, rBase, base+uOff+kk,
				rBase, base+uOff+kk+1, base+uOff+kk,
			)
		} else {
			*dstInds = append(*dstInds,
				base+fOff+kk, base+fOff+kk+1, base+uOff+kk,
				base+fOff+kk+1, base+uOff+kk+1, base+uOff+kk,
			)
		}
	}

	// Longitudinal core strips U->B1, B1->B2, B2->E with mirrored diagonals across the centerline.
	for k := 0; k < circleShadowArcSteps; k++ {
		kk := uint16(k)
		if k < halfSteps {
			*dstInds = append(*dstInds,
				base+uOff+kk, base+uOff+kk+1, base+b1Off+kk+1,
				base+uOff+kk, base+b1Off+kk+1, base+b1Off+kk,
				base+b1Off+kk, base+b1Off+kk+1, base+b2Off+kk+1,
				base+b1Off+kk, base+b2Off+kk+1, base+b2Off+kk,
				base+b2Off+kk, base+b2Off+kk+1, base+eOff+kk+1,
				base+b2Off+kk, base+eOff+kk+1, base+eOff+kk,
			)
		} else {
			*dstInds = append(*dstInds,
				base+uOff+kk, base+uOff+kk+1, base+b1Off+kk,
				base+uOff+kk+1, base+b1Off+kk+1, base+b1Off+kk,
				base+b1Off+kk, base+b1Off+kk+1, base+b2Off+kk,
				base+b1Off+kk+1, base+b2Off+kk+1, base+b2Off+kk,
				base+b2Off+kk, base+b2Off+kk+1, base+eOff+kk,
				base+b2Off+kk+1, base+eOff+kk+1, base+eOff+kk,
			)
		}
	}

	// Mirror-symmetric 2-band smoothstep penumbra wings along laser-straight diverging rails.
	const lastU = uint16(last)
	*dstInds = append(*dstInds,
		// Left (+p) wing inner (U/B1/B2/E -> M0/M1/M2/ME):
		base+uOff, lBase+0, lBase+1,
		base+uOff, lBase+1, base+b1Off,
		base+b1Off, lBase+1, lBase+2,
		base+b1Off, lBase+2, base+b2Off,
		base+b2Off, lBase+2, lBase+3,
		base+b2Off, lBase+3, base+eOff,
		// Left (+p) wing outer (M0/M1/M2/ME -> F/P1/P2/PE):
		lBase+0, base+fOff, lBase+4,
		lBase+0, lBase+4, lBase+1,
		lBase+1, lBase+4, lBase+5,
		lBase+1, lBase+5, lBase+2,
		lBase+2, lBase+5, lBase+6,
		lBase+2, lBase+6, lBase+3,
		// Right (-p) wing inner (exact mirror):
		base+uOff+lastU, rBase+1, rBase+0,
		base+uOff+lastU, base+b1Off+lastU, rBase+1,
		base+b1Off+lastU, rBase+2, rBase+1,
		base+b1Off+lastU, base+b2Off+lastU, rBase+2,
		base+b2Off+lastU, rBase+3, rBase+2,
		base+b2Off+lastU, base+eOff+lastU, rBase+3,
		// Right (-p) wing outer (exact mirror):
		rBase+0, rBase+4, base+fOff+lastU,
		rBase+0, rBase+1, rBase+4,
		rBase+1, rBase+5, rBase+4,
		rBase+1, rBase+2, rBase+5,
		rBase+2, rBase+6, rBase+5,
		rBase+2, rBase+3, rBase+6,
	)
}

// appendCircleShadow emits a zero-allocation, non-overlapping rounded shadow volume for a circular
// caster (used by OccluderCircle and OccluderChain end-caps/knees). The shadow root wraps around
// the object base with a convex 5-point semicircle cap (never cutting a bright notch behind the body)
// surrounded by a soft blurred 0 -> opacity feather halo that merges seamlessly into side penumbra wings.
func (s *LightingSystem) appendCircleShadow(
	dstVerts *[]ebiten.Vertex,
	dstInds *[]uint16,
	cx, cy, r float64,
	opacity, selfShadowPadding, shadowLength, shadowSoftness float64,
	basePenumbraRad float64,
	lightPos Vector,
	lightRadius, extrudeLen float64,
	lm *lightmapTransform,
	isSpot bool,
	spotDir Vector,
	cosOuterCone, cosInnerCone float64,
	buildDaylight bool,
	dayBaseStrength float64,
) {
	if r <= 0.5 {
		return
	}
	dx := cx - lightPos.X
	dy := cy - lightPos.Y
	dist := math.Hypot(dx, dy)
	if dist <= r*0.5 || dist >= lightRadius+r {
		return
	}

	const arcPts = circleShadowArcSteps + 1
	const finiteVerts = arcPts*5 + 14
	const infiniteVerts = arcPts*3 + 6
	finiteShadow := shadowLength > 0
	neededVerts := infiniteVerts
	if finiteShadow {
		neededVerts = finiteVerts
	}
	if len(*dstVerts)+neededVerts > maxLightingShadowVerts {
		return
	}

	invDist := 1.0 / dist
	ux := dx * invDist
	uy := dy * invDist
	px := -uy
	py := ux

	soft := resolveOccluderSoftness(shadowSoftness)
	pad := selfShadowPadding * r
	// Convex half-circle root cap extending smoothly beneath the object base (toward light along -ux)
	// so the shadow hugs the trunk/boulder naturally with zero bright concave cutout gap, surrounded
	// by a generous blurred feather rim tapering smoothly to alpha 0.
	capBulge, rootFeather, sideFeather := circleShadowRootMetrics(r, soft, dist, pad, shadowLength, finiteShadow)

	var fx, fy [arcPts]float64
	var umx, umy [arcPts]float64
	var rx, ry [arcPts]float64
	var vfx, vfy [arcPts]float32
	var vux, vuy [arcPts]float32

	rOuter := r + sideFeather
	for k := 0; k < arcPts; k++ {
		sA := circleArcSin[k]
		cA := circleArcCos[k]
		umx[k] = cx + px*(r*sA) + ux*(pad-capBulge*cA)
		umy[k] = cy + py*(r*sA) + uy*(pad-capBulge*cA)
		fx[k] = cx + px*(rOuter*sA) + ux*(pad-(capBulge+rootFeather)*cA)
		fy[k] = cy + py*(rOuter*sA) + uy*(pad-(capBulge+rootFeather)*cA)
		rx[k], ry[k] = normalize2D(umx[k]-lightPos.X, umy[k]-lightPos.Y)
		vfx[k], vfy[k] = lm.worldToLightmap(fx[k], fy[k])
		vux[k], vuy[k] = lm.worldToLightmap(umx[k], umy[k])
	}

	penAng := basePenumbraRad * soft
	sinP, cosP := math.Sincos(penAng)
	// Outward penumbra rays (+penAng on k=0/+p side, -penAng on k=4/-p side).
	p1rx := rx[0]*cosP - ry[0]*sinP
	p1ry := rx[0]*sinP + ry[0]*cosP
	p2rx := rx[arcPts-1]*cosP + ry[arcPts-1]*sinP
	p2ry := -rx[arcPts-1]*sinP + ry[arcPts-1]*cosP

	op := float32(opacity)

	if finiteShadow {
		reachLen := clampFiniteShadowReach(dist, r, shadowLength, lightRadius, extrudeLen)
		appendCircleFiniteShadowMesh(
			dstVerts, dstInds,
			&fx, &fy, &umx, &umy, &rx, &ry,
			&vfx, &vfy, &vux, &vuy,
			p1rx, p1ry, p2rx, p2ry,
			lightPos, reachLen, lm, 1, op,
		)
	} else {
		var ewx, ewy [arcPts]float64
		var vex, vey [arcPts]float32
		var rayLen0, rayLenLast float64
		for k := 0; k < arcPts; k++ {
			ex := lightPos.X + rx[k]*extrudeLen
			ey := lightPos.Y + ry[k]*extrudeLen
			ewx[k], ewy[k] = ex, ey
			if k == 0 {
				rayLen0 = math.Hypot(ex-umx[0], ey-umy[0])
			} else if k == arcPts-1 {
				rayLenLast = math.Hypot(ex-umx[arcPts-1], ey-umy[arcPts-1])
			}
			vex[k], vey[k] = lm.worldToLightmap(ex, ey)
		}
		p1x := fx[0] + p1rx*rayLen0
		p1y := fy[0] + p1ry*rayLen0
		p2x := fx[arcPts-1] + p2rx*rayLenLast
		p2y := fy[arcPts-1] + p2ry*rayLenLast
		vp1x, vp1y := lm.worldToLightmap(p1x, p1y)
		vp2x, vp2y := lm.worldToLightmap(p2x, p2y)

		vm0lx, vm0ly := lm.worldToLightmap(umx[0]+(fx[0]-umx[0])*shadowMidPenFrac, umy[0]+(fy[0]-umy[0])*shadowMidPenFrac)
		vmelx, vmely := lm.worldToLightmap(ewx[0]+(p1x-ewx[0])*shadowMidPenFrac, ewy[0]+(p1y-ewy[0])*shadowMidPenFrac)
		vm0rx, vm0ry := lm.worldToLightmap(umx[arcPts-1]+(fx[arcPts-1]-umx[arcPts-1])*shadowMidPenFrac, umy[arcPts-1]+(fy[arcPts-1]-umy[arcPts-1])*shadowMidPenFrac)
		vmerx, vmery := lm.worldToLightmap(ewx[arcPts-1]+(p2x-ewx[arcPts-1])*shadowMidPenFrac, ewy[arcPts-1]+(p2y-ewy[arcPts-1])*shadowMidPenFrac)
		midPenOp := op * shadowMidPenAlpha

		base := uint16(len(*dstVerts))
		// Layout: [0..4]=F (0), [5..9]=U (op), [10..14]=E (op), [15]=P1 (0), [16]=P2 (0),
		//         [17]=M0L (midPenOp), [18]=MEL (midPenOp), [19]=M0R (midPenOp), [20]=MER (midPenOp).
		for k := 0; k < arcPts; k++ {
			*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vfx[k], DstY: vfy[k], ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0})
		}
		for k := 0; k < arcPts; k++ {
			*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vux[k], DstY: vuy[k], ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op})
		}
		for k := 0; k < arcPts; k++ {
			*dstVerts = append(*dstVerts, ebiten.Vertex{DstX: vex[k], DstY: vey[k], ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op})
		}
		*dstVerts = append(*dstVerts,
			ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			ebiten.Vertex{DstX: vm0lx, DstY: vm0ly, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midPenOp},
			ebiten.Vertex{DstX: vmelx, DstY: vmely, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midPenOp},
			ebiten.Vertex{DstX: vm0rx, DstY: vm0ry, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midPenOp},
			ebiten.Vertex{DstX: vmerx, DstY: vmery, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: midPenOp},
		)

		const (
			fOff      = 0
			uOff      = arcPts
			eOff      = arcPts * 2
			last      = uint16(arcPts - 1)
			halfSteps = circleShadowArcSteps / 2
		)
		p1Idx := base + arcPts*3
		p2Idx := p1Idx + 1
		m0lIdx := p1Idx + 2
		melIdx := p1Idx + 3
		m0rIdx := p1Idx + 4
		merIdx := p1Idx + 5

		for k := 0; k < circleShadowArcSteps; k++ {
			kk := uint16(k)
			if k == 0 {
				*dstInds = append(*dstInds,
					base+fOff, base+fOff+1, base+uOff+1,
					base+fOff, base+uOff+1, m0lIdx,
					m0lIdx, base+uOff+1, base+uOff,
					base+uOff, base+uOff+1, base+eOff+1,
					base+uOff, base+eOff+1, base+eOff,
				)
			} else if k < halfSteps {
				*dstInds = append(*dstInds,
					base+fOff+kk, base+fOff+kk+1, base+uOff+kk+1,
					base+fOff+kk, base+uOff+kk+1, base+uOff+kk,
					base+uOff+kk, base+uOff+kk+1, base+eOff+kk+1,
					base+uOff+kk, base+eOff+kk+1, base+eOff+kk,
				)
			} else if k == circleShadowArcSteps-1 {
				*dstInds = append(*dstInds,
					base+fOff+kk, base+fOff+kk+1, base+uOff+kk,
					base+fOff+kk+1, m0rIdx, base+uOff+kk,
					m0rIdx, base+uOff+kk+1, base+uOff+kk,
					base+uOff+kk, base+uOff+kk+1, base+eOff+kk,
					base+uOff+kk+1, base+eOff+kk+1, base+eOff+kk,
				)
			} else {
				*dstInds = append(*dstInds,
					base+fOff+kk, base+fOff+kk+1, base+uOff+kk,
					base+fOff+kk+1, base+uOff+kk+1, base+uOff+kk,
					base+uOff+kk, base+uOff+kk+1, base+eOff+kk,
					base+uOff+kk+1, base+eOff+kk+1, base+eOff+kk,
				)
			}
		}
		*dstInds = append(*dstInds,
			// Left (+p) 2-band smoothstep wing:
			base+uOff, m0lIdx, melIdx,
			base+uOff, melIdx, base+eOff,
			m0lIdx, base+fOff, p1Idx,
			m0lIdx, p1Idx, melIdx,
			// Right (-p) 2-band smoothstep wing (exact mirror):
			base+uOff+last, merIdx, m0rIdx,
			base+uOff+last, base+eOff+last, merIdx,
			m0rIdx, p2Idx, base+fOff+last,
			m0rIdx, merIdx, p2Idx,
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
		alpha := dayBaseStrength * opacity * coneW * distW
		if alpha > 0.004 && len(s.dayShadowVerts)+finiteVerts <= maxLightingShadowVerts {
			dayLen := math.Min(lightRadius, dist+r*4.5+lightRadius*0.35)
			if finiteShadow {
				dayLen = clampFiniteShadowReach(dist, r, shadowLength, lightRadius, dayLen)
			} else {
				dayLen = clampFiniteShadowReach(dist, r, dayLen-dist, lightRadius, dayLen)
			}
			da := float32(Clamp(alpha, 0.0, 0.75))
			appendCircleFiniteShadowMesh(
				&s.dayShadowVerts, &s.dayShadowInds,
				&fx, &fy, &umx, &umy, &rx, &ry,
				&vfx, &vfy, &vux, &vuy,
				p1rx, p1ry, p2rx, p2ry,
				lightPos, dayLen, lm, 0, da,
			)
		}
	}
}

func (s *LightingSystem) appendChainShadows(
	dstVerts *[]ebiten.Vertex,
	dstInds *[]uint16,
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
	b1Op := op * shadowBand1Alpha
	b2Op := op * shadowBand2Alpha
	finiteShadow := occ.shadowLength > 0
	soft := resolveOccluderSoftness(occ.shadowSoftness)
	featherRatio := Clamp(0.32+0.16*soft, 0.28, 0.85)

	// 1. Emit continuous, gap-free feathered-root umbra quads for every consecutive spine segment (pts[k] -> pts[k+1]).
	// Because each endpoint's soft start (pSoft), full-umbra rim (pUmbra), mid bands, and tip depend only on
	// (p, r, lightPos), consecutive quads share exact joint edges with zero gaps AND smooth feathered roots.
	for k := 0; k < n-1; k++ {
		if finiteShadow {
			if len(*dstVerts)+10 > maxLightingShadowVerts {
				return
			}
		} else if len(*dstVerts)+6 > maxLightingShadowVerts {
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
		featherA := ra * featherRatio
		featherB := rb * featherRatio
		if finiteShadow {
			maxF := occ.shadowLength * 0.42
			if featherA > maxF {
				featherA = maxF
			}
			if featherB > maxF {
				featherB = maxF
			}
		}

		// Soft zero-alpha root edge + smooth full-umbra inner rim.
		aSoftX := a.X + rAx*padA
		aSoftY := a.Y + rAy*padA
		bSoftX := b.X + rBx*padB
		bSoftY := b.Y + rBy*padB

		ax := aSoftX + rAx*featherA
		ay := aSoftY + rAy*featherA
		bx := bSoftX + rBx*featherB
		by := bSoftY + rBy*featherB

		vasx, vasy := lm.worldToLightmap(aSoftX, aSoftY)
		vbsx, vbsy := lm.worldToLightmap(bSoftX, bSoftY)
		vax, vay := lm.worldToLightmap(ax, ay)
		vbx, vby := lm.worldToLightmap(bx, by)

		if finiteShadow {
			effLenA := clampFiniteShadowReach(distA, ra, occ.shadowLength, lightRadius, extrudeLen)
			effLenB := clampFiniteShadowReach(distB, rb, occ.shadowLength, lightRadius, extrudeLen)
			if effLenA < distA+padA+featherA+1.0 {
				effLenA = distA + padA + featherA + 1.0
			}
			if effLenB < distB+padB+featherB+1.0 {
				effLenB = distB + padB + featherB + 1.0
			}
			eAx := lightPos.X + rAx*effLenA
			eAy := lightPos.Y + rAy*effLenA
			eBx := lightPos.X + rBx*effLenB
			eBy := lightPos.Y + rBy*effLenB

			b1Ax := ax + (eAx-ax)*shadowBand1Frac
			b1Ay := ay + (eAy-ay)*shadowBand1Frac
			b1Bx := bx + (eBx-bx)*shadowBand1Frac
			b1By := by + (eBy-by)*shadowBand1Frac
			b2Ax := ax + (eAx-ax)*shadowBand2Frac
			b2Ay := ay + (eAy-ay)*shadowBand2Frac
			b2Bx := bx + (eBx-bx)*shadowBand2Frac
			b2By := by + (eBy-by)*shadowBand2Frac

			vb1bx, vb1by := lm.worldToLightmap(b1Bx, b1By)
			vb1ax, vb1ay := lm.worldToLightmap(b1Ax, b1Ay)
			vb2bx, vb2by := lm.worldToLightmap(b2Bx, b2By)
			vb2ax, vb2ay := lm.worldToLightmap(b2Ax, b2Ay)
			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(*dstVerts))
			*dstVerts = append(*dstVerts,
				ebiten.Vertex{DstX: vasx, DstY: vasy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbsx, DstY: vbsy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vb1bx, DstY: vb1by, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b1Op},
				ebiten.Vertex{DstX: vb1ax, DstY: vb1ay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b1Op},
				ebiten.Vertex{DstX: vb2bx, DstY: vb2by, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b2Op},
				ebiten.Vertex{DstX: vb2ax, DstY: vb2ay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b2Op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			*dstInds = append(*dstInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
				base+5, base+4, base+6,
				base+5, base+6, base+7,
				base+7, base+6, base+8,
				base+7, base+8, base+9,
			)
		} else {
			eAx := lightPos.X + rAx*extrudeLen
			eAy := lightPos.Y + rAy*extrudeLen
			eBx := lightPos.X + rBx*extrudeLen
			eBy := lightPos.Y + rBy*extrudeLen

			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(*dstVerts))
			*dstVerts = append(*dstVerts,
				ebiten.Vertex{DstX: vasx, DstY: vasy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbsx, DstY: vbsy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
			)
			*dstInds = append(*dstInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
			)
		}

		if buildDaylight && dayBaseStrength > 0.002 && len(s.dayShadowVerts)+10 <= maxLightingShadowVerts {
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
					dayLenA := dayLen
					dayLenB := dayLen
					if finiteShadow {
						dayLenA = clampFiniteShadowReach(distA, ra, occ.shadowLength, lightRadius, dayLen)
						dayLenB = clampFiniteShadowReach(distB, rb, occ.shadowLength, lightRadius, dayLen)
					}
					if dayLenA < distA+padA+featherA+1.0 {
						dayLenA = distA + padA + featherA + 1.0
					}
					if dayLenB < distB+padB+featherB+1.0 {
						dayLenB = distB + padB + featherB + 1.0
					}
					deAwx, deAwy := lightPos.X+rAx*dayLenA, lightPos.Y+rAy*dayLenA
					deBwx, deBwy := lightPos.X+rBx*dayLenB, lightPos.Y+rBy*dayLenB
					db1Ax, db1Ay := lm.worldToLightmap(ax+(deAwx-ax)*shadowBand1Frac, ay+(deAwy-ay)*shadowBand1Frac)
					db1Bx, db1By := lm.worldToLightmap(bx+(deBwx-bx)*shadowBand1Frac, by+(deBwy-by)*shadowBand1Frac)
					db2Ax, db2Ay := lm.worldToLightmap(ax+(deAwx-ax)*shadowBand2Frac, ay+(deAwy-ay)*shadowBand2Frac)
					db2Bx, db2By := lm.worldToLightmap(bx+(deBwx-bx)*shadowBand2Frac, by+(deBwy-by)*shadowBand2Frac)
					deAx, deAy := lm.worldToLightmap(deAwx, deAwy)
					deBx, deBy := lm.worldToLightmap(deBwx, deBwy)
					b1Da := da * shadowBand1Alpha
					b2Da := da * shadowBand2Alpha
					dbase := uint16(len(s.dayShadowVerts))
					s.dayShadowVerts = append(s.dayShadowVerts,
						ebiten.Vertex{DstX: vasx, DstY: vasy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						ebiten.Vertex{DstX: vbsx, DstY: vbsy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
						ebiten.Vertex{DstX: db1Bx, DstY: db1By, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b1Da},
						ebiten.Vertex{DstX: db1Ax, DstY: db1Ay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b1Da},
						ebiten.Vertex{DstX: db2Bx, DstY: db2By, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b2Da},
						ebiten.Vertex{DstX: db2Ax, DstY: db2Ay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b2Da},
						ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
					)
					s.dayShadowInds = append(s.dayShadowInds,
						dbase, dbase+1, dbase+2,
						dbase, dbase+2, dbase+3,
						dbase+3, dbase+2, dbase+4,
						dbase+3, dbase+4, dbase+5,
						dbase+5, dbase+4, dbase+6,
						dbase+5, dbase+6, dbase+7,
						dbase+7, dbase+6, dbase+8,
						dbase+7, dbase+8, dbase+9,
					)
				}
			}
		}
	}

	// 2. Emit smooth curved rounded end-caps + feathered penumbras at head (0), tail (n-1),
	// and any interior bend knee where both neighboring segments lie on the same side of the light ray.
	for j := 0; j < n; j++ {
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

		s.appendCircleShadow(
			dstVerts, dstInds,
			pt.X, pt.Y, r,
			occ.opacity, occ.selfShadowPadding, occ.shadowLength, occ.shadowSoftness,
			chainPenumbraRadians,
			lightPos, lightRadius, extrudeLen, lm,
			isSpot, spotDir, cosOuterCone, cosInnerCone,
			emitDayCap, dayBaseStrength,
		)
	}
}

func (s *LightingSystem) appendPolygonShadows(
	dstVerts *[]ebiten.Vertex,
	dstInds *[]uint16,
	occ *collectedOccluder,
	lightPos Vector,
	lightYSorted bool,
	lightAnchorY float64,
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
	var ok bool
	if lightPos, ok = resolvePolygonLightOrigin(verts, occ.area2, lightPos, lightYSorted, lightAnchorY); !ok {
		return
	}
	op := float32(occ.opacity)
	b1Op := op * shadowBand1Alpha
	b2Op := op * shadowBand2Alpha
	finiteShadow := occ.shadowLength > 0
	soft := resolveOccluderSoftness(occ.shadowSoftness)
	penAng := polygonPenumbraRadians * soft
	sinP, cosP := math.Sincos(penAng)
	polyFeather := Clamp(2.2*soft, 1.5, 6.5)
	if finiteShadow && polyFeather > occ.shadowLength*0.40 {
		polyFeather = occ.shadowLength * 0.40
	}

	for j := 0; j < n; j++ {
		if len(*dstVerts)+18 > maxLightingShadowVerts {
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

		// Soft zero-alpha root edge (a, b) smoothly ramping into full-umbra rim (aIn, bIn).
		aInX := a.X + rAx*polyFeather
		aInY := a.Y + rAy*polyFeather
		bInX := b.X + rBx*polyFeather
		bInY := b.Y + rBy*polyFeather

		vasx, vasy := lm.worldToLightmap(a.X, a.Y)
		vbsx, vbsy := lm.worldToLightmap(b.X, b.Y)
		vax, vay := lm.worldToLightmap(aInX, aInY)
		vbx, vby := lm.worldToLightmap(bInX, bInY)

		if finiteShadow {
			effLenA := clampFiniteShadowReach(distA, 0, occ.shadowLength, lightRadius, extrudeLen)
			effLenB := clampFiniteShadowReach(distB, 0, occ.shadowLength, lightRadius, extrudeLen)
			if effLenA < distA+polyFeather+1.0 {
				effLenA = distA + polyFeather + 1.0
			}
			if effLenB < distB+polyFeather+1.0 {
				effLenB = distB + polyFeather + 1.0
			}
			eAx := lightPos.X + rAx*effLenA
			eAy := lightPos.Y + rAy*effLenA
			eBx := lightPos.X + rBx*effLenB
			eBy := lightPos.Y + rBy*effLenB

			b1Ax := aInX + (eAx-aInX)*shadowBand1Frac
			b1Ay := aInY + (eAy-aInY)*shadowBand1Frac
			b1Bx := bInX + (eBx-bInX)*shadowBand1Frac
			b1By := bInY + (eBy-bInY)*shadowBand1Frac
			b2Ax := aInX + (eAx-aInX)*shadowBand2Frac
			b2Ay := aInY + (eAy-aInY)*shadowBand2Frac
			b2Bx := bInX + (eBx-bInX)*shadowBand2Frac
			b2By := bInY + (eBy-bInY)*shadowBand2Frac

			vb1bx, vb1by := lm.worldToLightmap(b1Bx, b1By)
			vb1ax, vb1ay := lm.worldToLightmap(b1Ax, b1Ay)
			vb2bx, vb2by := lm.worldToLightmap(b2Bx, b2By)
			vb2ax, vb2ay := lm.worldToLightmap(b2Ax, b2Ay)
			vebx, veby := lm.worldToLightmap(eBx, eBy)
			veax, veay := lm.worldToLightmap(eAx, eAy)

			base := uint16(len(*dstVerts))
			*dstVerts = append(*dstVerts,
				ebiten.Vertex{DstX: vasx, DstY: vasy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbsx, DstY: vbsy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vb1bx, DstY: vb1by, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b1Op},
				ebiten.Vertex{DstX: vb1ax, DstY: vb1ay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b1Op},
				ebiten.Vertex{DstX: vb2bx, DstY: vb2by, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b2Op},
				ebiten.Vertex{DstX: vb2ax, DstY: vb2ay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: b2Op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
			)
			*dstInds = append(*dstInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
				base+5, base+4, base+6,
				base+5, base+6, base+7,
				base+7, base+6, base+8,
				base+7, base+8, base+9,
			)

			// Emit 3-band soft penumbra wings at silhouette vertices where a back-facing edge meets a front-facing edge.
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
					p1Ax := a.X + (pAx-a.X)*shadowBand1Frac
					p1Ay := a.Y + (pAy-a.Y)*shadowBand1Frac
					p2Ax := a.X + (pAx-a.X)*shadowBand2Frac
					p2Ay := a.Y + (pAy-a.Y)*shadowBand2Frac
					vp1x, vp1y := lm.worldToLightmap(p1Ax, p1Ay)
					vp2x, vp2y := lm.worldToLightmap(p2Ax, p2Ay)
					vpx, vpy := lm.worldToLightmap(pAx, pAy)
					pbase := uint16(len(*dstVerts))
					*dstVerts = append(*dstVerts,
						ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					*dstInds = append(*dstInds,
						base, base+3, base+5,
						base, base+5, pbase,
						base+5, base+7, pbase+1,
						base+5, pbase+1, pbase,
						base+7, base+9, pbase+2,
						base+7, pbase+2, pbase+1,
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
					p1Bx := b.X + (pBx-b.X)*shadowBand1Frac
					p1By := b.Y + (pBy-b.Y)*shadowBand1Frac
					p2Bx := b.X + (pBx-b.X)*shadowBand2Frac
					p2By := b.Y + (pBy-b.Y)*shadowBand2Frac
					vp1x, vp1y := lm.worldToLightmap(p1Bx, p1By)
					vp2x, vp2y := lm.worldToLightmap(p2Bx, p2By)
					vpx, vpy := lm.worldToLightmap(pBx, pBy)
					pbase := uint16(len(*dstVerts))
					*dstVerts = append(*dstVerts,
						ebiten.Vertex{DstX: vp1x, DstY: vp1y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vp2x, DstY: vp2y, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					*dstInds = append(*dstInds,
						base+2, base+1, pbase,
						base+2, pbase, base+4,
						base+4, pbase, pbase+1,
						base+4, pbase+1, base+6,
						base+6, pbase+1, pbase+2,
						base+6, pbase+2, base+8,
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

			base := uint16(len(*dstVerts))
			*dstVerts = append(*dstVerts,
				ebiten.Vertex{DstX: vasx, DstY: vasy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbsx, DstY: vbsy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
				ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: vebx, DstY: veby, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
				ebiten.Vertex{DstX: veax, DstY: veay, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: op},
			)
			*dstInds = append(*dstInds,
				base, base+1, base+2,
				base, base+2, base+3,
				base+3, base+2, base+4,
				base+3, base+4, base+5,
			)

			// Emit soft penumbra wings at silhouette vertices where a back-facing edge meets a front-facing edge.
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
					vpx, vpy := lm.worldToLightmap(lightPos.X+prx*extrudeLen, lightPos.Y+pry*extrudeLen)
					pbase := uint16(len(*dstVerts))
					*dstVerts = append(*dstVerts,
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					*dstInds = append(*dstInds,
						base, base+3, base+5,
						base, base+5, pbase,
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
					vpx, vpy := lm.worldToLightmap(lightPos.X+prx*extrudeLen, lightPos.Y+pry*extrudeLen)
					pbase := uint16(len(*dstVerts))
					*dstVerts = append(*dstVerts,
						ebiten.Vertex{DstX: vpx, DstY: vpy, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 0},
					)
					*dstInds = append(*dstInds,
						base+2, base+1, pbase,
						base+2, pbase, base+4,
					)
				}
			}
		}

		if buildDaylight && dayBaseStrength > 0.002 && len(s.dayShadowVerts)+8 <= maxLightingShadowVerts {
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
						dayLenA := clampFiniteShadowReach(distA, 0, occ.shadowLength, lightRadius, dayLen)
						dayLenB := clampFiniteShadowReach(distB, 0, occ.shadowLength, lightRadius, dayLen)
						if dayLenA < distA+polyFeather+1.0 {
							dayLenA = distA + polyFeather + 1.0
						}
						if dayLenB < distB+polyFeather+1.0 {
							dayLenB = distB + polyFeather + 1.0
						}
						deAwx, deAwy := lightPos.X+rAx*dayLenA, lightPos.Y+rAy*dayLenA
						deBwx, deBwy := lightPos.X+rBx*dayLenB, lightPos.Y+rBy*dayLenB
						db1Ax, db1Ay := lm.worldToLightmap(aInX+(deAwx-aInX)*shadowBand1Frac, aInY+(deAwy-aInY)*shadowBand1Frac)
						db1Bx, db1By := lm.worldToLightmap(bInX+(deBwx-bInX)*shadowBand1Frac, bInY+(deBwy-bInY)*shadowBand1Frac)
						db2Ax, db2Ay := lm.worldToLightmap(aInX+(deAwx-aInX)*shadowBand2Frac, aInY+(deAwy-aInY)*shadowBand2Frac)
						db2Bx, db2By := lm.worldToLightmap(bInX+(deBwx-bInX)*shadowBand2Frac, bInY+(deBwy-bInY)*shadowBand2Frac)
						deAx, deAy := lm.worldToLightmap(deAwx, deAwy)
						deBx, deBy := lm.worldToLightmap(deBwx, deBwy)
						b1Da := da * shadowBand1Alpha
						b2Da := da * shadowBand2Alpha
						dbase := uint16(len(s.dayShadowVerts))
						s.dayShadowVerts = append(s.dayShadowVerts,
							ebiten.Vertex{DstX: vax, DstY: vay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: vbx, DstY: vby, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: da},
							ebiten.Vertex{DstX: db1Bx, DstY: db1By, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b1Da},
							ebiten.Vertex{DstX: db1Ax, DstY: db1Ay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b1Da},
							ebiten.Vertex{DstX: db2Bx, DstY: db2By, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b2Da},
							ebiten.Vertex{DstX: db2Ax, DstY: db2Ay, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: b2Da},
							ebiten.Vertex{DstX: deBx, DstY: deBy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
							ebiten.Vertex{DstX: deAx, DstY: deAy, ColorR: 0, ColorG: 0, ColorB: 0, ColorA: 0},
						)
						s.dayShadowInds = append(s.dayShadowInds,
							dbase, dbase+1, dbase+2,
							dbase, dbase+2, dbase+3,
							dbase+3, dbase+2, dbase+4,
							dbase+3, dbase+4, dbase+5,
							dbase+5, dbase+4, dbase+6,
							dbase+5, dbase+6, dbase+7,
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

func isPointInsidePolygonOccluder(verts []Vector, area2 float64, pos Vector) bool {
	n := len(verts)
	if n < 3 || area2 == 0 {
		return false
	}
	for j := 0; j < n; j++ {
		if !polygonEdgeBackFacing(verts[j], verts[(j+1)%n], area2, pos) {
			return false
		}
	}
	return true
}

// resolvePolygonLightOrigin checks whether lightPos sits strictly inside a closed convex
// polygon occluder. When outside, it returns (lightPos, true) unchanged. When inside,
// Y-sorted lights whose anchorY falls outside the polygon below lightPos fall back to
// (lightPos.X, anchorY); otherwise it returns (_, false) so the occluder is skipped.
func resolvePolygonLightOrigin(verts []Vector, area2 float64, lightPos Vector, ySorted bool, anchorY float64) (Vector, bool) {
	if !isPointInsidePolygonOccluder(verts, area2, lightPos) {
		return lightPos, true
	}
	if ySorted && anchorY > lightPos.Y {
		anchorPos := V(lightPos.X, anchorY)
		if !isPointInsidePolygonOccluder(verts, area2, anchorPos) {
			return anchorPos, true
		}
	}
	return lightPos, false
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
	ambient, daylightFactor, flashBoost := s.resolveAmbientAndDaylightWithFlash(w, cam)
	effDaylight := daylightFactor
	if flashBoost > 0.02 {
		effDaylight = math.Max(daylightFactor, Clamp(flashBoost*1.15, 0.0, 1.0))
	}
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
		objAmbient := ambient
		if s.minObjectAmbient.R > 0 || s.minObjectAmbient.G > 0 || s.minObjectAmbient.B > 0 {
			objAmbient = maxAmbientRGBA(ambient, s.minObjectAmbient)
		}
		s.objectLightmapBuf.Fill(objAmbient)
	}
	s.hasCasterSplit = false
	s.casterSplitEnt = teishoku.Entity{}
	s.casterSplitDone = false
	s.collectOccluders(cam)
	s.frameShadowLights = s.frameShadowLights[:0]
	s.exportedShadowLights = s.exportedShadowLights[:0]
	s.lightOccIndices = s.lightOccIndices[:0]
	s.frameAmbientLum = ambientLuminanceFloor(ambient)
	s.frameDaylightFactor = daylightFactor
	s.lightFrameValid = true
	s.lastCasterCarves = 0
	s.lastObjShadowCarves = 0

	shader := getLight2DShader()
	whiteDot := defaultWhiteImage()
	useCull := cam != nil && cam.HasCamera

	s.hasClipWorld = false
	if cam != nil && cam.HasCamera && sw > 0 && sh > 0 {
		if det := lm.va*lm.vd - lm.vb*lm.vc; math.Abs(det) > 1e-12 {
			invDet := 1.0 / det
			sx0 := float64(screenBounds.Min.X) - lm.vtx
			sy0 := float64(screenBounds.Min.Y) - lm.vty
			sx1 := float64(screenBounds.Max.X) - lm.vtx
			sy1 := float64(screenBounds.Max.Y) - lm.vty
			w0x, w0y := (lm.vd*sx0-lm.vb*sy0)*invDet, (-lm.vc*sx0+lm.va*sy0)*invDet
			w1x, w1y := (lm.vd*sx1-lm.vb*sy0)*invDet, (-lm.vc*sx1+lm.va*sy0)*invDet
			w2x, w2y := (lm.vd*sx1-lm.vb*sy1)*invDet, (-lm.vc*sx1+lm.va*sy1)*invDet
			w3x, w3y := (lm.vd*sx0-lm.vb*sy1)*invDet, (-lm.vc*sx0+lm.va*sy1)*invDet
			minX := math.Min(math.Min(w0x, w1x), math.Min(w2x, w3x))
			minY := math.Min(math.Min(w0y, w1y), math.Min(w2y, w3y))
			maxX := math.Max(math.Max(w0x, w1x), math.Max(w2x, w3x))
			maxY := math.Max(math.Max(w0y, w1y), math.Max(w2y, w3y))
			if maxX > minX && maxY > minY {
				s.clipWorldMinX = minX
				s.clipWorldMinY = minY
				s.clipWorldMaxX = maxX
				s.clipWorldMaxY = maxY
				s.hasClipWorld = true
			}
		}
	}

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
			intensity, falloff := resolveLightIntensityAndFalloff(l, s.elapsed)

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

			wantDaylightBeam := effDaylight > 0.25 && l.DaylightVisible > 0.01
			wantDaylightShadow := wantDaylightBeam && l.CastShadows && !l.SkipAnalyticalShadows && l.DaylightShadowStrength > 0.01
			nightBloom := s.bloomStrength * (1.0 - daylightFactor*0.85) * 0.45
			dayBeam := 0.0
			if wantDaylightBeam {
				dayBeam = l.DaylightVisible * effDaylight * 0.22 * Clamp(intensity, 0.5, 2.4)
			}
			addWeight := float32(math.Max(nightBloom, dayBeam))
			if l.SkipAnalyticalShadows {
				addWeight = 0
			}

			lightAnchorY := math.Max(lightPos.Y, s.resolveEntitySortY(l.IgnoreEntity, t.Position.Y))
			hasGroundShadows := false
			hasObjShadows := false
			if l.CastShadows && !l.SkipAnalyticalShadows && len(s.occludersBuf) > 0 && lmRadius >= 4.0 {
				s.buildLightShadows(lightPos, lightAnchorY, l, spotDir, halfCone, &lm, wantDaylightShadow, effDaylight)
				hasGroundShadows = len(s.shadowInds) > 0
				hasObjShadows = len(s.objShadowInds) > 0
				if wantDaylightShadow && len(s.dayShadowInds) > 0 {
					s.daylightShadowBuf = ensureOffscreenImage(s.daylightShadowBuf, lw, lh)
					if !hasDaylightShadows {
						s.daylightShadowBuf.Clear()
						hasDaylightShadows = true
					}
					s.daylightShadowBuf.DrawTriangles(s.dayShadowVerts, s.dayShadowInds, whiteDot, &s.dayShadowDrawOpts)
				}
			} else {
				s.shadowVerts = s.shadowVerts[:0]
				s.shadowInds = s.shadowInds[:0]
				s.objShadowVerts = s.objShadowVerts[:0]
				s.objShadowInds = s.objShadowInds[:0]
				s.dayShadowVerts = s.dayShadowVerts[:0]
				s.dayShadowInds = s.dayShadowInds[:0]
			}
			hasCarvedShadows := hasGroundShadows || hasObjShadows
			canopyCutoffPos := V(lightPos.X, lightAnchorY)
			if l.CastShadows {
				s.appendCachedShadowLight(lightPos, canopyCutoffPos.Y, l, intensity, falloff)
			}

			hasHidingCanopy := buildObjectLightmap && l.YSorted && s.collectHidingCanopiesInRadiusWithIgnore(Vector(t.Position), lightPos, l.Radius, l.IgnoreEntity)
			hasCanopyDrawers := buildObjectLightmap && l.YSorted && len(s.canopyMaskDrawers) > 0
			var casterT *TransformComponent
			var casterSP *SpriteComponent
			var casterImg *ebiten.Image
			var casterCarveAlpha float32
			hasCasterCarve := false
			if buildObjectLightmap && l.Kind == Light2DSpot && halfCone < math.Pi-0.01 {
				casterT, casterSP, casterImg, casterCarveAlpha, hasCasterCarve = s.resolveCarvableIgnoreSprite(w, l, spotDir)
			}
			needCustomObjCarve := buildObjectLightmap && (hasHidingCanopy || hasCanopyDrawers || hasCasterCarve)

			if !hasCarvedShadows {
				// Zero-copy direct-draw fast path for unshadowed lights (fireflies, distant lights, open campfires):
				// draws tight light quad directly onto lightmapBuf/objectLightmapBuf/additiveBuf with BlendLighter,
				// completely avoiding singleLightBuf clears and full-screen GPU blits!
				s.lightShaderOpts.Blend = ebiten.BlendLighter
				s.lightmapBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)
				if buildObjectLightmap {
					if !needCustomObjCarve {
						s.objectLightmapBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)
						if s.hasCasterSplit && s.casterLightmapBuf != nil {
							s.casterLightmapBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)
						}
					} else {
						s.ensureCasterSplit(hasCasterCarve, l.IgnoreEntity)
						clipRect := image.Rect(int(rx0), int(ry0), int(rx1), int(ry1))
						subLight := s.singleLightBuf.SubImage(clipRect).(*ebiten.Image)
						subLight.Clear()
						s.compositeCustomObjectLight(
							w, subLight, clipRect, shader, whiteDot, &lm, cam, canopyCutoffPos, l.Radius,
							hasHidingCanopy, hasCanopyDrawers, hasCasterCarve,
							casterT, casterSP, casterImg, casterCarveAlpha,
						)
						s.lightShaderOpts.Blend = ebiten.BlendLighter
					}
				}
				if addWeight > 0.004 {
					if !hasAdditive {
						s.additiveBuf.Clear()
						hasAdditive = true
					}
					origIntensity := s.uIntensity[0]
					clampedIntensity := origIntensity
					if clampedIntensity > 1.0 {
						clampedIntensity = 1.0
					}
					s.uIntensity[0] = clampedIntensity * addWeight
					s.additiveBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)
					s.uIntensity[0] = origIntensity
				}
				s.lightShaderOpts.Blend = ebiten.BlendCopy
				continue
			}

			// Shadow-casting light path: clear and blit ONLY the tight clipped light bounding rect [rx0..rx1, ry0..ry1]
			// instead of full-screen singleLightBuf clears/blits (10x-25x less GPU fill-rate when zoomed out!).
			clipRect := image.Rect(int(rx0), int(ry0), int(rx1), int(ry1))
			subLight := s.singleLightBuf.SubImage(clipRect).(*ebiten.Image)
			subLight.Clear()
			s.lightShaderOpts.Blend = ebiten.BlendCopy
			s.singleLightBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)

			// 2. Carve solid-wall object-blocking shadows (BlocksObjectLight) first so they occlude
			//    both objectLightmapBuf and lightmapBuf without double-carving.
			if hasObjShadows {
				s.singleLightBuf.DrawTriangles(s.objShadowVerts, s.objShadowInds, whiteDot, &s.shadowDrawOpts)
			}

			// 3. When running split-layer lighting and no foreground canopy/caster masks apply,
			//    accumulate wall-carved light onto objectLightmapBuf BEFORE carving dynamic 2D ground-only shadows.
			if buildObjectLightmap && !needCustomObjCarve {
				if hasObjShadows {
					s.lastObjShadowCarves++
				}
				s.imgOpts.GeoM.Reset()
				s.imgOpts.GeoM.Translate(float64(clipRect.Min.X), float64(clipRect.Min.Y))
				s.imgOpts.ColorScale.Reset()
				s.imgOpts.Blend = ebiten.BlendLighter
				s.imgOpts.Filter = ebiten.FilterNearest
				s.objectLightmapBuf.DrawImage(subLight, &s.imgOpts)
				if s.hasCasterSplit && s.casterLightmapBuf != nil {
					s.casterLightmapBuf.DrawImage(subLight, &s.imgOpts)
				}
			}

			// 4. Carve remaining ground-only dynamic 2D shadows in 1 DrawTriangles call.
			if hasGroundShadows {
				s.singleLightBuf.DrawTriangles(s.shadowVerts, s.shadowInds, whiteDot, &s.shadowDrawOpts)
			}

			// 5. Accumulate shadowed light onto lightmapBuf via additive BlendLighter (tight clipped sub-rect!).
			s.imgOpts.GeoM.Reset()
			s.imgOpts.GeoM.Translate(float64(clipRect.Min.X), float64(clipRect.Min.Y))
			s.imgOpts.ColorScale.Reset()
			s.imgOpts.Blend = ebiten.BlendLighter
			s.imgOpts.Filter = ebiten.FilterNearest
			s.lightmapBuf.DrawImage(subLight, &s.imgOpts)

			// 6. Accumulate optional night luminous bloom and/or daylight beam glow (tight clipped sub-rect!).
			if addWeight > 0.004 {
				if !hasAdditive {
					s.additiveBuf.Clear()
					hasAdditive = true
				}
				s.imgOpts.GeoM.Reset()
				s.imgOpts.GeoM.Translate(float64(clipRect.Min.X), float64(clipRect.Min.Y))
				s.imgOpts.ColorScale.Reset()
				s.imgOpts.ColorScale.Scale(addWeight, addWeight, addWeight, addWeight)
				s.imgOpts.Blend = ebiten.BlendLighter
				s.imgOpts.Filter = ebiten.FilterNearest
				s.additiveBuf.DrawImage(subLight, &s.imgOpts)
			}

			// 7. Per-canopy silhouette occlusion for YSorted lights (plus caster silhouette carving
			//    for directional spotlights with IgnoreEntity) before accumulating into objectLightmapBuf.
			if needCustomObjCarve {
				s.ensureCasterSplit(hasCasterCarve, l.IgnoreEntity)
				s.compositeCustomObjectLight(
					w, subLight, clipRect, shader, whiteDot, &lm, cam, canopyCutoffPos, l.Radius,
					hasHidingCanopy, hasCanopyDrawers, hasCasterCarve,
					casterT, casterSP, casterImg, casterCarveAlpha,
				)
			}
		}
	}

	s.hasClipWorld = false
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
	s.hasCasterSplit = false
	s.casterSplitEnt = teishoku.Entity{}
	s.casterSplitDone = false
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
	s.bindObjectTarget(rdr)

	s.splitActive = true
}

func pointToRectDistance(px, py, x0, y0, x1, y1 float64) float64 {
	dx := 0.0
	if px < x0 {
		dx = x0 - px
	} else if px > x1 {
		dx = px - x1
	}
	dy := 0.0
	if py < y0 {
		dy = y0 - py
	} else if py > y1 {
		dy = py - y1
	}
	return math.Hypot(dx, dy)
}

func (s *LightingSystem) resolveEntitySortY(ent teishoku.Entity, fallbackY float64) float64 {
	if s.orderBuilder != nil && ent != (teishoku.Entity{}) {
		if ord := s.orderBuilder.Get(ent); ord != nil {
			if ord.AutoSortY {
				return fallbackY + ord.YOffset
			}
			return ord.Index
		}
	}
	return fallbackY
}

func isForegroundOfLight(occSortY, lightSortY float64, occEnt, ignoreEnt teishoku.Entity) bool {
	return occSortY > lightSortY || (occSortY == lightSortY && ignoreEnt != (teishoku.Entity{}) && occEnt.ID > ignoreEnt.ID)
}

// collectHidingCanopies finds visible CanopyOccluder sprites standing in front of a YSorted light
// (sortY > lightSortY) whose sprite bounds overlap or closely border the light emitter.
// Returns true if one or more canopies should carve their silhouette from objectLightmapBuf.
func (s *LightingSystem) collectHidingCanopies(lightEntityPos, lightPos Vector) bool {
	return s.collectHidingCanopiesInRadiusWithIgnore(lightEntityPos, lightPos, 0, teishoku.Entity{})
}

func (s *LightingSystem) collectHidingCanopiesInRadius(lightEntityPos, lightPos Vector, lightRadius float64) bool {
	return s.collectHidingCanopiesInRadiusWithIgnore(lightEntityPos, lightPos, lightRadius, teishoku.Entity{})
}

func (s *LightingSystem) collectHidingCanopiesInRadiusWithIgnore(lightEntityPos, lightPos Vector, lightRadius float64, ignoreEnt teishoku.Entity) bool {
	s.hidingCanopies = s.hidingCanopies[:0]
	if !s.hasCanopyOccluders || s.tsBuilder == nil {
		return false
	}
	lightSortY := s.resolveEntitySortY(ignoreEnt, lightEntityPos.Y)
	if s.ySortedFullCanopyOcclusion && lightRadius > 0 {
		maxR := lightRadius + 90.0
		maxRSq := maxR * maxR
		for i := range s.occludersBuf {
			occ := &s.occludersBuf[i]
			if !occ.canopyOccluder {
				continue
			}
			occSortY := s.resolveEntitySortY(occ.entity, occ.baseY)
			if !isForegroundOfLight(occSortY, lightSortY, occ.entity, ignoreEnt) {
				continue
			}
			dx := occ.cx - lightPos.X
			dy := occ.cy - lightPos.Y
			if dx*dx+dy*dy <= maxRSq {
				s.hidingCanopies = append(s.hidingCanopies, hidingCanopyEntry{
					entity: occ.entity,
					alpha:  1.0,
				})
			}
		}
		return len(s.hidingCanopies) > 0
	}
	const fadeMargin = 18.0
	chestPos := V(lightEntityPos.X, lightEntityPos.Y-12.0)

	for i := range s.occludersBuf {
		occ := &s.occludersBuf[i]
		if !occ.canopyOccluder {
			continue
		}
		occSortY := s.resolveEntitySortY(occ.entity, occ.baseY)
		if !isForegroundOfLight(occSortY, lightSortY, occ.entity, ignoreEnt) {
			continue
		}
		t, sp := s.tsBuilder.Get(occ.entity)
		if t == nil || sp == nil || sp.Width <= 0 || sp.Height <= 0 {
			continue
		}
		sx, sy := t.Scale.X, t.Scale.Y
		if sx == 0 {
			sx = 1
		}
		if sy == 0 {
			sy = 1
		}
		px := t.Position.X - t.Origin.X
		py := t.Position.Y - t.Origin.Y
		x0 := px - t.Offset.X*sx
		x1 := px + (float64(sp.Width)-t.Offset.X)*sx
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		y0 := py - t.Offset.Y*sy
		y1 := py + (float64(sp.Height)-t.Offset.Y)*sy
		if y0 > y1 {
			y0, y1 = y1, y0
		}

		d := math.Min(
			pointToRectDistance(lightPos.X, lightPos.Y, x0, y0, x1, y1),
			pointToRectDistance(chestPos.X, chestPos.Y, x0, y0, x1, y1),
		)
		if d >= fadeMargin {
			continue
		}
		alpha := float32(smoothstep01(1.0 - d/fadeMargin))
		if alpha > 0.01 {
			s.hidingCanopies = append(s.hidingCanopies, hidingCanopyEntry{
				entity: occ.entity,
				alpha:  alpha,
			})
		}
	}
	return len(s.hidingCanopies) > 0
}

func computeLightmapGeoM(lm *lightmapTransform) ebiten.GeoM {
	var lmGeoM ebiten.GeoM
	lmGeoM.SetElement(0, 0, lm.va*lm.scaleX)
	lmGeoM.SetElement(0, 1, lm.vb*lm.scaleX)
	lmGeoM.SetElement(0, 2, (lm.vtx-lm.minX)*lm.scaleX)
	lmGeoM.SetElement(1, 0, lm.vc*lm.scaleY)
	lmGeoM.SetElement(1, 1, lm.vd*lm.scaleY)
	lmGeoM.SetElement(1, 2, (lm.vty-lm.minY)*lm.scaleY)
	return lmGeoM
}

func (s *LightingSystem) resolveTextureManager(w *teishoku.World) *TextureManager {
	tm := s.tmHandle.Get()
	if tm == nil && w != nil {
		if res, _ := teishoku.GetResource[TextureManager](w.Resources()); res != nil {
			s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
			tm = res
		}
	}
	return tm
}

// resolveCarvableIgnoreSprite returns the caster sprite/transform/texture and carve alpha
// for a directional spotlight with an IgnoreEntity so its own silhouette is carved out of
// objectLightmapBuf without darkening the ground ahead of it:
//   - N / NW / NE (spotDir.Y < -0.15): carveAlpha = 1.0 (100% opaque back/head/pack in front of the ground beam)
//   - E / W / shallow (-0.15 <= spotDir.Y <= 0.25): carveAlpha = 0.88 (preserves zero horizontal self-lighting seam)
//   - S / SE / SW (spotDir.Y > 0.25): smoothstep from 0.88 down to 0.35 at straight South so the caster's front
//     lower body receives warm bounce light from its own flashlight instead of a dark cutout
func (s *LightingSystem) resolveCarvableIgnoreSprite(
	w *teishoku.World,
	l *Light2DComponent,
	spotDir Vector,
) (*TransformComponent, *SpriteComponent, *ebiten.Image, float32, bool) {
	if l == nil || l.Kind != Light2DSpot {
		return nil, nil, nil, 0, false
	}
	if l.IgnoreEntity == (teishoku.Entity{}) || s.tsBuilder == nil {
		return nil, nil, nil, 0, false
	}
	t, sp := s.tsBuilder.Get(l.IgnoreEntity)
	if t == nil || sp == nil || sp.Width <= 0 || sp.Height <= 0 || sp.Opacity <= 0.01 {
		return nil, nil, nil, 0, false
	}
	tm := s.resolveTextureManager(w)
	if tm == nil {
		return nil, nil, nil, 0, false
	}
	img := tm.Get(sp.TextureID)
	if img == nil {
		return nil, nil, nil, 0, false
	}
	carveAlpha := float32(0.88)
	if spotDir.Y < -0.15 {
		carveAlpha = 1.0
	} else if spotDir.Y > 0.25 {
		t := Clamp((spotDir.Y-0.25)/0.55, 0.0, 1.0)
		s := t * t * (3.0 - 2.0*t)
		carveAlpha = float32(Lerp(0.88, 0.35, s))
	}
	return t, sp, img, carveAlpha, true
}

func (s *LightingSystem) buildSpriteCarveQuad(
	t *TransformComponent,
	sp *SpriteComponent,
	img *ebiten.Image,
	lm *lightmapTransform,
	alpha float32,
) bool {
	if t == nil || sp == nil || img == nil || lm == nil || sp.Width <= 0 || sp.Height <= 0 || alpha <= 0 {
		return false
	}
	sMinX, sMinY, sMaxX, sMaxY := resolveSpriteSourceBounds(sp, img)
	if sMaxX <= sMinX || sMaxY <= sMinY {
		return false
	}
	sx, sy := t.Scale.X, t.Scale.Y
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	tx := t.Position.X - t.Origin.X
	ty := t.Position.Y - t.Origin.Y
	x0 := -t.Offset.X * sx
	y0 := -t.Offset.Y * sy
	x1 := (float64(sp.Width) - t.Offset.X) * sx
	y1 := (float64(sp.Height) - t.Offset.Y) * sy

	var p0x, p0y, p1x, p1y, p2x, p2y, p3x, p3y float64
	if t.Rotation == 0 {
		p0x, p0y = x0+tx, y0+ty
		p1x, p1y = x1+tx, y0+ty
		p2x, p2y = x1+tx, y1+ty
		p3x, p3y = x0+tx, y1+ty
	} else {
		sinR, cosR := math.Sincos(t.Rotation)
		x0c, x0s := x0*cosR, x0*sinR
		x1c, x1s := x1*cosR, x1*sinR
		y0c, y0s := y0*cosR, y0*sinR
		y1c, y1s := y1*cosR, y1*sinR
		p0x, p0y = x0c-y0s+tx, x0s+y0c+ty
		p1x, p1y = x1c-y0s+tx, x1s+y0c+ty
		p2x, p2y = x1c-y1s+tx, x1s+y1c+ty
		p3x, p3y = x0c-y1s+tx, x0s+y1c+ty
	}

	dx0, dy0 := lm.worldToLightmap(p0x, p0y)
	dx1, dy1 := lm.worldToLightmap(p1x, p1y)
	dx2, dy2 := lm.worldToLightmap(p2x, p2y)
	dx3, dy3 := lm.worldToLightmap(p3x, p3y)

	s.spriteCarveVerts[0] = ebiten.Vertex{DstX: dx0, DstY: dy0, SrcX: sMinX, SrcY: sMinY, ColorR: alpha, ColorG: alpha, ColorB: alpha, ColorA: alpha}
	s.spriteCarveVerts[1] = ebiten.Vertex{DstX: dx1, DstY: dy1, SrcX: sMaxX, SrcY: sMinY, ColorR: alpha, ColorG: alpha, ColorB: alpha, ColorA: alpha}
	s.spriteCarveVerts[2] = ebiten.Vertex{DstX: dx2, DstY: dy2, SrcX: sMaxX, SrcY: sMaxY, ColorR: alpha, ColorG: alpha, ColorB: alpha, ColorA: alpha}
	s.spriteCarveVerts[3] = ebiten.Vertex{DstX: dx3, DstY: dy3, SrcX: sMinX, SrcY: sMaxY, ColorR: alpha, ColorG: alpha, ColorB: alpha, ColorA: alpha}
	return true
}

func (s *LightingSystem) carveEntitySprite(
	target *ebiten.Image,
	t *TransformComponent,
	sp *SpriteComponent,
	img *ebiten.Image,
	lm *lightmapTransform,
	alpha float32,
) bool {
	if target == nil || !s.buildSpriteCarveQuad(t, sp, img, lm, alpha) {
		return false
	}
	cb := target.Bounds()
	minX := min(min(s.spriteCarveVerts[0].DstX, s.spriteCarveVerts[1].DstX), min(s.spriteCarveVerts[2].DstX, s.spriteCarveVerts[3].DstX))
	maxX := max(max(s.spriteCarveVerts[0].DstX, s.spriteCarveVerts[1].DstX), max(s.spriteCarveVerts[2].DstX, s.spriteCarveVerts[3].DstX))
	minY := min(min(s.spriteCarveVerts[0].DstY, s.spriteCarveVerts[1].DstY), min(s.spriteCarveVerts[2].DstY, s.spriteCarveVerts[3].DstY))
	maxY := max(max(s.spriteCarveVerts[0].DstY, s.spriteCarveVerts[1].DstY), max(s.spriteCarveVerts[2].DstY, s.spriteCarveVerts[3].DstY))
	if maxX <= float32(cb.Min.X) || minX >= float32(cb.Max.X) || maxY <= float32(cb.Min.Y) || minY >= float32(cb.Max.Y) {
		return false
	}
	target.DrawTriangles(s.spriteCarveVerts[:], s.lightQuadInds[:], img, &s.spriteCarveOpts)
	return true
}

func (s *LightingSystem) ensureCasterSplit(hasCasterCarve bool, ignoreEnt teishoku.Entity) {
	if !hasCasterCarve || s.hasCasterSplit || s.casterLightmapBuf == nil || s.objectLightmapBuf == nil {
		return
	}
	s.imgOpts.GeoM.Reset()
	s.imgOpts.ColorScale.Reset()
	s.imgOpts.Blend = ebiten.BlendCopy
	s.imgOpts.Filter = ebiten.FilterNearest
	s.casterLightmapBuf.DrawImage(s.objectLightmapBuf, &s.imgOpts)
	s.hasCasterSplit = true
	s.casterSplitEnt = ignoreEnt
}

func (s *LightingSystem) bindObjectTarget(rdr *BatchRenderer) {
	rdr.Begin(s.objectBuf)
	if s.savedHasVM {
		vm := s.savedVM
		if s.savedScreenBounds.Min.X != 0 || s.savedScreenBounds.Min.Y != 0 {
			vm.Translate(-float64(s.savedScreenBounds.Min.X), -float64(s.savedScreenBounds.Min.Y))
		}
		rdr.SetViewMatrix(vm)
	} else if s.savedScreenBounds.Min.X != 0 || s.savedScreenBounds.Min.Y != 0 {
		var offsetVM Matrix
		offsetVM.Translate(-float64(s.savedScreenBounds.Min.X), -float64(s.savedScreenBounds.Min.Y))
		rdr.SetViewMatrix(offsetVM)
	}
}

func (s *LightingSystem) compositeObjectBuf(savedScreen, lmBuf *ebiten.Image) {
	if lmBuf != nil {
		ob := s.objectBuf.Bounds()
		lb := lmBuf.Bounds()
		if ob.Dx() > 0 && ob.Dy() > 0 && lb.Dx() > 0 && lb.Dy() > 0 {
			s.imgOpts.GeoM.Reset()
			s.imgOpts.GeoM.Scale(float64(ob.Dx())/float64(lb.Dx()), float64(ob.Dy())/float64(lb.Dy()))
			s.imgOpts.ColorScale.Reset()
			s.imgOpts.Blend = lightingMultiplyBlend
			s.imgOpts.Filter = ebiten.FilterLinear
			s.objectBuf.DrawImage(lmBuf, &s.imgOpts)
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
}

// ActiveCasterSplit returns the entity whose spotlight silhouette carved casterLightmapBuf
// and true when split-layer rendering should flush casterLightmapBuf immediately after
// drawing that entity so foreground objects remain uncarved.
func (s *LightingSystem) ActiveCasterSplit() (teishoku.Entity, bool) {
	if s == nil || !s.splitActive || !s.hasCasterSplit || s.casterSplitDone || s.casterLightmapBuf == nil {
		return teishoku.Entity{}, false
	}
	return s.casterSplitEnt, true
}

// FlushCasterSplit flushes all sprites drawn up to and including the spotlight caster,
// multiplies them by casterLightmapBuf (with the caster's silhouette carved), composites
// them onto the saved screen target, clears objectBuf, and keeps rdr bound to objectBuf
// with the active view matrix so foreground objects receive uncarved objectLightmapBuf.
func (s *LightingSystem) FlushCasterSplit(rdr *BatchRenderer) {
	if s == nil || !s.splitActive || !s.hasCasterSplit || s.casterSplitDone || rdr == nil ||
		s.savedScreen == nil || s.objectBuf == nil || s.casterLightmapBuf == nil {
		return
	}
	rdr.Flush()
	s.compositeObjectBuf(s.savedScreen, s.casterLightmapBuf)
	s.objectBuf.Clear()
	s.bindObjectTarget(rdr)
	s.casterSplitDone = true
}

// FlushEntityLuminousSplit flushes all sprites drawn up to and including ent,
// composites them onto the saved screen target using the active object or caster
// lightmap, invokes ent's registered EntityLuminousDrawer directly on the lit
// screen target, clears objectBuf, and rebinds rdr to objectBuf so foreground
// entities naturally occlude the emissive visuals.
// When ent is also the active spotlight caster, the caster split and luminous
// split are combined into a single flush.
func (s *LightingSystem) FlushEntityLuminousSplit(w *teishoku.World, ent teishoku.Entity, rdr *BatchRenderer) bool {
	if s == nil || !s.splitActive || len(s.entityLuminous) == 0 || rdr == nil ||
		s.savedScreen == nil || s.objectBuf == nil {
		return false
	}
	var fn EntityLuminousDrawer
	for i := range s.entityLuminous {
		if s.entityLuminous[i].entity == ent {
			fn = s.entityLuminous[i].draw
			break
		}
	}
	if fn == nil {
		return false
	}
	lmBuf := s.objectLightmapBuf
	if s.hasCasterSplit && !s.casterSplitDone && s.casterLightmapBuf != nil {
		lmBuf = s.casterLightmapBuf
		if ent == s.casterSplitEnt {
			s.casterSplitDone = true
		}
	}
	rdr.Flush()
	s.compositeObjectBuf(s.savedScreen, lmBuf)
	rdr.Begin(s.savedScreen)
	if s.savedHasVM {
		rdr.SetViewMatrix(s.savedVM)
	}
	fn(w, rdr)
	rdr.Flush()
	s.objectBuf.Clear()
	s.bindObjectTarget(rdr)
	return true
}

func (s *LightingSystem) compositeCustomObjectLight(
	w *teishoku.World,
	subLight *ebiten.Image,
	clipRect image.Rectangle,
	shader *ebiten.Shader,
	whiteDot *ebiten.Image,
	lm *lightmapTransform,
	cam *ActiveCamera,
	canopyCutoffPos Vector,
	lightRadius float64,
	hasHidingCanopy, hasCanopyDrawers, hasCasterCarve bool,
	casterT *TransformComponent,
	casterSP *SpriteComponent,
	casterImg *ebiten.Image,
	casterCarveAlpha float32,
) {
	s.lightShaderOpts.Blend = ebiten.BlendCopy
	s.singleLightBuf.DrawTrianglesShader(s.lightQuadVerts[:], s.lightQuadInds[:], shader, &s.lightShaderOpts)
	if len(s.objShadowInds) > 0 {
		s.singleLightBuf.DrawTriangles(s.objShadowVerts, s.objShadowInds, whiteDot, &s.shadowDrawOpts)
		s.lastObjShadowCarves++
	}
	if hasHidingCanopy {
		s.carveHidingCanopies(w, lm)
	}
	if hasCanopyDrawers {
		s.runCanopyMaskDrawers(w, subLight, lm, cam, canopyCutoffPos, lightRadius)
	}
	s.imgOpts.GeoM.Reset()
	s.imgOpts.GeoM.Translate(float64(clipRect.Min.X), float64(clipRect.Min.Y))
	s.imgOpts.ColorScale.Reset()
	s.imgOpts.Blend = ebiten.BlendLighter
	s.imgOpts.Filter = ebiten.FilterNearest
	// FIRST accumulate subLight uncarved by IgnoreEntity so foreground objects show zero X-ray cutout.
	s.objectLightmapBuf.DrawImage(subLight, &s.imgOpts)
	// THEN carve the caster silhouette into subLight and accumulate into casterLightmapBuf.
	if hasCasterCarve {
		if s.carveEntitySprite(subLight, casterT, casterSP, casterImg, lm, casterCarveAlpha) {
			s.lastCasterCarves++
		}
	}
	if s.hasCasterSplit && s.casterLightmapBuf != nil {
		s.casterLightmapBuf.DrawImage(subLight, &s.imgOpts)
	}
}

func (s *LightingSystem) runCanopyMaskDrawers(
	w *teishoku.World,
	target *ebiten.Image,
	lm *lightmapTransform,
	cam *ActiveCamera,
	lightPos Vector,
	lightRadius float64,
) {
	if len(s.canopyMaskDrawers) == 0 || target == nil {
		return
	}
	var viewBounds Rectangle
	if cam != nil && cam.HasCamera {
		viewBounds = cam.ViewBounds
	} else {
		viewBounds = Rectangle{
			Min: V(lightPos.X-lightRadius, lightPos.Y-lightRadius),
			Max: V(lightPos.X+lightRadius, lightPos.Y+lightRadius),
		}
	}
	tm := s.resolveTextureManager(w)
	camGeoM := computeLightmapGeoM(lm)
	for _, fn := range s.canopyMaskDrawers {
		if fn != nil {
			fn(w, target, camGeoM, tm, lightPos, lightRadius, viewBounds)
		}
	}
}

// carveHidingCanopies erases the exact sprite silhouettes of s.hidingCanopies from s.singleLightBuf
// using BlendDestinationOut so canopies covering a YSorted light emitter stay cleanly unlit.
func (s *LightingSystem) carveHidingCanopies(w *teishoku.World, lm *lightmapTransform) {
	if len(s.hidingCanopies) == 0 || s.tsBuilder == nil || s.singleLightBuf == nil {
		return
	}
	tm := s.resolveTextureManager(w)
	if tm == nil {
		return
	}

	lmGeoM := computeLightmapGeoM(lm)

	s.canopyCarveOpts.Blend = ebiten.BlendDestinationOut
	s.canopyCarveOpts.Filter = ebiten.FilterLinear

	for _, hc := range s.hidingCanopies {
		t, sp := s.tsBuilder.Get(hc.entity)
		if t == nil || sp == nil || sp.Width <= 0 || sp.Height <= 0 {
			continue
		}
		img := tm.Get(sp.TextureID)
		if img == nil {
			continue
		}
		srcImg := img
		sMinX, sMinY, sMaxX, sMaxY := resolveSpriteSourceBounds(sp, img)
		ib := img.Bounds()
		r := image.Rect(int(sMinX), int(sMinY), int(sMaxX), int(sMaxY))
		if !r.Empty() && r != ib {
			sub, ok := img.SubImage(r).(*ebiten.Image)
			if !ok || sub == nil {
				continue
			}
			srcImg = sub
		}
		sb := srcImg.Bounds()
		srcW, srcH := float64(sb.Dx()), float64(sb.Dy())
		if srcW <= 0 || srcH <= 0 {
			continue
		}

		s.canopyCarveOpts.GeoM.Reset()
		if srcW != float64(sp.Width) || srcH != float64(sp.Height) {
			s.canopyCarveOpts.GeoM.Scale(float64(sp.Width)/srcW, float64(sp.Height)/srcH)
		}
		s.canopyCarveOpts.GeoM.Translate(-t.Offset.X, -t.Offset.Y)
		sx, sy := t.Scale.X, t.Scale.Y
		if sx == 0 {
			sx = 1
		}
		if sy == 0 {
			sy = 1
		}
		s.canopyCarveOpts.GeoM.Scale(sx, sy)
		if t.Rotation != 0 {
			s.canopyCarveOpts.GeoM.Rotate(t.Rotation)
		}
		s.canopyCarveOpts.GeoM.Translate(t.Position.X-t.Origin.X, t.Position.Y-t.Origin.Y)
		s.canopyCarveOpts.GeoM.Concat(lmGeoM)

		s.canopyCarveOpts.ColorScale.Reset()
		s.canopyCarveOpts.ColorScale.Scale(hc.alpha, hc.alpha, hc.alpha, hc.alpha)
		s.singleLightBuf.DrawImage(srcImg, &s.canopyCarveOpts)
	}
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
	lmBuf := s.objectLightmapBuf
	if s.hasCasterSplit && !s.casterSplitDone && s.casterLightmapBuf != nil {
		lmBuf = s.casterLightmapBuf
	}
	s.hasCasterSplit = false
	s.casterSplitDone = false
	s.casterSplitEnt = teishoku.Entity{}
	savedScreen := s.savedScreen
	s.savedScreen = nil
	if savedScreen == nil || s.objectBuf == nil {
		return
	}

	// Finish all vertical sprites/meshes/3D lines drawn into s.objectBuf.
	rdr.Flush()

	// Multiply s.objectBuf in-place by the active object/caster lightmap and composite over ground.
	s.compositeObjectBuf(savedScreen, lmBuf)

	// Restore BatchRenderer target and exact ViewMatrix.
	rdr.Begin(savedScreen)
	if s.savedHasVM {
		rdr.SetViewMatrix(s.savedVM)
	}
}
