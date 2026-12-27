package katsu2d

import (
	"image/color"
	"math"

	"github.com/edwinsyarief/teishoku"
)

// ShadowType selects how a ShadowComponent renders a shadow or reflection.
type ShadowType int

const (
	// ShadowTypeProjected renders a directional skewed projection of the entity's sprite silhouette
	// (or a floor/water reflection when PreserveColor is true).
	ShadowTypeProjected ShadowType = iota
	// ShadowTypeDrop renders an offset silhouette copy of the entity's sprite.
	ShadowTypeDrop
	// ShadowTypeContact renders a soft anti-aliased elliptical contact blob under the caster
	// using a shared radial gradient texture.
	ShadowTypeContact
	// ShadowTypeContactCapsule renders an analytical rotatable rounded-pill (capsule)
	// ambient-occlusion contact shadow using the shared radial contact texture
	// (RadiusX = spine half-length >= 0, RadiusY = capsule radius > 0, Rotation = radians).
	ShadowTypeContactCapsule
	// ShadowTypeMesh3D projects a registered 3D ShadowMesh3D silhouette onto the ground plane (z=0)
	// using the active sun or radial light projection vector.
	ShadowTypeMesh3D
	// ShadowTypeContactFootprint renders a rounded-polygon (Minkowski-sum) ambient-occlusion
	// contact shadow derived from a registered ShadowMesh3D's ground footprint (
	// MeshID = 1-based mesh ID, RadiusX = outer feather width in ground px, PerspectiveY = vertical foreshortening).
	ShadowTypeContactFootprint
)

// ShadowComponent configures a cast shadow, drop shadow, contact blob, or reflection for an entity.
// It is a pure POD struct containing zero pointers and zero GPU image references.
//
// Offset shifts the shadow anchor in world pixels consistently across Projected, Drop, Contact, and ContactCapsule shadows
// (in addition to any global ShadowRenderSystem offset and ShadowLightComponent.Offset when UseGlobalLight is true).
type ShadowComponent struct {
	Type    ShadowType
	Angle   float64
	Length  float64
	Offset  Vector
	Scale   Vector
	RadiusX float64
	RadiusY float64
	// Rotation rotates ShadowTypeContact and ShadowTypeContactCapsule footprints
	// around their anchor in radians (0 = axis-aligned).
	Rotation float64
	// PerspectiveY foreshortens rotated ShadowTypeContactCapsule Y coordinates after
	// ground-plane rotation to match 2.5D/isometric perspective (<= 0 or 1.0 = isotropic).
	PerspectiveY float64
	// CoreRatio sets the flat full-opacity inner core fraction [0, 0.95] for ShadowTypeContact
	// and ShadowTypeContactCapsule shadows before the smooth quadratic outer feather begins
	// (<= 0 = standard full-radius falloff).
	CoreRatio float64
	Elevation float64
	Color      color.RGBA
	Opacity    float64
	BottomTrim float64
	// Optional 3-strip split bottom trim for 2.5D diagonal stances where left and right feet
	// rest at different screen-Y heights (SplitBottomTrim <= 0 keeps the single flat quad path).
	SplitBottomTrim float64
	SplitStartFrac  float64
	SplitEndFrac    float64
	FadeOut         bool
	FadeAlpha       float64
	// FadeExponent > 1.0 splits projected fade-out shadows into 2 vertical bands at 45% height
	// for concave falloff (midAlpha = tip + (base - tip) * (1 - 0.45)^FadeExponent).
	// Values <= 1.0 preserve the default linear 4-vert / 8-vert quad path.
	FadeExponent   float64
	PreserveColor  bool
	UseGlobalLight bool
	Enabled        bool
	// MeshID references a 1-based ShadowMesh3D entry in ShadowMeshRegistry for
	// ShadowTypeMesh3D and ShadowTypeContactFootprint.
	MeshID int32
}

// ShadowComponentOption configures a ShadowComponent during construction.
type ShadowComponentOption func(*ShadowComponent)

// WithShadowBottomTrim trims empty transparent bottom padding pixels from the base of a projected shadow
// so the shadow base anchors tightly against the visible bottom pixels (e.g. boots or rock bases).
func WithShadowBottomTrim(px float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		if px > 0 {
			s.BottomTrim = px
		} else {
			s.BottomTrim = 0
		}
	}
}

