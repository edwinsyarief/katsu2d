package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestShadowMeshRegistry(t *testing.T) {
	reg := NewShadowMeshRegistry()
	if reg.Count() != 0 {
		t.Fatalf("expected empty registry, got %d", reg.Count())
	}
	if reg.Get(0) != nil || reg.Get(1) != nil || reg.Get(-3) != nil {
		t.Fatal("expected nil for invalid registry IDs")
	}

	// Reject empty vertices or fewer than 3 indices.
	if id := reg.Register(ShadowMesh3D{}); id != 0 {
		t.Fatalf("expected 0 for empty mesh, got %d", id)
	}
	if id := reg.Register(ShadowMesh3D{
		Vertices: []ShadowVertex3D{{X: 0, Y: 0, Z: 10}},
		Indices:  []uint16{0, 0},
	}); id != 0 {
		t.Fatalf("expected 0 for < 3 indices, got %d", id)
	}

	// Valid registration copies input slices and computes missing bounds.
	verts := []ShadowVertex3D{
		{X: -3, Y: 0, Z: 0},
		{X: 3, Y: 4, Z: 0},
		{X: 0, Y: 0, Z: 12},
	}
	inds := []uint16{0, 1, 2}
	id1 := reg.Register(ShadowMesh3D{Vertices: verts, Indices: inds})
	if id1 != 1 || reg.Count() != 1 {
		t.Fatalf("expected id=1 count=1, got id=%d count=%d", id1, reg.Count())
	}
	// Mutating caller slices must not mutate stored mesh.
	verts[2].Z = 999
	inds[0] = 2

	got := reg.Get(id1)
	if got == nil {
		t.Fatal("expected registered mesh for id=1")
	}
	if got.Vertices[2].Z != 12 || got.Indices[0] != 0 {
		t.Fatalf("expected registry copy isolation, got v2.Z=%f i0=%d", got.Vertices[2].Z, got.Indices[0])
	}
	if !approxEqual32(got.MaxZ, 12, 1e-5) || !approxEqual32(got.MaxR, 5, 1e-5) {
		t.Fatalf("expected computed MaxZ=12 MaxR=5, got MaxZ=%f MaxR=%f", got.MaxZ, got.MaxR)
	}

	mb := NewShadowMesh3DBuilder()
	mb.AddBox(0, 0, 0, 10, 4, 3, 0)
	id2 := reg.Register(mb.Build())
	if id2 != 2 || reg.Count() != 2 {
		t.Fatalf("expected id=2 count=2, got id=%d count=%d", id2, reg.Count())
	}
}

