package katsu2d

import (
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// RibbonSystemOption configures a RibbonSystem.
type RibbonSystemOption func(*RibbonSystem)

// WithRibbonOnUpdate registers a system-level callback invoked for every RibbonComponent during Update.
func WithRibbonOnUpdate(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, dt float64)) RibbonSystemOption {
	return func(s *RibbonSystem) {
		s.onUpdate = fn
	}
}

// WithRibbonOnBeforeDraw registers a system-level callback invoked immediately before each non-ordered ribbon draw.
func WithRibbonOnBeforeDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonSystemOption {
	return func(s *RibbonSystem) {
		s.onBeforeDraw = fn
	}
}

// WithRibbonOnAfterDraw registers a system-level callback invoked immediately after each non-ordered ribbon draw.
func WithRibbonOnAfterDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonSystemOption {
	return func(s *RibbonSystem) {
		s.onAfterDraw = fn
	}
}

// WithRibbonCustomDraw registers a system-level custom draw callback replacing default mesh submission.
func WithRibbonCustomDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)) RibbonSystemOption {
	return func(s *RibbonSystem) {
		s.customDraw = fn
	}
}

// RibbonSystem updates all RibbonComponent entities (texture resolution, UV scrolling,
// optional transform tracking, hooks, and RibbonTrails.Update) and draws non-orderable
// ribbons via BatchRenderer. Ribbons with OrderableComponent are rendered by OrderedSpriteSystem.
type RibbonSystem struct {
	allFilter        *teishoku.Filter[RibbonComponent]
	drawFilter       *teishoku.Filter[RibbonComponent]
	transformBuilder *teishoku.Builder[TransformComponent]
	tmHandle         teishoku.ResourceHandle[TextureManager]
	camHandle        teishoku.ResourceHandle[ActiveCamera]
	onUpdate         func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, dt float64)
	onBeforeDraw     func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
	onAfterDraw      func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
	customDraw       func(w *teishoku.World, entity teishoku.Entity, comp *RibbonComponent, rdr *BatchRenderer)
	initialized      bool
}

// NewRibbonSystem creates a new RibbonSystem configured with any provided options.
func NewRibbonSystem(opts ...RibbonSystemOption) *RibbonSystem {
	s := &RibbonSystem{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Initialize caches the ECS filters, builders, and resource handles required by RibbonSystem.
func (s *RibbonSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.allFilter = teishoku.NewFilter[RibbonComponent](w)
	s.drawFilter = teishoku.Without[OrderableComponent](teishoku.NewFilter[RibbonComponent](w))
	s.transformBuilder = teishoku.NewBuilder[TransformComponent](w)
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.initialized = true
}

// Update resolves textures, advances UV scrolling, tracks transforms, runs hooks, and updates trails.
func (s *RibbonSystem) Update(w *teishoku.World, dt float64) {
	if w == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}
	if !s.tmHandle.Has() {
		s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	}
	tm := s.tmHandle.Get()

	chunks := s.allFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		ribbons := chunks.Get()
		for i := range entities {
			comp := &ribbons[i]
			if comp.Ribbon == nil {
				continue
			}
			if comp.TextureID >= 0 && tm != nil {
				if img := tm.Get(comp.TextureID); img != nil && comp.Ribbon.GetTexture() != img {
					comp.Ribbon.SetTexture(img)
				}
			}
			if comp.UVScrollSpeed != 0 && dt != 0 {
				comp.Ribbon.SetTextureOffset(comp.Ribbon.GetTextureOffset() + comp.UVScrollSpeed*dt)
			}
			if comp.FollowTransform {
				if tr := s.transformBuilder.Get(entities[i]); tr != nil {
					comp.Ribbon.AddPoint(Vector(tr.Position).Add(comp.FollowOffset))
				}
			}
			if comp.OnUpdate != nil {
				comp.OnUpdate(w, entities[i], comp, dt)
			}
			if s.onUpdate != nil {
				s.onUpdate(w, entities[i], comp, dt)
			}
			comp.Ribbon.Update(dt)
		}
	}
}

// Draw submits all visible non-orderable RibbonComponent entities to BatchRenderer.
func (s *RibbonSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if w == nil || rdr == nil {
		return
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
	useCull := cam != nil && cam.HasCamera

	chunks := s.drawFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		ribbons := chunks.Get()
		for i := range entities {
			comp := &ribbons[i]
			if !comp.Visible || comp.Ribbon == nil {
				continue
			}

			hasCustom := comp.CustomDraw != nil || s.customDraw != nil
			if useCull && !hasCustom {
				if b := comp.Ribbon.GetBounds(); !b.Empty() {
					rect := Rectangle{
						Min: Vector{X: float64(b.Min.X) - 32, Y: float64(b.Min.Y) - 32},
						Max: Vector{X: float64(b.Max.X) + 32, Y: float64(b.Max.Y) + 32},
					}
					if !cam.IsVisible(rect) {
						continue
					}
				}
			}

			if comp.OnBeforeDraw != nil {
				comp.OnBeforeDraw(w, entities[i], comp, rdr)
			}
			if s.onBeforeDraw != nil {
				s.onBeforeDraw(w, entities[i], comp, rdr)
			}

			if comp.CustomDraw != nil {
				comp.CustomDraw(w, entities[i], comp, rdr)
			} else if s.customDraw != nil {
				s.customDraw(w, entities[i], comp, rdr)
			} else {
				drawRibbonComponent(comp, rdr)
			}

			if comp.OnAfterDraw != nil {
				comp.OnAfterDraw(w, entities[i], comp, rdr)
			}
			if s.onAfterDraw != nil {
				s.onAfterDraw(w, entities[i], comp, rdr)
			}
		}
	}
}

func drawRibbonComponent(comp *RibbonComponent, rdr *BatchRenderer) {
	verts, inds := comp.Ribbon.GetMesh()
	if len(verts) == 0 || len(inds) == 0 {
		return
	}
	img := defaultWhiteImage()
	if comp.Ribbon.GetTextureMode() != LineTextureNone && comp.Ribbon.GetTexture() != nil {
		img = comp.Ribbon.GetTexture()
	}
	blend := comp.BlendMode
	if blend == (ebiten.Blend{}) {
		blend = ebiten.BlendSourceOver
	}
	addr := comp.Address
	if addr == ebiten.AddressUnsafe && comp.Ribbon.GetTexture() != nil && comp.Ribbon.GetTextureMode() == LineTextureTile {
		addr = ebiten.AddressRepeat
	}
	rdr.AddCustomMeshesWithOptions(verts, inds, img, blend, addr, comp.AntiAlias)
}
