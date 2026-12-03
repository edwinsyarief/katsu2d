package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestLineCylindricalShadingAndPointRollsAndSegments(t *testing.T) {
	tex := ebiten.NewImage(32, 16)
	defer tex.Deallocate()

	// 1. Plain 2-point horizontal cylindrical segment (no caps/joints) -> 14 verts (7 rows x 2), 36 indices (6 strips), 1 segment slice.
	l := NewLine()
	l.SetWidth(20)
	l.SetDefaultColor(color.RGBA{R: 200, G: 200, B: 200, A: 255})
	l.SetTexture(tex)
	l.SetTextureMode(LineTextureTile)
	l.SetCylindricalShading(true, 0.25, 0.35)
	l.AddPoint(V(0, 100))
	l.AddPoint(V(80, 100))

	if !l.IsDirty() {
		t.Fatal("expected newly populated line to be dirty")
	}
	l.BuildMesh()
	if l.IsDirty() {
		t.Fatal("expected line not to be dirty after BuildMesh")
	}
	l.SetDirty()
	if !l.IsDirty() {
		t.Fatal("expected SetDirty to mark line dirty")
	}
	l.BuildMesh()

	if l.GetTexture() != tex {
		t.Fatal("GetTexture mismatch")
	}
	if l.GetTextureMode() != LineTextureTile {
		t.Fatalf("GetTextureMode = %v, want LineTextureTile", l.GetTextureMode())
	}
	if !l.NeedsRepeatAddress() {
		t.Fatal("expected NeedsRepeatAddress to be true for tiled cylindrical line")
	}

	verts, inds := l.GetMesh()
	if len(verts) != 14 {
		t.Fatalf("expected 14 vertices for 7-row cylindrical segment, got %d", len(verts))
	}
	if len(inds) != 36 {
		t.Fatalf("expected 36 indices for 6 cylindrical strips, got %d", len(inds))
	}

	// Verify true sin(theta) cross-section foreshortening for width=20 (halfWidth=10):
	// For left-to-right (+X), normal = (0, 1), so row 0..6 span y = 90..110 via sin(theta).
	wantOffsets := [7]float32{-10.0, -8.660254, -5.0, 0.0, 5.0, 8.660254, 10.0}
	for r := range 7 {
		assertClose32(t, verts[r].DstY, 100.0+wantOffsets[r], 1e-3, "cylindrical sin(theta) DstY")
	}

	topRow := verts[0]
	upperMidRow := verts[2]
	bottomRow := verts[6]
	if !(topRow.DstY < bottomRow.DstY) {
		t.Fatalf("expected row 0 DstY (%v) < row 6 DstY (%v)", topRow.DstY, bottomRow.DstY)
	}
	if !(upperMidRow.ColorR > topRow.ColorR && upperMidRow.ColorR > bottomRow.ColorR) {
		t.Fatalf("expected upper-mid specular ridge ColorR (%v) > top rim (%v) and bottom rim (%v)",
			upperMidRow.ColorR, topRow.ColorR, bottomRow.ColorR)
	}
	if !(topRow.ColorR > bottomRow.ColorR) {
		t.Fatalf("expected top rim ColorR (%v) > bottom rim ColorR (%v)", topRow.ColorR, bottomRow.ColorR)
	}
	assertClose32(t, topRow.ColorA, 1.0, 1e-4, "top row alpha preserved")
	assertClose32(t, bottomRow.ColorA, 1.0, 1e-4, "bottom row alpha preserved")

	// Verify zero lighting flip on reversed heading (-X vs +X):
	// Every row r of +X should match row (6-r) of -X in both screen Y and RGB shading!
	lRev := NewLine()
	lRev.SetWidth(20)
	lRev.SetDefaultColor(color.RGBA{R: 200, G: 200, B: 200, A: 255})
	lRev.SetTexture(tex)
	lRev.SetTextureMode(LineTextureTile)
	lRev.SetCylindricalShading(true, 0.25, 0.35)
	lRev.AddPoint(V(80, 100))
	lRev.AddPoint(V(0, 100))
	lRev.BuildMesh()
	vertsRev, _ := lRev.GetMesh()
	if len(vertsRev) != 14 {
		t.Fatalf("expected 14 vertices for reversed cylindrical segment, got %d", len(vertsRev))
	}
	for r := range 7 {
		fwd := verts[r]
		rev := vertsRev[6-r]
		assertClose32(t, rev.DstY, fwd.DstY, 1e-4, "reversed heading DstY match")
		assertClose32(t, rev.ColorR, fwd.ColorR, 1e-5, "reversed heading consistent top-left ColorR")
		assertClose32(t, rev.ColorG, fwd.ColorG, 1e-5, "reversed heading consistent top-left ColorG")
		assertClose32(t, rev.ColorB, fwd.ColorB, 1e-5, "reversed heading consistent top-left ColorB")
	}

	segs := l.GetSegments()
	if len(segs) != 1 {
		t.Fatalf("expected 1 segment slice, got %d", len(segs))
	}
	if segs[0].VertStart != 0 || segs[0].VertCount != 14 || segs[0].IndStart != 0 || segs[0].IndCount != 36 {
		t.Fatalf("unexpected segment slice: %+v", segs[0])
	}
	if math.Abs(segs[0].SortY-100.0) > 1e-6 {
		t.Fatalf("expected SortY=100, got %v", segs[0].SortY)
	}

	// 2. Visible hemisphere UV mapping (vFrac in [0.25..0.75]) + point rolls shift V by (roll / (2*pi)) * texH.
	// At pA (roll=0), row 0 (vFrac=0.25) -> SrcY = 0.25 * 16 = 4.0, row 6 (vFrac=0.75) -> SrcY = 12.0.
	// At pB (roll=pi/2), roll shift = +0.25 * 16 = +4.0 px -> row 0 SrcY = 8.0, row 6 SrcY = 16.0.
	l.SetPointRolls([]float64{0, math.Pi * 0.5})
	l.BuildMesh()
	vertsRolled, _ := l.GetMesh()
	assertClose32(t, vertsRolled[0].SrcY, 4.0, 1e-4, "roll=0 row0 SrcY (vFrac=0.25)")
	assertClose32(t, vertsRolled[3].SrcY, 8.0, 1e-4, "roll=0 row3 SrcY (vFrac=0.50)")
	assertClose32(t, vertsRolled[6].SrcY, 12.0, 1e-4, "roll=0 row6 SrcY (vFrac=0.75)")
	assertClose32(t, vertsRolled[7].SrcY, 8.0, 1e-4, "roll=pi/2 row0 SrcY")
	assertClose32(t, vertsRolled[13].SrcY, 16.0, 1e-4, "roll=pi/2 row6 SrcY")

	// 3. Multi-segment line with caps, joints, spline, resampling, and rolls:
	// verify every vertex & index belongs to a LineSegmentSlice with valid local index bounds.
	l2 := NewLine()
	l2.SetWidth(14)
	l2.SetTexture(tex)
	l2.SetTextureMode(LineTextureTile)
	l2.SetJointMode(LineJointRound)
	l2.SetCapMode(LineCapRound, LineCapRound)
	l2.SetCylindricalShading(true, 0.2, 0.3)
	l2.EnableCatmullRom(true, 3)
	l2.SetStepDistance(12)
	l2.AddPoint(V(0, 20))
	l2.AddPoint(V(40, 60))
	l2.AddPoint(V(80, 100))
	l2.AddPoint(V(120, 140))
	l2.SetPointRolls([]float64{0, 0.5, 1.0, 1.5})
	l2.BuildMesh()

	v2, i2 := l2.GetMesh()
	s2 := l2.GetSegments()
	if len(s2) < 3 {
		t.Fatalf("expected multiple segments after spline+resample, got %d", len(s2))
	}
	totalVerts := 0
	totalInds := 0
	for k, seg := range s2 {
		if seg.VertStart != totalVerts {
			t.Fatalf("seg[%d] VertStart=%d, want %d", k, seg.VertStart, totalVerts)
		}
		if seg.IndStart != totalInds {
			t.Fatalf("seg[%d] IndStart=%d, want %d", k, seg.IndStart, totalInds)
		}
		for idxPos := seg.IndStart; idxPos < seg.IndStart+seg.IndCount; idxPos++ {
			vi := int(i2[idxPos])
			if vi < seg.VertStart || vi >= seg.VertStart+seg.VertCount {
				t.Fatalf("seg[%d] index %d out of vertex range [%d, %d)", k, vi, seg.VertStart, seg.VertStart+seg.VertCount)
			}
		}
		totalVerts += seg.VertCount
		totalInds += seg.IndCount
	}
	if totalVerts != len(v2) || totalInds != len(i2) {
		t.Fatalf("segment coverage mismatch: verts %d/%d, inds %d/%d", totalVerts, len(v2), totalInds, len(i2))
	}
}

