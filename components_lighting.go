package katsu2d

import (
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
)

// Light2DKind selects the emission geometry of a Light2DComponent.
type Light2DKind int

const (
	// Light2DPoint emits light radially in 360 degrees.
	Light2DPoint Light2DKind = iota
	// Light2DSpot emits a directional cone beam along Direction with full width ConeAngle.
	Light2DSpot
)

const (
	defaultLightIntensity             = 1.0
	defaultLightFalloff               = 1.5
	defaultLightConeAngle             = math.Pi / 3.0
	defaultLightSoftEdge              = 0.35
	defaultLightDaylightShadowStr     = 0.35
	defaultOccluderOpacity            = 0.94
	defaultOccluderSelfShadowPadding  = 0.45
)

// Light2DComponent configures a real-time 2D point or directional spotlight rendered by LightingSystem.
type Light2DComponent struct {
	Kind                   Light2DKind
	Color                  color.RGBA
	Radius                 float64
	Intensity              float64
	Falloff                float64
	Direction              float64 // radians (0 = +X, pi/2 = +Y)
	ConeAngle              float64 // full cone angle in radians (for Light2DSpot)
	SoftEdge               float64 // angular penumbra softness in [0..1]
	FlickerAmp             float64
	FlickerSpeed           float64
	FlickerPhase           float64
	Offset                 Vector
	CastShadows               bool
	SkipRadialProjectedShadow bool
	// SkipAnalyticalShadows skips LightingSystem analytical occluder shadow carving
	// (buildLightShadows / daylightShadowBuf) for this light while CastShadows still
	// publishes it to CollectFrameShadowLights so ShadowRenderSystem renders crisp
	// radial sprite silhouettes only.
	SkipAnalyticalShadows bool
	DaylightVisible        float64         // [0..1], e.g. 0.0 for subtle torches, 0.65 for strong flashlight
	DaylightShadowStrength float64         // [0..1], directional shadow strength cast in daylight
	IgnoreEntity           teishoku.Entity // Optional occluder entity ignored by this light (e.g. flashlight owner)
	HasIgnoreEntity        bool            // Enables IgnoreEntity filtering when true
	YSorted                bool            // When true in split-layer lighting, occludes light behind foreground sprites (Order > light.Position.Y)
	Elevation              float64         // Vertical elevation of the emitter; occluders with MaxElevation > 0 && Elevation >= MaxElevation do not block this light
	Enabled                bool
}

// ShadowLightInfo describes an active visible shadow-casting 2D light gathered
// for the current frame.
type ShadowLightInfo struct {
	Pos                    Vector
	Radius                 float64
	Intensity              float64
	Falloff                float64
	IsSpot                 bool
	SpotDir                Vector
	CosHalfCone            float64
	DaylightVisible        float64
	DaylightShadowStrength    float64
	IgnoreEntity              teishoku.Entity
	SkipRadialProjectedShadow bool
}

// Light2DOption configures a Light2DComponent during construction.
type Light2DOption func(*Light2DComponent)

// NewPointLight2D constructs a 360-degree radial point light with smooth defaults.
func NewPointLight2D(radius float64, col color.RGBA, opts ...Light2DOption) Light2DComponent {
	if radius < 0 {
		radius = 0
	}
	l := Light2DComponent{
		Kind:                   Light2DPoint,
		Color:                  col,
		Radius:                 radius,
		Intensity:              defaultLightIntensity,
		Falloff:                defaultLightFalloff,
		SoftEdge:               defaultLightSoftEdge,
		CastShadows:            true,
		DaylightVisible:        0.0,
		DaylightShadowStrength: defaultLightDaylightShadowStr,
		Enabled:                true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&l)
		}
	}
	return l
}

