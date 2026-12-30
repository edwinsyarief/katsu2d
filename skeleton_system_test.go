package katsu2d

import (
	"testing"

	"github.com/edwinsyarief/katsu2d/skel"
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestSkeletonSystemECSAndZeroAllocs(t *testing.T) {
	tex := ebiten.NewImage(32, 32)
	defer tex.Deallocate()

	b := skel.NewSkeletonBuilder()
	b.AddBone("root", "", skel.Vec3{}, skel.QuatIdentity(), 0)
	b.AddBone("cape", "root", skel.Vec3{X: 0, Y: -0.1, Z: 1.0}, skel.QuatFromAxisAngle(skel.Vec3{X: 1, Y: 0, Z: 0}, 3.14159), 0.5)
	b.AddSlot("cape_slot", "cape", 0, 0)
	b.AddSpring("spring_cape", "cape", 70, 9, skel.Vec3{X: 0, Y: 0, Z: -2}, 0.5, 30)
	b.Attach("default", "cape_slot", skel.NewAttachment("cape",
		skel.BuildRigidQuadMesh2D(tex, 0, 0, 16, 24, -8, -40, 16, 24, 1)))
	data, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}

	w := teishoku.NewWorld()
	teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0),
			WithWindStrength(4.0),
		),
	)

	proj := skel.CameraProj{YawDeg: 180, ElevDeg: 38, PixelsPerUnit: 58.8}
	sc := NewSkeletonComponent(data, proj)
	sc.WindScale = 1.0
	tr := NewTransformComponent()
	tr.Position = Point{X: 100, Y: 200}

	ent := teishoku.NewBuilder2[TransformComponent, SkeletonComponent](w).NewEntityWith(tr, sc)
	sys := NewSkeletonSystem()
	sys.Initialize(w)

	rdr := NewBatchRenderer()
	rdr.Begin(nil)

	// Warm up one frame so buffers are sized and spring initialized.
	sys.Update(w, 1.0/60.0)
	sys.Draw(w, rdr)
	if len(rdr.vertices) == 0 || len(rdr.indices) == 0 {
		t.Fatalf("expected batched skeleton geometry in BatchRenderer, got verts=%d inds=%d", len(rdr.vertices), len(rdr.indices))
	}

	gotComp := teishoku.GetComponent[SkeletonComponent](w, ent)
	if gotComp.Instance.Wind.X <= 0 {
		t.Fatalf("expected WindControllerComponent wind fed into skeleton instance, got %+v", gotComp.Instance.Wind)
	}

	allocs := testing.AllocsPerRun(50, func() {
		rdr.vertices = rdr.vertices[:0]
		rdr.indices = rdr.indices[:0]
		rdr.currentImage = nil
		sys.Update(w, 1.0/60.0)
		sys.Draw(w, rdr)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/run in SkeletonSystem Update+Draw, got %.2f", allocs)
	}
}