func TestLineSystemUpdateAndDrawHooks(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	tex := ebiten.NewImage(16, 16)
	defer tex.Deallocate()
	texID := tm.Add(tex)
	teishoku.AddResource(w.Resources(), tm)

	line1 := NewLine()
	line1.SetTextureMode(LineTextureTile)
	line1.AddPoint(V(0, 10))
	line1.AddPoint(V(100, 10))

	lineOrdered := NewLine()
	lineOrdered.AddPoint(V(0, 50))
	lineOrdered.AddPoint(V(100, 50))

	var compUpdates, sysUpdates, compBefore, compAfter, sysBefore, sysAfter int
	var orderedDraws int

	bLine := teishoku.NewBuilder[LineComponent](w)
	e1 := bLine.NewEntityWith(NewLineComponent(
		line1,
		WithLineTextureID(texID),
		WithLineUVScrollSpeed(2.0),
		WithLineComponentOnUpdate(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ float64) {
			compUpdates++
		}),
		WithLineComponentOnBeforeDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
			compBefore++
		}),
		WithLineComponentOnAfterDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
			compAfter++
		}),
	))

	// Ordered line should be updated by LineSystem, but NOT drawn by LineSystem.Draw.
	teishoku.NewBuilder2[LineComponent, OrderableComponent](w).NewEntityWith(
		NewLineComponent(
			lineOrdered,
			WithLineComponentOnBeforeDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
				orderedDraws++
			}),
		),
		NewOrderableComponent(50),
	)

	sys := NewLineSystem(
		WithLineOnUpdate(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ float64) {
			sysUpdates++
		}),
		WithLineOnBeforeDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
			sysBefore++
		}),
		WithLineOnAfterDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
			sysAfter++
		}),
	)
	sys.Initialize(w)
	sys.Update(w, 0.5)

	lc1 := teishoku.GetComponent[LineComponent](w, e1)
	if lc1.Line.GetTexture() != tex {
		t.Fatal("expected LineSystem.Update to resolve TextureID onto Line")
	}
	if math.Abs(lc1.Line.GetTextureOffset()-1.0) > 1e-6 {
		t.Fatalf("expected texture offset 1.0 after 0.5s at speed 2.0, got %v", lc1.Line.GetTextureOffset())
	}
	if compUpdates != 1 || sysUpdates != 2 {
		t.Fatalf("unexpected update counts: comp=%d sys=%d", compUpdates, sysUpdates)
	}

	screen := ebiten.NewImage(128, 128)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	sys.Draw(w, rdr)
	rdr.Flush()

	if compBefore != 1 || compAfter != 1 || sysBefore != 1 || sysAfter != 1 {
		t.Fatalf("unexpected draw hook counts: compBefore=%d compAfter=%d sysBefore=%d sysAfter=%d",
			compBefore, compAfter, sysBefore, sysAfter)
	}
	if orderedDraws != 0 {
		t.Fatalf("expected LineSystem.Draw to skip OrderableComponent line, got %d draws", orderedDraws)
	}
}