// NewSpotLight2D constructs a directional spotlight cone with smooth angular penumbra.
func NewSpotLight2D(radius, coneAngleRad float64, col color.RGBA, opts ...Light2DOption) Light2DComponent {
	if radius < 0 {
		radius = 0
	}
	if coneAngleRad <= 0 {
		coneAngleRad = defaultLightConeAngle
	}
	l := Light2DComponent{
		Kind:                   Light2DSpot,
		Color:                  col,
		Radius:                 radius,
		Intensity:              defaultLightIntensity,
		Falloff:                defaultLightFalloff,
		ConeAngle:              Clamp(coneAngleRad, 0.05, math.Pi*2.0),
		SoftEdge:               defaultLightSoftEdge,
		CastShadows:            true,
		DaylightVisible:        0.0,
		DaylightShadowStrength: defaultLightDaylightShadowStr,
		Enabled:                true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&l)
		}
	}
	return l
}

// WithLightIntensity sets the light brightness multiplier (typically 0..2.5).
func WithLightIntensity(intensity float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.Intensity = math.Max(0.0, intensity)
	}
}

// WithLightFalloff sets the radial attenuation exponent (default 1.5).
func WithLightFalloff(falloff float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.Falloff = math.Max(0.05, falloff)
	}
}

// WithLightDirection sets the spotlight aim angle in radians (0 = +X, pi/2 = +Y).
func WithLightDirection(radians float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.Direction = radians
	}
}

// WithLightSoftEdge sets the spotlight angular edge softness in [0..1].
func WithLightSoftEdge(softEdge float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.SoftEdge = Clamp(softEdge, 0.0, 1.0)
	}
}

// WithLightFlicker configures smooth organic flicker modulation (e.g. campfires or torches).
func WithLightFlicker(amp, speed, phase float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.FlickerAmp = Clamp(amp, 0.0, 1.0)
		l.FlickerSpeed = math.Max(0.0, speed)
		l.FlickerPhase = phase
	}
}

// WithLightOffset sets a local offset from the entity's TransformComponent.Position.
func WithLightOffset(offset Vector) Light2DOption {
	return func(l *Light2DComponent) {
		l.Offset = offset
	}
}

// WithLightCastShadows enables or disables dynamic occluder shadow casting for this light.
func WithLightCastShadows(cast bool) Light2DOption {
	return func(l *Light2DComponent) {
		l.CastShadows = cast
	}
}

// WithLightSkipRadialProjectedShadow skips ShadowRenderSystem radial projected silhouette
// shadows for this light while keeping LightingSystem analytical occluder shadows active.
func WithLightSkipRadialProjectedShadow(skip bool) Light2DOption {
	return func(l *Light2DComponent) {
		l.SkipRadialProjectedShadow = skip
	}
}

// WithLightSkipAnalyticalShadows skips LightingSystem analytical occluder shadow carving
// (buildLightShadows / daylightShadowBuf) for this light while CastShadows still publishes
// it to CollectFrameShadowLights so ShadowRenderSystem renders radial sprite silhouettes only.
func WithLightSkipAnalyticalShadows(skip bool) Light2DOption {
	return func(l *Light2DComponent) {
		l.SkipAnalyticalShadows = skip
	}
}

// WithLightDaylightVisible sets how strongly this light remains visible during bright daylight [0..1].
func WithLightDaylightVisible(strength float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.DaylightVisible = Clamp(strength, 0.0, 1.0)
	}
}

// WithLightDaylightShadowStrength sets the directional shadow strength cast by this light in daylight [0..1].
func WithLightDaylightShadowStrength(strength float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.DaylightShadowStrength = Clamp(strength, 0.0, 1.0)
	}
}

// WithLightIgnoreEntity causes this light to skip shadow casting from the specified entity's
// LightOccluderComponent (e.g. a player's flashlight ignoring the player so it never self-occludes).
func WithLightIgnoreEntity(ent teishoku.Entity) Light2DOption {
	return func(l *Light2DComponent) {
		l.IgnoreEntity = ent
		l.HasIgnoreEntity = true
	}
}

// WithLightYSorted enables canopy-aware depth occlusion for this light (e.g. a player's
// flashlight) in split-layer lighting so overhanging tree/pillar canopies that physically cover
// the light emitter (baseY > light.Position.Y) occlude the beam instead of lighting up on top.
func WithLightYSorted(enabled bool) Light2DOption {
	return func(l *Light2DComponent) {
		l.YSorted = enabled
	}
}