// WithShadowSplitBottomTrim configures a secondary bottom trim (px) for the right side of a
// projected shadow across normalized source-X transition bounds [startFrac, endFrac].
func WithShadowSplitBottomTrim(rightTrimPx, startFrac, endFrac float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		if rightTrimPx <= 0 || endFrac <= startFrac {
			s.SplitBottomTrim = 0
			s.SplitStartFrac = 0
			s.SplitEndFrac = 0
			return
		}
		start := Clamp(startFrac, 0, 1)
		end := Clamp(endFrac, 0, 1)
		if end <= start {
			s.SplitBottomTrim = 0
			s.SplitStartFrac = 0
			s.SplitEndFrac = 0
			return
		}
		s.SplitBottomTrim = rightTrimPx
		s.SplitStartFrac = start
		s.SplitEndFrac = end
	}
}

// WithShadowRotation sets the rotation angle in radians for ShadowTypeContact and
// ShadowTypeContactCapsule shadows.
func WithShadowRotation(radians float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		s.Rotation = radians
	}
}

// WithShadowOffset sets the local world-space anchor offset applied to the shadow.
func WithShadowOffset(offset Vector) ShadowComponentOption {
	return func(s *ShadowComponent) {
		s.Offset = offset
	}
}

// WithShadowPerspectiveY sets the vertical perspective foreshortening factor applied
// after ground-plane rotation on ShadowTypeContactCapsule shadows so elongated AO
// footprints align cleanly to both isometric axes (values <= 0 default to 1.0).
func WithShadowPerspectiveY(scale float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		if scale > 0 {
			s.PerspectiveY = scale
		} else {
			s.PerspectiveY = 0
		}
	}
}

// WithShadowCoreRatio sets the flat full-opacity inner core fraction [0, 0.95] for
// ShadowTypeContact and ShadowTypeContactCapsule shadows before the smooth quadratic
// outer feather begins (values <= 0 reset to 0 for standard full-radius falloff).
func WithShadowCoreRatio(ratio float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		if ratio <= 0 {
			s.CoreRatio = 0
			return
		}
		s.CoreRatio = Clamp(ratio, 0, 0.95)
	}
}

// WithShadowFadeExponent configures a concave vertical fade-out exponent (> 1.0)
// for projected shadows with FadeOut enabled. Values <= 1.0 reset to 0 (linear fade).
func WithShadowFadeExponent(exp float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		if exp > 1.0 {
			s.FadeExponent = exp
		} else {
			s.FadeExponent = 0
		}
	}
}