func TestRibbonSystemFollowTransformAndHooks(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	tex := ebiten.NewImage(32, 8)
	defer tex.Deallocate()
	texID := tm.Add(tex)
	teishoku.AddResource(w.Resources(), tm)

	rt := NewRibbonTrails().
		SetWidths(12, 4).
		SetLifetime(2.0).
		SetTextureMode(LineTextureTile)

	var updates, afterDraws int
	ent := teishoku.NewBuilder2[TransformComponent, RibbonComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 10, Y: 20}, Scale: Point{X: 1, Y: 1}},
		NewRibbonComponent(
			rt,
			WithRibbonTextureID(texID),
			WithRibbonUVScrollSpeed(1.5),
			WithRibbonFollowTransform(true, V(5, -5)),
			WithRibbonComponentOnUpdate(func(_ *teishoku.World, _ teishoku.Entity, _ *RibbonComponent, _ float64) {
				updates++
			}),
			WithRibbonComponentOnAfterDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *RibbonComponent, _ *BatchRenderer) {
				afterDraws++
			}),
		),
	)

	sys := NewRibbonSystem()
	sys.Initialize(w)

	sys.Update(w, 0.1)
	tr := teishoku.GetComponent[TransformComponent](w, ent)
	tr.Position = Point{X: 50, Y: 60}
	sys.Update(w, 0.1)

	if rt.GetTexture() != tex {
		t.Fatal("expected RibbonSystem to resolve TextureID")
	}
	if rt.GetTextureMode() != LineTextureTile {
		t.Fatalf("expected LineTextureTile, got %v", rt.GetTextureMode())
	}
	if math.Abs(rt.GetTextureOffset()-0.3) > 1e-6 {
		t.Fatalf("expected texture offset 0.3, got %v", rt.GetTextureOffset())
	}
	if rt.PointCount() != 2 {
		t.Fatalf("expected 2 followed points, got %d", rt.PointCount())
	}
	verts, inds := rt.GetMesh()
	if len(verts) == 0 || len(inds) == 0 {
		t.Fatal("expected non-empty ribbon mesh after 2 points")
	}
	if rt.GetBounds().Empty() {
		t.Fatal("expected non-empty ribbon bounds")
	}
	if updates != 2 {
		t.Fatalf("expected 2 OnUpdate calls, got %d", updates)
	}

	screen := ebiten.NewImage(128, 128)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	sys.Draw(w, rdr)
	rdr.Flush()
	if afterDraws != 1 {
		t.Fatalf("expected 1 OnAfterDraw call, got %d", afterDraws)
	}

	rt.Reset()
	if rt.PointCount() != 0 {
		t.Fatalf("expected 0 points after Reset, got %d", rt.PointCount())
	}
	vAfter, iAfter := rt.GetMesh()
	if len(vAfter) != 0 || len(iAfter) != 0 {
		t.Fatal("expected empty mesh after Reset")
	}
}