// WithLightElevation sets the vertical elevation of the light emitter (default 0.0).
// Occluders with MaxElevation > 0 skip blocking lights whose Elevation >= MaxElevation.
func WithLightElevation(elevation float64) Light2DOption {
	return func(l *Light2DComponent) {
		l.Elevation = elevation
	}
}

// WithLightEnabled sets whether the light is initially active.
func WithLightEnabled(enabled bool) Light2DOption {
	return func(l *Light2DComponent) {
		l.Enabled = enabled
	}
}

// LightOccluderShape selects the silhouette geometry used to cast 2D light shadows.
type LightOccluderShape int

const (
	// OccluderCircle casts tangent-projected shadows with soft penumbras from a circular trunk/pillar/rock.
	OccluderCircle LightOccluderShape = iota
	// OccluderPolygon casts back-facing edge-projected shadows from an arbitrary convex/closed polygon.
	OccluderPolygon
	// OccluderChain casts continuous gap-free shadows along a connected polyline/ribbon spine
	// (ideal for snakes, ropes, tentacles, walls, and curved bodies).
	OccluderChain
)

// LightOccluderComponent marks an entity as a 2D light blocker that casts real-time shadows
// away from nearby Light2DComponents.
type LightOccluderComponent struct {
	Shape             LightOccluderShape
	Radius            float64
	Vertices          []Vector
	ChainPoints       []Vector
	ChainRadii        []float64
	ChainWorldSpace   bool
	Offset            Vector
	Opacity           float64
	SelfShadowPadding float64
	ShadowLength      float64 // world px; <= 0 = infinite/full light radius, > 0 = finite smooth-fading shadow length
	ShadowSoftness    float64 // penumbra softness multiplier; <= 0 defaults to 1.0 (e.g. 2.2 = ~8.8 deg feathered edge)
	MaxElevation      float64 // <= 0 = infinite height (blocks lights at all elevations); > 0 = blocks only lights with Elevation < MaxElevation
	Height            float64 // > 0 = physical height in world pixels for height-aware shadow queries (PointLightShadowFactorAtHeight); 0 = unbounded/full height
	CanopyOccluder    bool    // tall overhanging sprite (tree/pillar) whose silhouette occludes YSorted lights hidden behind it
	BlocksObjectLight bool    // when true, shadows also carve objectLightmapBuf (for solid cave/cliff/building walls)
	Enabled           bool
}

// OccluderOption configures a LightOccluderComponent during construction.
type OccluderOption func(*LightOccluderComponent)

// LightOccluderOption is an alias for OccluderOption.
type LightOccluderOption = OccluderOption

