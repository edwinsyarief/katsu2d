package katsu2d

import (
	_ "embed"
	"image/color"
	"math"
	"sync"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed internal_assets/shaders/shadow_blur.kage
var shadowBlurShaderSrc []byte

var (
	shadowBlurOnce   sync.Once
	shadowBlurShader *ebiten.Shader

	contactShadowOnce sync.Once
	contactShadowImg  *ebiten.Image

	shadowMaskBlend = ebiten.Blend{
		BlendFactorSourceRGB:        ebiten.BlendFactorOne,
		BlendFactorDestinationRGB:   ebiten.BlendFactorOne,
		BlendOperationRGB:           ebiten.BlendOperationMax,
		BlendFactorSourceAlpha:      ebiten.BlendFactorOne,
		BlendFactorDestinationAlpha: ebiten.BlendFactorOne,
		BlendOperationAlpha:         ebiten.BlendOperationMax,
	}

	scaleMaskBlend = ebiten.Blend{
		BlendFactorSourceRGB:        ebiten.BlendFactorZero,
		BlendFactorDestinationRGB:   ebiten.BlendFactorSourceAlpha,
		BlendOperationRGB:           ebiten.BlendOperationAdd,
		BlendFactorSourceAlpha:      ebiten.BlendFactorZero,
		BlendFactorDestinationAlpha: ebiten.BlendFactorSourceAlpha,
		BlendOperationAlpha:         ebiten.BlendOperationAdd,
	}
)

// ShadowMaskBlend returns the non-accumulating Max blend mode used inside ShadowRenderSystem's
// composited offscreen shadow mask so overlapping shadows and fading tips never double-darken.
func ShadowMaskBlend() ebiten.Blend {
	return shadowMaskBlend
}

// ShadowMaskDrawer appends custom shadow mask geometry directly into ShadowRenderSystem's
// composited offscreen mask BatchRenderer (with ActiveCamera ViewMatrix already active).
type ShadowMaskDrawer func(
	w *teishoku.World,
	batch *BatchRenderer,
	tm *TextureManager,
	cam *ActiveCamera,
	light ShadowLightComponent,
	hasLight bool,
)

// RadialShadowMaskDrawer appends custom 360-degree radial shadow mask geometry directly into
// ShadowRenderSystem's composited offscreen mask image (dst) using camGeoM to map world
// coordinates into mask pixels. light.Strength is normalized relative to the mask composite
// opacity so drawing with ComputeRadialShadowProjection and ShadowMaskBlend preserves exact
// screen-space opacity without double-darkening.
type RadialShadowMaskDrawer func(w *teishoku.World, dst *ebiten.Image, camGeoM ebiten.GeoM, light RadialShadowLight)

const (
	contactShadowSize       = 64
	defaultShadowOpacity    = 0.45
	defaultShadowCullMargin = 128.0
	defaultBlurDownsample   = 0.5
	minBlurDownsample       = 0.25
	maxBlurDownsample       = 1.0
	maxContactBatchVerts    = 16380 * 4
	maxMeshBatchVerts       = 32768
	maxRadialShadowLights   = 8
)

// ComputeRadialShadowProjection computes the 2.5D projected shadow skew angle, signed
// vertical length (negative north of light, positive south of light), and attenuated
// strength for an object at objPos illuminated by light.
func ComputeRadialShadowProjection(objPos Vector, light RadialShadowLight, baseLength float64) (angle, length, strength float64, ok bool) {
	if light.Radius <= 0.5 || light.Strength <= 0.001 || baseLength <= 0 {
		return 0, 0, 0, false
	}
	dx := objPos.X - light.Pos.X
	dy := objPos.Y - light.Pos.Y
	dist := math.Hypot(dx, dy)
	if dist < 2.0 || dist >= light.Radius {
		return 0, 0, 0, false
	}

	invDist := 1.0 / dist
	ux := dx * invDist
	uy := dy * invDist

	coneW := 1.0
	if light.IsSpot {
		cosTheta := ux*light.SpotDir.X + uy*light.SpotDir.Y
		if cosTheta <= light.CosHalfCone {
			return 0, 0, 0, false
		}
		cosSpan := math.Max(0.06, (1.0-light.CosHalfCone)*0.30)
		t := Clamp((cosTheta-light.CosHalfCone)/cosSpan, 0.0, 1.0)
		coneW = t * t * (3.0 - 2.0*t)
	}

	u := 1.0 - dist/light.Radius
	smoothAtten := u * u * (3.0 - 2.0*u)
	strength = Clamp(light.Strength, 0.0, 1.0) * smoothAtten * coneW
	if strength <= 0.002 {
		return 0, 0, 0, false
	}

	projMag := baseLength * (0.55 + 0.70*u)
	angle = ux * projMag
	length = uy * projMag
	return angle, length, strength, true
}

func getShadowBlurShader() *ebiten.Shader {
	shadowBlurOnce.Do(func() {
		var err error
		shadowBlurShader, err = ebiten.NewShader(shadowBlurShaderSrc)
		if err != nil {
			panic("katsu2d: failed to compile shadow_blur.kage: " + err.Error())
		}
	})
	return shadowBlurShader
}

// ContactShadowTexture returns the shared 64x64 soft radial contact-shadow texture
// with premultiplied-white (a, a, a, a) quadratic falloff.
func ContactShadowTexture() *ebiten.Image {
	return contactShadowTexture()
}

// contactShadowTexture lazily generates and returns a shared 64x64 soft radial
// contact-shadow texture with premultiplied white (a, a, a, a) quadratic falloff.
func contactShadowTexture() *ebiten.Image {
	contactShadowOnce.Do(func() {
		pixels := make([]byte, contactShadowSize*contactShadowSize*4)
		const half = float64(contactShadowSize) * 0.5
		const invHalf = 1.0 / half
		for y := range contactShadowSize {
			dy := (float64(y) + 0.5 - half) * invHalf
			dy2 := dy * dy
			row := y * contactShadowSize * 4
			for x := range contactShadowSize {
				dx := (float64(x) + 0.5 - half) * invHalf
				r2 := dx*dx + dy2
				if r2 >= 1.0 {
					continue
				}
				t := 1.0 - r2
				v := uint8(math.Round(t * t * 255.0))
				idx := row + x*4
				pixels[idx] = v
				pixels[idx+1] = v
				pixels[idx+2] = v
				pixels[idx+3] = v
			}
		}
		img := ebiten.NewImage(contactShadowSize, contactShadowSize)
		img.WritePixels(pixels)
		contactShadowImg = img
	})
	return contactShadowImg
}

// ShadowOption configures a ShadowRenderSystem.
type ShadowOption func(*ShadowRenderSystem)

// ShadowSystemOption is an alias for ShadowOption.
type ShadowSystemOption = ShadowOption

// WithShadowComposited enables or disables single-pass offscreen mask compositing
// to prevent overlapping shadows from double-darkening.
func WithShadowComposited(enabled bool) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.composited = enabled
	}
}

// WithShadowBlur configures the 2-pass separable Kage Gaussian blur radius in pixels.
// Setting a positive radius implicitly enables composited mode.
func WithShadowBlur(radius float64) ShadowOption {
	return func(s *ShadowRenderSystem) {
		if radius < 0 {
			radius = 0
		}
		s.blurRadius = radius
		if radius > 0 {
			s.composited = true
		}
	}
}

// WithShadowBlurDownsample sets the resolution scale factor for offscreen shadow blur
// passes, clamped to [0.25, 1.0] (default 0.5 when blur is enabled).
func WithShadowBlurDownsample(scale float64) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.blurDownsample = Clamp(scale, minBlurDownsample, maxBlurDownsample)
	}
}

// WithShadowGlobalOpacity sets the uniform opacity applied when compositing
// the offscreen shadow mask onto the screen (default 0.45).
func WithShadowGlobalOpacity(opacity float64) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.globalOpacity = Clamp(opacity, 0.0, 1.0)
	}
}

// WithShadowContactMinOpacity sets a minimum ambient-occlusion opacity floor for ShadowTypeContact
// ground shadows so stones, bushes, and low objects stay visibly grounded even at night when
// global sunlight shadow opacity drops low (default 0 uses globalOpacity).
func WithShadowContactMinOpacity(minOpacity float64) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.contactMinOpacity = Clamp(minOpacity, 0.0, 1.0)
	}
}

// WithShadowGlobalColor sets an optional tint multiplier applied when compositing
// the offscreen shadow mask onto the screen.
func WithShadowGlobalColor(col color.RGBA) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.globalColor = col
		s.hasGlobalColor = true
	}
}

// WithShadowGlobalOffset sets a global world-space anchor offset applied to all
// projected, drop, and contact shadows rendered by ShadowRenderSystem.
func WithShadowGlobalOffset(offset Vector) ShadowOption {
	return func(s *ShadowRenderSystem) {
		s.globalOffset = offset
	}
}

// WithShadowFrustumMargin sets the extra world-space padding around ActiveCamera.ViewBounds
// used for shadow frustum culling (default 128).
func WithShadowFrustumMargin(margin float64) ShadowOption {
	return func(s *ShadowRenderSystem) {
		if margin < 0 {
			margin = 0
		}
		s.frustumMargin = margin
	}
}

type radialProjectedCaster struct {
	ent     teishoku.Entity
	t       TransformComponent
	sp      SpriteComponent
	sh      ShadowComponent
	tex     *ebiten.Image
	col     color.RGBA
	srcMinX float32
	srcMinY float32
	srcMaxX float32
	srcMaxY float32
}

type radialMesh3DCaster struct {
	ent  teishoku.Entity
	t    TransformComponent
	sh   ShadowComponent
	mesh *ShadowMesh3D
	col  color.RGBA
}

// ShadowRenderSystem renders projected, drop, contact, mesh3D, and reflection shadows
// with optional offscreen compositing and 2-pass separable Gaussian blur.
type ShadowRenderSystem struct {
	shadowFilter  *teishoku.Filter2[TransformComponent, ShadowComponent]
	lightFilter   *teishoku.Filter[ShadowLightComponent]
	spriteBuilder *teishoku.Builder[SpriteComponent]
	tmHandle      teishoku.ResourceHandle[TextureManager]
	camHandle     teishoku.ResourceHandle[ActiveCamera]
	meshRegHandle teishoku.ResourceHandle[ShadowMeshRegistry]
	meshReg       *ShadowMeshRegistry

	composited        bool
	blurRadius        float64
	blurDownsample    float64
	globalOpacity     float64
	contactMinOpacity float64
	globalColor       color.RGBA
	hasGlobalColor    bool
	globalOffset      Vector
	frustumMargin     float64

	quadVerts          [4]ebiten.Vertex
	quadIndices        [6]uint16
	fadeVerts          [6]ebiten.Vertex
	fadeInds           [12]uint16
	splitVerts         [8]ebiten.Vertex
	splitIndices       [18]uint16
	splitFadeVerts     [12]ebiten.Vertex
	splitFadeInds      [36]uint16
	capsuleVerts       [8]ebiten.Vertex
	screenVerts        [4]ebiten.Vertex
	contactMaskVerts   []ebiten.Vertex
	contactMaskInds    []uint16
	contactDirectVerts []ebiten.Vertex
	contactDirectInds  []uint16
	meshMaskVerts      []ebiten.Vertex
	meshMaskInds       []uint16
	meshDirectVerts    []ebiten.Vertex
	meshDirectInds     []uint16

	shadowBatch    *BatchRenderer
	shadowTarget   *ebiten.Image
	blurTarget     *ebiten.Image
	blurTempTarget *ebiten.Image

	blurShaderOpts  ebiten.DrawTrianglesShaderOptions
	scaleMaskOpts   ebiten.DrawTrianglesOptions
	compositeOpts   ebiten.DrawImageOptions
	dirHAny         any
	dirVAny         any
	tintPass1Any    any
	tintPass2       []float32
	tintPass2Any    any
	cachedRadius    float32
	cachedRadiusAny any

	lightingSys       *LightingSystem
	maskDrawers       []ShadowMaskDrawer
	contactAODrawers  []ShadowMaskDrawer
	radialMaskDrawers []RadialShadowMaskDrawer
	radialLightsBuf      []RadialShadowLight
	radialCastersBuf     []radialProjectedCaster
	radialMeshCastersBuf []radialMesh3DCaster
	lodDisabled          bool
	initialized          bool
}

// SetMeshRegistry binds a ShadowMeshRegistry used to resolve ShadowTypeMesh3D components.
// Passing nil falls back to the ShadowMeshRegistry world resource if registered.
func (s *ShadowRenderSystem) SetMeshRegistry(reg *ShadowMeshRegistry) {
	if s != nil {
		s.meshReg = reg
	}
}

// SetLightingSystem binds a LightingSystem so ShadowRenderSystem automatically projects
// 360-degree radial shadows for active shadow-casting point and spot lights inside the
// composited shadow mask pass. Passing nil disables radial light shadows.
func (s *ShadowRenderSystem) SetLightingSystem(ls *LightingSystem) {
	if s != nil {
		s.lightingSys = ls
	}
}

// AddMaskDrawer registers a custom drawer invoked during ShadowRenderSystem's composited
// shadow mask pass before Gaussian blur and final screen compositing.
func (s *ShadowRenderSystem) AddMaskDrawer(fn ShadowMaskDrawer) {
	if s != nil && fn != nil {
		s.maskDrawers = append(s.maskDrawers, fn)
	}
}

// ClearMaskDrawers removes all registered custom shadow mask drawers.
func (s *ShadowRenderSystem) ClearMaskDrawers() {
	if s != nil {
		clear(s.maskDrawers)
		s.maskDrawers = s.maskDrawers[:0]
	}
}

// AddContactAODrawer registers a custom ground ambient-occlusion drawer invoked during
// ShadowRenderSystem's Contact AO stage with contactMinOpacity respected so procedural
// systems stay visibly grounded even at night or under overcast lighting.
func (s *ShadowRenderSystem) AddContactAODrawer(fn ShadowMaskDrawer) {
	if s != nil && fn != nil {
		s.contactAODrawers = append(s.contactAODrawers, fn)
	}
}

// ClearContactAODrawers removes all registered ground Contact AO drawers.
func (s *ShadowRenderSystem) ClearContactAODrawers() {
	if s != nil {
		clear(s.contactAODrawers)
		s.contactAODrawers = s.contactAODrawers[:0]
	}
}

// AddRadialMaskDrawer registers a custom drawer invoked for each active radial shadow
// light inside ShadowRenderSystem's composited shadow mask pass before Gaussian blur.
func (s *ShadowRenderSystem) AddRadialMaskDrawer(fn RadialShadowMaskDrawer) {
	if s != nil && fn != nil {
		s.radialMaskDrawers = append(s.radialMaskDrawers, fn)
	}
}

// ClearRadialMaskDrawers removes all registered custom radial shadow mask drawers.
func (s *ShadowRenderSystem) ClearRadialMaskDrawers() {
	if s != nil {
		clear(s.radialMaskDrawers)
		s.radialMaskDrawers = s.radialMaskDrawers[:0]
	}
}

// SetLODEnabled enables or disables zoom-based blur skipping and small contact-shadow culling (default true).
// Passing false keeps shadow blur and all contact shadows active at every zoom level.
func (s *ShadowRenderSystem) SetLODEnabled(enabled bool) {
	if s != nil {
		s.lodDisabled = !enabled
	}
}