func TestOrderedSpriteSystemPerSegmentInterleaving(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	treeTex := ebiten.NewImage(16, 32)
	defer treeTex.Deallocate()
	treeTexID := tm.Add(treeTex)
	teishoku.AddResource(w.Resources(), tm)

	// Tree sprite at Y = 100.
	treeEnt := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(treeTexID, 16, 32),
		NewYOrderableComponent(0),
	)

	// Snake line crossing from above the tree (Y=40..80) to below the tree (Y=120..160).
	snake := NewLine()
	snake.SetWidth(14)
	snake.SetCylindricalShading(true, 0.2, 0.3)
	snake.SetCapMode(LineCapRound, LineCapRound)
	snake.AddPoint(V(60, 40))  // seg 0: SortY = 60  (< 100)
	snake.AddPoint(V(80, 80))  // seg 1: SortY = 85  (< 100)
	snake.AddPoint(V(100, 90)) // seg 2: SortY = 110 (> 100)
	snake.AddPoint(V(120, 130))
	snake.AddPoint(V(140, 160)) // seg 3: SortY = 145 (> 100)

	var beforeCalls, afterCalls int
	snakeEnt := teishoku.NewBuilder2[LineComponent, OrderableComponent](w).NewEntityWith(
		NewLineComponent(
			snake,
			WithLinePerSegmentDepthSort(true),
			WithLineComponentOnBeforeDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
				beforeCalls++
			}),
			WithLineComponentOnAfterDraw(func(_ *teishoku.World, _ teishoku.Entity, _ *LineComponent, _ *BatchRenderer) {
				afterCalls++
			}),
		),
		NewOrderableComponent(0),
	)

	sys := NewOrderedSpriteSystem()
	sys.Initialize(w)
	sys.Update(w, 1.0/60.0)

	// Expect 4 snake segments + 1 tree = 5 sorted entries.
	if len(sys.entries) != 5 {
		t.Fatalf("expected 5 sorted entries, got %d", len(sys.entries))
	}

	treePos := -1
	for i, e := range sys.entries {
		if e.entity == treeEnt && e.kind == orderKindSprite {
			treePos = i
		}
	}
	if treePos != 2 {
		t.Fatalf("expected tree at index 2 (after 2 segments < 100, before 2 segments > 100), got %d; entries=%+v", treePos, sys.entries)
	}
	for i := 0; i < treePos; i++ {
		e := sys.entries[i]
		if e.entity != snakeEnt || e.kind != orderKindLineSegment || !(e.order < 100) {
			t.Fatalf("entry[%d] before tree should be snake segment < 100, got %+v", i, e)
		}
	}
	for i := treePos + 1; i < len(sys.entries); i++ {
		e := sys.entries[i]
		if e.entity != snakeEnt || e.kind != orderKindLineSegment || !(e.order > 100) {
			t.Fatalf("entry[%d] after tree should be snake segment > 100, got %+v", i, e)
		}
	}

	screen := ebiten.NewImage(256, 256)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	sys.Draw(w, rdr)
	rdr.Flush()

	if beforeCalls != 1 || afterCalls != 1 {
		t.Fatalf("expected OnBeforeDraw and OnAfterDraw to fire once per per-segment line, got before=%d after=%d", beforeCalls, afterCalls)
	}

	// Verify BatchRenderer.AddCustomMeshesSliceWithOptions rebases cleanly with 0 allocs.
	verts, inds := snake.GetMesh()
	segs := snake.GetSegments()
	img := defaultWhiteImage()
	rdr.Begin(screen)
	for _, seg := range segs {
		rdr.AddCustomMeshesSliceWithOptions(verts, inds, seg.VertStart, seg.VertCount, seg.IndStart, seg.IndCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, true)
	}
	rdr.Flush()

	allocs := testing.AllocsPerRun(50, func() {
		rdr.vertices = rdr.vertices[:0]
		rdr.indices = rdr.indices[:0]
		rdr.currentImage = nil
		for _, seg := range segs {
			rdr.AddCustomMeshesSliceWithOptions(verts, inds, seg.VertStart, seg.VertCount, seg.IndStart, seg.IndCount, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, true)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in AddCustomMeshesSliceWithOptions, got %v", allocs)
	}
}

func BenchmarkLineCylindricalBuild(b *testing.B) {
	tex := ebiten.NewImage(32, 16)
	defer tex.Deallocate()
	l := NewLine()
	l.SetWidth(18)
	l.SetTexture(tex)
	l.SetTextureMode(LineTextureTile)
	l.SetJointMode(LineJointRound)
	l.SetCapMode(LineCapRound, LineCapRound)
	l.SetCylindricalShading(true, 0.25, 0.35)

	const numPts = 24
	rolls := make([]float64, numPts)
	for i := range numPts {
		x := float64(i) * 14.0
		y := 120.0 + math.Sin(float64(i)*0.45)*40.0
		l.AddPoint(V(x, y))
		rolls[i] = float64(i) * 0.22
	}
	l.SetPointRolls(rolls)
	l.BuildMesh()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		l.SetDirty()
		l.BuildMesh()
	}
}