// NewCircleOccluder constructs a circular shadow occluder (ideal for tree trunks, rocks, pillars, characters).
func NewCircleOccluder(radius float64, opts ...OccluderOption) LightOccluderComponent {
	if radius < 0 {
		radius = 0
	}
	o := LightOccluderComponent{
		Shape:             OccluderCircle,
		Radius:            radius,
		Opacity:           defaultOccluderOpacity,
		SelfShadowPadding: defaultOccluderSelfShadowPadding,
		Enabled:           true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// NewBoxOccluder constructs a rectangular polygon shadow occluder centered at Offset.
func NewBoxOccluder(width, height float64, opts ...OccluderOption) LightOccluderComponent {
	hw := math.Max(0.0, width) * 0.5
	hh := math.Max(0.0, height) * 0.5
	verts := []Vector{
		{X: -hw, Y: -hh},
		{X: hw, Y: -hh},
		{X: hw, Y: hh},
		{X: -hw, Y: hh},
	}
	return NewPolygonOccluder(verts, opts...)
}

// NewPolygonOccluder constructs a polygon shadow occluder from local-space vertices (CW or CCW).
func NewPolygonOccluder(vertices []Vector, opts ...OccluderOption) LightOccluderComponent {
	copied := make([]Vector, len(vertices))
	copy(copied, vertices)
	o := LightOccluderComponent{
		Shape:             OccluderPolygon,
		Vertices:          copied,
		Opacity:           defaultOccluderOpacity,
		SelfShadowPadding: defaultOccluderSelfShadowPadding,
		Enabled:           true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// NewPolygonOccluderFromShadowMesh extracts the scaled, optionally inset ground-plane convex
// hull of mesh and constructs an OccluderPolygon LightOccluderComponent. If mesh is nil or
// yields fewer than 3 hull vertices, it returns a disabled empty polygon occluder.
func NewPolygonOccluderFromShadowMesh(mesh *ShadowMesh3D, scale Vector, inset float64, opts ...OccluderOption) LightOccluderComponent {
	fp := mesh.GroundFootprintScaled(scale.X, scale.Y, inset)
	if len(fp) < 3 {
		o := NewPolygonOccluder(nil, opts...)
		o.Enabled = false
		return o
	}
	return NewPolygonOccluder(fp, opts...)
}

// NewChainOccluder constructs a continuous connected polyline shadow occluder
// (ideal for snakes, ribbons, ropes, and curved bodies). By default points are
// interpreted in world space (ChainWorldSpace = true); pass WithOccluderChainWorldSpace(false)
// for local-space points transformed by TransformComponent.
func NewChainOccluder(points []Vector, radius float64, opts ...OccluderOption) LightOccluderComponent {
	if radius < 0 {
		radius = 0
	}
	copied := make([]Vector, len(points))
	copy(copied, points)
	o := LightOccluderComponent{
		Shape:             OccluderChain,
		Radius:            radius,
		ChainPoints:       copied,
		ChainWorldSpace:   true,
		Opacity:           defaultOccluderOpacity,
		SelfShadowPadding: defaultOccluderSelfShadowPadding,
		Enabled:           true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// WithOccluderChainRadii configures per-point taper radii for an OccluderChain.
// Any point index beyond len(radii) falls back to LightOccluderComponent.Radius.
func WithOccluderChainRadii(radii []float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		copied := make([]float64, len(radii))
		copy(copied, radii)
		o.ChainRadii = copied
	}
}

// WithOccluderChainWorldSpace controls whether OccluderChain ChainPoints are in
// world space (true, default) or local space relative to TransformComponent (false).
func WithOccluderChainWorldSpace(worldSpace bool) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.ChainWorldSpace = worldSpace
	}
}

// SetChainPoints replaces the chain spine points in-place, reusing existing slice
// capacity whenever possible for zero per-frame heap allocations.
func (o *LightOccluderComponent) SetChainPoints(points []Vector) {
	if o == nil {
		return
	}
	n := len(points)
	if cap(o.ChainPoints) < n {
		o.ChainPoints = make([]Vector, n)
	} else {
		o.ChainPoints = o.ChainPoints[:n]
	}
	copy(o.ChainPoints, points)
}

// SetChainRadii replaces the per-point chain radii in-place, reusing existing slice
// capacity whenever possible for zero per-frame heap allocations.
func (o *LightOccluderComponent) SetChainRadii(radii []float64) {
	if o == nil {
		return
	}
	n := len(radii)
	if cap(o.ChainRadii) < n {
		o.ChainRadii = make([]float64, n)
	} else {
		o.ChainRadii = o.ChainRadii[:n]
	}
	copy(o.ChainRadii, radii)
}

// WithOccluderOffset sets the local offset from TransformComponent.Position.
func WithOccluderOffset(offset Vector) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.Offset = offset
	}
}

// WithOccluderOpacity sets shadow darkness in [0..1] (default 0.94).
func WithOccluderOpacity(opacity float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.Opacity = Clamp(opacity, 0.0, 1.0)
	}
}

// WithOccluderSelfShadowPadding sets the fraction of radius used to push shadow start slightly behind
// the occluder's front face so lights illuminate the front surface cleanly while casting shadow behind it.
func WithOccluderSelfShadowPadding(padding float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.SelfShadowPadding = Clamp(padding, -0.5, 1.5)
	}
}

// WithOccluderShadowLength sets a physically finite shadow extrusion length in world pixels.
// Values <= 0 keep infinite full-radius shadow extrusion (suitable for tall walls/buildings);
// values > 0 smoothly fade the shadow from Opacity at the caster base to 0.0 at length px behind the caster.
func WithOccluderShadowLength(length float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.ShadowLength = math.Max(0.0, length)
	}
}

