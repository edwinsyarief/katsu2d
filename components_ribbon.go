package katsu2d

import (
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// RibbonComponent attaches a RibbonTrails effect to an ECS entity with optional transform
// following, UV scrolling, texture resolution, and custom update/draw hooks.
type RibbonComponent struct {
	Ribbon          *RibbonTrails
	TextureID       int
	UVScrollSpeed   float64
	FollowTransform bool
	FollowOffset    Vector
	BlendMode       ebiten.Blend
	Address         ebiten.Address
	AntiAlias       bool
	Visible         bool

	OnUpdate     func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, dt float64)
	OnBeforeDraw func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
	OnAfterDraw  func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
	CustomDraw   func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
}

// RibbonComponentOption configures a RibbonComponent during construction.
type RibbonComponentOption func(*RibbonComponent)

// WithRibbonTextureID assigns a TextureManager texture ID resolved automatically by RibbonSystem.
func WithRibbonTextureID(id int) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.TextureID = id
	}
}

// WithRibbonUVScrollSpeed sets the horizontal UV scroll rate (normalized texture widths per second).
func WithRibbonUVScrollSpeed(speed float64) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.UVScrollSpeed = speed
	}
}

// WithRibbonFollowTransform enables or disables feeding the entity's TransformComponent position
// (plus offset) into the ribbon trail every update.
func WithRibbonFollowTransform(follow bool, offset Vector) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.FollowTransform = follow
		c.FollowOffset = offset
	}
}

// WithRibbonBlendMode sets the blend mode used when submitting the ribbon mesh to BatchRenderer.
func WithRibbonBlendMode(blend ebiten.Blend) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.BlendMode = blend
	}
}

// WithRibbonAddress sets the texture addressing mode used when rendering the ribbon.
func WithRibbonAddress(addr ebiten.Address) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.Address = addr
	}
}

// WithRibbonAntiAlias enables or disables anti-aliased triangle rasterization for the ribbon.
func WithRibbonAntiAlias(enabled bool) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.AntiAlias = enabled
	}
}

// WithRibbonVisible sets whether the ribbon is rendered.
func WithRibbonVisible(visible bool) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.Visible = visible
	}
}

// WithRibbonComponentOnUpdate registers a per-entity callback invoked during RibbonSystem.Update.
func WithRibbonComponentOnUpdate(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, dt float64)) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.OnUpdate = fn
	}
}

// WithRibbonComponentOnBeforeDraw registers a per-entity callback invoked before drawing the ribbon.
func WithRibbonComponentOnBeforeDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.OnBeforeDraw = fn
	}
}

// WithRibbonComponentOnAfterDraw registers a per-entity callback invoked after drawing the ribbon.
func WithRibbonComponentOnAfterDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.OnAfterDraw = fn
	}
}

// WithRibbonComponentCustomDraw registers a custom draw callback replacing default mesh submission.
func WithRibbonComponentCustomDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonComponentOption {
	return func(c *RibbonComponent) {
		c.CustomDraw = fn
	}
}

// NewRibbonComponent creates a RibbonComponent with sensible defaults (Visible: true, AntiAlias: true,
// BlendSourceOver, AddressUnsafe, TextureID: -1) and applies any provided options.
func NewRibbonComponent(ribbon *RibbonTrails, opts ...RibbonComponentOption) RibbonComponent {
	c := RibbonComponent{
		Ribbon:    ribbon,
		TextureID: -1,
		BlendMode: ebiten.BlendSourceOver,
		Address:   ebiten.AddressUnsafe,
		AntiAlias: true,
		Visible:   true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}