func TestLineSegmentSortGroupReducesEntries(t *testing.T) {
	w := teishoku.NewWorld(32)
	line := NewLine()
	line.SetWidth(16)
	line.SetJointMode(LineJointRound)
	for i := 0; i < 13; i++ {
		line.AddPoint(V(float64(i)*10, 100+float64(i)*6))
	}

	b := teishoku.NewBuilder3[TransformComponent, LineComponent, OrderableComponent](w)
	ent := b.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 100}, Z: 1},
		NewLineComponent(
			line,
			WithLinePerSegmentDepthSort(true),
			WithLineSegmentSortGroup(4),
		),
		NewOrderableComponent(100),
	)

	ordSys := NewOrderedSpriteSystem()
	ordSys.Initialize(w)
	ordSys.Update(w, 1.0/60.0)

	segs := line.GetSegments()
	if len(segs) != 12 {
		t.Fatalf("expected 12 line segments, got %d", len(segs))
	}
	if len(ordSys.entries) != 3 {
		t.Fatalf("expected SegmentSortGroup(4) to collapse 12 segments into 3 ordered entries, got %d", len(ordSys.entries))
	}
	for i, e := range ordSys.entries {
		if e.entity != ent || e.kind != orderKindLineSegment {
			t.Fatalf("entry %d unexpected entity/kind: %+v", i, e)
		}
		if e.segIdx != i*4 || e.segEnd != (i+1)*4 {
			t.Fatalf("entry %d expected seg range [%d,%d), got [%d,%d)", i, i*4, (i+1)*4, e.segIdx, e.segEnd)
		}
	}
	if !ordSys.entries[0].isFirst || !ordSys.entries[2].isLast {
		t.Fatalf("expected isFirst on entry 0 and isLast on entry 2: %+v", ordSys.entries)
	}
}