// NewShadowRenderSystem creates a new ShadowRenderSystem with pre-allocated rendering buffers.
func NewShadowRenderSystem(opts ...ShadowOption) *ShadowRenderSystem {
	tintPass2 := []float32{1, 1, 1, 1}
	s := &ShadowRenderSystem{
		blurDownsample:     defaultBlurDownsample,
		globalOpacity:      defaultShadowOpacity,
		globalColor:        color.RGBA{R: 255, G: 255, B: 255, A: 255},
		frustumMargin:      defaultShadowCullMargin,
		quadIndices:        [6]uint16{0, 1, 2, 0, 2, 3},
		fadeInds:           [12]uint16{0, 1, 3, 0, 3, 2, 2, 3, 5, 2, 5, 4},
		splitIndices:       [18]uint16{0, 1, 5, 0, 5, 4, 1, 2, 6, 1, 6, 5, 2, 3, 7, 2, 7, 6},
		splitFadeInds: [36]uint16{
			0, 1, 5, 0, 5, 4, 1, 2, 6, 1, 6, 5, 2, 3, 7, 2, 7, 6,
			4, 5, 9, 4, 9, 8, 5, 6, 10, 5, 10, 9, 6, 7, 11, 6, 11, 10,
		},
		contactMaskVerts:     make([]ebiten.Vertex, 0, 512),
		contactMaskInds:      make([]uint16, 0, 768),
		contactDirectVerts:   make([]ebiten.Vertex, 0, 512),
		contactDirectInds:    make([]uint16, 0, 768),
		meshMaskVerts:        make([]ebiten.Vertex, 0, 1024),
		meshMaskInds:         make([]uint16, 0, 2048),
		meshDirectVerts:      make([]ebiten.Vertex, 0, 512),
		meshDirectInds:       make([]uint16, 0, 1024),
		radialLightsBuf:      make([]RadialShadowLight, 0, maxRadialShadowLights),
		radialCastersBuf:     make([]radialProjectedCaster, 0, 128),
		radialMeshCastersBuf: make([]radialMesh3DCaster, 0, 64),
		dirHAny:            []float32{1, 0},
		dirVAny:            []float32{0, 1},
		tintPass1Any:       []float32{1, 1, 1, 1},
		tintPass2:          tintPass2,
		tintPass2Any:       tintPass2,
		cachedRadius:       -1,
	}
	s.blurShaderOpts.Uniforms = make(map[string]any, 4)
	s.scaleMaskOpts.Blend = scaleMaskBlend
	s.scaleMaskOpts.Address = ebiten.AddressUnsafe
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// SetComposited enables or disables single-pass offscreen shadow mask compositing.
func (s *ShadowRenderSystem) SetComposited(enabled bool) {
	s.composited = enabled
	if !enabled {
		s.Dispose()
	}
}

// SetBlurRadius sets the 2-pass Gaussian blur radius in pixels.
// Setting a positive radius implicitly enables composited mode.
func (s *ShadowRenderSystem) SetBlurRadius(radius float64) {
	if radius < 0 {
		radius = 0
	}
	s.blurRadius = radius
	if radius > 0 {
		s.composited = true
	} else {
		if s.blurTarget != nil {
			s.blurTarget.Deallocate()
			s.blurTarget = nil
		}
		if s.blurTempTarget != nil {
			s.blurTempTarget.Deallocate()
			s.blurTempTarget = nil
		}
	}
}

// SetBlurDownsample sets the resolution scale factor for offscreen shadow blur passes,
// clamped to [0.25, 1.0].
func (s *ShadowRenderSystem) SetBlurDownsample(scale float64) {
	s.blurDownsample = Clamp(scale, minBlurDownsample, maxBlurDownsample)
	if s.blurDownsample >= 1.0 && s.blurTempTarget != nil {
		s.blurTempTarget.Deallocate()
		s.blurTempTarget = nil
	}
}

// SetGlobalOpacity sets the uniform opacity used when compositing the offscreen shadow mask.
func (s *ShadowRenderSystem) SetGlobalOpacity(opacity float64) {
	s.globalOpacity = Clamp(opacity, 0.0, 1.0)
}

// SetGlobalOffset sets the world-space anchor offset applied to all rendered shadows.
func (s *ShadowRenderSystem) SetGlobalOffset(offset Vector) {
	if s == nil {
		return
	}
	s.globalOffset = offset
}

// GlobalOffset returns the world-space anchor offset applied to all rendered shadows.
func (s *ShadowRenderSystem) GlobalOffset() Vector {
	if s == nil {
		return Vector{}
	}
	return s.globalOffset
}

// IsComposited reports whether offscreen shadow mask compositing is enabled.
func (s *ShadowRenderSystem) IsComposited() bool {
	return s.composited
}

// BlurRadius returns the current Gaussian blur radius in pixels.
func (s *ShadowRenderSystem) BlurRadius() float64 {
	return s.blurRadius
}

// BlurDownsample returns the current offscreen shadow blur resolution scale factor.
func (s *ShadowRenderSystem) BlurDownsample() float64 {
	return s.blurDownsample
}

// Dispose releases all offscreen GPU render targets held by the system.
func (s *ShadowRenderSystem) Dispose() {
	if s.shadowTarget != nil {
		s.shadowTarget.Deallocate()
		s.shadowTarget = nil
	}
	if s.blurTarget != nil {
		s.blurTarget.Deallocate()
		s.blurTarget = nil
	}
	if s.blurTempTarget != nil {
		s.blurTempTarget.Deallocate()
		s.blurTempTarget = nil
	}
	s.blurShaderOpts.Images[0] = nil
	s.radialLightsBuf = s.radialLightsBuf[:0]
	clear(s.radialCastersBuf)
	s.radialCastersBuf = s.radialCastersBuf[:0]
	clear(s.radialMeshCastersBuf)
	s.radialMeshCastersBuf = s.radialMeshCastersBuf[:0]
}

// Initialize binds the system's ECS filters, builder, resource handles, and layout listener once.
func (s *ShadowRenderSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.shadowFilter = teishoku.NewFilter2[TransformComponent, ShadowComponent](w)
	s.lightFilter = teishoku.NewFilter[ShadowLightComponent](w)
	s.spriteBuilder = teishoku.NewBuilder[SpriteComponent](w)
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.meshRegHandle = teishoku.UseResource[ShadowMeshRegistry](w.Resources())

	Subscribe(w, s.onEngineLayoutChanged)
	s.initialized = true
}

func (s *ShadowRenderSystem) onEngineLayoutChanged(evt EngineLayoutChangedEvent) {
	if s.composited {
		s.ensureTargets(evt.Width, evt.Height, s.blurRadius > 0)
	}
}

func (s *ShadowRenderSystem) ensureShadowBatch() {
	if s.shadowBatch == nil {
		s.shadowBatch = NewBatchRenderer()
	}
}

func (s *ShadowRenderSystem) ensureTargets(width, height int, needBlur bool) {
	if width <= 0 || height <= 0 {
		return
	}
	if s.shadowTarget != nil {
		b := s.shadowTarget.Bounds()
		if b.Dx() != width || b.Dy() != height {
			s.shadowTarget.Deallocate()
			s.shadowTarget = nil
		}
	}
	if s.shadowTarget == nil {
		s.shadowTarget = newOffscreenImage(width, height)
	}

	if !needBlur {
		if s.blurRadius <= 0 {
			if s.blurTarget != nil {
				s.blurTarget.Deallocate()
				s.blurTarget = nil
			}
			if s.blurTempTarget != nil {
				s.blurTempTarget.Deallocate()
				s.blurTempTarget = nil
			}
		}
		return
	}

	scale := Clamp(s.blurDownsample, minBlurDownsample, maxBlurDownsample)
	blurW, blurH := width, height
	useDownsample := scale < 1.0
	if useDownsample {
		blurW = max(1, int(float64(width)*scale))
		blurH = max(1, int(float64(height)*scale))
	}

	if s.blurTarget != nil {
		b := s.blurTarget.Bounds()
		if b.Dx() != blurW || b.Dy() != blurH {
			s.blurTarget.Deallocate()
			s.blurTarget = nil
		}
	}
	if s.blurTarget == nil {
		s.blurTarget = newOffscreenImage(blurW, blurH)
	}

	if !useDownsample {
		if s.blurTempTarget != nil {
			s.blurTempTarget.Deallocate()
			s.blurTempTarget = nil
		}
		return
	}

	if s.blurTempTarget != nil {
		b := s.blurTempTarget.Bounds()
		if b.Dx() != blurW || b.Dy() != blurH {
			s.blurTempTarget.Deallocate()
			s.blurTempTarget = nil
		}
	}
	if s.blurTempTarget == nil {
		s.blurTempTarget = newOffscreenImage(blurW, blurH)
	}
}

func (s *ShadowRenderSystem) beginMask(rdr *BatchRenderer, screenW, screenH int, useBlur bool) bool {
	s.ensureTargets(screenW, screenH, useBlur)
	if s.shadowTarget == nil {
		return false
	}
	s.ensureShadowBatch()
	s.shadowTarget.Fill(color.RGBA{})
	s.shadowBatch.Begin(s.shadowTarget)
	if vm, hasVM := rdr.GetViewMatrix(); hasVM {
		s.shadowBatch.SetViewMatrix(vm)
	} else {
		s.shadowBatch.ResetViewMatrix()
	}
	return true
}

func appendContactQuad(verts []ebiten.Vertex, inds []uint16, quad *[4]ebiten.Vertex) ([]ebiten.Vertex, []uint16) {
	base := uint16(len(verts))
	verts = append(verts, quad[0], quad[1], quad[2], quad[3])
	inds = append(inds, base, base+1, base+2, base, base+2, base+3)
	return verts, inds
}

func appendIndexedVerts(dstVerts []ebiten.Vertex, dstInds []uint16, srcVerts []ebiten.Vertex, srcInds []uint16) ([]ebiten.Vertex, []uint16) {
	base := uint16(len(dstVerts))
	dstVerts = append(dstVerts, srcVerts...)
	for i := range srcInds {
		dstInds = append(dstInds, base+srcInds[i])
	}
	return dstVerts, dstInds
}

func applyGeoMToVerts(verts []ebiten.Vertex, camGeoM *ebiten.GeoM) {
	if camGeoM == nil || len(verts) == 0 {
		return
	}
	a := camGeoM.Element(0, 0)
	b := camGeoM.Element(0, 1)
	tx := camGeoM.Element(0, 2)
	c := camGeoM.Element(1, 0)
	d := camGeoM.Element(1, 1)
	ty := camGeoM.Element(1, 2)
	for i := range verts {
		x := float64(verts[i].DstX)
		y := float64(verts[i].DstY)
		verts[i].DstX = float32(a*x + b*y + tx)
		verts[i].DstY = float32(c*x + d*y + ty)
	}
}

func (s *ShadowRenderSystem) collectRadialShadowLights(w *teishoku.World, cam *ActiveCamera) float64 {
	s.radialLightsBuf = s.radialLightsBuf[:0]
	if s.lightingSys == nil || !s.lightingSys.IsEnabled() {
		return 0
	}
	lights := s.lightingSys.CollectFrameShadowLights(w, cam)
	if len(lights) == 0 {
		return 0
	}

	ambient, daylightFactor, flashBoost := s.lightingSys.resolveAmbientAndDaylightWithFlash(w, cam)
	ambLum := (0.299*float64(ambient.R) + 0.587*float64(ambient.G) + 0.114*float64(ambient.B)) / 255.0
	darkness := 1.0 - daylightFactor*0.85
	contrast := Clamp((1.0-ambLum)*1.05, 0.20, 1.0)
	flashWeight := 0.0
	if flashBoost > 0.02 {
		flashWeight = Clamp(flashBoost*1.15, 0.0, 1.0)
	}

	maxStrength := 0.0
	for i := range lights {
		lt := &lights[i]
		if lt.SkipRadialProjectedShadow {
			continue
		}
		if lt.DaylightShadowStrength <= 0.01 && (lt.Intensity < 0.45 || lt.Radius < 90.0) {
			continue
		}

		nightStr := Clamp(lt.Intensity/1.4, 0.0, 1.15) * darkness * contrast * 0.65
		dayStr := Clamp(lt.DaylightShadowStrength, 0.0, 1.0) * Clamp(lt.DaylightVisible, 0.0, 1.0) * daylightFactor * Clamp(lt.Intensity*0.75, 0.4, 1.2) * 0.62
		flashStr := 0.0
		if flashWeight > 0 {
			flashStr = Clamp(lt.DaylightShadowStrength, 0.0, 1.0) * flashWeight * Clamp(lt.Intensity*0.7, 0.45, 1.15) * 0.72
		}
		strength := Clamp(math.Max(nightStr, math.Max(dayStr, flashStr)), 0.0, 0.85)
		if strength <= 0.015 {
			continue
		}

		entry := RadialShadowLight{
			Pos:          lt.Pos,
			Radius:       lt.Radius,
			Strength:     strength,
			IsSpot:       lt.IsSpot,
			SpotDir:      lt.SpotDir,
			CosHalfCone:  lt.CosHalfCone,
			IgnoreEntity: lt.IgnoreEntity,
		}
		if len(s.radialLightsBuf) < maxRadialShadowLights {
			s.radialLightsBuf = append(s.radialLightsBuf, entry)
		} else {
			weakIdx := 0
			weakStr := s.radialLightsBuf[0].Strength
			for j := 1; j < len(s.radialLightsBuf); j++ {
				if s.radialLightsBuf[j].Strength < weakStr {
					weakStr = s.radialLightsBuf[j].Strength
					weakIdx = j
				}
			}
			if strength <= weakStr {
				continue
			}
			s.radialLightsBuf[weakIdx] = entry
		}
		if strength > maxStrength {
			maxStrength = strength
		}
	}
	return maxStrength
}

func scaleQuadVertexColor(verts *[4]ebiten.Vertex, k float32) {
	scaleSliceVertexColor(verts[:], k)
}

func scaleSliceVertexColor(verts []ebiten.Vertex, k float32) {
	for i := range verts {
		verts[i].ColorR *= k
		verts[i].ColorG *= k
		verts[i].ColorB *= k
		verts[i].ColorA *= k
	}
}

func sliceVertexBounds(verts []ebiten.Vertex, margin float64) Rectangle {
	if len(verts) == 0 {
		return Rectangle{}
	}
	minX := verts[0].DstX
	maxX := minX
	minY := verts[0].DstY
	maxY := minY
	for i := 1; i < len(verts); i++ {
		v := verts[i]
		if v.DstX < minX {
			minX = v.DstX
		} else if v.DstX > maxX {
			maxX = v.DstX
		}
		if v.DstY < minY {
			minY = v.DstY
		} else if v.DstY > maxY {
			maxY = v.DstY
		}
	}
	return Rectangle{
		Min: Vector{X: float64(minX) - margin, Y: float64(minY) - margin},
		Max: Vector{X: float64(maxX) + margin, Y: float64(maxY) + margin},
	}
}

func hasSplitBottomTrim(sh *ShadowComponent, dstH float64) bool {
	return sh != nil && sh.SplitBottomTrim > 0 && sh.SplitBottomTrim < dstH &&
		sh.SplitEndFrac > sh.SplitStartFrac && sh.SplitStartFrac >= 0 && sh.SplitEndFrac <= 1 &&
		math.Abs(sh.SplitBottomTrim-sh.BottomTrim) > 1e-4
}

// Draw renders all enabled ShadowComponents in the world.
func (s *ShadowRenderSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if w == nil || rdr == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	screen := rdr.GetScreen()
	if screen == nil {
		return
	}
	screenBounds := screen.Bounds()
	screenW, screenH := screenBounds.Dx(), screenBounds.Dy()
	if screenW <= 0 || screenH <= 0 {
		return
	}

	tm := s.tmHandle.Get()
	if tm == nil {
		tm = GetTextureManager(w)
		if tm == nil {
			return
		}
		s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	}

	cam := s.camHandle.Get()
	if cam == nil {
		if c := GetActiveCamera(w); c != nil {
			s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
			cam = c
		}
	}
	useCull := cam != nil && cam.HasCamera

	var light ShadowLightComponent
	var hasLight bool
	s.lightFilter.EachChunk(func(lights []ShadowLightComponent) {
		if hasLight {
			return
		}
		for i := range lights {
			if lights[i].Enabled {
				light = lights[i]
				hasLight = true
				return
			}
		}
	})

	useComposited := s.composited
	maxRadialStrength := s.collectRadialShadowLights(w, cam)
	hasRadialLights := len(s.radialLightsBuf) > 0

	effGlobalOpacity := s.globalOpacity
	sunMaskScale := 1.0
	if hasRadialLights {
		if useComposited {
			effGlobalOpacity = math.Max(s.globalOpacity, maxRadialStrength)
			if effGlobalOpacity > 0.001 {
				sunMaskScale = Clamp(s.globalOpacity/effGlobalOpacity, 0.0, 1.0)
			} else {
				sunMaskScale = 0.0
			}
		} else {
			effGlobalOpacity = maxRadialStrength
		}
	}

	effectiveBlur := s.blurRadius
	if hasLight && light.Softness > 0 && s.blurRadius > 0 {
		effectiveBlur = s.blurRadius * (1.0 + Clamp(light.Softness, 0.0, 1.0)*1.45)
	}
	useBlur := (useComposited || hasRadialLights) && effectiveBlur > 0
	if useBlur && !s.lodDisabled && cam != nil && cam.HasCamera && cam.Zoom > 0 && cam.Zoom < 0.58 {
		useBlur = false
	}
	contactAOInMainMask := useComposited && len(s.contactAODrawers) > 0 && s.globalOpacity >= s.contactMinOpacity && sunMaskScale > 0.001
	maskBegun := false
	needDeferredSunRescale := useComposited && (len(s.maskDrawers) > 0 || contactAOInMainMask) && sunMaskScale > 0.001 && sunMaskScale < 0.999

	s.contactMaskVerts = s.contactMaskVerts[:0]
	s.contactMaskInds = s.contactMaskInds[:0]
	s.contactDirectVerts = s.contactDirectVerts[:0]
	s.contactDirectInds = s.contactDirectInds[:0]
	s.meshMaskVerts = s.meshMaskVerts[:0]
	s.meshMaskInds = s.meshMaskInds[:0]
	s.meshDirectVerts = s.meshDirectVerts[:0]
	s.meshDirectInds = s.meshDirectInds[:0]
	s.radialCastersBuf = s.radialCastersBuf[:0]
	s.radialMeshCastersBuf = s.radialMeshCastersBuf[:0]

	var meshReg *ShadowMeshRegistry
	meshRegChecked := false

	chunks := s.shadowFilter.Chunks()
	for chunks.Next() {
		ents := chunks.Entities()
		transforms, shadows := chunks.Get()
		for i := range shadows {
			sh := &shadows[i]
			if !sh.Enabled {
				continue
			}

			angle := sh.Angle
			length := sh.Length
			col := sh.Color
			opacity := sh.Opacity
			extraOffset := s.globalOffset
			if sh.UseGlobalLight && hasLight {
				angle = light.Angle
				length = light.Length
				col = light.Color
				opacity = light.Opacity
				extraOffset.X += light.Offset.X
				extraOffset.Y += light.Offset.Y
			}

			t := &transforms[i]
			if sh.Type == ShadowTypeMesh3D {
				if !meshRegChecked {
					meshRegChecked = true
					meshReg = s.resolveMeshRegistry(w)
				}
				mesh := meshReg.Get(sh.MeshID)
				if mesh == nil || len(mesh.Vertices) == 0 || len(mesh.Indices) < 3 {
					continue
				}
				shScaleX, shScaleY := resolveShadowScale(sh)
				scaleMax := math.Max(1.0, math.Max(math.Abs(t.Scale.X), math.Abs(t.Scale.Y)))
				if hasRadialLights && !sh.PreserveColor {
					radialVisible := true
					if useCull {
						radExt := (float64(mesh.MaxR)*math.Abs(shScaleX) + float64(mesh.MaxZ)*math.Abs(shScaleY)*1.4) * scaleMax + 16.0
						radMargin := s.frustumMargin + radExt +
							math.Abs(sh.Offset.X+s.globalOffset.X) + math.Abs(sh.Offset.Y+s.globalOffset.Y) + math.Abs(sh.Elevation) +
							math.Abs(t.Origin.X) + math.Abs(t.Origin.Y)
						radialVisible = cam.IsPointVisible(Vector(t.Position), radMargin)
					}
					if radialVisible {
						radialCol := col
						if s.hasGlobalColor {
							radialCol = color.RGBA{R: 255, G: 255, B: 255, A: 255}
						}
						s.radialMeshCastersBuf = append(s.radialMeshCastersBuf, radialMesh3DCaster{
							ent:  ents[i],
							t:    *t,
							sh:   *sh,
							mesh: mesh,
							col:  radialCol,
						})
					}
				}
				if useCull {
					ext := (float64(mesh.MaxR)*math.Abs(shScaleX) + float64(mesh.MaxZ)*math.Abs(shScaleY)*math.Hypot(angle, length)) * scaleMax + 16.0
					coarseMargin := s.frustumMargin + ext +
						math.Abs(sh.Offset.X+extraOffset.X) + math.Abs(sh.Offset.Y+extraOffset.Y) + math.Abs(sh.Elevation) +
						math.Abs(t.Origin.X) + math.Abs(t.Origin.Y)
					if !cam.IsPointVisible(Vector(t.Position), coarseMargin) {
						continue
					}
				}
				toMask := useComposited && !sh.PreserveColor
				if toMask && sunMaskScale <= 0.001 {
					continue
				}
				drawCol := col
				var baseOpacity float64
				if toMask {
					baseOpacity = Clamp(sh.Opacity, 0.0, 1.0)
					if !needDeferredSunRescale {
						baseOpacity *= sunMaskScale
					}
					if s.hasGlobalColor {
						drawCol = color.RGBA{R: 255, G: 255, B: 255, A: 255}
					}
				} else {
					if sh.UseGlobalLight && hasLight && sh.Opacity > 0 {
						baseOpacity = Clamp(sh.Opacity*opacity, 0.0, 1.0)
					} else {
						baseOpacity = Clamp(opacity, 0.0, 1.0)
					}
				}
				if baseOpacity <= 0.001 {
					continue
				}
				if toMask {
					if len(s.meshMaskVerts) > 0 && len(s.meshMaskVerts)+len(mesh.Vertices) > maxMeshBatchVerts {
						maskBegun = s.flushMeshMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
					}
					startVert := len(s.meshMaskVerts)
					startInd := len(s.meshMaskInds)
					s.meshMaskVerts, s.meshMaskInds = appendProjectedMesh3D(
						s.meshMaskVerts, s.meshMaskInds,
						mesh, t, sh, extraOffset, angle, length,
						drawCol, baseOpacity, true,
					)
					if useCull && len(s.meshMaskVerts) > startVert {
						bounds := sliceVertexBounds(s.meshMaskVerts[startVert:], s.frustumMargin)
						if !cam.IsVisible(bounds) {
							s.meshMaskVerts = s.meshMaskVerts[:startVert]
							s.meshMaskInds = s.meshMaskInds[:startInd]
						}
					}
				} else {
					if len(s.meshDirectVerts) > 0 && len(s.meshDirectVerts)+len(mesh.Vertices) > maxMeshBatchVerts {
						s.flushMeshDirectBatch(rdr)
					}
					startVert := len(s.meshDirectVerts)
					startInd := len(s.meshDirectInds)
					s.meshDirectVerts, s.meshDirectInds = appendProjectedMesh3D(
						s.meshDirectVerts, s.meshDirectInds,
						mesh, t, sh, extraOffset, angle, length,
						drawCol, baseOpacity, false,
					)
					if useCull && len(s.meshDirectVerts) > startVert {
						bounds := sliceVertexBounds(s.meshDirectVerts[startVert:], s.frustumMargin)
						if !cam.IsVisible(bounds) {
							s.meshDirectVerts = s.meshDirectVerts[:startVert]
							s.meshDirectInds = s.meshDirectInds[:startInd]
						}
					}
				}
				continue
			}

			sp := s.spriteBuilder.Get(ents[i])

			var tex *ebiten.Image
			var srcMinX, srcMinY, srcMaxX, srcMaxY float32
			canCastRadial := hasRadialLights && sh.Type == ShadowTypeProjected && !sh.PreserveColor && sp != nil && sp.Width > 0 && sp.Height > 0
			if canCastRadial {
				tex = tm.Get(sp.TextureID)
				if tex != nil {
					srcMinX, srcMinY, srcMaxX, srcMaxY = resolveSpriteSourceBounds(sp, tex)
					radialVisible := true
					if useCull {
						scaleMax := math.Max(1.0, math.Max(math.Abs(t.Scale.X), math.Abs(t.Scale.Y)))
						radMargin := s.frustumMargin + math.Max(140.0, float64(sp.Height)*1.35)*scaleMax +
							math.Abs(sh.Offset.X+s.globalOffset.X) + math.Abs(sh.Offset.Y+s.globalOffset.Y) + math.Abs(sh.Elevation) +
							math.Abs(t.Origin.X) + math.Abs(t.Origin.Y)
						radialVisible = cam.IsPointVisible(Vector(t.Position), radMargin)
					}
					if radialVisible {
						radialCol := col
						if s.hasGlobalColor {
							radialCol = color.RGBA{R: 255, G: 255, B: 255, A: 255}
						}
						s.radialCastersBuf = append(s.radialCastersBuf, radialProjectedCaster{
							ent:     ents[i],
							t:       *t,
							sp:      *sp,
							sh:      *sh,
							tex:     tex,
							col:     radialCol,
							srcMinX: srcMinX,
							srcMinY: srcMinY,
							srcMaxX: srcMaxX,
							srcMaxY: srcMaxY,
						})
					}
				}
			}

			var fpMesh *ShadowMesh3D
			if sh.Type == ShadowTypeContactFootprint {
				if !meshRegChecked {
					meshRegChecked = true
					meshReg = s.resolveMeshRegistry(w)
				}
				fpMesh = meshReg.Get(sh.MeshID)
				if fpMesh == nil || len(fpMesh.Footprint) < 3 {
					continue
				}
			}

			if useCull {
				isContactLike := sh.Type == ShadowTypeContact || sh.Type == ShadowTypeContactCapsule || sh.Type == ShadowTypeContactFootprint
				if !s.lodDisabled && isContactLike && cam.Zoom > 0 && cam.Zoom < 0.60 {
					maxR := math.Max(sh.RadiusX, sh.RadiusY)
					switch sh.Type {
					case ShadowTypeContactCapsule:
						maxR = math.Max(math.Max(0, sh.RadiusX)+math.Max(0, sh.RadiusY), math.Max(0, sh.RadiusY))
					case ShadowTypeContactFootprint:
						shScaleX, shScaleY := resolveShadowScale(sh)
						maxR = float64(fpMesh.MaxR)*math.Max(math.Abs(shScaleX), math.Abs(shScaleY)) + math.Max(1.0, sh.RadiusX)
					}
					if maxR > 0 && maxR*2.0*cam.Zoom < 4.0 {
						continue
					}
				}
				scaleMax := math.Max(1.0, math.Max(math.Abs(t.Scale.X), math.Abs(t.Scale.Y)))
				ext := math.Max(110.0, math.Max(math.Abs(length), math.Abs(angle))*140.0) * scaleMax
				switch sh.Type {
				case ShadowTypeContact:
					rMax := math.Max(sh.RadiusX, sh.RadiusY) * math.Max(1.0, math.Max(math.Abs(sh.Scale.X), math.Abs(sh.Scale.Y)))
					ext = math.Max(ext, rMax*1.42)
				case ShadowTypeContactCapsule:
					sx := math.Abs(sh.Scale.X)
					if sx == 0 {
						sx = 1
					}
					sy := math.Abs(sh.Scale.Y)
					if sy == 0 {
						sy = 1
					}
					rMax := math.Max(0, sh.RadiusX)*sx + math.Max(0, sh.RadiusY)*sy
					ext = math.Max(ext, rMax*1.42)
				case ShadowTypeContactFootprint:
					shScaleX, shScaleY := resolveShadowScale(sh)
					rMax := float64(fpMesh.MaxR)*math.Max(math.Abs(shScaleX), math.Abs(shScaleY))*scaleMax + math.Max(1.0, sh.RadiusX)
					ext = math.Max(ext, rMax*1.42)
				}
				coarseMargin := s.frustumMargin + ext +
					math.Abs(sh.Offset.X+extraOffset.X) + math.Abs(sh.Offset.Y+extraOffset.Y) + math.Abs(sh.Elevation) +
					math.Abs(t.Origin.X) + math.Abs(t.Origin.Y)
				if !cam.IsPointVisible(Vector(t.Position), coarseMargin) {
					continue
				}
			}

			toMask := useComposited && !sh.PreserveColor
			isContactAO := sh.Type == ShadowTypeContact || sh.Type == ShadowTypeContactCapsule || sh.Type == ShadowTypeContactFootprint
			// Keep grounded ambient-occlusion contact shadows visibly dark even when nighttime sun
			// shadow opacity drops low (e.g. rocks & pebbles illuminated by a flashlight beam),
			// without inflating softer contact shadows above their authored opacity.
			drawOpacity := opacity
			if isContactAO {
				drawOpacity, toMask = resolveContactShadowMode(
					opacity, s.globalOpacity, s.contactMinOpacity, sunMaskScale,
					toMask, needDeferredSunRescale,
				)
			}
			if toMask && sunMaskScale <= 0.001 {
				continue
			}

			drawCol := col
			if toMask {
				if !isContactAO {
					drawOpacity = 1.0
					if !needDeferredSunRescale {
						drawOpacity *= sunMaskScale
					}
				}
				if s.hasGlobalColor {
					drawCol = color.RGBA{R: 255, G: 255, B: 255, A: 255}
				}
			}

			useSplit := false
			useFade := false
			useCapsuleAO := false
			usePlateau := isContactAO && sh.CoreRatio > 0.001
			switch sh.Type {
			case ShadowTypeContact:
				tex = contactShadowTexture()
				if usePlateau {
					cx, cy, rx, ry, effOpacity, ok := resolveContactEllipse(t, sp, sh, extraOffset, drawOpacity)
					if !ok {
						continue
					}
					if toMask {
						if len(s.contactMaskVerts)+contactDiscPlateauVerts > maxContactBatchVerts {
							maskBegun = s.flushContactMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
						}
						startV, startI := len(s.contactMaskVerts), len(s.contactMaskInds)
						s.contactMaskVerts, s.contactMaskInds = appendContactDiscPlateauVerts(
							s.contactMaskVerts, s.contactMaskInds,
							cx, cy, rx, ry, sh.Rotation, sh.CoreRatio,
							0, 0, contactShadowSize, contactShadowSize,
							drawCol, effOpacity,
						)
						if useCull && len(s.contactMaskVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactMaskVerts[startV:], s.frustumMargin)) {
							s.contactMaskVerts = s.contactMaskVerts[:startV]
							s.contactMaskInds = s.contactMaskInds[:startI]
						}
					} else {
						if len(s.contactDirectVerts)+contactDiscPlateauVerts > maxContactBatchVerts {
							s.flushContactDirectBatch(rdr)
						}
						startV, startI := len(s.contactDirectVerts), len(s.contactDirectInds)
						s.contactDirectVerts, s.contactDirectInds = appendContactDiscPlateauVerts(
							s.contactDirectVerts, s.contactDirectInds,
							cx, cy, rx, ry, sh.Rotation, sh.CoreRatio,
							0, 0, contactShadowSize, contactShadowSize,
							drawCol, effOpacity,
						)
						if useCull && len(s.contactDirectVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactDirectVerts[startV:], s.frustumMargin)) {
							s.contactDirectVerts = s.contactDirectVerts[:startV]
							s.contactDirectInds = s.contactDirectInds[:startI]
						}
					}
					continue
				}
				tb := tex.Bounds()
				if !buildContactShadowVerticesOffset(
					&s.quadVerts, t, sp, sh, extraOffset,
					float32(tb.Min.X), float32(tb.Min.Y), float32(tb.Max.X), float32(tb.Max.Y),
					drawCol, drawOpacity,
				) {
					continue
				}
			case ShadowTypeContactCapsule:
				tex = contactShadowTexture()
				shScaleX, shScaleY := resolveShadowScale(sh)
				halfLen := math.Max(0, sh.RadiusX) * shScaleX
				radius := sh.RadiusY * shScaleY
				if radius <= 0 {
					continue
				}
				elevScale, elevAlpha := resolveContactElevation(sh.Elevation)
				halfLen *= elevScale
				radius *= elevScale
				effOpacity := Clamp(drawOpacity, 0.0, 1.0) * elevAlpha
				cx, cy := resolveContactShadowAnchor(t, sp, sh, extraOffset)
				if usePlateau {
					if effOpacity <= 0.001 {
						continue
					}
					isDisc := halfLen <= 0.01
					needed := contactCapsulePlateauVerts
					if isDisc {
						needed = contactDiscPlateauVerts
					}
					if toMask {
						if len(s.contactMaskVerts)+needed > maxContactBatchVerts {
							maskBegun = s.flushContactMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
						}
						startV, startI := len(s.contactMaskVerts), len(s.contactMaskInds)
						if isDisc {
							effPerspY := sh.PerspectiveY
							if effPerspY <= 0 {
								effPerspY = 1.0
							}
							s.contactMaskVerts, s.contactMaskInds = appendContactDiscPlateauVerts(
								s.contactMaskVerts, s.contactMaskInds,
								cx, cy, radius, radius*effPerspY, 0, sh.CoreRatio,
								0, 0, contactShadowSize, contactShadowSize,
								drawCol, effOpacity,
							)
						} else {
							s.contactMaskVerts, s.contactMaskInds = appendContactCapsulePlateauVerts(
								s.contactMaskVerts, s.contactMaskInds,
								cx, cy, halfLen, radius, sh.Rotation, sh.PerspectiveY, sh.CoreRatio,
								0, 0, contactShadowSize, contactShadowSize,
								drawCol, effOpacity,
							)
						}
						if useCull && len(s.contactMaskVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactMaskVerts[startV:], s.frustumMargin)) {
							s.contactMaskVerts = s.contactMaskVerts[:startV]
							s.contactMaskInds = s.contactMaskInds[:startI]
						}
					} else {
						if len(s.contactDirectVerts)+needed > maxContactBatchVerts {
							s.flushContactDirectBatch(rdr)
						}
						startV, startI := len(s.contactDirectVerts), len(s.contactDirectInds)
						if isDisc {
							effPerspY := sh.PerspectiveY
							if effPerspY <= 0 {
								effPerspY = 1.0
							}
							s.contactDirectVerts, s.contactDirectInds = appendContactDiscPlateauVerts(
								s.contactDirectVerts, s.contactDirectInds,
								cx, cy, radius, radius*effPerspY, 0, sh.CoreRatio,
								0, 0, contactShadowSize, contactShadowSize,
								drawCol, effOpacity,
							)
						} else {
							s.contactDirectVerts, s.contactDirectInds = appendContactCapsulePlateauVerts(
								s.contactDirectVerts, s.contactDirectInds,
								cx, cy, halfLen, radius, sh.Rotation, sh.PerspectiveY, sh.CoreRatio,
								0, 0, contactShadowSize, contactShadowSize,
								drawCol, effOpacity,
							)
						}
						if useCull && len(s.contactDirectVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactDirectVerts[startV:], s.frustumMargin)) {
							s.contactDirectVerts = s.contactDirectVerts[:startV]
							s.contactDirectInds = s.contactDirectInds[:startI]
						}
					}
					continue
				}
				if halfLen <= 0.01 {
					if !buildContactDiscVertices(&s.quadVerts, cx, cy, radius, 0, 0, contactShadowSize, contactShadowSize, drawCol, effOpacity) {
						continue
					}
				} else {
					if !buildContactCapsuleVerticesPerspective(
						&s.capsuleVerts, cx, cy, halfLen, radius, sh.Rotation, sh.PerspectiveY,
						0, 0, contactShadowSize, contactShadowSize,
						drawCol, effOpacity,
					) {
						continue
					}
					useCapsuleAO = true
				}
			case ShadowTypeContactFootprint:
				tex = contactShadowTexture()
				shScaleX, shScaleY := resolveShadowScale(sh)
				esx := t.Scale.X
				if esx == 0 {
					esx = 1
				}
				esy := t.Scale.Y
				if esy == 0 {
					esy = 1
				}
				elevScale, elevAlpha := resolveContactElevation(sh.Elevation)
				effOpacity := Clamp(drawOpacity, 0.0, 1.0) * elevAlpha
				if effOpacity <= 0.001 {
					continue
				}
				cx, cy := resolveContactShadowAnchor(t, sp, sh, extraOffset)
				needed := contactFootprintMaxVerts(len(fpMesh.Footprint))
				if needed == 0 {
					continue
				}
				feather := math.Max(1.0, sh.RadiusX) * elevScale
				sx := esx * shScaleX * elevScale
				sy := esy * shScaleY * elevScale
				if toMask {
					if len(s.contactMaskVerts)+needed > maxContactBatchVerts {
						maskBegun = s.flushContactMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
					}
					startV, startI := len(s.contactMaskVerts), len(s.contactMaskInds)
					s.contactMaskVerts, s.contactMaskInds = appendContactFootprintVerts(
						s.contactMaskVerts, s.contactMaskInds,
						fpMesh.Footprint, cx, cy, sx, sy, t.Rotation, feather, sh.PerspectiveY,
						0, 0, contactShadowSize, contactShadowSize,
						drawCol, effOpacity,
					)
					if useCull && len(s.contactMaskVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactMaskVerts[startV:], s.frustumMargin)) {
						s.contactMaskVerts = s.contactMaskVerts[:startV]
						s.contactMaskInds = s.contactMaskInds[:startI]
					}
				} else {
					if len(s.contactDirectVerts)+needed > maxContactBatchVerts {
						s.flushContactDirectBatch(rdr)
					}
					startV, startI := len(s.contactDirectVerts), len(s.contactDirectInds)
					s.contactDirectVerts, s.contactDirectInds = appendContactFootprintVerts(
						s.contactDirectVerts, s.contactDirectInds,
						fpMesh.Footprint, cx, cy, sx, sy, t.Rotation, feather, sh.PerspectiveY,
						0, 0, contactShadowSize, contactShadowSize,
						drawCol, effOpacity,
					)
					if useCull && len(s.contactDirectVerts) > startV && !cam.IsVisible(sliceVertexBounds(s.contactDirectVerts[startV:], s.frustumMargin)) {
						s.contactDirectVerts = s.contactDirectVerts[:startV]
						s.contactDirectInds = s.contactDirectInds[:startI]
					}
				}
				continue
			case ShadowTypeProjected:
				if sp == nil || sp.Width <= 0 || sp.Height <= 0 {
					continue
				}
				if tex == nil {
					tex = tm.Get(sp.TextureID)
					if tex == nil {
						continue
					}
					srcMinX, srcMinY, srcMaxX, srcMaxY = resolveSpriteSourceBounds(sp, tex)
				}
				useSplit = hasSplitBottomTrim(sh, float64(sp.Height))
				useFade = sh.FadeOut && sh.FadeExponent > 1.0
				if useSplit {
					buildSplitProjectedShadowVerticesOffset(
						&s.splitVerts, t, sp, sh, extraOffset, angle, length,
						srcMinX, srcMinY, srcMaxX, srcMaxY,
						drawCol, drawOpacity, toMask, false,
					)
					if useFade {
						mr, mg, mb, ma := projectedFadeMidRGBA(drawCol, drawOpacity, sh.FadeAlpha, sh.FadeExponent, toMask, sh.PreserveColor)
						expandSplitProjectedFadeBands(&s.splitFadeVerts, &s.splitVerts, mr, mg, mb, ma)
						if toMask && drawOpacity < 0.999 {
							scaleSliceVertexColor(s.splitFadeVerts[:], float32(drawOpacity))
						}
					} else if toMask && drawOpacity < 0.999 {
						scaleSliceVertexColor(s.splitVerts[:], float32(drawOpacity))
					}
				} else {
					buildProjectedShadowVerticesOffset(
						&s.quadVerts, t, sp, sh, extraOffset, angle, length,
						srcMinX, srcMinY, srcMaxX, srcMaxY,
						drawCol, drawOpacity, toMask,
					)
					if useFade {
						mr, mg, mb, ma := projectedFadeMidRGBA(drawCol, drawOpacity, sh.FadeAlpha, sh.FadeExponent, toMask, sh.PreserveColor)
						expandProjectedQuadFadeBands(&s.fadeVerts, &s.quadVerts, mr, mg, mb, ma)
						if toMask && drawOpacity < 0.999 {
							scaleSliceVertexColor(s.fadeVerts[:], float32(drawOpacity))
						}
					} else if toMask && drawOpacity < 0.999 {
						scaleQuadVertexColor(&s.quadVerts, float32(drawOpacity))
					}
				}
			case ShadowTypeDrop:
				if sp == nil || sp.Width <= 0 || sp.Height <= 0 {
					continue
				}
				tex = tm.Get(sp.TextureID)
				if tex == nil {
					continue
				}
				srcMinX, srcMinY, srcMaxX, srcMaxY = resolveSpriteSourceBounds(sp, tex)
				buildDropShadowVerticesOffset(
					&s.quadVerts, t, sp, sh, extraOffset, angle,
					srcMinX, srcMinY, srcMaxX, srcMaxY,
					drawCol, drawOpacity, sh.PreserveColor,
				)
			default:
				continue
			}

			verts := s.quadVerts[:]
			inds := s.quadIndices[:]
			if useSplit {
				if useFade {
					verts = s.splitFadeVerts[:]
					inds = s.splitFadeInds[:]
				} else {
					verts = s.splitVerts[:]
					inds = s.splitIndices[:]
				}
			} else if useFade {
				verts = s.fadeVerts[:]
				inds = s.fadeInds[:]
			} else if useCapsuleAO {
				verts = s.capsuleVerts[:]
				inds = s.splitIndices[:]
			}

			if useCull {
				bounds := sliceVertexBounds(verts, s.frustumMargin)
				if !cam.IsVisible(bounds) {
					continue
				}
			}

			if isContactAO {
				if toMask {
					if len(s.contactMaskVerts)+len(verts) > maxContactBatchVerts {
						maskBegun = s.flushContactMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
					}
					s.contactMaskVerts, s.contactMaskInds = appendIndexedVerts(s.contactMaskVerts, s.contactMaskInds, verts, inds)
				} else {
					if len(s.contactDirectVerts)+len(verts) > maxContactBatchVerts {
						s.flushContactDirectBatch(rdr)
					}
					s.contactDirectVerts, s.contactDirectInds = appendIndexedVerts(s.contactDirectVerts, s.contactDirectInds, verts, inds)
				}
				continue
			}

			if toMask {
				if !maskBegun {
					maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
					if !maskBegun {
						continue
					}
				}
				s.shadowBatch.AddCustomMeshesWithBlend(verts, inds, tex, shadowMaskBlend)
			} else {
				rdr.AddCustomMeshes(verts, inds, tex)
			}
		}
	}

	maskBegun = s.flushContactMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
	s.flushContactDirectBatch(rdr)
	maskBegun = s.flushMeshMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
	s.flushMeshDirectBatch(rdr)

	if useComposited && sunMaskScale > 0.001 && len(s.maskDrawers) > 0 {
		if !maskBegun {
			maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
		}
		if maskBegun {
			for _, drawer := range s.maskDrawers {
				if drawer != nil {
					drawer(w, s.shadowBatch, tm, cam, light, hasLight)
				}
			}
		}
	}
	if contactAOInMainMask {
		if !maskBegun {
			maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
		}
		if maskBegun {
			for _, drawer := range s.contactAODrawers {
				if drawer != nil {
					drawer(w, s.shadowBatch, tm, cam, light, hasLight)
				}
			}
		}
	}

	if maskBegun && needDeferredSunRescale {
		s.shadowBatch.Flush()
		fw := float32(screenW)
		fh := float32(screenH)
		k := float32(sunMaskScale)
		s.screenVerts[0] = ebiten.Vertex{DstX: 0, DstY: 0, SrcX: 0.5, SrcY: 0.5, ColorR: k, ColorG: k, ColorB: k, ColorA: k}
		s.screenVerts[1] = ebiten.Vertex{DstX: fw, DstY: 0, SrcX: 0.5, SrcY: 0.5, ColorR: k, ColorG: k, ColorB: k, ColorA: k}
		s.screenVerts[2] = ebiten.Vertex{DstX: fw, DstY: fh, SrcX: 0.5, SrcY: 0.5, ColorR: k, ColorG: k, ColorB: k, ColorA: k}
		s.screenVerts[3] = ebiten.Vertex{DstX: 0, DstY: fh, SrcX: 0.5, SrcY: 0.5, ColorR: k, ColorG: k, ColorB: k, ColorA: k}
		s.shadowTarget.DrawTriangles(s.screenVerts[:], s.quadIndices[:], defaultWhiteImage(), &s.scaleMaskOpts)
	}

	if hasRadialLights && effGlobalOpacity > 0.001 && (len(s.radialCastersBuf) > 0 || len(s.radialMeshCastersBuf) > 0 || len(s.radialMaskDrawers) > 0) {
		invEff := 1.0 / effGlobalOpacity
		for ci := range s.radialCastersBuf {
			c := &s.radialCastersBuf[ci]
			objPos := Vector{
				X: c.t.Position.X + c.sh.Offset.X,
				Y: c.t.Position.Y + c.sh.Offset.Y,
			}
			useSplit := hasSplitBottomTrim(&c.sh, float64(c.sp.Height))
			refTrim := c.sh.BottomTrim
			if useSplit {
				refTrim = math.Min(refTrim, c.sh.SplitBottomTrim)
			}
			if refTrim > 0 && refTrim < float64(c.sp.Height) {
				ly := (float64(c.sp.Height) - refTrim - c.t.Offset.Y) * c.t.Scale.Y
				objPos.Y += ly
			}
			baseLen := 0.80
			if !c.sh.UseGlobalLight && math.Abs(c.sh.Length) > 0.01 {
				baseLen = Clamp(math.Abs(c.sh.Length), 0.35, 1.35)
			}
			for li := range s.radialLightsBuf {
				rl := &s.radialLightsBuf[li]
				if rl.IgnoreEntity != (teishoku.Entity{}) && c.ent == rl.IgnoreEntity {
					continue
				}
				if math.Abs(objPos.X-rl.Pos.X) >= rl.Radius || math.Abs(objPos.Y-rl.Pos.Y) >= rl.Radius {
					continue
				}
				angle, length, rStrength, ok := ComputeRadialShadowProjection(objPos, *rl, baseLen)
				if !ok {
					continue
				}
				maskAlpha := Clamp(rStrength*invEff, 0.0, 1.0)
				if maskAlpha <= 0.002 {
					continue
				}
				useFade := c.sh.FadeOut && c.sh.FadeExponent > 1.0
				verts := s.quadVerts[:]
				inds := s.quadIndices[:]
				if useSplit {
					buildSplitProjectedShadowVerticesOffset(
						&s.splitVerts, &c.t, &c.sp, &c.sh, s.globalOffset,
						angle, length, c.srcMinX, c.srcMinY, c.srcMaxX, c.srcMaxY,
						c.col, maskAlpha, false, true,
					)
					if useFade {
						mr, mg, mb, ma := projectedFadeMidRGBA(c.col, maskAlpha, c.sh.FadeAlpha, c.sh.FadeExponent, false, false)
						expandSplitProjectedFadeBands(&s.splitFadeVerts, &s.splitVerts, mr, mg, mb, ma)
						verts = s.splitFadeVerts[:]
						inds = s.splitFadeInds[:]
					} else {
						verts = s.splitVerts[:]
						inds = s.splitIndices[:]
					}
				} else {
					buildRadialProjectedShadowVerticesOffset(
						&s.quadVerts, &c.t, &c.sp, &c.sh, s.globalOffset,
						angle, length, c.srcMinX, c.srcMinY, c.srcMaxX, c.srcMaxY,
						c.col, maskAlpha,
					)
					if useFade {
						mr, mg, mb, ma := projectedFadeMidRGBA(c.col, maskAlpha, c.sh.FadeAlpha, c.sh.FadeExponent, false, false)
						expandProjectedQuadFadeBands(&s.fadeVerts, &s.quadVerts, mr, mg, mb, ma)
						verts = s.fadeVerts[:]
						inds = s.fadeInds[:]
					}
				}
				if useCull {
					bounds := sliceVertexBounds(verts, s.frustumMargin)
					if !cam.IsVisible(bounds) {
						continue
					}
				}
				if !maskBegun {
					maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
					if !maskBegun {
						continue
					}
				}
				s.shadowBatch.AddCustomMeshesWithBlend(verts, inds, c.tex, shadowMaskBlend)
			}
		}

		for ci := range s.radialMeshCastersBuf {
			c := &s.radialMeshCastersBuf[ci]
			objPos := Vector{
				X: c.t.Position.X - c.t.Origin.X + c.sh.Offset.X,
				Y: c.t.Position.Y - c.t.Origin.Y + c.sh.Offset.Y,
			}
			baseLen := 0.80
			if !c.sh.UseGlobalLight && math.Abs(c.sh.Length) > 0.01 {
				baseLen = Clamp(math.Abs(c.sh.Length), 0.35, 1.35)
			}
			shOpacity := Clamp(c.sh.Opacity, 0.0, 1.0)
			if shOpacity <= 0.001 {
				continue
			}
			for li := range s.radialLightsBuf {
				rl := &s.radialLightsBuf[li]
				if rl.IgnoreEntity != (teishoku.Entity{}) && c.ent == rl.IgnoreEntity {
					continue
				}
				if math.Abs(objPos.X-rl.Pos.X) >= rl.Radius || math.Abs(objPos.Y-rl.Pos.Y) >= rl.Radius {
					continue
				}
				angle, length, rStrength, ok := ComputeRadialShadowProjection(objPos, *rl, baseLen)
				if !ok {
					continue
				}
				maskAlpha := Clamp(rStrength*invEff*shOpacity, 0.0, 1.0)
				if maskAlpha <= 0.002 {
					continue
				}
				if len(s.meshMaskVerts) > 0 && len(s.meshMaskVerts)+len(c.mesh.Vertices) > maxMeshBatchVerts {
					maskBegun = s.flushMeshMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)
				}
				startVert := len(s.meshMaskVerts)
				startInd := len(s.meshMaskInds)
				s.meshMaskVerts, s.meshMaskInds = appendProjectedMesh3D(
					s.meshMaskVerts, s.meshMaskInds,
					c.mesh, &c.t, &c.sh, s.globalOffset,
					angle, length, c.col, maskAlpha, true,
				)
				if useCull && len(s.meshMaskVerts) > startVert {
					bounds := sliceVertexBounds(s.meshMaskVerts[startVert:], s.frustumMargin)
					if !cam.IsVisible(bounds) {
						s.meshMaskVerts = s.meshMaskVerts[:startVert]
						s.meshMaskInds = s.meshMaskInds[:startInd]
					}
				}
			}
		}
		maskBegun = s.flushMeshMaskBatch(rdr, screenW, screenH, useBlur, maskBegun)

		if len(s.radialMaskDrawers) > 0 {
			if maskBegun {
				s.shadowBatch.Flush()
			}
			var camGeoM ebiten.GeoM
			if vm, hasVM := rdr.GetViewMatrix(); hasVM {
				camGeoM = vm
			} else if cam != nil && cam.HasCamera {
				camGeoM = cam.ViewMatrix
			}
			for li := range s.radialLightsBuf {
				rl := s.radialLightsBuf[li]
				rl.Strength = Clamp(rl.Strength*invEff, 0.0, 1.0)
				if rl.Strength <= 0.002 {
					continue
				}
				for _, drawer := range s.radialMaskDrawers {
					if drawer == nil {
						continue
					}
					if !maskBegun {
						maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
						if !maskBegun {
							break
						}
					}
					drawer(w, s.shadowTarget, camGeoM, rl)
				}
			}
		}
	}

	s.radialCastersBuf = s.radialCastersBuf[:0]
	clear(s.radialMeshCastersBuf)
	s.radialMeshCastersBuf = s.radialMeshCastersBuf[:0]

	if maskBegun {
		s.shadowBatch.Flush()
		rdr.Flush()
		s.compositeMask(screen, screenW, screenH, useBlur, effGlobalOpacity, effectiveBlur)
	}

	if len(s.contactAODrawers) > 0 && !contactAOInMainMask {
		aoOpacity := math.Max(s.globalOpacity, s.contactMinOpacity)
		if aoOpacity > 0.001 {
			if !maskBegun {
				rdr.Flush()
			}
			if s.beginMask(rdr, screenW, screenH, useBlur) {
				for _, drawer := range s.contactAODrawers {
					if drawer != nil {
						drawer(w, s.shadowBatch, tm, cam, light, hasLight)
					}
				}
				s.shadowBatch.Flush()
				s.compositeMask(screen, screenW, screenH, useBlur, aoOpacity, effectiveBlur)
			}
		}
	}
}