// NewProjectedShadow creates a directional projected cast shadow with black tint,
// opacity 0.4, tip fade-out enabled, and global light inheritance enabled.
func NewProjectedShadow(angle, length float64, opts ...ShadowComponentOption) ShadowComponent {
	s := ShadowComponent{
		Type:           ShadowTypeProjected,
		Angle:          angle,
		Length:         length,
		Scale:          Vector{X: 1, Y: 1},
		Color:          color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity:        0.4,
		FadeOut:        true,
		FadeAlpha:      0.0,
		UseGlobalLight: true,
		Enabled:        true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewDropShadow creates an offset silhouette drop shadow with black tint and opacity 0.4.
func NewDropShadow(offset Vector, opts ...ShadowComponentOption) ShadowComponent {
	s := ShadowComponent{
		Type:    ShadowTypeDrop,
		Offset:  offset,
		Scale:   Vector{X: 1, Y: 1},
		Color:   color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity: 0.4,
		Enabled: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewContactShadow creates a soft elliptical contact shadow with black tint and opacity 0.45.
func NewContactShadow(radiusX, radiusY float64, opts ...ShadowComponentOption) ShadowComponent {
	s := ShadowComponent{
		Type:    ShadowTypeContact,
		Scale:   Vector{X: 1, Y: 1},
		RadiusX: radiusX,
		RadiusY: radiusY,
		Color:   color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity: 0.45,
		Enabled: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewContactCapsuleShadow creates a rotatable rounded-pill contact AO shadow with black tint
// and opacity 0.45. halfLength is the spine half-length (>= 0), radius is the capsule radius (> 0),
// and rotation is in radians.
func NewContactCapsuleShadow(halfLength, radius, rotation float64, opts ...ShadowComponentOption) ShadowComponent {
	if halfLength < 0 {
		halfLength = 0
	}
	if radius < 0 {
		radius = 0
	}
	s := ShadowComponent{
		Type:     ShadowTypeContactCapsule,
		Scale:    Vector{X: 1, Y: 1},
		RadiusX:  halfLength,
		RadiusY:  radius,
		Rotation: rotation,
		Color:    color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity:  0.45,
		Enabled:  true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewMesh3DShadow creates a directional 3D-mesh projected cast shadow referencing a
// 1-based mesh ID registered in ShadowMeshRegistry.
func NewMesh3DShadow(meshID int32, opts ...ShadowComponentOption) ShadowComponent {
	s := ShadowComponent{
		Type:           ShadowTypeMesh3D,
		MeshID:         meshID,
		Angle:          0.55,
		Length:         -0.68,
		Scale:          Vector{X: 1, Y: 0.72},
		Color:          color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity:        0.78,
		FadeOut:        true,
		FadeAlpha:      0.16,
		FadeExponent:   1.35,
		UseGlobalLight: true,
		Enabled:        true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewContactFootprintShadow creates a rounded-polygon ground ambient-occlusion shadow
// matching the ground footprint of a registered ShadowMesh3D with feather pixels of smooth
// quadratic falloff evenly around every edge and corner.
func NewContactFootprintShadow(meshID int32, feather, perspY float64, opts ...ShadowComponentOption) ShadowComponent {
	if perspY <= 0 {
		perspY = 0
	}
	s := ShadowComponent{
		Type:         ShadowTypeContactFootprint,
		MeshID:       meshID,
		RadiusX:      math.Max(1.0, feather),
		PerspectiveY: perspY,
		Scale:        Vector{X: 1, Y: 1},
		Color:        color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity:      0.40,
		Enabled:      true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// NewReflectionShadow creates a color-preserving vertical reflection anchored at the caster base.
func NewReflectionShadow(length float64, opts ...ShadowComponentOption) ShadowComponent {
	s := ShadowComponent{
		Type:          ShadowTypeProjected,
		Angle:         0,
		Length:        length,
		Scale:         Vector{X: 1, Y: 1},
		Color:         color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Opacity:       0.35,
		FadeOut:       true,
		FadeAlpha:     0.0,
		PreserveColor: true,
		Enabled:       true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

// ShadowLightComponent defines an optional global directional light source
// inherited by ShadowComponents with UseGlobalLight enabled.
type ShadowLightComponent struct {
	Angle    float64
	Length   float64
	Offset   Vector
	Color    color.RGBA
	Opacity  float64
	Softness float64 // Global weather/overcast penumbra softness [0..1] (default 0).
	Enabled  bool
}

// ShadowLightOption configures a ShadowLightComponent during construction.
type ShadowLightOption func(*ShadowLightComponent)

// WithShadowLightOffset sets a global world-space anchor offset applied to all
// shadows that inherit from this ShadowLightComponent (UseGlobalLight == true).
func WithShadowLightOffset(offset Vector) ShadowLightOption {
	return func(l *ShadowLightComponent) {
		l.Offset = offset
	}
}

// WithShadowLightSoftness sets the global weather/overcast penumbra softness [0..1]
// used to scale ShadowRenderSystem Gaussian blur.
func WithShadowLightSoftness(softness float64) ShadowLightOption {
	return func(l *ShadowLightComponent) {
		l.Softness = Clamp(softness, 0.0, 1.0)
	}
}

// NewShadowLightComponent creates an enabled global directional shadow light
// with default black shadow tint and zero anchor offset.
func NewShadowLightComponent(angle, length, opacity float64, opts ...ShadowLightOption) ShadowLightComponent {
	l := ShadowLightComponent{
		Angle:   angle,
		Length:  length,
		Color:   color.RGBA{R: 0, G: 0, B: 0, A: 255},
		Opacity: opacity,
		Enabled: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&l)
		}
	}
	return l
}

// RadialShadowLight describes an active 2D point or directional spotlight used
// to project 360-degree radial silhouettes inside ShadowRenderSystem.
type RadialShadowLight struct {
	Pos          Vector
	Radius       float64
	Strength     float64 // [0..1] shadow opacity/strength contribution
	IsSpot       bool
	SpotDir      Vector
	CosHalfCone  float64
	IgnoreEntity teishoku.Entity
}