// WithOccluderShadowSoftness sets the penumbra angle softness multiplier.
// Values <= 0 default to 1.0 (~4 deg circle penumbra); positive values are clamped to [0.25, 4.0]
// (e.g. 2.2 produces soft natural feathered shadow edges).
func WithOccluderShadowSoftness(softness float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		if softness <= 0 {
			o.ShadowSoftness = 0
			return
		}
		o.ShadowSoftness = Clamp(softness, 0.25, 4.0)
	}
}

// WithOccluderCanopy marks this occluder as a tall overhanging canopy/structure (such as a tree
// or ruin pillar) whose sprite silhouette should occlude YSorted lights (like a player flashlight)
// on the object lightmap whenever the light emitter is standing behind it (baseY > light.Position.Y).
func WithOccluderCanopy(enabled bool) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.CanopyOccluder = enabled
	}
}

// WithOccluderMaxElevation sets the vertical height cutoff of the occluder (default 0.0 = infinite height).
// When > 0, this occluder only blocks lights whose Elevation < MaxElevation.
func WithOccluderMaxElevation(maxElevation float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.MaxElevation = math.Max(0.0, maxElevation)
	}
}

// WithOccluderHeight sets the physical height of the occluder in world pixels for
// height-aware shadow queries (PointLightShadowFactorAtHeight). Negative values
// are clamped to 0 (unbounded/full height — always occludes).
func WithOccluderHeight(px float64) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.Height = math.Max(0.0, px)
	}
}

// WithOccluderBlocksObjectLight controls whether shadows cast by this occluder also carve the
// split-layer object lightmap in addition to the ground lightmap (ideal for solid walls and cliffs).
func WithOccluderBlocksObjectLight(blocks bool) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.BlocksObjectLight = blocks
	}
}

// WithOccluderEnabled sets whether the occluder initially casts shadows.
func WithOccluderEnabled(enabled bool) OccluderOption {
	return func(o *LightOccluderComponent) {
		o.Enabled = enabled
	}
}

// AmbientLight is a generic world-level resource (stored in teishoku.World.Resources)
// allowing any game (day/night cycle, cave/indoor transition, alarm strobe, storm flash)
// to drive scene-wide ambient color, daylight factor, directional shadow opacity, and
// transient ambient flashes across LightingSystem and GrassControllerSystem without
// coupling Katsu2D to any game-specific time-of-day or weather model.
type AmbientLight struct {
	// Active enables reading this resource in LightingSystem and GrassControllerSystem.
	Active bool
	// Color is the scene-wide ambient light color (A is treated as 255).
	Color color.RGBA
	// DaylightFactor is the normalized ambient brightness in [0..1] (0 = dark night/indoors, 1 = bright daylight).
	DaylightFactor float64
	// ShadowOpacity is the optional directional shadow opacity in [0..1] used by GrassControllerSystem.
	ShadowOpacity float64
	// FlashBoost blends Color toward FlashColor by Clamp(FlashBoost, 0, 1) for transient sky/explosion flashes.
	FlashBoost float64
	// FlashColor is the tint blended in when FlashBoost > 0 (defaults to icy white {215, 230, 255, 255} when A == 0).
	FlashColor color.RGBA
}

// GetAmbientLight returns the world's AmbientLight resource, or nil if absent or inactive.
func GetAmbientLight(w *teishoku.World) *AmbientLight {
	if w == nil {
		return nil
	}
	res, _ := teishoku.GetResource[AmbientLight](w.Resources())
	if res == nil || !res.Active {
		return nil
	}
	return res
}

// EnsureAmbientLight returns the world's AmbientLight resource, creating and registering one if absent.
func EnsureAmbientLight(w *teishoku.World) *AmbientLight {
	if w == nil {
		return nil
	}
	res := w.Resources()
	if existing, _ := teishoku.GetResource[AmbientLight](res); existing != nil {
		return existing
	}
	al := &AmbientLight{
		Color:          color.RGBA{R: 255, G: 255, B: 255, A: 255},
		DaylightFactor: 1.0,
	}
	teishoku.AddResource(res, al)
	return al
}
