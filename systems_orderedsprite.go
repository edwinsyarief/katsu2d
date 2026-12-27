package katsu2d

import (
	"cmp"
	"image/color"
	"math"
	"slices"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// OrderedSpriteSystemOption configures an OrderedSpriteSystem.
type OrderedSpriteSystemOption func(*OrderedSpriteSystem)

// WithOrderedSpriteFrustumMargin sets the extra world-space padding around ActiveCamera.ViewBounds
// used for ordered sprite, line, and ribbon frustum culling (default 96).
func WithOrderedSpriteFrustumMargin(margin float64) OrderedSpriteSystemOption {
	return func(s *OrderedSpriteSystem) {
		if margin < 0 {
			margin = 0
		}
		s.frustumMargin = margin
	}
}

type orderEntry = spriteRenderEntry

type orderedLineTracker struct {
	entity  teishoku.Entity
	lastIdx int
}

// OrderedSpriteSystem sorts and renders entities possessing OrderableComponent alongside
// SpriteComponent, LineComponent (whole or per-segment Y-interleaved), or RibbonComponent,
// ordered by Z, then OrderableComponent.Index (or LineSegmentSlice.SortY), then Entity.ID, then segment index.
type OrderedSpriteSystem struct {
	transform        *Transform
	filter           *teishoku.Filter3[TransformComponent, SpriteComponent, OrderableComponent]
	lineFilter       *teishoku.Filter2[LineComponent, OrderableComponent]
	ribbonFilter     *teishoku.Filter2[RibbonComponent, OrderableComponent]
	customDrawFilter *teishoku.Filter2[CustomDrawComponent, OrderableComponent]
	transformBuilder *teishoku.Builder[TransformComponent]
	tsBuilder        *teishoku.Builder2[TransformComponent, SpriteComponent]
	meshBuilder      *teishoku.Builder[MeshComponent]
	particleBuilder  *teishoku.Builder[ParticleComponent]
	grassBuilder     *teishoku.Builder[GrassComponent]
	lineBuilder      *teishoku.Builder[LineComponent]
	ribbonBuilder    *teishoku.Builder[RibbonComponent]
	customDrawBldr   *teishoku.Builder[CustomDrawComponent]
	tmHandle         teishoku.ResourceHandle[TextureManager]
	camHandle        teishoku.ResourceHandle[ActiveCamera]
	lightingSys      *LightingSystem
	frustumMargin    float64
	entries          []orderEntry
	lineTrackers     []orderedLineTracker
	worldVertices    []ebiten.Vertex
	lodDisabled      bool
	initialized      bool
}

// SetLightingSystem binds the LightingSystem used for 2.5D ground-root flashlight shadowing
// on ordered sprites (skipping grass blades and self-luminous particles).
func (s *OrderedSpriteSystem) SetLightingSystem(ls *LightingSystem) {
	if s != nil {
		s.lightingSys = ls
	}
}

// SetLODEnabled enables or disables zoom-based grass stride culling in Update (default true).
// Passing false keeps 100% of visible orderable grass sprites rendered at every zoom level.
func (s *OrderedSpriteSystem) SetLODEnabled(enabled bool) {
	if s != nil {
		s.lodDisabled = !enabled
	}
}

// NewOrderedSpriteSystem creates a new OrderedSpriteSystem.
func NewOrderedSpriteSystem(opts ...OrderedSpriteSystemOption) *OrderedSpriteSystem {
	s := &OrderedSpriteSystem{
		transform:     T(),
		frustumMargin: defaultSpriteFrustumMargin,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Initialize prepares the OrderedSpriteSystem's ECS filters, builders, and resource handles.
func (s *OrderedSpriteSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.filter = teishoku.NewFilter3[TransformComponent, SpriteComponent, OrderableComponent](w)
	s.lineFilter = teishoku.NewFilter2[LineComponent, OrderableComponent](w)
	s.ribbonFilter = teishoku.NewFilter2[RibbonComponent, OrderableComponent](w)
	s.customDrawFilter = teishoku.NewFilter2[CustomDrawComponent, OrderableComponent](w)
	s.transformBuilder = teishoku.NewBuilder[TransformComponent](w)
	s.tsBuilder = teishoku.NewBuilder2[TransformComponent, SpriteComponent](w)
	s.meshBuilder = teishoku.NewBuilder[MeshComponent](w)
	s.particleBuilder = teishoku.NewBuilder[ParticleComponent](w)
	s.grassBuilder = teishoku.NewBuilder[GrassComponent](w)
	s.lineBuilder = teishoku.NewBuilder[LineComponent](w)
	s.ribbonBuilder = teishoku.NewBuilder[RibbonComponent](w)
	s.customDrawBldr = teishoku.NewBuilder[CustomDrawComponent](w)
	s.tmHandle = teishoku.UseResource[TextureManager](w.Resources())
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.initialized = true
}

// Update collects visible orderable sprites, lines (whole or per-segment), and ribbons,
// updates Y-sorted indices, and sorts when out of order.
func (s *OrderedSpriteSystem) Update(w *teishoku.World, dt float64) {
	if w == nil {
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
	grassStride := uint32(1)
	if !s.lodDisabled {
		grassStride = grassLODStride(cam)
	}

	s.entries = s.entries[:0]

	// 1. Collect orderable sprites.
	chunks := s.filter.Chunks()
	for chunks.Next() {
		entities := chunks.Entities()
		if len(entities) == 0 {
			continue
		}
		transforms, sprites, orderables := chunks.Get()
		isGrassChunk := grassStride > 1 && s.grassBuilder != nil && s.grassBuilder.Has(entities[0])
		for i := range entities {
			if isGrassChunk && entities[i].ID%grassStride != 0 {
				continue
			}
			o := &orderables[i]
			if o.AutoSortY {
				o.Index = transforms[i].Position.Y + o.YOffset
			}
			if useCull && !cam.IsVisible(spriteWorldBounds(&transforms[i], &sprites[i], s.frustumMargin)) {
				continue
			}
			s.entries = append(s.entries, orderEntry{
				entity: entities[i],
				segIdx: -1,
				z:      transforms[i].Z,
				order:  o.Index,
				kind:   orderKindSprite,
			})
		}
	}

	// 2. Collect orderable lines (whole or per-segment Y-interleaved).
	hasPerSegLine := false
	lineChunks := s.lineFilter.Chunks()
	for lineChunks.Next() {
		entities := lineChunks.Entities()
		lines, orderables := lineChunks.Get()
		for i := range entities {
			lc := &lines[i]
			if !lc.Visible || lc.Line == nil {
				continue
			}
			o := &orderables[i]

			if useCull && lc.CustomDraw == nil {
				if b := lc.Line.GetBounds(); !b.Empty() {
					lineRect := Rectangle{
						Min: Vector{X: float64(b.Min.X) - s.frustumMargin, Y: float64(b.Min.Y) - s.frustumMargin},
						Max: Vector{X: float64(b.Max.X) + s.frustumMargin, Y: float64(b.Max.Y) + s.frustumMargin},
					}
					if !cam.IsVisible(lineRect) {
						continue
					}
				}
			}
			lc.Line.BuildMesh()

			var z float64
			var tr *TransformComponent
			if s.transformBuilder != nil {
				tr = s.transformBuilder.Get(entities[i])
				if tr != nil {
					z = tr.Z
				}
			}

			if lc.PerSegmentDepthSort && lc.CustomDraw == nil {
				segs := lc.Line.GetSegments()
				if len(segs) == 0 {
					continue
				}
				verts, _ := lc.Line.GetMesh()
				yOff := o.YOffset + lc.YOffset
				groupSize := lc.SegmentSortGroup
				if groupSize <= 1 {
					for segIdx := range segs {
						seg := segs[segIdx]
						if seg.VertCount <= 0 || seg.IndCount <= 0 {
							continue
						}
						if useCull && !segmentVisible(cam, verts, seg, s.frustumMargin) {
							continue
						}
						hasPerSegLine = true
						s.entries = append(s.entries, orderEntry{
							entity: entities[i],
							segIdx: segIdx,
							segEnd: segIdx + 1,
							z:      z,
							order:  seg.SortY + yOff,
							kind:   orderKindLineSegment,
						})
					}
				} else {
					for segStart := 0; segStart < len(segs); segStart += groupSize {
						segEnd := min(segStart+groupSize, len(segs))
						var sortSum float64
						validCount := 0
						anyVisible := !useCull
						for k := segStart; k < segEnd; k++ {
							seg := segs[k]
							if seg.VertCount <= 0 || seg.IndCount <= 0 {
								continue
							}
							sortSum += seg.SortY
							validCount++
							if !anyVisible && segmentVisible(cam, verts, seg, s.frustumMargin) {
								anyVisible = true
							}
						}
						if validCount == 0 || !anyVisible {
							continue
						}
						hasPerSegLine = true
						s.entries = append(s.entries, orderEntry{
							entity: entities[i],
							segIdx: segStart,
							segEnd: segEnd,
							z:      z,
							order:  sortSum/float64(validCount) + yOff,
							kind:   orderKindLineSegment,
						})
					}
				}
			} else {
				if o.AutoSortY {
					if tr != nil {
						o.Index = tr.Position.Y + o.YOffset + lc.YOffset
					} else if b := lc.Line.GetBounds(); !b.Empty() {
						o.Index = 0.5*float64(b.Min.Y+b.Max.Y) + o.YOffset + lc.YOffset
					}
				}
				s.entries = append(s.entries, orderEntry{
					entity: entities[i],
					segIdx: -1,
					z:      z,
					order:  o.Index,
					kind:   orderKindLineWhole,
				})
			}
		}
	}

	// 3. Collect orderable ribbons.
	ribbonChunks := s.ribbonFilter.Chunks()
	for ribbonChunks.Next() {
		entities := ribbonChunks.Entities()
		ribbons, orderables := ribbonChunks.Get()
		for i := range entities {
			rc := &ribbons[i]
			if !rc.Visible || rc.Ribbon == nil {
				continue
			}
			o := &orderables[i]

			var z float64
			var tr *TransformComponent
			if s.transformBuilder != nil {
				tr = s.transformBuilder.Get(entities[i])
				if tr != nil {
					z = tr.Z
				}
			}
			if o.AutoSortY {
				if tr != nil {
					o.Index = tr.Position.Y + o.YOffset
				} else if b := rc.Ribbon.GetBounds(); !b.Empty() {
					o.Index = 0.5*float64(b.Min.Y+b.Max.Y) + o.YOffset
				}
			}
			if useCull && rc.CustomDraw == nil {
				if b := rc.Ribbon.GetBounds(); !b.Empty() {
					ribRect := Rectangle{
						Min: Vector{X: float64(b.Min.X) - s.frustumMargin, Y: float64(b.Min.Y) - s.frustumMargin},
						Max: Vector{X: float64(b.Max.X) + s.frustumMargin, Y: float64(b.Max.Y) + s.frustumMargin},
					}
					if !cam.IsVisible(ribRect) {
						continue
					}
				}
			}
			s.entries = append(s.entries, orderEntry{
				entity: entities[i],
				segIdx: -1,
				z:      z,
				order:  o.Index,
				kind:   orderKindRibbon,
			})
		}
	}

	// 4. Collect orderable custom-draw entities (e.g. game-specific weather bolts, spells, splashes).
	if s.customDrawFilter != nil {
		cdChunks := s.customDrawFilter.Chunks()
		for cdChunks.Next() {
			entities := cdChunks.Entities()
			draws, orderables := cdChunks.Get()
			for i := range entities {
				cd := &draws[i]
				if !cd.Visible || cd.Draw == nil {
					continue
				}
				o := &orderables[i]
				z := cd.Z
				if o.AutoSortY && s.transformBuilder != nil {
					if tr := s.transformBuilder.Get(entities[i]); tr != nil {
						o.Index = tr.Position.Y + o.YOffset
						if z == 0 {
							z = tr.Z
						}
					}
				}
				if useCull && (cd.Bounds.Max.X > cd.Bounds.Min.X && cd.Bounds.Max.Y > cd.Bounds.Min.Y) {
					cullRect := Rectangle{
						Min: Vector{X: cd.Bounds.Min.X - s.frustumMargin, Y: cd.Bounds.Min.Y - s.frustumMargin},
						Max: Vector{X: cd.Bounds.Max.X + s.frustumMargin, Y: cd.Bounds.Max.Y + s.frustumMargin},
					}
					if !cam.IsVisible(cullRect) {
						continue
					}
				}
				s.entries = append(s.entries, orderEntry{
					entity: entities[i],
					segIdx: -1,
					z:      z,
					order:  o.Index,
					kind:   orderKindCustomDraw,
				})
			}
		}
	}

	sorted := true
	for i := 1; i < len(s.entries); i++ {
		if compareOrderEntry(s.entries[i-1], s.entries[i]) > 0 {
			sorted = false
			break
		}
	}
	if !sorted {
		slices.SortFunc(s.entries, compareOrderEntry)
	}

	if hasPerSegLine {
		s.lineTrackers = s.lineTrackers[:0]
		for i := range s.entries {
			if s.entries[i].kind != orderKindLineSegment {
				continue
			}
			ent := s.entries[i].entity
			found := -1
			for j := range s.lineTrackers {
				if s.lineTrackers[j].entity == ent {
					found = j
					break
				}
			}
			if found < 0 {
				s.entries[i].isFirst = true
				s.lineTrackers = append(s.lineTrackers, orderedLineTracker{entity: ent, lastIdx: i})
			} else {
				s.lineTrackers[found].lastIdx = i
			}
		}
		for _, tr := range s.lineTrackers {
			s.entries[tr.lastIdx].isLast = true
		}
	}
}

func compareOrderEntry(a, b orderEntry) int {
	if c := cmp.Compare(a.z, b.z); c != 0 {
		return c
	}
	if c := cmp.Compare(a.order, b.order); c != 0 {
		return c
	}
	if c := cmp.Compare(a.entity.ID, b.entity.ID); c != 0 {
		return c
	}
	return cmp.Compare(a.segIdx, b.segIdx)
}

func segmentVisible(cam *ActiveCamera, verts []ebiten.Vertex, seg LineSegmentSlice, margin float64) bool {
	if seg.VertStart < 0 || seg.VertStart+seg.VertCount > len(verts) || seg.VertCount <= 0 {
		return false
	}
	v0 := verts[seg.VertStart]
	minX, maxX := float64(v0.DstX), float64(v0.DstX)
	minY, maxY := float64(v0.DstY), float64(v0.DstY)
	for i := seg.VertStart + 1; i < seg.VertStart+seg.VertCount; i++ {
		vx, vy := float64(verts[i].DstX), float64(verts[i].DstY)
		minX = math.Min(minX, vx)
		maxX = math.Max(maxX, vx)
		minY = math.Min(minY, vy)
		maxY = math.Max(maxY, vy)
	}
	return cam.IsVisible(Rectangle{
		Min: Vector{X: minX - margin, Y: minY - margin},
		Max: Vector{X: maxX + margin, Y: maxY + margin},
	})
}

// Draw submits all sorted orderable sprites, meshes, lines (whole or per-segment), and ribbons to BatchRenderer.
func (s *OrderedSpriteSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
	if rdr == nil {
		return
	}
	tm := s.tmHandle.Get()
	var casterSplitEnt teishoku.Entity
	var hasCasterSplit bool
	if s.lightingSys != nil {
		casterSplitEnt, hasCasterSplit = s.lightingSys.ActiveCasterSplit()
	}
	hasLuminousSplits := s.lightingSys != nil && s.lightingSys.HasEntityLuminousDrawers()
	for i := range s.entries {
		entry := s.entries[i]
		switch entry.kind {
		case orderKindSprite:
			var shadowedSp *SpriteComponent
			var origCol color.RGBA
			if s.lightingSys != nil &&
				(s.grassBuilder == nil || !s.grassBuilder.Has(entry.entity)) &&
				(s.particleBuilder == nil || !s.particleBuilder.Has(entry.entity)) {
				if t, sp := s.tsBuilder.Get(entry.entity); t != nil && sp != nil {
					mul := s.lightingSys.pointLightShadowFactorForSprite(w, entry.entity, t.Position.X, t.Position.Y)
					mul *= s.lightingSys.directionalBacklightFactorForSprite(w, entry.entity, t.Position.X, t.Position.Y)
					if mul < 0.999 {
						origCol = sp.Color
						sp.Color.R = uint8(Clamp(float64(sp.Color.R)*mul, 0, 255))
						sp.Color.G = uint8(Clamp(float64(sp.Color.G)*mul, 0, 255))
						sp.Color.B = uint8(Clamp(float64(sp.Color.B)*mul, 0, 255))
						shadowedSp = sp
					}
				}
			}
			s.worldVertices = drawSingleSpriteEntry(
				entry.entity,
				s.tsBuilder,
				s.meshBuilder,
				s.particleBuilder,
				tm,
				s.transform,
				s.worldVertices,
				rdr,
			)
			if shadowedSp != nil {
				shadowedSp.Color = origCol
			}
		case orderKindLineWhole:
			lc := s.lineBuilder.Get(entry.entity)
			if lc == nil || !lc.Visible || lc.Line == nil {
				continue
			}
			if lc.OnBeforeDraw != nil {
				lc.OnBeforeDraw(w, entry.entity, lc, rdr)
			}
			if lc.CustomDraw != nil {
				lc.CustomDraw(w, entry.entity, lc, rdr)
			} else {
				drawLineComponentWhole(lc, rdr)
			}
			if lc.OnAfterDraw != nil {
				lc.OnAfterDraw(w, entry.entity, lc, rdr)
			}
		case orderKindLineSegment:
			lc := s.lineBuilder.Get(entry.entity)
			if lc == nil || !lc.Visible || lc.Line == nil {
				continue
			}
			segs := lc.Line.GetSegments()
			if entry.segIdx < 0 || entry.segIdx >= len(segs) {
				continue
			}
			end := entry.segEnd
			if end <= entry.segIdx {
				end = entry.segIdx + 1
			}
			if end > len(segs) {
				end = len(segs)
			}
			if entry.isFirst && lc.OnBeforeDraw != nil {
				lc.OnBeforeDraw(w, entry.entity, lc, rdr)
			}
			for k := entry.segIdx; k < end; k++ {
				if segs[k].VertCount > 0 && segs[k].IndCount > 0 {
					drawLineComponentSegment(lc, segs[k], rdr)
				}
			}
			if entry.isLast && lc.OnAfterDraw != nil {
				lc.OnAfterDraw(w, entry.entity, lc, rdr)
			}
		case orderKindRibbon:
			rc := s.ribbonBuilder.Get(entry.entity)
			if rc == nil || !rc.Visible || rc.Ribbon == nil {
				continue
			}
			if rc.OnBeforeDraw != nil {
				rc.OnBeforeDraw(w, entry.entity, rc, rdr)
			}
			if rc.CustomDraw != nil {
				rc.CustomDraw(w, entry.entity, rc, rdr)
			} else {
				drawRibbonComponent(rc, rdr)
			}
			if rc.OnAfterDraw != nil {
				rc.OnAfterDraw(w, entry.entity, rc, rdr)
			}
		case orderKindCustomDraw:
			if s.customDrawBldr == nil {
				continue
			}
			cd := s.customDrawBldr.Get(entry.entity)
			if cd == nil || !cd.Visible || cd.Draw == nil {
				continue
			}
			cd.Draw(w, entry.entity, rdr)
		}
		if entry.kind != orderKindLineSegment || entry.isLast {
			if hasLuminousSplits && s.lightingSys.FlushEntityLuminousSplit(w, entry.entity, rdr) {
				if hasCasterSplit && entry.entity == casterSplitEnt {
					hasCasterSplit = false
				}
			} else if hasCasterSplit && entry.entity == casterSplitEnt {
				s.lightingSys.FlushCasterSplit(rdr)
				hasCasterSplit = false
			}
		}
	}
}