func (s *ShadowRenderSystem) compositeMask(screen *ebiten.Image, screenW, screenH int, useBlur bool, opacity, blurRadius float64) {
	a := float32(Clamp(opacity, 0.0, 1.0))
	var tr, tg, tb, ta float32
	if s.hasGlobalColor {
		const inv255 = float32(1.0 / 255.0)
		ca := float32(s.globalColor.A) * inv255
		ta = a * ca
		tr = float32(s.globalColor.R) * inv255 * ta
		tg = float32(s.globalColor.G) * inv255 * ta
		tb = float32(s.globalColor.B) * inv255 * ta
	} else {
		tr, tg, tb, ta = a, a, a, a
	}

	screenBounds := screen.Bounds()
	if useBlur && s.blurTarget != nil {
		shader := getShadowBlurShader()
		scale := Clamp(s.blurDownsample, minBlurDownsample, maxBlurDownsample)
		if scale < 1.0 && s.blurTempTarget != nil {
			tempBounds := s.blurTempTarget.Bounds()
			blurW, blurH := tempBounds.Dx(), tempBounds.Dy()

			s.blurTempTarget.Fill(color.RGBA{})
			s.compositeOpts.GeoM.Reset()
			s.compositeOpts.GeoM.Scale(float64(blurW)/float64(screenW), float64(blurH)/float64(screenH))
			s.compositeOpts.ColorScale.Reset()
			s.compositeOpts.Filter = ebiten.FilterLinear
			s.blurTempTarget.DrawImage(s.shadowTarget, &s.compositeOpts)

			bw := float32(blurW)
			bh := float32(blurH)
			s.screenVerts[0] = ebiten.Vertex{DstX: 0, DstY: 0, SrcX: 0, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.screenVerts[1] = ebiten.Vertex{DstX: bw, DstY: 0, SrcX: bw, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.screenVerts[2] = ebiten.Vertex{DstX: bw, DstY: bh, SrcX: bw, SrcY: bh, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
			s.screenVerts[3] = ebiten.Vertex{DstX: 0, DstY: bh, SrcX: 0, SrcY: bh, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}

			radius32 := float32(blurRadius * scale)
			if radius32 != s.cachedRadius || s.cachedRadiusAny == nil {
				s.cachedRadius = radius32
				s.cachedRadiusAny = radius32
				s.blurShaderOpts.Uniforms["Radius"] = s.cachedRadiusAny
			}

			s.blurTarget.Fill(color.RGBA{})
			s.blurShaderOpts.Images[0] = s.blurTempTarget
			s.blurShaderOpts.Uniforms["Direction"] = s.dirHAny
			s.blurShaderOpts.Uniforms["Tint"] = s.tintPass1Any
			s.blurTarget.DrawTrianglesShader(s.screenVerts[:], s.quadIndices[:], shader, &s.blurShaderOpts)

			s.blurTempTarget.Fill(color.RGBA{})
			s.blurShaderOpts.Images[0] = s.blurTarget
			s.blurShaderOpts.Uniforms["Direction"] = s.dirVAny
			s.blurShaderOpts.Uniforms["Tint"] = s.tintPass1Any
			s.blurTempTarget.DrawTrianglesShader(s.screenVerts[:], s.quadIndices[:], shader, &s.blurShaderOpts)
			s.blurShaderOpts.Images[0] = nil

			s.compositeOpts.GeoM.Reset()
			s.compositeOpts.GeoM.Scale(float64(screenW)/float64(blurW), float64(screenH)/float64(blurH))
			if screenBounds.Min.X != 0 || screenBounds.Min.Y != 0 {
				s.compositeOpts.GeoM.Translate(float64(screenBounds.Min.X), float64(screenBounds.Min.Y))
			}
			s.compositeOpts.ColorScale.Reset()
			s.compositeOpts.ColorScale.Scale(tr, tg, tb, ta)
			s.compositeOpts.Filter = ebiten.FilterLinear
			screen.DrawImage(s.blurTempTarget, &s.compositeOpts)
			return
		}

		s.blurTarget.Fill(color.RGBA{})

		fw := float32(screenW)
		fh := float32(screenH)
		s.screenVerts[0] = ebiten.Vertex{DstX: 0, DstY: 0, SrcX: 0, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
		s.screenVerts[1] = ebiten.Vertex{DstX: fw, DstY: 0, SrcX: fw, SrcY: 0, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
		s.screenVerts[2] = ebiten.Vertex{DstX: fw, DstY: fh, SrcX: fw, SrcY: fh, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}
		s.screenVerts[3] = ebiten.Vertex{DstX: 0, DstY: fh, SrcX: 0, SrcY: fh, ColorR: 1, ColorG: 1, ColorB: 1, ColorA: 1}

		radius32 := float32(blurRadius)
		if radius32 != s.cachedRadius || s.cachedRadiusAny == nil {
			s.cachedRadius = radius32
			s.cachedRadiusAny = radius32
			s.blurShaderOpts.Uniforms["Radius"] = s.cachedRadiusAny
		}
		s.blurShaderOpts.Images[0] = s.shadowTarget
		s.blurShaderOpts.Uniforms["Direction"] = s.dirHAny
		s.blurShaderOpts.Uniforms["Tint"] = s.tintPass1Any
		s.blurTarget.DrawTrianglesShader(s.screenVerts[:], s.quadIndices[:], shader, &s.blurShaderOpts)

		if screenBounds.Min.X != 0 || screenBounds.Min.Y != 0 {
			dx0 := float32(screenBounds.Min.X)
			dy0 := float32(screenBounds.Min.Y)
			dx1 := float32(screenBounds.Max.X)
			dy1 := float32(screenBounds.Max.Y)
			s.screenVerts[0].DstX, s.screenVerts[0].DstY = dx0, dy0
			s.screenVerts[1].DstX, s.screenVerts[1].DstY = dx1, dy0
			s.screenVerts[2].DstX, s.screenVerts[2].DstY = dx1, dy1
			s.screenVerts[3].DstX, s.screenVerts[3].DstY = dx0, dy1
		}

		s.tintPass2[0] = tr
		s.tintPass2[1] = tg
		s.tintPass2[2] = tb
		s.tintPass2[3] = ta
		s.blurShaderOpts.Images[0] = s.blurTarget
		s.blurShaderOpts.Uniforms["Direction"] = s.dirVAny
		s.blurShaderOpts.Uniforms["Tint"] = s.tintPass2Any
		screen.DrawTrianglesShader(s.screenVerts[:], s.quadIndices[:], shader, &s.blurShaderOpts)
		s.blurShaderOpts.Images[0] = nil
		return
	}

	s.compositeOpts.GeoM.Reset()
	if screenBounds.Min.X != 0 || screenBounds.Min.Y != 0 {
		s.compositeOpts.GeoM.Translate(float64(screenBounds.Min.X), float64(screenBounds.Min.Y))
	}
	s.compositeOpts.ColorScale.Reset()
	s.compositeOpts.ColorScale.Scale(tr, tg, tb, ta)
	s.compositeOpts.Filter = ebiten.FilterNearest
	screen.DrawImage(s.shadowTarget, &s.compositeOpts)
}

const projectedShadowFadeMidFrac = 0.45

func projectedFadeMidRGBA(col color.RGBA, opacity, fadeAlpha, fadeExp float64, isMask, preserveColor bool) (float32, float32, float32, float32) {
	baseAlpha := Clamp(opacity, 0.0, 1.0)
	if isMask {
		baseAlpha = 1.0
	}
	tipAlpha := baseAlpha * Clamp(fadeAlpha, 0.0, 1.0)
	midAlpha := tipAlpha + (baseAlpha-tipAlpha)*math.Pow(1.0-projectedShadowFadeMidFrac, fadeExp)
	return premultipliedShadowRGBA(col, midAlpha, preserveColor && !isMask)
}

func expandProjectedQuadFadeBands(dst *[6]ebiten.Vertex, quad *[4]ebiten.Vertex, mr, mg, mb, ma float32) {
	const f = float32(projectedShadowFadeMidFrac)
	bl, br, tr, tl := quad[0], quad[1], quad[2], quad[3]
	dst[0] = bl
	dst[1] = br
	dst[2] = ebiten.Vertex{
		DstX: bl.DstX + (tl.DstX-bl.DstX)*f, DstY: bl.DstY + (tl.DstY-bl.DstY)*f,
		SrcX: bl.SrcX + (tl.SrcX-bl.SrcX)*f, SrcY: bl.SrcY + (tl.SrcY-bl.SrcY)*f,
		ColorR: mr, ColorG: mg, ColorB: mb, ColorA: ma,
	}
	dst[3] = ebiten.Vertex{
		DstX: br.DstX + (tr.DstX-br.DstX)*f, DstY: br.DstY + (tr.DstY-br.DstY)*f,
		SrcX: br.SrcX + (tr.SrcX-br.SrcX)*f, SrcY: br.SrcY + (tr.SrcY-br.SrcY)*f,
		ColorR: mr, ColorG: mg, ColorB: mb, ColorA: ma,
	}
	dst[4] = tl
	dst[5] = tr
}

func expandSplitProjectedFadeBands(dst *[12]ebiten.Vertex, split *[8]ebiten.Vertex, mr, mg, mb, ma float32) {
	const f = float32(projectedShadowFadeMidFrac)
	for c := range 4 {
		b := split[c]
		t := split[4+c]
		dst[c] = b
		dst[4+c] = ebiten.Vertex{
			DstX: b.DstX + (t.DstX-b.DstX)*f, DstY: b.DstY + (t.DstY-b.DstY)*f,
			SrcX: b.SrcX + (t.SrcX-b.SrcX)*f, SrcY: b.SrcY + (t.SrcY-b.SrcY)*f,
			ColorR: mr, ColorG: mg, ColorB: mb, ColorA: ma,
		}
		dst[8+c] = t
	}
}

func premultipliedShadowRGBA(col color.RGBA, alpha float64, preserveColor bool) (float32, float32, float32, float32) {
	a := float32(Clamp(alpha, 0.0, 1.0))
	if preserveColor {
		return a, a, a, a
	}
	const inv255 = float32(1.0 / 255.0)
	ca := a * float32(col.A) * inv255
	return float32(col.R) * inv255 * ca,
		float32(col.G) * inv255 * ca,
		float32(col.B) * inv255 * ca,
		ca
}

func (s *ShadowRenderSystem) resolveMeshRegistry(w *teishoku.World) *ShadowMeshRegistry {
	if s.meshReg != nil {
		return s.meshReg
	}
	if reg := s.meshRegHandle.Get(); reg != nil {
		return reg
	}
	if reg, _ := teishoku.GetResource[ShadowMeshRegistry](w.Resources()); reg != nil {
		s.meshRegHandle = teishoku.UseResource[ShadowMeshRegistry](w.Resources())
		return reg
	}
	return nil
}

func (s *ShadowRenderSystem) flushContactMaskBatch(rdr *BatchRenderer, screenW, screenH int, useBlur, maskBegun bool) bool {
	if len(s.contactMaskVerts) == 0 {
		return maskBegun
	}
	if !maskBegun {
		maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
	}
	if maskBegun {
		s.shadowBatch.AddCustomMeshesWithBlend(s.contactMaskVerts, s.contactMaskInds, contactShadowTexture(), shadowMaskBlend)
	}
	s.contactMaskVerts = s.contactMaskVerts[:0]
	s.contactMaskInds = s.contactMaskInds[:0]
	return maskBegun
}

func (s *ShadowRenderSystem) flushContactDirectBatch(rdr *BatchRenderer) {
	if len(s.contactDirectVerts) == 0 {
		return
	}
	rdr.AddCustomMeshes(s.contactDirectVerts, s.contactDirectInds, contactShadowTexture())
	s.contactDirectVerts = s.contactDirectVerts[:0]
	s.contactDirectInds = s.contactDirectInds[:0]
}

func (s *ShadowRenderSystem) flushMeshMaskBatch(rdr *BatchRenderer, screenW, screenH int, useBlur, maskBegun bool) bool {
	if len(s.meshMaskVerts) == 0 {
		return maskBegun
	}
	if !maskBegun {
		maskBegun = s.beginMask(rdr, screenW, screenH, useBlur)
	}
	if maskBegun {
		s.shadowBatch.AddCustomMeshesWithBlend(s.meshMaskVerts, s.meshMaskInds, defaultWhiteImage(), shadowMaskBlend)
	}
	s.meshMaskVerts = s.meshMaskVerts[:0]
	s.meshMaskInds = s.meshMaskInds[:0]
	return maskBegun
}

func (s *ShadowRenderSystem) flushMeshDirectBatch(rdr *BatchRenderer) {
	if len(s.meshDirectVerts) == 0 {
		return
	}
	rdr.AddCustomMeshes(s.meshDirectVerts, s.meshDirectInds, defaultWhiteImage())
	s.meshDirectVerts = s.meshDirectVerts[:0]
	s.meshDirectInds = s.meshDirectInds[:0]
}

func appendProjectedMesh3D(
	verts []ebiten.Vertex,
	inds []uint16,
	mesh *ShadowMesh3D,
	t *TransformComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle, length float64,
	col color.RGBA,
	baseOpacity float64,
	toMask bool,
) ([]ebiten.Vertex, []uint16) {
	_ = toMask
	if mesh == nil || t == nil || sh == nil || len(mesh.Vertices) == 0 || len(mesh.Indices) < 3 {
		return verts, inds
	}
	if len(verts)+len(mesh.Vertices) > maxVertices {
		return verts, inds
	}
	esx := t.Scale.X
	if esx == 0 {
		esx = 1
	}
	esy := t.Scale.Y
	if esy == 0 {
		esy = 1
	}
	absESY := math.Abs(esy)
	shScaleX, shScaleY := resolveShadowScale(sh)

	worldX := t.Position.X - t.Origin.X + sh.Offset.X + extraOffset.X
	worldY := t.Position.Y - t.Origin.Y + sh.Offset.Y + extraOffset.Y

	rotated := t.Rotation != 0
	var sinR, cosR float64
	if rotated {
		sinR, cosR = math.Sincos(t.Rotation)
	}

	projX := absESY * shScaleY * angle
	projY := absESY * shScaleY * length
	clampedBase := Clamp(baseOpacity, 0.0, 1.0)
	useFade := sh.FadeOut && mesh.MaxZ > 1e-4
	invMaxZ := 0.0
	if useFade {
		invMaxZ = 1.0 / float64(mesh.MaxZ)
	}
	useExp := sh.FadeExponent > 1.0
	tipFrac := Clamp(sh.FadeAlpha, 0.0, 1.0)
	fadeSpan := 1.0 - tipFrac

	baseVertIdx := uint16(len(verts))
	for i := range mesh.Vertices {
		v := mesh.Vertices[i]
		lx := float64(v.X) * esx * shScaleX
		ly := float64(v.Y) * esy * shScaleX
		lz := float64(v.Z)
		var rx, ry float64
		if rotated {
			rx = lx*cosR - ly*sinR
			ry = lx*sinR + ly*cosR
		} else {
			rx = lx
			ry = ly
		}
		px := worldX + rx + lz*projX
		py := worldY + ry + lz*projY

		vAlpha := clampedBase
		if useFade {
			hFrac := Clamp(lz*invMaxZ, 0.0, 1.0)
			fadeT := 1.0 - hFrac
			if useExp {
				fadeT = math.Pow(fadeT, sh.FadeExponent)
			}
			vAlpha *= tipFrac + fadeSpan*fadeT
		}
		cr, cg, cb, ca := premultipliedShadowRGBA(col, vAlpha, false)
		verts = append(verts, ebiten.Vertex{
			DstX: float32(px), DstY: float32(py),
			SrcX: 0.5, SrcY: 0.5,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		})
	}
	for i := range mesh.Indices {
		inds = append(inds, baseVertIdx+mesh.Indices[i])
	}
	return verts, inds
}

// buildProjectedShadowVertices populates dst with 4 vertices representing a projected
// cast shadow (or reflection) anchored at the caster's base.
func buildProjectedShadowVertices(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	angle, length float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
	isMask bool,
) {
	buildProjectedShadowVerticesOffset(
		dst, t, sp, sh, Vector{}, angle, length,
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		col, opacity, isMask,
	)
}

type projectedShadowFrame struct {
	shScaleX, shScaleY float64
	dstW, effH         float64
	absESX, absESY     float64
	lx0, lx1, ly       float64
	sMinX, sMaxX       float32
	effSrcMaxY         float32
}

func resolveProjectedShadowFrame(
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
) projectedShadowFrame {
	shScaleX := sh.Scale.X
	if shScaleX == 0 {
		shScaleX = 1
	}
	shScaleY := sh.Scale.Y
	if shScaleY == 0 {
		shScaleY = 1
	}

	dstW := float64(sp.Width)
	dstH := float64(sp.Height)
	effH := dstH
	effSrcMaxY := srcMaxY
	if sh.BottomTrim > 0 && sh.BottomTrim < dstH {
		srcH := float64(srcMaxY - srcMinY)
		effH = dstH - sh.BottomTrim
		effSrcMaxY = srcMaxY - float32(sh.BottomTrim*srcH/dstH)
	}

	lx0 := -t.Offset.X * t.Scale.X
	lx1 := (dstW - t.Offset.X) * t.Scale.X
	ly := (effH - t.Offset.Y) * t.Scale.Y

	sMinX, sMaxX := srcMinX, srcMaxX
	if lx0 > lx1 {
		lx0, lx1 = lx1, lx0
		sMinX, sMaxX = sMaxX, sMinX
	}

	return projectedShadowFrame{
		shScaleX:   shScaleX,
		shScaleY:   shScaleY,
		dstW:       dstW,
		effH:       effH,
		absESX:     math.Abs(t.Scale.X),
		absESY:     math.Abs(t.Scale.Y),
		lx0:        lx0,
		lx1:        lx1,
		ly:         ly,
		sMinX:      sMinX,
		sMaxX:      sMaxX,
		effSrcMaxY: effSrcMaxY,
	}
}

func finalizeProjectedShadowQuad(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle float64,
	bx0, by0, bx1, by1, skewX, projY float64,
	sMinX, srcMinY, sMaxX, effSrcMaxY float32,
	col color.RGBA,
	opacity float64,
	isMask bool,
) {
	if t.Rotation != 0 {
		sin, cos := math.Sincos(t.Rotation)
		bx0, by0 = bx0*cos-by0*sin, bx0*sin+by0*cos
		bx1, by1 = bx1*cos-by1*sin, bx1*sin+by1*cos
	}

	elevX := sh.Elevation * angle
	elevY := sh.Elevation * 0.5
	tx := t.Position.X - t.Origin.X + sh.Offset.X + extraOffset.X + elevX
	ty := t.Position.Y - t.Origin.Y + sh.Offset.Y + extraOffset.Y + elevY
	bx0 += tx
	by0 += ty
	bx1 += tx
	by1 += ty

	tx0 := bx0 + skewX
	ty0 := by0 + projY
	tx1 := bx1 + skewX
	ty1 := by1 + projY

	baseAlpha := Clamp(opacity, 0.0, 1.0)
	if isMask {
		baseAlpha = 1.0
	}
	tipAlpha := baseAlpha
	if sh.FadeOut {
		tipAlpha = baseAlpha * Clamp(sh.FadeAlpha, 0.0, 1.0)
	}

	preserve := sh.PreserveColor && !isMask
	baseR, baseG, baseB, baseA := premultipliedShadowRGBA(col, baseAlpha, preserve)
	tipR, tipG, tipB, tipA := premultipliedShadowRGBA(col, tipAlpha, preserve)

	dst[0] = ebiten.Vertex{
		DstX: float32(bx0), DstY: float32(by0),
		SrcX: sMinX, SrcY: effSrcMaxY,
		ColorR: baseR, ColorG: baseG, ColorB: baseB, ColorA: baseA,
	}
	dst[1] = ebiten.Vertex{
		DstX: float32(bx1), DstY: float32(by1),
		SrcX: sMaxX, SrcY: effSrcMaxY,
		ColorR: baseR, ColorG: baseG, ColorB: baseB, ColorA: baseA,
	}
	dst[2] = ebiten.Vertex{
		DstX: float32(tx1), DstY: float32(ty1),
		SrcX: sMaxX, SrcY: srcMinY,
		ColorR: tipR, ColorG: tipG, ColorB: tipB, ColorA: tipA,
	}
	dst[3] = ebiten.Vertex{
		DstX: float32(tx0), DstY: float32(ty0),
		SrcX: sMinX, SrcY: srcMinY,
		ColorR: tipR, ColorG: tipG, ColorB: tipB, ColorA: tipA,
	}
}

func buildProjectedShadowVerticesOffset(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle, length float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
	isMask bool,
) {
	f := resolveProjectedShadowFrame(t, sp, sh, srcMinX, srcMinY, srcMaxX, srcMaxY)
	bx0, bx1 := f.lx0, f.lx1
	if f.shScaleX != 1 {
		midX := (bx0 + bx1) * 0.5
		halfW := (bx1 - bx0) * 0.5 * f.shScaleX
		bx0 = midX - halfW
		bx1 = midX + halfW
	}
	skewX := f.effH * angle * f.absESY * f.shScaleY
	projY := f.effH * length * f.absESY * f.shScaleY
	finalizeProjectedShadowQuad(
		dst, t, sh, extraOffset, angle,
		bx0, f.ly, bx1, f.ly, skewX, projY,
		f.sMinX, srcMinY, f.sMaxX, f.effSrcMaxY,
		col, opacity, isMask,
	)
}

func buildRadialProjectedShadowVerticesOffset(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle, length float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) {
	f := resolveProjectedShadowFrame(t, sp, sh, srcMinX, srcMinY, srcMaxX, srcMaxY)
	midX := (f.lx0 + f.lx1) * 0.5
	halfW := (f.lx1 - f.lx0) * 0.5 * f.shScaleX

	mag := math.Hypot(angle, length)
	dirX, dirY := 0.0, 1.0
	if mag > 1e-6 {
		inv := 1.0 / mag
		dirX, dirY = angle*inv, length*inv
	}
	perpX := halfW
	perpY := Clamp(dirX*(1.0-math.Abs(dirY))*halfW*0.10, -2.6, 2.6)

	projScale := f.effH * f.absESY
	skewX := projScale * angle * f.shScaleY
	projY := projScale * length * f.shScaleY
	finalizeProjectedShadowQuad(
		dst, t, sh, extraOffset, angle,
		midX-perpX, f.ly-perpY, midX+perpX, f.ly+perpY, skewX, projY,
		f.sMinX, srcMinY, f.sMaxX, f.effSrcMaxY,
		col, opacity, false,
	)
}

func buildSplitProjectedShadowVerticesOffset(
	dst *[8]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle, length float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
	isMask, radial bool,
) {
	if sp == nil || sp.Width <= 0 || sp.Height <= 0 {
		return
	}
	shScaleX := sh.Scale.X
	if shScaleX == 0 {
		shScaleX = 1
	}
	shScaleY := sh.Scale.Y
	if shScaleY == 0 {
		shScaleY = 1
	}

	dstW := float64(sp.Width)
	dstH := float64(sp.Height)
	maxTrim := math.Max(0, dstH-1)
	leftTrim := Clamp(sh.BottomTrim, 0, maxTrim)
	rightTrim := Clamp(sh.SplitBottomTrim, 0, maxTrim)
	uStart := Clamp(sh.SplitStartFrac, 0, 1)
	uEnd := Clamp(sh.SplitEndFrac, 0, 1)
	uCols := [4]float64{0.0, uStart, uEnd, 1.0}
	trims := [4]float64{leftTrim, leftTrim, rightTrim, rightTrim}

	refTrim := math.Min(trims[0], trims[3])
	effHRef := dstH - refTrim
	absESY := math.Abs(t.Scale.Y)
	skewX := effHRef * angle * absESY * shScaleY
	projY := effHRef * length * absESY * shScaleY

	lx0 := -t.Offset.X * t.Scale.X
	lx1 := (dstW - t.Offset.X) * t.Scale.X
	midX := (lx0 + lx1) * 0.5
	halfW := math.Abs(lx1-lx0) * 0.5 * shScaleX

	var perpY float64
	if radial {
		mag := math.Hypot(angle, length)
		dirX, dirY := 0.0, 1.0
		if mag > 1e-6 {
			inv := 1.0 / mag
			dirX, dirY = angle*inv, length*inv
		}
		perpY = Clamp(dirX*(1.0-math.Abs(dirY))*halfW*0.10, -2.6, 2.6)
	}

	var sinRot, cosRot float64
	if t.Rotation != 0 {
		sinRot, cosRot = math.Sincos(t.Rotation)
	}
	elevX := sh.Elevation * angle
	elevY := sh.Elevation * 0.5
	tx := t.Position.X - t.Origin.X + sh.Offset.X + extraOffset.X + elevX
	ty := t.Position.Y - t.Origin.Y + sh.Offset.Y + extraOffset.Y + elevY

	effMask := isMask && !radial
	baseAlpha := Clamp(opacity, 0.0, 1.0)
	if effMask {
		baseAlpha = 1.0
	}
	tipAlpha := baseAlpha
	if sh.FadeOut {
		tipAlpha = baseAlpha * Clamp(sh.FadeAlpha, 0.0, 1.0)
	}
	preserve := sh.PreserveColor && !isMask && !radial
	baseR, baseG, baseB, baseA := premultipliedShadowRGBA(col, baseAlpha, preserve)
	tipR, tipG, tipB, tipA := premultipliedShadowRGBA(col, tipAlpha, preserve)

	srcW := srcMaxX - srcMinX
	srcH := float64(srcMaxY - srcMinY)
	flipped := t.Scale.X < 0
	for c := range 4 {
		idx := c
		if flipped {
			idx = 3 - c
		}
		uc := uCols[idx]
		trim := trims[idx]
		localX := (uc*dstW - t.Offset.X) * t.Scale.X
		bx := midX + (localX-midX)*shScaleX
		effH := dstH - trim
		by := (effH - t.Offset.Y) * t.Scale.Y
		if radial && halfW > 1e-6 {
			by += ((bx - midX) / halfW) * perpY
		}
		if t.Rotation != 0 {
			bx, by = bx*cosRot-by*sinRot, bx*sinRot+by*cosRot
		}
		bx += tx
		by += ty
		topX := bx + skewX
		topY := by + projY
		srcX := srcMinX + float32(uc)*srcW
		srcYBot := srcMaxY - float32(trim*srcH/dstH)
		dst[c] = ebiten.Vertex{
			DstX: float32(bx), DstY: float32(by),
			SrcX: srcX, SrcY: srcYBot,
			ColorR: baseR, ColorG: baseG, ColorB: baseB, ColorA: baseA,
		}
		dst[4+c] = ebiten.Vertex{
			DstX: float32(topX), DstY: float32(topY),
			SrcX: srcX, SrcY: srcMinY,
			ColorR: tipR, ColorG: tipG, ColorB: tipB, ColorA: tipA,
		}
	}
}

// buildDropShadowVertices populates dst with 4 vertices representing an offset
// silhouette copy of the entity's sprite.
func buildDropShadowVertices(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	angle float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
	preserveColor bool,
) {
	buildDropShadowVerticesOffset(
		dst, t, sp, sh, Vector{}, angle,
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		col, opacity, preserveColor,
	)
}

func buildDropShadowVerticesOffset(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	angle float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
	preserveColor bool,
) {
	shScaleX := sh.Scale.X
	if shScaleX == 0 {
		shScaleX = 1
	}
	shScaleY := sh.Scale.Y
	if shScaleY == 0 {
		shScaleY = 1
	}

	scaleX := t.Scale.X * shScaleX
	scaleY := t.Scale.Y * shScaleY
	dstW := float64(sp.Width)
	dstH := float64(sp.Height)

	x0 := -t.Offset.X * scaleX
	y0 := -t.Offset.Y * scaleY
	x1 := (dstW - t.Offset.X) * scaleX
	y1 := (dstH - t.Offset.Y) * scaleY

	sMinX, sMaxX := srcMinX, srcMaxX
	if x0 > x1 {
		x0, x1 = x1, x0
		sMinX, sMaxX = sMaxX, sMinX
	}

	elevX := sh.Elevation * angle
	elevY := sh.Elevation * 0.5
	tx := t.Position.X - t.Origin.X + sh.Offset.X + extraOffset.X + elevX
	ty := t.Position.Y - t.Origin.Y + sh.Offset.Y + extraOffset.Y + elevY

	var p0x, p0y, p1x, p1y, p2x, p2y, p3x, p3y float64
	if t.Rotation == 0 {
		p0x, p0y = x0+tx, y0+ty
		p1x, p1y = x1+tx, y0+ty
		p2x, p2y = x1+tx, y1+ty
		p3x, p3y = x0+tx, y1+ty
	} else {
		sin, cos := math.Sincos(t.Rotation)
		x0c, x0s := x0*cos, x0*sin
		x1c, x1s := x1*cos, x1*sin
		y0c, y0s := y0*cos, y0*sin
		y1c, y1s := y1*cos, y1*sin

		p0x, p0y = x0c-y0s+tx, x0s+y0c+ty
		p1x, p1y = x1c-y0s+tx, x1s+y0c+ty
		p2x, p2y = x1c-y1s+tx, x1s+y1c+ty
		p3x, p3y = x0c-y1s+tx, x0s+y1c+ty
	}

	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, preserveColor)
	dst[0] = ebiten.Vertex{DstX: float32(p0x), DstY: float32(p0y), SrcX: sMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[1] = ebiten.Vertex{DstX: float32(p1x), DstY: float32(p1y), SrcX: sMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[2] = ebiten.Vertex{DstX: float32(p2x), DstY: float32(p2y), SrcX: sMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[3] = ebiten.Vertex{DstX: float32(p3x), DstY: float32(p3y), SrcX: sMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
}

// buildContactShadowVertices populates dst with 4 vertices for an elliptical radial
// contact shadow centered at the caster's ground base. Returns false if the shadow has zero area.
func buildContactShadowVertices(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) bool {
	return buildContactShadowVerticesOffset(
		dst, t, sp, sh, Vector{},
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		col, opacity,
	)
}

func resolveContactShadowMode(
	opacity, globalOpacity, contactMinOpacity, sunMaskScale float64,
	toMask, needDeferredSunRescale bool,
) (drawOpacity float64, outToMask bool) {
	if toMask && contactMinOpacity > 0 {
		nightTarget := math.Min(opacity, contactMinOpacity)
		if nightTarget > globalOpacity {
			return nightTarget, false
		}
	}
	if !toMask {
		return opacity, false
	}
	maskAlpha := 1.0
	if globalOpacity > 0.001 {
		maskAlpha = Clamp(opacity/globalOpacity, 0.0, 1.0)
	}
	if !needDeferredSunRescale {
		maskAlpha *= sunMaskScale
	}
	return maskAlpha, true
}

func resolveShadowScale(sh *ShadowComponent) (scaleX, scaleY float64) {
	scaleX = sh.Scale.X
	if scaleX == 0 {
		scaleX = 1
	}
	scaleY = sh.Scale.Y
	if scaleY == 0 {
		scaleY = 1
	}
	return scaleX, scaleY
}

func resolveContactElevation(elev float64) (scale, alpha float64) {
	if elev < 0 {
		elev = 0
	}
	return 1.0 / (1.0 + elev*0.015), 1.0 / (1.0 + elev*0.02)
}

func resolveContactShadowAnchor(t *TransformComponent, sp *SpriteComponent, sh *ShadowComponent, extraOffset Vector) (cx, cy float64) {
	var lx, ly float64
	if sp != nil {
		lx = (float64(sp.Width)*0.5 - t.Offset.X) * t.Scale.X
		ly = (float64(sp.Height) - t.Offset.Y) * t.Scale.Y
	} else {
		lx = -t.Offset.X * t.Scale.X
		ly = -t.Offset.Y * t.Scale.Y
	}
	if t.Rotation != 0 {
		sin, cos := math.Sincos(t.Rotation)
		lx, ly = lx*cos-ly*sin, lx*sin+ly*cos
	}
	return lx + (t.Position.X - t.Origin.X) + sh.Offset.X + extraOffset.X,
		ly + (t.Position.Y - t.Origin.Y) + sh.Offset.Y + extraOffset.Y
}

func buildContactDiscVertices(
	dst *[4]ebiten.Vertex,
	cx, cy, radius float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) bool {
	if radius <= 0 || opacity <= 0.001 {
		return false
	}
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)
	x0 := float32(cx - radius)
	y0 := float32(cy - radius)
	x1 := float32(cx + radius)
	y1 := float32(cy + radius)
	dst[0] = ebiten.Vertex{DstX: x0, DstY: y0, SrcX: srcMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[1] = ebiten.Vertex{DstX: x1, DstY: y0, SrcX: srcMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[2] = ebiten.Vertex{DstX: x1, DstY: y1, SrcX: srcMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[3] = ebiten.Vertex{DstX: x0, DstY: y1, SrcX: srcMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	return true
}

// buildContactCapsuleVerticesOffset populates dst with 8 vertices forming a 3-segment
// analytical rounded-pill (capsule) ambient-occlusion shadow rotated around (cx, cy).
// When used with index pattern {0,1,5, 0,5,4, 1,2,6, 1,6,5, 2,3,7, 2,7,6} and
// contactShadowTexture(), overlapping caps and spine join seamlessly with zero double-darkening.
func buildContactCapsuleVerticesOffset(
	dst *[8]ebiten.Vertex,
	cx, cy, halfLen, radius, rotation float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) bool {
	return buildContactCapsuleVerticesPerspective(
		dst, cx, cy, halfLen, radius, rotation, 1.0,
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		col, opacity,
	)
}

func buildContactCapsuleVerticesPerspective(
	dst *[8]ebiten.Vertex,
	cx, cy, halfLen, radius, rotation, perspY float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) bool {
	if radius <= 0 || opacity <= 0.001 {
		return false
	}
	if halfLen < 0 {
		halfLen = 0
	}
	if perspY <= 0 {
		perspY = 1.0
	}
	srcMidX := (srcMinX + srcMaxX) * 0.5
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)

	xs := [4]float64{-halfLen - radius, -halfLen, halfLen, halfLen + radius}
	us := [4]float32{srcMinX, srcMidX, srcMidX, srcMaxX}

	sin, cos := 0.0, 1.0
	if rotation != 0 {
		sin, cos = math.Sincos(rotation)
	}
	rSin, rCos := radius*sin, radius*cos
	for i := range 4 {
		x := xs[i]
		xCos, xSin := x*cos, x*sin
		dst[i] = ebiten.Vertex{
			DstX: float32(cx + xCos + rSin), DstY: float32(cy + (xSin-rCos)*perspY),
			SrcX: us[i], SrcY: srcMinY,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		}
		dst[4+i] = ebiten.Vertex{
			DstX: float32(cx + xCos - rSin), DstY: float32(cy + (xSin+rCos)*perspY),
			SrcX: us[i], SrcY: srcMaxY,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		}
	}
	return true
}

// AppendContactCapsuleVerts appends an analytical rotatable rounded-pill contact AO
// mesh sampling ContactShadowTexture() into verts and inds with zero heap allocations
// when caller slices have sufficient capacity. When halfLen <= 0.01 it emits an exact
// 4-vertex circular disc.
func AppendContactCapsuleVerts(
	verts []ebiten.Vertex,
	inds []uint16,
	camGeoM *ebiten.GeoM,
	cx, cy, halfLen, radius, rotation float64,
	col color.RGBA,
	opacity float64,
) ([]ebiten.Vertex, []uint16) {
	if halfLen <= 0.01 {
		if len(verts)+4 > maxVertices {
			return verts, inds
		}
		var quad [4]ebiten.Vertex
		if !buildContactDiscVertices(&quad, cx, cy, radius, 0, 0, contactShadowSize, contactShadowSize, col, opacity) {
			return verts, inds
		}
		if camGeoM != nil {
			applyGeoMToVerts(quad[:], camGeoM)
		}
		return appendContactQuad(verts, inds, &quad)
	}
	if len(verts)+8 > maxVertices {
		return verts, inds
	}
	var capVerts [8]ebiten.Vertex
	if !buildContactCapsuleVerticesOffset(&capVerts, cx, cy, halfLen, radius, rotation, 0, 0, contactShadowSize, contactShadowSize, col, opacity) {
		return verts, inds
	}
	if camGeoM != nil {
		applyGeoMToVerts(capVerts[:], camGeoM)
	}
	base := uint16(len(verts))
	verts = append(verts, capVerts[0], capVerts[1], capVerts[2], capVerts[3], capVerts[4], capVerts[5], capVerts[6], capVerts[7])
	inds = append(inds,
		base, base+1, base+5, base, base+5, base+4,
		base+1, base+2, base+6, base+1, base+6, base+5,
		base+2, base+3, base+7, base+2, base+7, base+6,
	)
	return verts, inds
}

// AppendPolylineShadowVerts appends soft Gaussian-feathered segment quads and rounded
// joint/endpoint caps sampling ContactShadowTexture() along pts with per-point halfWidths,
// offset by (offX, offY) and scaled by widthScale. Draw with ShadowMaskBlend() so
// overlapping joints and curved spines merge cleanly without double-darkening.
func AppendPolylineShadowVerts(
	verts []ebiten.Vertex,
	inds []uint16,
	camGeoM *ebiten.GeoM,
	pts []Vector,
	halfWidths []float64,
	offX, offY, widthScale float64,
	col color.RGBA,
	opacity float64,
) ([]ebiten.Vertex, []uint16) {
	if len(pts) == 0 || len(halfWidths) == 0 || widthScale <= 0 || opacity <= 0.001 {
		return verts, inds
	}
	const srcMinX float32 = 0
	const srcMinY float32 = 0
	const srcMaxX float32 = contactShadowSize
	const srcMaxY float32 = contactShadowSize
	const srcMidX float32 = contactShadowSize * 0.5
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)

	lastHW := len(halfWidths) - 1
	startV := len(verts)

	for i := 0; i < len(pts)-1; i++ {
		if len(verts)+4 > maxVertices {
			break
		}
		p0 := pts[i]
		p1 := pts[i+1]
		dx := p1.X - p0.X
		dy := p1.Y - p0.Y
		segLen := math.Hypot(dx, dy)
		if segLen <= 1e-4 {
			continue
		}
		r0 := halfWidths[min(i, lastHW)] * widthScale
		r1 := halfWidths[min(i+1, lastHW)] * widthScale
		if r0 <= 0 && r1 <= 0 {
			continue
		}
		if r0 < 0 {
			r0 = 0
		}
		if r1 < 0 {
			r1 = 0
		}
		invLen := 1.0 / segLen
		nx := -dy * invLen
		ny := dx * invLen
		x0 := p0.X + offX
		y0 := p0.Y + offY
		x1 := p1.X + offX
		y1 := p1.Y + offY
		base := uint16(len(verts))
		verts = append(verts,
			ebiten.Vertex{DstX: float32(x0 - nx*r0), DstY: float32(y0 - ny*r0), SrcX: srcMidX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(x1 - nx*r1), DstY: float32(y1 - ny*r1), SrcX: srcMidX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(x1 + nx*r1), DstY: float32(y1 + ny*r1), SrcX: srcMidX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(x0 + nx*r0), DstY: float32(y0 + ny*r0), SrcX: srcMidX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		)
		inds = append(inds, base, base+1, base+2, base, base+2, base+3)
	}

	for i := range pts {
		if len(verts)+4 > maxVertices {
			break
		}
		r := halfWidths[min(i, lastHW)] * widthScale
		if r <= 0 {
			continue
		}
		cx := pts[i].X + offX
		cy := pts[i].Y + offY
		base := uint16(len(verts))
		verts = append(verts,
			ebiten.Vertex{DstX: float32(cx - r), DstY: float32(cy - r), SrcX: srcMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(cx + r), DstY: float32(cy - r), SrcX: srcMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(cx + r), DstY: float32(cy + r), SrcX: srcMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
			ebiten.Vertex{DstX: float32(cx - r), DstY: float32(cy + r), SrcX: srcMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		)
		inds = append(inds, base, base+1, base+2, base, base+2, base+3)
	}

	if camGeoM != nil && len(verts) > startV {
		applyGeoMToVerts(verts[startV:], camGeoM)
	}
	return verts, inds
}

const (
	contactDiscPlateauSegs     = 20
	contactDiscPlateauVerts    = 1 + 2*contactDiscPlateauSegs
	contactDiscPlateauInds     = 9 * contactDiscPlateauSegs
	contactCapsulePlateauSegs  = 10
	contactCapsulePlateauRing  = 2 * (contactCapsulePlateauSegs + 1)
	contactCapsulePlateauVerts = 1 + 2*contactCapsulePlateauRing
	contactCapsulePlateauInds  = 9 * contactCapsulePlateauRing
	maxContactFootprintVerts   = 64
	maxContactFootprintRing    = maxContactFootprintVerts * 4
)

func contactFootprintMaxVerts(footprintLen int) int {
	k := min(footprintLen, maxContactFootprintVerts)
	if k < 3 {
		return 0
	}
	arcSegs := 4
	if k > 8 {
		arcSegs = 3
	}
	return 1 + 2*k*(arcSegs+1)
}

// appendContactFootprintVerts appends a Minkowski-sum rounded-polygon contact AO shadow
// matching footprint (in screen space, un-foreshortened by perspY) with a flat full-opacity
// inner core and a smooth C1 (1-t^2)^2 quadratic outer feather of width feather around every
// edge and corner, sampled from ContactShadowTexture().
func appendContactFootprintVerts(
	verts []ebiten.Vertex,
	inds []uint16,
	footprint []Vector,
	cx, cy, sx, sy, rotation, feather, perspY float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) ([]ebiten.Vertex, []uint16) {
	if len(footprint) < 3 || feather <= 0 || opacity <= 0.001 {
		return verts, inds
	}
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	effPerspY := perspY
	if effPerspY <= 0 {
		effPerspY = 1.0
	}
	invPerspY := 1.0 / effPerspY

	kRaw := min(len(footprint), maxContactFootprintVerts)
	var gp [maxContactFootprintVerts]Vector
	rotated := rotation != 0
	var sinR, cosR float64
	if rotated {
		sinR, cosR = math.Sincos(rotation)
	}
	k := 0
	for i := range kRaw {
		p := footprint[i]
		gx := p.X * sx
		gy := (p.Y * sy) * invPerspY
		if rotated {
			gx, gy = gx*cosR-gy*sinR, gx*sinR+gy*cosR
		}
		if k > 0 && math.Abs(gx-gp[k-1].X) <= 1e-6 && math.Abs(gy-gp[k-1].Y) <= 1e-6 {
			continue
		}
		gp[k] = Vector{X: gx, Y: gy}
		k++
	}
	if k > 1 && math.Abs(gp[k-1].X-gp[0].X) <= 1e-6 && math.Abs(gp[k-1].Y-gp[0].Y) <= 1e-6 {
		k--
	}
	if k < 3 {
		return verts, inds
	}

	area2 := 0.0
	for i := range k {
		j := (i + 1) % k
		area2 += gp[i].X*gp[j].Y - gp[j].X*gp[i].Y
	}
	if math.Abs(area2) <= 1e-6 {
		return verts, inds
	}
	if area2 < 0 {
		for i, j := 0, k-1; i < j; i, j = i+1, j-1 {
			gp[i], gp[j] = gp[j], gp[i]
		}
	}

	arcSegs := 4
	if k > 8 {
		arcSegs = 3
	}
	if len(verts)+1+2*k*(arcSegs+1) > maxVertices {
		return verts, inds
	}

	var gcx, gcy float64
	for i := range k {
		gcx += gp[i].X
		gcy += gp[i].Y
	}
	invK := 1.0 / float64(k)
	gcx *= invK
	gcy *= invK

	var enx, eny [maxContactFootprintVerts]float64
	for i := range k {
		p0 := gp[i]
		p1 := gp[(i+1)%k]
		dx := p1.X - p0.X
		dy := p1.Y - p0.Y
		segLen := math.Hypot(dx, dy)
		if segLen <= 1e-6 {
			return verts, inds
		}
		invLen := 1.0 / segLen
		// Positive-area (CCW in Y-down screen space) outward unit normal is (dy, -dx)/len.
		nx := dy * invLen
		ny := -dx * invLen
		if (p0.X-gcx)*nx+(p0.Y-gcy)*ny < 0 {
			nx, ny = -nx, -ny
		}
		enx[i] = nx
		eny[i] = ny
	}

	midU := (srcMinX + srcMaxX) * 0.5
	midV := (srcMinY + srcMaxY) * 0.5
	halfU := (srcMaxX - srcMinX) * 0.5
	halfV := (srcMaxY - srcMinY) * 0.5
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)

	startV := len(verts)
	verts = append(verts, ebiten.Vertex{
		DstX:   float32(cx + gcx),
		DstY:   float32(cy + gcy*effPerspY),
		SrcX:   midU,
		SrcY:   midV,
		ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
	})

	var outer [maxContactFootprintRing]ebiten.Vertex
	m := 0
	for i := range k {
		prev := (i - 1 + k) % k
		n0x, n0y := enx[prev], eny[prev]
		n1x, n1y := enx[i], eny[i]
		vx, vy := gp[i].X, gp[i].Y
		innerX := float32(cx + vx)
		innerY := float32(cy + vy*effPerspY)

		dot := n0x*n1x + n0y*n1y
		cross := n0x*n1y - n0y*n1x
		dTheta := math.Atan2(cross, dot)
		if dTheta <= 1e-4 {
			if m >= maxContactFootprintRing {
				break
			}
			verts = append(verts, ebiten.Vertex{
				DstX: innerX, DstY: innerY,
				SrcX: midU, SrcY: midV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			})
			outer[m] = ebiten.Vertex{
				DstX:   float32(cx + vx + n1x*feather),
				DstY:   float32(cy + (vy+n1y*feather)*effPerspY),
				SrcX:   midU + float32(n1x)*halfU,
				SrcY:   midV + float32(n1y)*halfV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			}
			m++
			continue
		}
		step := dTheta / float64(arcSegs)
		for j := range arcSegs + 1 {
			if m >= maxContactFootprintRing {
				break
			}
			var nx, ny float64
			switch j {
			case 0:
				nx, ny = n0x, n0y
			case arcSegs:
				nx, ny = n1x, n1y
			default:
				sinA, cosA := math.Sincos(step * float64(j))
				nx = n0x*cosA - n0y*sinA
				ny = n0x*sinA + n0y*cosA
			}
			verts = append(verts, ebiten.Vertex{
				DstX: innerX, DstY: innerY,
				SrcX: midU, SrcY: midV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			})
			outer[m] = ebiten.Vertex{
				DstX:   float32(cx + vx + nx*feather),
				DstY:   float32(cy + (vy+ny*feather)*effPerspY),
				SrcX:   midU + float32(nx)*halfU,
				SrcY:   midV + float32(ny)*halfV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			}
			m++
		}
	}
	if m < 3 {
		return verts[:startV], inds
	}
	verts = append(verts, outer[:m]...)
	inds = appendPlateauRingIndices(inds, uint16(startV), m)
	return verts, inds
}

func appendPlateauRingIndices(inds []uint16, base uint16, ringCount int) []uint16 {
	innerBase := base + 1
	outerBase := innerBase + uint16(ringCount)
	rn := uint16(ringCount)
	for k := range rn {
		next := (k + 1) % rn
		ik, in := innerBase+k, innerBase+next
		ok, on := outerBase+k, outerBase+next
		inds = append(inds,
			base, ik, in,
			ik, ok, on, ik, on, in,
		)
	}
	return inds
}

// appendContactDiscPlateauVerts appends a 41-vertex (60-triangle) elliptical contact shadow
// with a flat full-opacity inner core (fraction coreRatio of rx/ry) and a smooth C1 (1-t^2)^2
// quadratic outer feather sampled from ContactShadowTexture().
func appendContactDiscPlateauVerts(
	verts []ebiten.Vertex,
	inds []uint16,
	cx, cy, rx, ry, rotation, coreRatio float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) ([]ebiten.Vertex, []uint16) {
	if rx <= 0 || ry <= 0 || opacity <= 0.001 || len(verts)+contactDiscPlateauVerts > maxVertices {
		return verts, inds
	}
	coreRatio = Clamp(coreRatio, 0.0, 0.95)
	midU := (srcMinX + srcMaxX) * 0.5
	midV := (srcMinY + srcMaxY) * 0.5
	halfU := (srcMaxX - srcMinX) * 0.5
	halfV := (srcMaxY - srcMinY) * 0.5
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)

	sinR, cosR := 0.0, 1.0
	if rotation != 0 {
		sinR, cosR = math.Sincos(rotation)
	}

	base := uint16(len(verts))
	verts = append(verts, ebiten.Vertex{
		DstX: float32(cx), DstY: float32(cy),
		SrcX: midU, SrcY: midV,
		ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
	})

	var outer [contactDiscPlateauSegs]ebiten.Vertex
	const step = 2.0 * math.Pi / contactDiscPlateauSegs
	for i := range contactDiscPlateauSegs {
		sinA, cosA := math.Sincos(step * float64(i))
		olx := rx * cosA
		oly := ry * sinA
		ilx := olx * coreRatio
		ily := oly * coreRatio

		verts = append(verts, ebiten.Vertex{
			DstX:   float32(cx + ilx*cosR - ily*sinR),
			DstY:   float32(cy + ilx*sinR + ily*cosR),
			SrcX:   midU,
			SrcY:   midV,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		})
		outer[i] = ebiten.Vertex{
			DstX:   float32(cx + olx*cosR - oly*sinR),
			DstY:   float32(cy + olx*sinR + oly*cosR),
			SrcX:   midU + float32(cosA)*halfU,
			SrcY:   midV + float32(sinA)*halfV,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		}
	}
	verts = append(verts, outer[:]...)
	inds = appendPlateauRingIndices(inds, base, contactDiscPlateauSegs)
	return verts, inds
}

// appendContactCapsulePlateauVerts appends a 45-vertex (66-triangle) rounded-pill contact AO
// shadow with a flat full-opacity inner core (radius*coreRatio) and a smooth C1 (1-t^2)^2
// quadratic outer feather sampled from ContactShadowTexture().
func appendContactCapsulePlateauVerts(
	verts []ebiten.Vertex,
	inds []uint16,
	cx, cy, halfLen, radius, rotation, perspY, coreRatio float64,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) ([]ebiten.Vertex, []uint16) {
	if radius <= 0 || opacity <= 0.001 || len(verts)+contactCapsulePlateauVerts > maxVertices {
		return verts, inds
	}
	if halfLen < 0 {
		halfLen = 0
	}
	if perspY <= 0 {
		perspY = 1.0
	}
	coreRatio = Clamp(coreRatio, 0.0, 0.95)
	rInner := radius * coreRatio
	rOuter := radius
	midU := (srcMinX + srcMaxX) * 0.5
	midV := (srcMinY + srcMaxY) * 0.5
	halfU := (srcMaxX - srcMinX) * 0.5
	halfV := (srcMaxY - srcMinY) * 0.5
	cr, cg, cb, ca := premultipliedShadowRGBA(col, opacity, false)

	sinR, cosR := 0.0, 1.0
	if rotation != 0 {
		sinR, cosR = math.Sincos(rotation)
	}

	base := uint16(len(verts))
	verts = append(verts, ebiten.Vertex{
		DstX: float32(cx), DstY: float32(cy),
		SrcX: midU, SrcY: midV,
		ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
	})

	var outer [contactCapsulePlateauRing]ebiten.Vertex
	const capStep = math.Pi / contactCapsulePlateauSegs
	k := 0
	for side := range 2 {
		centerX := halfLen
		startAngle := -math.Pi * 0.5
		if side == 1 {
			centerX = -halfLen
			startAngle = math.Pi * 0.5
		}
		for i := range contactCapsulePlateauSegs + 1 {
			ny, nx := math.Sincos(startAngle + capStep*float64(i))
			ilx := centerX + rInner*nx
			ily := rInner * ny
			olx := centerX + rOuter*nx
			oly := rOuter * ny

			verts = append(verts, ebiten.Vertex{
				DstX:   float32(cx + ilx*cosR - ily*sinR),
				DstY:   float32(cy + (ilx*sinR+ily*cosR)*perspY),
				SrcX:   midU,
				SrcY:   midV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			})
			outer[k] = ebiten.Vertex{
				DstX:   float32(cx + olx*cosR - oly*sinR),
				DstY:   float32(cy + (olx*sinR+oly*cosR)*perspY),
				SrcX:   midU + float32(nx)*halfU,
				SrcY:   midV + float32(ny)*halfV,
				ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
			}
			k++
		}
	}
	verts = append(verts, outer[:]...)
	inds = appendPlateauRingIndices(inds, base, contactCapsulePlateauRing)
	return verts, inds
}

func resolveContactEllipse(
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	opacity float64,
) (cx, cy, rx, ry, effOpacity float64, ok bool) {
	shScaleX, shScaleY := resolveShadowScale(sh)
	rx = sh.RadiusX * shScaleX
	ry = sh.RadiusY * shScaleY
	if rx <= 0 && sp != nil && sp.Width > 0 {
		rx = float64(sp.Width) * 0.45 * math.Abs(t.Scale.X) * shScaleX
	}
	if ry <= 0 && rx > 0 {
		ry = rx * 0.45
	}
	if rx <= 0 || ry <= 0 {
		return 0, 0, 0, 0, 0, false
	}
	elevScale, elevAlpha := resolveContactElevation(sh.Elevation)
	rx *= elevScale
	ry *= elevScale
	effOpacity = Clamp(opacity, 0.0, 1.0) * elevAlpha
	cx, cy = resolveContactShadowAnchor(t, sp, sh, extraOffset)
	return cx, cy, rx, ry, effOpacity, true
}

func buildContactShadowVerticesOffset(
	dst *[4]ebiten.Vertex,
	t *TransformComponent,
	sp *SpriteComponent,
	sh *ShadowComponent,
	extraOffset Vector,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	col color.RGBA,
	opacity float64,
) bool {
	cx, cy, rx, ry, effOpacity, ok := resolveContactEllipse(t, sp, sh, extraOffset, opacity)
	if !ok {
		return false
	}

	cr, cg, cb, ca := premultipliedShadowRGBA(col, effOpacity, false)
	if sh.Rotation == 0 {
		x0 := float32(cx - rx)
		y0 := float32(cy - ry)
		x1 := float32(cx + rx)
		y1 := float32(cy + ry)

		dst[0] = ebiten.Vertex{DstX: x0, DstY: y0, SrcX: srcMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
		dst[1] = ebiten.Vertex{DstX: x1, DstY: y0, SrcX: srcMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
		dst[2] = ebiten.Vertex{DstX: x1, DstY: y1, SrcX: srcMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
		dst[3] = ebiten.Vertex{DstX: x0, DstY: y1, SrcX: srcMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
		return true
	}

	sin, cos := math.Sincos(sh.Rotation)
	ux, uy := rx*cos, rx*sin
	vx, vy := -ry*sin, ry*cos
	dst[0] = ebiten.Vertex{DstX: float32(cx - ux - vx), DstY: float32(cy - uy - vy), SrcX: srcMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[1] = ebiten.Vertex{DstX: float32(cx + ux - vx), DstY: float32(cy + uy - vy), SrcX: srcMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[2] = ebiten.Vertex{DstX: float32(cx + ux + vx), DstY: float32(cy + uy + vy), SrcX: srcMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	dst[3] = ebiten.Vertex{DstX: float32(cx - ux + vx), DstY: float32(cy - uy + vy), SrcX: srcMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca}
	return true
}