func TestShadowMesh3DBuilderPrimitives(t *testing.T) {
	t.Run("AddBoxAndTransform", func(t *testing.T) {
		mb := NewShadowMesh3DBuilder()
		mb.AddBox(2, -1, 0, 20, 6, 4, 0)
		m := mb.Build()
		if len(m.Vertices) != 8 || len(m.Indices) != 36 {
			t.Fatalf("expected 8 verts / 36 inds for box, got %d/%d", len(m.Vertices), len(m.Indices))
		}
		if !approxEqual32(m.MaxZ, 20, 1e-5) {
			t.Fatalf("expected MaxZ=20, got %f", m.MaxZ)
		}
		wantR := float32(math.Hypot(8, 5))
		if !approxEqual32(m.MaxR, wantR, 1e-4) {
			t.Fatalf("expected MaxR=%.4f, got %.4f", wantR, m.MaxR)
		}

		// Builder Scale/Translate must produce a fresh mesh without mutating prior Build().
		mb.Scale(0.5, 0.5, 0.5)
		mb.Translate(10, 0, 5)
		m2 := mb.Build()
		if !approxEqual32(m.MaxZ, 20, 1e-5) {
			t.Fatalf("previous built mesh mutated: MaxZ=%f", m.MaxZ)
		}
		if !approxEqual32(m2.MaxZ, 15, 1e-5) {
			t.Fatalf("expected scaled+translated MaxZ=15, got %f", m2.MaxZ)
		}
	})

	t.Run("AddBoxRotated", func(t *testing.T) {
		mb := NewShadowMesh3DBuilder()
		mb.AddBox(0, 0, 2, 12, 10, 4, math.Pi/2)
		m := mb.Build()
		var maxAbsX, maxAbsY float32
		for _, v := range m.Vertices {
			if ax := float32(math.Abs(float64(v.X))); ax > maxAbsX {
				maxAbsX = ax
			}
			if ay := float32(math.Abs(float64(v.Y))); ay > maxAbsY {
				maxAbsY = ay
			}
		}
		if !approxEqual32(maxAbsX, 4, 1e-4) || !approxEqual32(maxAbsY, 10, 1e-4) {
			t.Fatalf("expected 90-deg rotated extents X=4 Y=10, got X=%f Y=%f", maxAbsX, maxAbsY)
		}
	})

	t.Run("AddPrismConvexAndStar", func(t *testing.T) {
		star := make([]Vector, 10)
		for i := range star {
			ang := float64(i) * math.Pi / 5.0
			r := 12.0
			if i%2 == 1 {
				r = 5.0
			}
			star[i] = Vector{X: math.Cos(ang) * r, Y: math.Sin(ang) * r}
		}
		mb := NewShadowMesh3DBuilder()
		mb.AddPrism(star, 0, 18)
		m := mb.Build()
		// 10 bottom + 10 top + 2 centers = 22 verts; 10*(1+1+2)=40 tris = 120 inds.
		if len(m.Vertices) != 22 || len(m.Indices) != 120 {
			t.Fatalf("expected 22 verts / 120 inds for 10-pt star prism, got %d/%d", len(m.Vertices), len(m.Indices))
		}
		if !approxEqual32(m.MaxZ, 18, 1e-5) || !approxEqual32(m.MaxR, 12, 1e-4) {
			t.Fatalf("unexpected star prism bounds: MaxZ=%f MaxR=%f", m.MaxZ, m.MaxR)
		}
	})

	t.Run("AddLoftAndMismatchGuard", func(t *testing.T) {
		r0 := []ShadowVertex3D{{X: -10, Y: -10, Z: 0}, {X: 10, Y: -10, Z: 0}, {X: 10, Y: 10, Z: 0}, {X: -10, Y: 10, Z: 0}}
		r1 := []ShadowVertex3D{{X: -4, Y: -4, Z: 16}, {X: 4, Y: -4, Z: 16}, {X: 4, Y: 4, Z: 16}, {X: -4, Y: 4, Z: 16}}
		mb := NewShadowMesh3DBuilder()
		mb.AddLoft([][]ShadowVertex3D{r0, r1}, true, true)
		m := mb.Build()
		// 8 ring verts + 2 fan centers = 10 verts; 4 side quads (24 inds) + 2*4 fan tris (24 inds) = 48 inds.
		if len(m.Vertices) != 10 || len(m.Indices) != 48 {
			t.Fatalf("expected 10 verts / 48 inds for capped loft, got %d/%d", len(m.Vertices), len(m.Indices))
		}
		if !approxEqual32(m.MaxZ, 16, 1e-5) || !approxEqual32(m.MaxR, float32(math.Hypot(10, 10)), 1e-4) {
			t.Fatalf("unexpected loft bounds: MaxZ=%f MaxR=%f", m.MaxZ, m.MaxR)
		}

		// Mismatched ring lengths should be ignored cleanly.
		mbBad := NewShadowMesh3DBuilder()
		mbBad.AddLoft([][]ShadowVertex3D{r0, r1[:3]}, true, true)
		if bad := mbBad.Build(); len(bad.Vertices) != 0 || len(bad.Indices) != 0 {
			t.Fatalf("expected empty mesh for mismatched loft rings, got %d/%d", len(bad.Vertices), len(bad.Indices))
		}
	})

	t.Run("AddBeamVerticalAndDiagonal", func(t *testing.T) {
		mb := NewShadowMesh3DBuilder()
		mb.AddBeam(ShadowVertex3D{X: 0, Y: 0, Z: 0}, ShadowVertex3D{X: 0, Y: 0, Z: 30}, 2.0)
		vertBeam := mb.Build()
		if len(vertBeam.Vertices) != 8 || len(vertBeam.Indices) != 36 {
			t.Fatalf("expected 8 verts / 36 inds for vertical beam, got %d/%d", len(vertBeam.Vertices), len(vertBeam.Indices))
		}
		var minX, maxX, minY, maxY float32
		for i, v := range vertBeam.Vertices {
			if i == 0 {
				minX, maxX, minY, maxY = v.X, v.X, v.Y, v.Y
				continue
			}
			if v.X < minX {
				minX = v.X
			}
			if v.X > maxX {
				maxX = v.X
			}
			if v.Y < minY {
				minY = v.Y
			}
			if v.Y > maxY {
				maxY = v.Y
			}
		}
		if !approxEqual32(maxX-minX, 4.0, 1e-4) || !approxEqual32(maxY-minY, 4.0, 1e-4) {
			t.Fatalf("expected vertical beam cross-section 4x4, got %.4fx%.4f", maxX-minX, maxY-minY)
		}
		if !approxEqual32(vertBeam.MaxZ, 30, 1e-5) {
			t.Fatalf("expected vertical beam MaxZ=30, got %f", vertBeam.MaxZ)
		}

		mbDiag := NewShadowMesh3DBuilder()
		mbDiag.AddBeam(ShadowVertex3D{X: -10, Y: -5, Z: 0}, ShadowVertex3D{X: 10, Y: 5, Z: 20}, 1.5)
		diag := mbDiag.Build()
		if len(diag.Vertices) != 8 || len(diag.Indices) != 36 {
			t.Fatalf("expected 8 verts / 36 inds for diagonal beam, got %d/%d", len(diag.Vertices), len(diag.Indices))
		}
		if diag.MaxZ <= 20.0 {
			t.Fatalf("expected diagonal beam cap MaxZ > 20, got %f", diag.MaxZ)
		}
	})

	t.Run("AddVertexAddTriangleAddQuad", func(t *testing.T) {
		mb := NewShadowMesh3DBuilder()
		i0 := mb.AddVertex(0, 0, 0)
		i1 := mb.AddVertex(2, 0, 0)
		i2 := mb.AddVertex(0, 2, 0)
		if i0 != 0 || i1 != 1 || i2 != 2 {
			t.Fatalf("unexpected vertex indices: %d %d %d", i0, i1, i2)
		}
		mb.AddTriangle(
			ShadowVertex3D{X: 0, Y: 0, Z: 0},
			ShadowVertex3D{X: 4, Y: 0, Z: 0},
			ShadowVertex3D{X: 0, Y: 0, Z: 10},
		)
		mb.AddQuad(
			ShadowVertex3D{X: 0, Y: 0, Z: 0},
			ShadowVertex3D{X: 2, Y: 0, Z: 0},
			ShadowVertex3D{X: 2, Y: 2, Z: 5},
			ShadowVertex3D{X: 0, Y: 2, Z: 5},
		)
		m := mb.Build()
		if len(m.Vertices) != 10 || len(m.Indices) != 9 {
			t.Fatalf("expected 10 verts / 9 inds, got %d/%d", len(m.Vertices), len(m.Indices))
		}
	})
}

