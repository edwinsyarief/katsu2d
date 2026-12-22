package katsu2d

import (
	"image/color"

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
)

// ShadowComponent configures a cast shadow, drop shadow, contact blob, or reflection for an entity.
// It is a pure POD struct containing zero pointers and zero GPU image references.
//
// Offset shifts the shadow anchor in world pixels consistently across Projected, Drop, and Contact shadows
// (in addition to any global ShadowRenderSystem offset and ShadowLightComponent.Offset when UseGlobalLight is true).
type ShadowComponent struct {
	Type    ShadowType
	Angle   float64
	Length  float64
	Offset  Vector
	Scale   Vector
	RadiusX float64
	RadiusY float64
	// Rotation rotates ShadowTypeContact elliptical blobs around their anchor in radians (0 = axis-aligned).
	Rotation   float64
	Elevation  float64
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
	PreserveColor   bool
	UseGlobalLight  bool
	Enabled         bool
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

// WithShadowRotation sets the rotation angle in radians for ShadowTypeContact ovals.
func WithShadowRotation(radians float64) ShadowComponentOption {
	return func(s *ShadowComponent) {
		s.Rotation = radians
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
	Angle   float64
	Length  float64
	Offset  Vector
	Color   color.RGBA
	Opacity float64
	Enabled bool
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
