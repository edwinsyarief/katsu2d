package katsu2d

import (
	"math"

	"github.com/edwinsyarief/teishoku"
)

// ColliderShape selects the 2D geometric shape used by a ColliderComponent.
type ColliderShape uint8

const (
	// ColliderCircle represents a circular collider centered at Transform.Position + Offset.
	ColliderCircle ColliderShape = iota
	// ColliderAABB represents an axis-aligned bounding box centered at Transform.Position + Offset.
	ColliderAABB
)

// ColliderBodyType selects how a ColliderComponent participates in collision resolution.
type ColliderBodyType uint8

const (
	// ColliderStatic represents an immovable obstacle (trees, rocks, walls, pillars).
	ColliderStatic ColliderBodyType = iota
	// ColliderDynamic represents a movable actor (player, NPCs, enemies, pushable crates).
	ColliderDynamic
	// ColliderTrigger represents a sensor volume (pickups, danger zones) that fires callbacks without pushing.
	ColliderTrigger
)

const (
	// DefaultColliderLayer is the default collision layer bitmask assigned by collider constructors.
	DefaultColliderLayer uint32 = 1
	// DefaultColliderMask is the default collision interaction mask matching all 32 layers.
	DefaultColliderMask uint32 = 0xFFFFFFFF
	defaultColliderMass        = 1.0
)

// ColliderComponent defines a lightweight, pure-POD 2D collision shape attached to an entity.
// World-space collider center is TransformComponent.Position + Offset.
type ColliderComponent struct {
	Shape      ColliderShape
	BodyType   ColliderBodyType
	Radius     float64 // Radius in world units (for ColliderCircle)
	HalfWidth  float64 // Half-extent along X in world units (for ColliderAABB)
	HalfHeight float64 // Half-extent along Y in world units (for ColliderAABB)
	Offset     Vector  // Local offset from TransformComponent.Position
	Layer      uint32  // Collision layer bitmask (default 1)
	Mask       uint32  // Layers this collider interacts with (default 0xFFFFFFFF)
	Mass       float64 // Dynamic-vs-dynamic push ratio (default 1.0)
	Enabled    bool    // Whether this collider participates in collision & spatial queries (default true)
}

// ColliderOption configures a ColliderComponent during construction.
type ColliderOption func(*ColliderComponent)

// NewCircleCollider constructs a circular ColliderComponent with sensible defaults
// (ColliderStatic, Layer=1, Mask=0xFFFFFFFF, Mass=1.0, Enabled=true).
func NewCircleCollider(radius float64, opts ...ColliderOption) ColliderComponent {
	if radius < 0 {
		radius = 0
	}
	c := ColliderComponent{
		Shape:    ColliderCircle,
		BodyType: ColliderStatic,
		Radius:   radius,
		Layer:    DefaultColliderLayer,
		Mask:     DefaultColliderMask,
		Mass:     defaultColliderMass,
		Enabled:  true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// NewBoxCollider constructs an axis-aligned box ColliderComponent of full width and height
// with sensible defaults (ColliderStatic, Layer=1, Mask=0xFFFFFFFF, Mass=1.0, Enabled=true).
func NewBoxCollider(width, height float64, opts ...ColliderOption) ColliderComponent {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	c := ColliderComponent{
		Shape:      ColliderAABB,
		BodyType:   ColliderStatic,
		HalfWidth:  width * 0.5,
		HalfHeight: height * 0.5,
		Layer:      DefaultColliderLayer,
		Mask:       DefaultColliderMask,
		Mass:       defaultColliderMass,
		Enabled:    true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// WithColliderBodyType sets the collider's body type (Static, Dynamic, or Trigger).
func WithColliderBodyType(bodyType ColliderBodyType) ColliderOption {
	return func(c *ColliderComponent) {
		c.BodyType = bodyType
	}
}

// WithColliderStatic configures the collider as an immovable static obstacle.
func WithColliderStatic() ColliderOption {
	return func(c *ColliderComponent) {
		c.BodyType = ColliderStatic
	}
}

// WithColliderDynamic configures the collider as a movable dynamic body.
func WithColliderDynamic() ColliderOption {
	return func(c *ColliderComponent) {
		c.BodyType = ColliderDynamic
	}
}

// WithColliderTrigger configures the collider as a non-solid sensor trigger volume.
func WithColliderTrigger() ColliderOption {
	return func(c *ColliderComponent) {
		c.BodyType = ColliderTrigger
	}
}

// WithColliderOffset sets the local offset from TransformComponent.Position.
func WithColliderOffset(offset Vector) ColliderOption {
	return func(c *ColliderComponent) {
		c.Offset = offset
	}
}

// WithColliderLayer sets the collision layer bitmask for this collider.
func WithColliderLayer(layer uint32) ColliderOption {
	return func(c *ColliderComponent) {
		c.Layer = layer
	}
}

// WithColliderMask sets the interaction bitmask specifying which layers this collider checks against.
func WithColliderMask(mask uint32) ColliderOption {
	return func(c *ColliderComponent) {
		c.Mask = mask
	}
}

// WithColliderMass sets the mass used for dynamic-vs-dynamic push splitting (default 1.0).
func WithColliderMass(mass float64) ColliderOption {
	return func(c *ColliderComponent) {
		c.Mass = math.Max(1e-4, mass)
	}
}

// WithColliderEnabled sets whether the collider is initially active.
func WithColliderEnabled(enabled bool) ColliderOption {
	return func(c *ColliderComponent) {
		c.Enabled = enabled
	}
}

// CollisionHit describes a detected solid collision or trigger overlap between EntityA and EntityB.
type CollisionHit struct {
	EntityA   teishoku.Entity
	EntityB   teishoku.Entity
	Normal    Vector  // Unit push normal pointing from B toward A
	Depth     float64 // Penetration depth (> 0)
	Point     Vector  // Contact point in world space
	IsTrigger bool    // True if either collider is a ColliderTrigger
}