func TestAppendProjectedMesh3D(t *testing.T) {
	mesh := &ShadowMesh3D{
		Vertices: []ShadowVertex3D{
			{X: 6, Y: 4, Z: 0},
			{X: 6, Y: 4, Z: 10},
			{X: 6, Y: 4, Z: 20},
			{X: 6, Y: 4, Z: 40},
		},
		Indices: []uint16{0, 1, 2, 1, 2, 3},
		MaxZ:    40,
		MaxR:    float32(math.Hypot(6, 4)),
	}
	tr := TransformComponent{
		Position: Point{X: 100, Y: 200},
		Origin:   Point{X: 10, Y: 20},
		Scale:    Point{X: 1, Y: 1},
	}
	sh := NewMesh3DShadow(1)
	sh.Offset = Vector{X: 5, Y: -3}
	sh.Scale = Vector{X: 1.5, Y: 0.72}
	sh.FadeOut = true
	sh.FadeAlpha = 0.2
	sh.FadeExponent = 2.0

	angle, length := 0.55, -0.68
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	baseOpacity := 0.8

	verts, inds := appendProjectedMesh3D(nil, nil, mesh, &tr, &sh, Vector{X: 2, Y: 1}, angle, length, col, baseOpacity, true)
	if len(verts) != 4 || len(inds) != 6 {
		t.Fatalf("expected 4 verts / 6 inds, got %d/%d", len(verts), len(inds))
	}

	worldX := 100.0 - 10.0 + 5.0 + 2.0
	worldY := 200.0 - 20.0 - 3.0 + 1.0
	groundX := worldX + 6.0*1.5
	groundY := worldY + 4.0*1.5
	if !approxEqual32(verts[0].DstX, float32(groundX), 1e-4) || !approxEqual32(verts[0].DstY, float32(groundY), 1e-4) {
		t.Fatalf("expected ground vertex at (%.2f,%.2f), got (%.2f,%.2f)", groundX, groundY, verts[0].DstX, verts[0].DstY)
	}

	topX := groundX + 40.0*0.72*angle
	topY := groundY + 40.0*0.72*length
	if !approxEqual32(verts[3].DstX, float32(topX), 1e-4) || !approxEqual32(verts[3].DstY, float32(topY), 1e-4) {
		t.Fatalf("expected top vertex at (%.2f,%.2f), got (%.2f,%.2f)", topX, topY, verts[3].DstX, verts[3].DstY)
	}

	// Src UV centers on 1x1 white image.
	if verts[0].SrcX != 0.5 || verts[0].SrcY != 0.5 {
		t.Fatalf("expected Src=(0.5,0.5), got (%f,%f)", verts[0].SrcX, verts[0].SrcY)
	}

	// Height fade must be strictly monotonic decreasing with Z and match exponent curve.
	for i := 0; i < len(verts)-1; i++ {
		if !(verts[i].ColorA > verts[i+1].ColorA) {
			t.Fatalf("expected strictly decreasing alpha v%d=%.5f > v%d=%.5f", i, verts[i].ColorA, i+1, verts[i+1].ColorA)
		}
	}
	wantMid := float32(baseOpacity * (0.2 + 0.8*math.Pow(0.5, 2.0)))
	if !approxEqual32(verts[2].ColorA, wantMid, 1e-5) {
		t.Fatalf("expected mid-height alpha %.5f, got %.5f", wantMid, verts[2].ColorA)
	}

	// Negative Scale.X mirrors local X without inverting Z or projection vector.
	trFlip := tr
	trFlip.Scale = Point{X: -1, Y: 1}
	vFlip, _ := appendProjectedMesh3D(nil, nil, mesh, &trFlip, &sh, Vector{X: 2, Y: 1}, angle, length, col, baseOpacity, true)
	flipGroundX := worldX - 6.0*1.5
	flipTopX := flipGroundX + 40.0*0.72*angle
	flipTopY := groundY + 40.0*0.72*length
	if !approxEqual32(vFlip[0].DstX, float32(flipGroundX), 1e-4) ||
		!approxEqual32(vFlip[3].DstX, float32(flipTopX), 1e-4) ||
		!approxEqual32(vFlip[3].DstY, float32(flipTopY), 1e-4) {
		t.Fatalf("flipped projection mismatch: v0=(%.2f,%.2f) v3=(%.2f,%.2f)", vFlip[0].DstX, vFlip[0].DstY, vFlip[3].DstX, vFlip[3].DstY)
	}

	// Ground-plane rotation rotates (lx, ly) while keeping sun projection vector in world space.
	trRot := tr
	trRot.Rotation = math.Pi / 2
	vRot, _ := appendProjectedMesh3D(nil, nil, mesh, &trRot, &sh, Vector{X: 2, Y: 1}, angle, length, col, baseOpacity, true)
	rotGroundX := worldX - 4.0*1.5
	rotGroundY := worldY + 6.0*1.5
	if !approxEqual32(vRot[0].DstX, float32(rotGroundX), 1e-4) || !approxEqual32(vRot[0].DstY, float32(rotGroundY), 1e-4) {
		t.Fatalf("rotated ground vertex mismatch: got (%.2f,%.2f) want (%.2f,%.2f)", vRot[0].DstX, vRot[0].DstY, rotGroundX, rotGroundY)
	}
	if !approxEqual32(vRot[3].DstX, float32(rotGroundX+40.0*0.72*angle), 1e-4) ||
		!approxEqual32(vRot[3].DstY, float32(rotGroundY+40.0*0.72*length), 1e-4) {
		t.Fatalf("rotated top vertex projection mismatch: got (%.2f,%.2f)", vRot[3].DstX, vRot[3].DstY)
	}

	// Zero heap allocations in hot path.
	vBuf := make([]ebiten.Vertex, 0, 16)
	iBuf := make([]uint16, 0, 16)
	if allocs := testing.AllocsPerRun(200, func() {
		vBuf, iBuf = appendProjectedMesh3D(vBuf[:0], iBuf[:0], mesh, &tr, &sh, Vector{}, angle, length, col, baseOpacity, true)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in appendProjectedMesh3D, got %.2f", allocs)
	}
}

func TestShadowRenderSystemMesh3DSunAndRadial(t *testing.T) {
	reg := NewShadowMeshRegistry()
	mb := NewShadowMesh3DBuilder()
	mb.AddBox(0, 0, 0, 40, 10, 6, 0)
	mb.AddBeam(ShadowVertex3D{X: 0, Y: 0, Z: 0}, ShadowVertex3D{X: 0, Y: 0, Z: 52}, 2.0)
	meshID := reg.Register(mb.Build())
	if meshID <= 0 {
		t.Fatal("failed to register test 3D shadow mesh")
	}

	w := teishoku.NewWorld(64)
	tm := NewTextureManager()
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), reg)

	cam := ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 320, 240),
	}
	teishoku.AddResource(w.Resources(), &cam)

	teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(
		NewShadowLightComponent(0.55, -0.68, 0.45, WithShadowLightSoftness(0.4)),
	)

	shDim := NewMesh3DShadow(meshID)
	shDim.Opacity = 0.40
	teishoku.NewBuilder2[TransformComponent, ShadowComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 90, Y: 140}, Scale: Point{X: 1, Y: 1}},
		shDim,
	)

	shFull := NewMesh3DShadow(meshID)
	shFull.Opacity = 1.0
	teishoku.NewBuilder2[TransformComponent, ShadowComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 210, Y: 140}, Scale: Point{X: 1, Y: 1}},
		shFull,
	)

	// Off-screen entity should be culled without panic or draw errors.
	teishoku.NewBuilder2[TransformComponent, ShadowComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 4000, Y: 4000}, Scale: Point{X: 1, Y: 1}},
		NewMesh3DShadow(meshID),
	)

	// Sun composited blur mode using world resource registry.
	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowBlur(1.5),
		WithShadowGlobalOpacity(0.6),
	)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	shadowSys.Draw(w, rdr)

	if shadowSys.shadowTarget == nil || shadowSys.blurTarget == nil {
		t.Fatal("expected shadowTarget and blurTarget populated for composited ShadowTypeMesh3D")
	}
	if len(shadowSys.meshMaskVerts) != 0 || len(shadowSys.meshMaskInds) != 0 {
		t.Fatalf("expected mesh mask scratch buffers flushed, got %d/%d", len(shadowSys.meshMaskVerts), len(shadowSys.meshMaskInds))
	}

	// Radial point light mode with explicit SetMeshRegistry binding.
	wRad := teishoku.NewWorld(64)
	teishoku.AddResource(wRad.Resources(), tm)
	teishoku.AddResource(wRad.Resources(), &cam)
	ls := NewLightingSystem()
	ls.Initialize(wRad)
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wRad).NewEntityWith(
		TransformComponent{Position: Point{X: 160, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(200, color.RGBA{R: 255, G: 200, B: 120, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
		),
	)
	teishoku.NewBuilder2[TransformComponent, ShadowComponent](wRad).NewEntityWith(
		TransformComponent{Position: Point{X: 210, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewMesh3DShadow(meshID),
	)
	radSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowGlobalOpacity(0.0),
		WithShadowBlur(1.5),
	)
	radSys.SetMeshRegistry(reg)
	radSys.SetLightingSystem(ls)
	radSys.Initialize(wRad)
	defer radSys.Dispose()

	rdr.Begin(screen)
	radSys.Draw(wRad, rdr)
	if radSys.shadowTarget == nil {
		t.Fatal("expected radial ShadowTypeMesh3D to populate shadowTarget even when globalOpacity=0")
	}
	if len(radSys.radialMeshCastersBuf) != 0 {
		t.Fatalf("expected radialMeshCastersBuf cleared after Draw, got %d", len(radSys.radialMeshCastersBuf))
	}

	// Verify 0 extra Go heap allocations per Draw when scaling from 1 to 32 Mesh3D casters
	// (any baseline allocs come solely from Ebitengine's internal/atlas DrawTriangles queue).
	makeMeshScene := func(count int) (*teishoku.World, *ShadowRenderSystem, *ebiten.Image, *BatchRenderer) {
		ws := teishoku.NewWorld(128)
		teishoku.AddResource(ws.Resources(), NewTextureManager())
		teishoku.AddResource(ws.Resources(), reg)
		c := ActiveCamera{HasCamera: true, Zoom: 1.0, ViewBounds: NewRectangle(-100, -100, 640, 480)}
		teishoku.AddResource(ws.Resources(), &c)
		teishoku.NewBuilder[ShadowLightComponent](ws).NewEntityWith(NewShadowLightComponent(0.55, -0.68, 0.45))
		b := teishoku.NewBuilder2[TransformComponent, ShadowComponent](ws)
		for i := range count {
			pos := Point{X: float64(40 + (i%8)*60), Y: float64(60 + (i/8)*70)}
			b.NewEntityWith(TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}}, NewMesh3DShadow(meshID))
		}
		sys := NewShadowRenderSystem(WithShadowComposited(true), WithShadowBlur(2.0), WithShadowGlobalOpacity(0.5))
		sys.Initialize(ws)
		scr := ebiten.NewImage(640, 480)
		br := NewBatchRenderer()
		for range 3 {
			br.Begin(scr)
			sys.Draw(ws, br)
		}
		return ws, sys, scr, br
	}
	w1, sys1, scr1, rdr1 := makeMeshScene(1)
	defer sys1.Dispose()
	defer scr1.Deallocate()
	allocs1 := testing.AllocsPerRun(40, func() {
		rdr1.Begin(scr1)
		sys1.Draw(w1, rdr1)
	})
	w32, sys32, scr32, rdr32 := makeMeshScene(32)
	defer sys32.Dispose()
	defer scr32.Deallocate()
	allocs32 := testing.AllocsPerRun(40, func() {
		rdr32.Begin(scr32)
		sys32.Draw(w32, rdr32)
	})
	if allocs32 != allocs1 {
		t.Fatalf("expected 0 extra allocs/draw scaling 1 -> 32 Mesh3D casters: a1=%.2f a32=%.2f", allocs1, allocs32)
	}
}

func BenchmarkShadowRenderSystemMesh3D(b *testing.B) {
	reg := NewShadowMeshRegistry()
	mb := NewShadowMesh3DBuilder()
	mb.AddBox(0, 0, 0, 32, 12, 8, 0)
	mb.AddBeam(ShadowVertex3D{X: -12, Y: -8, Z: 0}, ShadowVertex3D{X: -12, Y: -8, Z: 48}, 1.5)
	mb.AddBeam(ShadowVertex3D{X: 12, Y: -8, Z: 0}, ShadowVertex3D{X: 12, Y: -8, Z: 48}, 1.5)
	meshID := reg.Register(mb.Build())

	w := teishoku.NewWorld(128)
	tm := NewTextureManager()
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), reg)

	cam := ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(-100, -100, 640, 480),
	}
	teishoku.AddResource(w.Resources(), &cam)

	teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(
		NewShadowLightComponent(0.55, -0.68, 0.45),
	)

	builder := teishoku.NewBuilder2[TransformComponent, ShadowComponent](w)
	for i := range 32 {
		pos := Point{X: float64(40 + (i%8)*60), Y: float64(60 + (i/8)*70)}
		builder.NewEntityWith(
			TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}},
			NewMesh3DShadow(meshID),
		)
	}

	shadowSys := NewShadowRenderSystem(
		WithShadowComposited(true),
		WithShadowBlur(2.0),
		WithShadowGlobalOpacity(0.5),
	)
	shadowSys.Initialize(w)
	defer shadowSys.Dispose()

	screen := ebiten.NewImage(640, 480)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()

	for range 3 {
		rdr.Begin(screen)
		shadowSys.Draw(w, rdr)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rdr.Begin(screen)
		shadowSys.Draw(w, rdr)
	}
}

