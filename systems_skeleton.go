package katsu2d

import (
	"github.com/edwinsyarief/katsu2d/skel"
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

// SkeletonSystem advances Animator mixers, feeds WindControllerComponent wind into spring-damper
// secondary physics bones, evaluates world poses & dynamic slot depth sorting, and submits
// non-ordered SkeletonComponent entities straight into BatchRenderer without flushing.
// Entities carrying OrderableComponent are expected to render via DrawSkeletonEntity inside a
// CustomDrawComponent callback so they Y-sort cleanly with sprites, grass, and props.
type SkeletonSystem struct {
	updateFilter *teishoku.Filter2[TransformComponent, SkeletonComponent]
	drawFilter   *teishoku.Filter2[TransformComponent, SkeletonComponent]
	windFilter   *teishoku.Filter[WindControllerComponent]
	windCtrl     *WindControllerComponent
	camHandle    teishoku.ResourceHandle[ActiveCamera]
	initialized  bool
}

// NewSkeletonSystem creates a new SkeletonSystem.
func NewSkeletonSystem() *SkeletonSystem {
	return &SkeletonSystem{}
}

// SetWindController sets an explicit WindControllerComponent override for spring-bone wind.
// Passing nil restores automatic discovery of the first WindControllerComponent in the world.
func (s *SkeletonSystem) SetWindController(wc *WindControllerComponent) {
	s.windCtrl = wc
}

// Initialize caches the ECS query filters and camera resource handle.
func (s *SkeletonSystem) Initialize(w *teishoku.World) {
	if s.initialized || w == nil {
		return
	}
	s.updateFilter = teishoku.NewFilter2[TransformComponent, SkeletonComponent](w)
	s.drawFilter = teishoku.Without[OrderableComponent](teishoku.NewFilter2[TransformComponent, SkeletonComponent](w))
	s.windFilter = teishoku.NewFilter[WindControllerComponent](w)
	s.camHandle = teishoku.UseResource[ActiveCamera](w.Resources())
	s.initialized = true
}

// Update advances animation mixers, secondary wind physics, FK/IK/LookAt constraints,
// 2.5D projections, and back-to-front slot depth sorting with zero heap allocations.
func (s *SkeletonSystem) Update(w *teishoku.World, dt float64) {
	if w == nil {
		return
	}
	if !s.initialized {
		s.Initialize(w)
	}

	wc := s.windCtrl
	if wc == nil && s.windFilter != nil {
		wcChunks := s.windFilter.Chunks()
		for wcChunks.Next() {
			ctrls := wcChunks.Get()
			if len(ctrls) > 0 {
				wc = &ctrls[0]
				break
			}
		}
	}

	chunks := s.updateFilter.Chunks()
	for chunks.Next() {
		transforms, skeletons := chunks.Get()
		for i := range skeletons {
			comp := &skeletons[i]
			inst := comp.Instance
			if inst == nil {
				continue
			}
			if wc != nil && comp.WindScale != 0 {
				tr := &transforms[i]
				wind := wc.EffectiveWindAt(V(tr.Position.X, tr.Position.Y))
				// Screen-space +Y is South while 3D character world +Y is North.
				inst.SetWind(skel.Vec3{
					X: wind.X * comp.WindScale,
					Y: -wind.Y * comp.WindScale,
					Z: 0,
				})
			} else if comp.WindScale != 0 {
				inst.SetWind(skel.Vec3{})
			}
			if comp.Animator != nil {
				comp.Animator.Update(inst, dt)
			}
			inst.UpdateWorldPose(comp.Proj, dt)
		}
	}
}

// Draw submits all visible non-orderable SkeletonComponent entities into BatchRenderer.
func (s *SkeletonSystem) Draw(w *teishoku.World, rdr *BatchRenderer) {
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
		transforms, skeletons := chunks.Get()
		for i := range skeletons {
			comp := &skeletons[i]
			if !comp.Visible || comp.Instance == nil {
				continue
			}
			tr := &transforms[i]
			if useCull && !comp.Bounds.IsEmpty() {
				rect := Rectangle{
					Min: Vector{X: tr.Position.X + comp.Bounds.Min.X, Y: tr.Position.Y + comp.Bounds.Min.Y},
					Max: Vector{X: tr.Position.X + comp.Bounds.Max.X, Y: tr.Position.Y + comp.Bounds.Max.Y},
				}
				if !cam.IsVisible(rect) {
					continue
				}
			}
			DrawSkeletonEntity(rdr, tr, comp)
		}
	}
}

// DrawSkeletonEntity deforms comp.Instance and submits its batched slot geometry straight into
// rdr via AddCustomMeshesWithOptions with zero rdr.Flush() calls and zero heap allocations.
// Safe to invoke directly inside CustomDrawComponent callbacks for Y-sorted rendering.
func DrawSkeletonEntity(rdr *BatchRenderer, tr *TransformComponent, comp *SkeletonComponent) {
	if rdr == nil || tr == nil || comp == nil || !comp.Visible || comp.Instance == nil {
		return
	}
	rootX := tr.Position.X - tr.Origin.X
	rootY := tr.Position.Y - tr.Origin.Y
	scale := comp.Scale
	if scale == 0 {
		scale = 1.0
	}
	if tr.Scale.X != 0 {
		scale *= tr.Scale.X
	}

	const inv255 = float32(1.0 / 255.0)
	tint := [4]float32{
		float32(comp.Tint.R) * inv255,
		float32(comp.Tint.G) * inv255,
		float32(comp.Tint.B) * inv255,
		float32(comp.Tint.A) * inv255,
	}
	blend := comp.BlendMode
	if blend == (ebiten.Blend{}) {
		blend = ebiten.BlendSourceOver
	}
	addr := comp.Address

	skel.DeformAndSubmit(comp.Instance, rootX, rootY, scale, tint, func(verts []ebiten.Vertex, inds []uint16, img *ebiten.Image) {
		rdr.AddCustomMeshesWithOptions(verts, inds, img, blend, addr, false)
	})
}
