package katsu2d

import (
	"image/color"

	"github.com/edwinsyarief/katsu2d/skel"
	"github.com/hajimehoshi/ebiten/v2"
)

// SkeletonComponent attaches a 2.5D skinned skeletal rig instance and optional multi-layer
// animation mixer to an ECS entity.
type SkeletonComponent struct {
	Instance  *skel.SkeletonInstance
	Animator  *skel.Animator
	Proj      skel.CameraProj
	Scale     float64
	Tint      color.RGBA
	Visible   bool
	Z         float64
	Filter    ebiten.Filter // Used by direct skel.DeformAndDraw callers; BatchRenderer defaults to FilterNearest.
	WindScale float64       // Multiplies WindControllerComponent.EffectiveWindAt into Instance.Wind; 0 disables.
	BlendMode ebiten.Blend
	Address   ebiten.Address
	// Bounds optionally defines local world-space culling bounds around TransformComponent.Position.
	// When empty (Min == Max), frustum culling is skipped.
	Bounds Rectangle
}

// NewSkeletonComponent constructs a visible SkeletonComponent with a newly allocated instance
// and animator for the immutable shared data rig.
func NewSkeletonComponent(data *skel.SkeletonData, proj skel.CameraProj) SkeletonComponent {
	var inst *skel.SkeletonInstance
	var anim *skel.Animator
	if data != nil {
		inst = skel.NewSkeletonInstance(data)
		anim = skel.NewAnimator(data)
	}
	return SkeletonComponent{
		Instance:  inst,
		Animator:  anim,
		Proj:      proj,
		Scale:     1.0,
		Tint:      color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Visible:   true,
		Filter:    ebiten.FilterNearest,
		BlendMode: ebiten.BlendSourceOver,
		Address:   ebiten.AddressUnsafe,
	}
}

// NewSkeletonComponentFromInstance wraps pre-built instance and animator objects.
func NewSkeletonComponentFromInstance(inst *skel.SkeletonInstance, anim *skel.Animator, proj skel.CameraProj) SkeletonComponent {
	return SkeletonComponent{
		Instance:  inst,
		Animator:  anim,
		Proj:      proj,
		Scale:     1.0,
		Tint:      color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Visible:   true,
		Filter:    ebiten.FilterNearest,
		BlendMode: ebiten.BlendSourceOver,
		Address:   ebiten.AddressUnsafe,
	}
}