func TestShadowMeshGroundFootprintAndCapsuleAutoFit(t *testing.T) {
	var nilMesh *ShadowMesh3D
	if fp := nilMesh.GroundFootprint(2); fp != nil {
		t.Fatalf("expected nil footprint for nil mesh, got %v", fp)
	}
	if fp := (&ShadowMesh3D{}).GroundFootprint(0); fp != nil {
		t.Fatalf("expected nil footprint for empty mesh, got %v", fp)
	}

	// Build a tent-like mesh with a tight ground base (Z=0) and a wider overhang above Z=10.
	mb := NewShadowMesh3DBuilder()
	mb.AddBox(4, -2, 0, 12, 20, 10, 0)
	mb.AddBox(4, -2, 10, 22, 40, 25, 0) // overhang must be ignored by ground footprint
	mesh := mb.Build()

	fp := mesh.GroundFootprint(0)
	if len(fp) != 4 {
		t.Fatalf("expected 4-corner hull from ground base, got %d: %v", len(fp), fp)
	}
	if area2 := polygonSignedArea2(fp); area2 <= 0 {
		t.Fatalf("expected positive-signed-area (CCW) hull, got area2=%f", area2)
	}
	var minX, maxX, minY, maxY float64
	for i, p := range fp {
		if i == 0 || p.X < minX {
			minX = p.X
		}
		if i == 0 || p.X > maxX {
			maxX = p.X
		}
		if i == 0 || p.Y < minY {
			minY = p.Y
		}
		if i == 0 || p.Y > maxY {
			maxY = p.Y
		}
	}
	if !approxEqual(minX, -16, 1e-4) || !approxEqual(maxX, 24, 1e-4) || !approxEqual(minY, -12, 1e-4) || !approxEqual(maxY, 8, 1e-4) {
		t.Fatalf("ground footprint leaked overhang verts: X=[%.2f,%.2f] Y=[%.2f,%.2f]", minX, maxX, minY, maxY)
	}

	// HiDPI 0.5x scaling and negative flipX must still produce CCW positive-area hull.
	fpFlip := mesh.GroundFootprintScaled(-0.5, 0.5, 0)
	if polygonSignedArea2(fpFlip) <= 0 {
		t.Fatalf("expected positive signed area even with flipX=-0.5")
	}
	fMinX, fMaxX := fpFlip[0].X, fpFlip[0].X
	for _, p := range fpFlip {
		if p.X < fMinX {
			fMinX = p.X
		}
		if p.X > fMaxX {
			fMaxX = p.X
		}
	}
	if !approxEqual(fMinX, -12, 1e-4) || !approxEqual(fMaxX, 8, 1e-4) {
		t.Fatalf("flipX=-0.5 scaled X mismatch: [%.2f,%.2f] want [-12,8]", fMinX, fMaxX)
	}

	// Inset strictly shrinks inward and clamps safely below polygon inradius (never inverts).
	fpInset := mesh.GroundFootprint(3.0)
	if len(fpInset) != 4 || polygonSignedArea2(fpInset) <= 0 || polygonSignedArea2(fpInset) >= polygonSignedArea2(fp) {
		t.Fatalf("expected inset hull smaller & positive area: base=%f inset=%f", polygonSignedArea2(fp), polygonSignedArea2(fpInset))
	}
	if !approxEqual(fpInset[0].X, -13, 1e-3) || !approxEqual(fpInset[2].X, 21, 1e-3) ||
		!approxEqual(fpInset[0].Y, -9, 1e-3) || !approxEqual(fpInset[2].Y, 5, 1e-3) {
		t.Fatalf("unexpected 3px inset rect corners: %v", fpInset)
	}
	fpHugeInset := mesh.GroundFootprint(999.0)
	if len(fpHugeInset) != 4 || polygonSignedArea2(fpHugeInset) <= 0 {
		t.Fatalf("huge inset inverted or collapsed hull: area2=%f verts=%v", polygonSignedArea2(fpHugeInset), fpHugeInset)
	}

	// Mesh with < 3 distinct ground vertices must fall back to all vertices.
	elevMesh := ShadowMesh3D{
		Vertices: []ShadowVertex3D{
			{X: -5, Y: 0, Z: 0},
			{X: 5, Y: 0, Z: 0},
			{X: -10, Y: -8, Z: 12},
			{X: 10, Y: -8, Z: 12},
			{X: 10, Y: 8, Z: 12},
			{X: -10, Y: 8, Z: 12},
		},
		Indices: []uint16{0, 1, 2, 2, 3, 4, 2, 4, 5},
	}
	if fpElev := elevMesh.GroundFootprint(0); len(fpElev) != 4 || polygonSignedArea2(fpElev) <= 0 {
		t.Fatalf("expected fallback hull from all vertices, got %v", fpElev)
	}

	// FitContactCapsuleFromFootprint on a foreshortened rotated rectangle (perspY=0.58, rot=30deg).
	const perspY = 0.58
	const wantRot = math.Pi / 6
	const wantHalfL, wantHalfW = 30.0, 10.0
	const wantGCX, wantGCY = 10.0, 10.0
	const feather = 6.0
	sinR, cosR := math.Sincos(wantRot)
	rawCorners := [][2]float64{
		{-wantHalfL, -wantHalfW}, {wantHalfL, -wantHalfW},
		{wantHalfL, wantHalfW}, {-wantHalfL, wantHalfW},
	}
	isoQuad := make([]Vector, 4)
	for i, c := range rawCorners {
		gx := wantGCX + c[0]*cosR - c[1]*sinR
		gy := wantGCY + c[0]*sinR + c[1]*cosR
		isoQuad[i] = Vector{X: gx, Y: gy * perspY}
	}
	halfLen, radius, offX, offY, rot, core := FitContactCapsuleFromFootprint(isoQuad, perspY, feather)
	if !approxEqual(offX, wantGCX, 1e-4) || !approxEqual(offY, wantGCY*perspY, 1e-4) {
		t.Fatalf("fitted offset mismatch: (%.4f,%.4f) want (%.4f,%.4f)", offX, offY, wantGCX, wantGCY*perspY)
	}
	if !approxEqual(rot, wantRot, 1e-4) {
		t.Fatalf("fitted rotation mismatch: %.5f want %.5f", rot, wantRot)
	}
	if !approxEqual(halfLen, wantHalfL-wantHalfW, 1e-4) || !approxEqual(radius, wantHalfW+feather, 1e-4) {
		t.Fatalf("fitted capsule dims mismatch: halfLen=%.4f radius=%.4f", halfLen, radius)
	}
	if !approxEqual(core, wantHalfW/(wantHalfW+feather), 1e-4) {
		t.Fatalf("fitted coreRatio mismatch: %.5f want %.5f", core, wantHalfW/(wantHalfW+feather))
	}
	// feather == 0 resets coreRatio to 0.
	_, rNoFeather, _, _, _, coreZero := FitContactCapsuleFromFootprint(isoQuad, perspY, 0)
	if coreZero != 0 || !approxEqual(rNoFeather, wantHalfW, 1e-4) {
		t.Fatalf("expected coreRatio=0 radius=%.2f with feather=0, got core=%.4f r=%.4f", wantHalfW, coreZero, rNoFeather)
	}

	// NewContactCapsuleFromShadowMesh applies user opts AFTERWARDS to override defaults.
	autoCap := NewContactCapsuleFromShadowMesh(&mesh, Vector{X: 0.5, Y: 0.5}, perspY, 5.0,
		func(s *ShadowComponent) { s.Opacity = 0.77 },
		WithShadowCoreRatio(0.42),
		WithShadowOffset(V(3, -4)),
		WithShadowPerspectiveY(0.65),
	)
	if autoCap.Type != ShadowTypeContactCapsule || !approxEqual(autoCap.Opacity, 0.77, 1e-9) ||
		!approxEqual(autoCap.CoreRatio, 0.42, 1e-9) || !approxEqual(autoCap.Offset.X, 3, 1e-9) ||
		!approxEqual(autoCap.Offset.Y, -4, 1e-9) || !approxEqual(autoCap.PerspectiveY, 0.65, 1e-9) {
		t.Fatalf("user opts failed to override NewContactCapsuleFromShadowMesh defaults: %+v", autoCap)
	}

	// NewPolygonOccluderFromShadowMesh: valid inset polygon, nil fallback, and LightingSystem zero-alloc shadows.
	occ := NewPolygonOccluderFromShadowMesh(&mesh, Vector{X: 1, Y: 1}, 2.0, WithOccluderOpacity(0.9))
	if occ.Shape != OccluderPolygon || !occ.Enabled || len(occ.Vertices) != 4 || polygonSignedArea2(occ.Vertices) <= 0 {
		t.Fatalf("unexpected polygon occluder from ShadowMesh3D: %+v", occ)
	}
	if !approxEqual(occ.Opacity, 0.9, 1e-9) {
		t.Fatalf("expected occluder Opacity=0.9, got %f", occ.Opacity)
	}
	disabledOcc := NewPolygonOccluderFromShadowMesh(nil, Vector{X: 1, Y: 1}, 2.0, WithOccluderEnabled(true))
	if disabledOcc.Shape != OccluderPolygon || disabledOcc.Enabled || len(disabledOcc.Vertices) != 0 {
		t.Fatalf("expected disabled empty occluder for nil mesh, got %+v", disabledOcc)
	}
	lineMesh := ShadowMesh3D{
		Vertices: []ShadowVertex3D{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}},
		Indices:  []uint16{0, 1, 0},
	}
	disabledLine := NewPolygonOccluderFromShadowMesh(&lineMesh, Vector{X: 1, Y: 1}, 1.0)
	if disabledLine.Enabled {
		t.Fatalf("expected disabled occluder for < 3 hull vertices, got %+v", disabledLine)
	}

	// Verify LightingSystem generates shadows cleanly with 0 heap allocs.
	ls := NewLightingSystem()
	w := teishoku.NewWorld(32)
	ls.Initialize(w)
	defer ls.Dispose()
	lm := lightmapTransform{va: 1, vd: 1, scaleX: 1, scaleY: 1, radiusScale: 1, lw: 800, lh: 600}
	occT := TransformComponent{Position: Point{X: 220, Y: 120}, Scale: Point{X: 1, Y: 1}}
	ptLight := NewPointLight2D(300, color.RGBA{R: 255, G: 220, B: 180, A: 255})
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &occT, &occ)
	ls.buildLightShadows(V(100, 120), 120, &ptLight, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowInds) == 0 {
		t.Fatal("expected non-empty polygon shadow geometry from ShadowMesh3D occluder")
	}
	if allocs := testing.AllocsPerRun(100, func() {
		ls.buildLightShadows(V(100, 120), 120, &ptLight, V(1, 0), math.Pi, &lm, false, 0.0)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in LightingSystem.buildLightShadows with mesh occluder, got %.2f", allocs)
	}
}

