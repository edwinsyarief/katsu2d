package katsu2d

import "github.com/edwinsyarief/teishoku"

// OrderableComponent controls draw ordering within a Z layer.
// When AutoSortY is true, OrderedSpriteSystem updates Index each frame to Position.Y + YOffset.
type OrderableComponent struct {
	Index     float64
	AutoSortY bool
	YOffset   float64
}

// NewOrderableComponent creates an OrderableComponent with a fixed sort index.
func NewOrderableComponent(index float64) OrderableComponent {
	return OrderableComponent{
		Index: index,
	}
}

// NewYOrderableComponent creates an OrderableComponent that automatically sorts by Position.Y + yOffset.
func NewYOrderableComponent(yOffset float64) OrderableComponent {
	return OrderableComponent{
		AutoSortY: true,
		YOffset:   yOffset,
	}
}

// CustomDrawComponent attaches an arbitrary BatchRenderer draw callback to an entity.
// When paired with OrderableComponent, OrderedSpriteSystem depth-sorts it by
// (Z, OrderableComponent.Index) alongside sprites, lines, and ribbons.
type CustomDrawComponent struct {
	Visible bool
	Z       float64
	// Bounds optionally specifies world-space bounds for camera frustum culling.
	// When empty (Min == Max), frustum culling is skipped for this entity.
	Bounds Rectangle
	Draw   func(w *teishoku.World, entity teishoku.Entity, rdr *BatchRenderer)
}

// NewCustomDrawComponent creates a visible CustomDrawComponent on layer z with callback draw.
func NewCustomDrawComponent(z float64, draw func(w *teishoku.World, entity teishoku.Entity, rdr *BatchRenderer)) CustomDrawComponent {
	return CustomDrawComponent{
		Visible: true,
		Z:       z,
		Draw:    draw,
	}
}
