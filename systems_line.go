package katsu2d

import (
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// LineSystemOption configures a LineSystem.
type LineSystemOption func(*LineSystem)

// WithLineOnUpdate registers a system-level callback invoked for every LineComponent during Update.
func WithLineOnUpdate(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, dt float64)) LineSystemOption {
	return func(s *LineSystem) {
		s.onUpdate = fn
	}
}

// WithLineOnBeforeDraw registers a system-level callback invoked immediately before each non-ordered line draw.
func WithLineOnBeforeDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineSystemOption {
	return func(s *LineSystem) {
		s.onBeforeDraw = fn
	}
}

// WithLineOnAfterDraw registers a system-level callback invoked immediately after each non-ordered line draw.
func WithLineOnAfterDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineSystemOption {
	return func(s *LineSystem) {
		s.onAfterDraw = fn
	}
}

// WithLineCustomDraw registers a system-level custom draw callback replacing default mesh submission.
func WithLineCustomDraw(fn func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)) LineSystemOption {
	return func(s *LineSystem) {
		s.customDraw = fn
	}
}

// LineSystem updates all LineComponent entities (texture resolution, UV scrolling, hooks, mesh building)
// and renders visible LineComponent entities that do not have OrderableComponent through BatchRenderer.
// Entities possessing OrderableComponent are rendered in Y-sorted order by OrderedSpriteSystem.
type LineSystem struct {
	allFilter    *teishoku.Filter[LineComponent]
	drawFilter   *teishoku.Filter[LineComponent]
	tmHandle     teishoku.ResourceHandle[TextureManager]
	camHandle    teishoku.ResourceHandle[ActiveCamera]
	onUpdate     func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, dt float64)
	onBeforeDraw func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
	onAfterDraw  func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
	customDraw   func(w *teishoku.World, entity teishoku.Entity, comp *LineComponent, rdr *BatchRenderer)
	initialized  bool
}

// NewLineSystem creates a new LineSystem configured with any provided options.
func NewLineSystem(opts ...LineSystemOption) *LineSystem {
	s := &LineSystem{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Initialize caches the ECS filters and resource handles required by LineSystem.
func (s *LineSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.allFilter = teishoku.NewFilter[LineComponent](w)
	s.drawFilter = teishoku.Without[OrderableComponent](teishoku.NewFilter[LineComponent](w))
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.initialized = true
}

// Update resolves textures, advances UV scrolling, runs update hooks, and rebuilds dirty line meshes.
func (s *LineSystem) Update(w *teishoku.World, dt float64) {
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
	cam := s.camHandle.Get()
	if cam == nil {
		if c := GetActiveCamera(w); c != nil {
			s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
			cam = c
		}
	}
	useCull := cam != nil && cam.HasCamera

	chunks := s.allFilter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		lines := chunks.Get()
		for i := range entities {
			comp := &lines[i]
			if comp.Line == nil {
				continue
			}
			if comp.TextureID >= 0 && tm != nil {
				if img := tm.Get(comp.TextureID); img != nil && comp.Line.GetTexture() != img {
					comp.Line.SetTexture(img)
				}
			}
			if comp.UVScrollSpeed != 0 && dt != 0 {
				comp.Line.SetTextureOffset(comp.Line.GetTextureOffset() + comp.UVScrollSpeed*dt)
			}
			if comp.OnUpdate != nil {
				comp.OnUpdate(w, entities[i], comp, dt)
			}
			if s.onUpdate != nil {
				s.onUpdate(w, entities[i], comp, dt)
			}
			if !comp.Visible {
				continue
			}
			if useCull && comp.CustomDraw == nil && s.customDraw == nil {
				if b := comp.Line.GetBounds(); !b.Empty() {
					const cullPad = 160.0
					rect := Rectangle{
						Min: Vector{X: float64(b.Min.X) - cullPad, Y: float64(b.Min.Y) - cullPad},
						Max: Vector{X: float64(b.Max.X) + cullPad, Y: float64(b.Max.Y) + cullPad},
					}
					if !cam.IsVisible(rect) {
						continue
					}
				}
			}
			comp.Line.BuildMesh()
		}
	}
}

// Draw submits all visible non-orderable LineComponent entities to BatchRenderer.
func (s *LineSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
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
		lines := chunks.Get()
		for i := range entities {
			comp := &lines[i]
			if !comp.Visible || comp.Line == nil {
				continue
			}
			comp.Line.BuildMesh()

			hasCustom := comp.CustomDraw != nil || s.customDraw != nil
			if useCull && !hasCustom {
				if b := comp.Line.GetBounds(); !b.Empty() {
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
				drawLineComponentWhole(comp, rdr)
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

func resolveLineRenderState(comp *LineComponent) (*ebiten.Image, ebiten.Blend, ebiten.Address) {
	img := defaultWhiteImage()
	if comp.Line.GetTextureMode() != LineTextureNone && comp.Line.GetTexture() != nil {
		img = comp.Line.GetTexture()
	}
	blend := comp.BlendMode
	if blend == (ebiten.Blend{}) {
		blend = ebiten.BlendSourceOver
	}
	addr := comp.Address
	if addr == ebiten.AddressUnsafe && comp.Line.NeedsRepeatAddress() {
		addr = ebiten.AddressRepeat
	}
	return img, blend, addr
}

func drawLineComponentWhole(comp *LineComponent, rdr *BatchRenderer) {
	verts, inds := comp.Line.GetMesh()
	if len(verts) == 0 || len(inds) == 0 {
		return
	}
	img, blend, addr := resolveLineRenderState(comp)
	rdr.AddCustomMeshesWithOptions(verts, inds, img, blend, addr, comp.AntiAlias)
}

func drawLineComponentSegment(comp *LineComponent, seg LineSegmentSlice, rdr *BatchRenderer) {
	verts, inds := comp.Line.GetMesh()
	if len(verts) == 0 || len(inds) == 0 || seg.VertCount <= 0 || seg.IndCount <= 0 {
		return
	}
	img, blend, addr := resolveLineRenderState(comp)
	rdr.AddCustomMeshesSliceWithOptions(verts, inds, seg.VertStart, seg.VertCount, seg.IndStart, seg.IndCount, img, blend, addr, comp.AntiAlias)
}
