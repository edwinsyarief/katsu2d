package katsu2d

import (
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// LineComponent attaches a drawable, optionally UV-scrolling and Y-interleaved Line to an ECS entity.
type LineComponent struct {
	Line                *Line
	TextureID           int
	UVScrollSpeed       float64
	BlendMode           ebiten.Blend
	Address             ebiten.Address
	AntiAlias           bool
	Visible             bool
	PerSegmentDepthSort bool
	SegmentSortGroup    int
	YOffset             float64

	OnUpdate     func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, dt float64)
	OnBeforeDraw func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
	OnAfterDraw  func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
	CustomDraw   func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
}

// LineComponentOption configures a LineComponent during construction.
type LineComponentOption func(*LineComponent)

// WithLineTextureID assigns a TextureManager texture ID resolved automatically by LineSystem.
func WithLineTextureID(id int) LineComponentOption {
	return func(c *LineComponent) {
		c.TextureID = id
	}
}

// WithLineUVScrollSpeed sets the horizontal UV scroll rate (normalized texture widths per second).
func WithLineUVScrollSpeed(speed float64) LineComponentOption {
	return func(c *LineComponent) {
		c.UVScrollSpeed = speed
	}
}

// WithLineBlendMode sets the blend mode used when submitting the line mesh to BatchRenderer.
func WithLineBlendMode(blend ebiten.Blend) LineComponentOption {
	return func(c *LineComponent) {
		c.BlendMode = blend
	}
}

// WithLineAddress sets the texture addressing mode used when rendering the line.
func WithLineAddress(addr ebiten.Address) LineComponentOption {
	return func(c *LineComponent) {
		c.Address = addr
	}
}

// WithLineAntiAlias enables or disables anti-aliased triangle rasterization for the line.
func WithLineAntiAlias(enabled bool) LineComponentOption {
	return func(c *LineComponent) {
		c.AntiAlias = enabled
	}
}

// WithLineVisible sets whether the line is rendered.
func WithLineVisible(visible bool) LineComponentOption {
	return func(c *LineComponent) {
		c.Visible = visible
	}
}

// WithLinePerSegmentDepthSort enables per-segment Y-depth interleaving when paired with OrderableComponent.
func WithLinePerSegmentDepthSort(enabled bool) LineComponentOption {
	return func(c *LineComponent) {
		c.PerSegmentDepthSort = enabled
	}
}

// WithLineSegmentSortGroup sets how many consecutive polyline segments are grouped into a single
// Y-sorted batch entry when PerSegmentDepthSort is enabled (default <= 1 sorts every segment individually).
// Values like 3 or 4 dramatically reduce GPU batch flushes when long multi-segment lines weave through dense grass.
func WithLineSegmentSortGroup(groupSize int) LineComponentOption {
	return func(c *LineComponent) {
		c.SegmentSortGroup = groupSize
	}
}

// WithLineYOffset adds an additional Y-sort offset when sorting the line in OrderedSpriteSystem.
func WithLineYOffset(yOffset float64) LineComponentOption {
	return func(c *LineComponent) {
		c.YOffset = yOffset
	}
}

// WithLineComponentOnUpdate registers a per-entity update callback invoked during LineSystem.Update.
func WithLineComponentOnUpdate(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, dt float64)) LineComponentOption {
	return func(c *LineComponent) {
		c.OnUpdate = fn
	}
}

// WithLineComponentOnBeforeDraw registers a per-entity callback invoked immediately before drawing the line.
func WithLineComponentOnBeforeDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineComponentOption {
	return func(c *LineComponent) {
		c.OnBeforeDraw = fn
	}
}

// WithLineComponentOnAfterDraw registers a per-entity callback invoked immediately after drawing the line.
func WithLineComponentOnAfterDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineComponentOption {
	return func(c *LineComponent) {
		c.OnAfterDraw = fn
	}
}

// WithLineComponentCustomDraw registers a custom draw callback replacing default mesh submission for the entity.
func WithLineComponentCustomDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineComponentOption {
	return func(c *LineComponent) {
		c.CustomDraw = fn
	}
}

// NewLineComponent creates a LineComponent with sensible defaults (Visible: true, AntiAlias: true,
// BlendSourceOver, AddressUnsafe, TextureID: -1) and applies any provided options.
func NewLineComponent(line *Line, opts ...LineComponentOption) LineComponent {
	c := LineComponent{
		Line:      line,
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