func TestContactFootprintShadowGeometryAndZeroAllocs(t *testing.T) {
	const perspY = 0.56
	const halfW = 24.0
	const halfD = 14.0
	const feather = 8.0

	// Build an isometric quad mesh with a wider overhang above Z=10 to confirm
	// ground footprint caching ignores elevated vertices.
	mb := NewShadowMesh3DBuilder()
	mb.AddBox(0, 0, 0, 10, halfW, halfD*perspY, 0)
	mb.AddBox(0, 0, 10, 22, halfW*2, halfD*perspY*2, 0)
	built := mb.Build()
	if len(built.Footprint) != 4 || polygonSignedArea2(built.Footprint) <= 0 {
		t.Fatalf("expected Build() to populate 4-vert CCW Footprint, got %v", built.Footprint)
	}

	// Register a raw mesh without pre-populated Footprint and confirm Register caches it.
	reg := NewShadowMeshRegistry()
	raw := ShadowMesh3D{Vertices: built.Vertices, Indices: built.Indices}
	meshID := reg.Register(raw)
	if meshID <= 0 {
		t.Fatal("failed to register footprint test mesh")
	}
	mesh := reg.Get(meshID)
	if mesh == nil || len(mesh.Footprint) != 4 || polygonSignedArea2(mesh.Footprint) <= 0 {
		t.Fatalf("expected Register() to populate 4-vert CCW Footprint, got %v", mesh)
	}

	// Verify caller Footprint slice isolation on Register.
	suppliedFP := []Vector{{-10, -5}, {10, -5}, {10, 5}, {-10, 5}}
	idSupplied := reg.Register(ShadowMesh3D{Vertices: built.Vertices, Indices: built.Indices, Footprint: suppliedFP})
	suppliedFP[0].X = -999
	if got := reg.Get(idSupplied); got == nil || got.Footprint[0].X != -10 {
		t.Fatalf("expected Register() to copy caller Footprint slice, got %v", got)
	}

	// Verify constructor defaults and option overrides.
	sh := NewContactFootprintShadow(meshID, feather, perspY)
	if sh.Type != ShadowTypeContactFootprint || sh.MeshID != meshID ||
		!approxEqual(sh.RadiusX, feather, 1e-9) || !approxEqual(sh.PerspectiveY, perspY, 1e-9) ||
		sh.Scale.X != 1 || sh.Scale.Y != 1 || !approxEqual(sh.Opacity, 0.40, 1e-9) || !sh.Enabled {
		t.Fatalf("unexpected NewContactFootprintShadow defaults: %+v", sh)
	}
	shMin := NewContactFootprintShadow(meshID, 0.2, -1, WithShadowOffset(V(3, -2)))
	if shMin.RadiusX != 1.0 || shMin.PerspectiveY != 0 || shMin.Offset.X != 3 || shMin.Offset.Y != -2 {
		t.Fatalf("unexpected clamped/option values: %+v", shMin)
	}

	// Verify geometry for normal, mirrored (flipX=-1), and rotated footprints.
	const cx, cy = 120.0, 90.0
	col := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	for _, tc := range []struct {
		name  string
		sx    float64
		sy    float64
		rot   float64
		wantX float64
		wantY float64
	}{
		{"normal", 1, 1, 0, halfW + feather, (halfD + feather) * perspY},
		{"flipX", -1, 1, 0, halfW + feather, (halfD + feather) * perspY},
		{"rotated90", 1, 1, math.Pi / 2, halfD + feather, (halfW + feather) * perspY},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verts, inds := appendContactFootprintVerts(
				nil, nil, mesh.Footprint,
				cx, cy, tc.sx, tc.sy, tc.rot, feather, perspY,
				0, 0, contactShadowSize, contactShadowSize,
				col, 0.40,
			)
			// 4 right-angle corners, arcSegs=4 -> M = 4*5 = 20, verts = 41, inds = 180.
			const wantM = 20
			if len(verts) != 1+2*wantM || len(inds) != 9*wantM {
				t.Fatalf("unexpected vert/ind counts: got %d/%d want %d/%d", len(verts), len(inds), 1+2*wantM, 9*wantM)
			}
			const mid = float32(contactShadowSize) * 0.5
			if verts[0].SrcX != mid || verts[0].SrcY != mid {
				t.Fatalf("expected center UV (%.1f,%.1f), got (%.2f,%.2f)", mid, mid, verts[0].SrcX, verts[0].SrcY)
			}
			if !approxEqual32(verts[0].DstX, float32(cx), 1e-3) || !approxEqual32(verts[0].DstY, float32(cy), 1e-3) {
				t.Fatalf("expected center Dst (%.1f,%.1f), got (%.2f,%.2f)", cx, cy, verts[0].DstX, verts[0].DstY)
			}
			for k := 1; k <= wantM; k++ {
				if verts[k].SrcX != mid || verts[k].SrcY != mid {
					t.Fatalf("inner vert %d UV mismatch: (%.2f,%.2f)", k, verts[k].SrcX, verts[k].SrcY)
				}
			}
			minX, maxX := math.Inf(1), math.Inf(-1)
			minY, maxY := math.Inf(1), math.Inf(-1)
			for k := 1 + wantM; k < len(verts); k++ {
				v := verts[k]
				uvR := math.Hypot(float64(v.SrcX-mid), float64(v.SrcY-mid))
				if !approxEqual(uvR, float64(mid), 1e-3) {
					t.Fatalf("outer vert %d UV radius mismatch: got %.4f want %.1f", k, uvR, mid)
				}
				if float64(v.DstX) < minX {
					minX = float64(v.DstX)
				}
				if float64(v.DstX) > maxX {
					maxX = float64(v.DstX)
				}
				if float64(v.DstY) < minY {
					minY = float64(v.DstY)
				}
				if float64(v.DstY) > maxY {
					maxY = float64(v.DstY)
				}
			}
			if !approxEqual(maxX-cx, tc.wantX, 1e-3) || !approxEqual(cx-minX, tc.wantX, 1e-3) ||
				!approxEqual(maxY-cy, tc.wantY, 1e-3) || !approxEqual(cy-minY, tc.wantY, 1e-3) {
				t.Fatalf("outer bounds mismatch: X=[%.3f,%.3f] Y=[%.3f,%.3f] want half (%.3f,%.3f)",
					minX-cx, maxX-cx, minY-cy, maxY-cy, tc.wantX, tc.wantY)
			}
			// Verify all 4 corners also have diagonal Minkowski expansion (half + feather/sqrt(2)).
			wantCornerX := (tc.wantX - feather) + feather/math.Sqrt2
			wantCornerY := (tc.wantY - feather*perspY) + feather/math.Sqrt2*perspY
			var gotQ [4]bool
			for k := 1 + wantM; k < len(verts); k++ {
				dx := float64(verts[k].DstX) - cx
				dy := float64(verts[k].DstY) - cy
				if math.Abs(dx) >= wantCornerX-1e-2 && math.Abs(dy) >= wantCornerY-1e-2 {
					qi := 0
					if dx < 0 {
						qi |= 1
					}
					if dy < 0 {
						qi |= 2
					}
					gotQ[qi] = true
				}
			}
			for qi, ok := range gotQ {
				if !ok {
					t.Fatalf("corner quadrant %d missing diagonal feather expansion (want >= %.2f, %.2f)", qi, wantCornerX, wantCornerY)
				}
			}
		})
	}

	// Zero heap allocations in appendContactFootprintVerts hot path.
	vBuf := make([]ebiten.Vertex, 0, 128)
	iBuf := make([]uint16, 0, 256)
	if allocs := testing.AllocsPerRun(200, func() {
		vBuf, iBuf = appendContactFootprintVerts(
			vBuf[:0], iBuf[:0], mesh.Footprint,
			cx, cy, -1, 1, 0.35, feather, perspY,
			0, 0, contactShadowSize, contactShadowSize,
			col, 0.40,
		)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in appendContactFootprintVerts, got %.2f", allocs)
	}

	// End-to-end ShadowRenderSystem Draw in composited mask, direct, and night contact-min modes.
	makeScene := func(count int, composited bool, globalOpacity, minOpacity float64) (*teishoku.World, *ShadowRenderSystem, *ebiten.Image, *BatchRenderer) {
		ws := teishoku.NewWorld(128)
		teishoku.AddResource(ws.Resources(), NewTextureManager())
		teishoku.AddResource(ws.Resources(), reg)
		cam := ActiveCamera{HasCamera: true, Zoom: 1.0, ViewBounds: NewRectangle(-100, -100, 640, 480)}
		teishoku.AddResource(ws.Resources(), &cam)
		teishoku.NewBuilder[ShadowLightComponent](ws).NewEntityWith(NewShadowLightComponent(0.55, -0.68, 0.45))
		b := teishoku.NewBuilder2[TransformComponent, ShadowComponent](ws)
		for i := range count {
			pos := Point{X: float64(50 + (i%6)*80), Y: float64(60 + (i/6)*70)}
			b.NewEntityWith(
				TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}},
				NewContactFootprintShadow(meshID, feather, perspY),
			)
		}
		// Invalid MeshID must be skipped cleanly without panic.
		b.NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
			NewContactFootprintShadow(999, feather, perspY),
		)
		sys := NewShadowRenderSystem(
			WithShadowComposited(composited),
			WithShadowBlur(1.5),
			WithShadowGlobalOpacity(globalOpacity),
			WithShadowContactMinOpacity(minOpacity),
		)
		sys.Initialize(ws)
		scr := ebiten.NewImage(640, 480)
		br := NewBatchRenderer()
		for range 3 {
			br.Begin(scr)
			sys.Draw(ws, br)
		}
		return ws, sys, scr, br
	}

	_, sysMask, scrMask, _ := makeScene(4, true, 0.50, 0.30)
	defer sysMask.Dispose()
	defer scrMask.Deallocate()
	if sysMask.shadowTarget == nil || len(sysMask.contactMaskVerts) != 0 || len(sysMask.contactMaskInds) != 0 {
		t.Fatalf("expected composited contact footprint mask populated and flushed")
	}

	// Nighttime contactMinOpacity > globalOpacity routes cleanly to direct batch.
	_, sysNight, scrNight, _ := makeScene(4, true, 0.10, 0.32)
	defer sysNight.Dispose()
	defer scrNight.Deallocate()
	if len(sysNight.contactDirectVerts) != 0 || len(sysNight.contactDirectInds) != 0 {
		t.Fatalf("expected night contact footprint direct batch flushed")
	}

	// Uncomposited direct mode.
	_, sysDirect, scrDirect, _ := makeScene(4, false, 0.45, 0.0)
	defer sysDirect.Dispose()
	defer scrDirect.Deallocate()
	if len(sysDirect.contactDirectVerts) != 0 || len(sysDirect.contactDirectInds) != 0 {
		t.Fatalf("expected direct contact footprint batch flushed")
	}

	// Verify 0 extra Go heap allocations per Draw scaling 3 -> 25 casters.
	w3, sys3, scr3, rdr3 := makeScene(3, true, 0.50, 0.30)
	defer sys3.Dispose()
	defer scr3.Deallocate()
	allocs3 := testing.AllocsPerRun(40, func() {
		rdr3.Begin(scr3)
		sys3.Draw(w3, rdr3)
	})
	w25, sys25, scr25, rdr25 := makeScene(25, true, 0.50, 0.30)
	defer sys25.Dispose()
	defer scr25.Deallocate()
	allocs25 := testing.AllocsPerRun(40, func() {
		rdr25.Begin(scr25)
		sys25.Draw(w25, rdr25)
	})
	if allocs25 != allocs3 {
		t.Fatalf("expected 0 extra allocs/draw scaling 3 -> 25 ContactFootprint casters: a3=%.2f a25=%.2f", allocs3, allocs25)
	}
}
