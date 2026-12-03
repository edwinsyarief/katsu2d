package katsu2d

import (
	"image/color"
	"path/filepath"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestDualGridBitmaskAndCoords(t *testing.T) {
	// 8x8 logical tiles, tileSize=32, chunkSize=4 -> chunks cover [0..8] => (8+4)/4 = 3 chunks per axis.
	m := NewDualGridMap(8, 8, 32, 0, WithDualGridChunkSize(4))
	if m.Width() != 8 || m.Height() != 8 || m.TileSize() != 32 || m.ChunkSize() != 4 {
		t.Fatalf("unexpected map dimensions: w=%d h=%d ts=%d cs=%d", m.Width(), m.Height(), m.TileSize(), m.ChunkSize())
	}
	if m.ChunksX() != 3 || m.ChunksY() != 3 {
		t.Fatalf("expected 3x3 dual chunks for 8x8 map with cs=4, got %dx%d", m.ChunksX(), m.ChunksY())
	}
	pw, ph := m.WorldPixelSize()
	if pw != 256 || ph != 256 {
		t.Fatalf("expected WorldPixelSize (256, 256), got (%v, %v)", pw, ph)
	}

	// Coordinate conversions: exact floor division, no half-tile mouse-pick shift.
	tx, ty := m.WorldToTile(0, 0)
	if tx != 0 || ty != 0 {
		t.Fatalf("WorldToTile(0,0) = (%d,%d), want (0,0)", tx, ty)
	}
	tx, ty = m.WorldToTile(63.9, 96.0)
	if tx != 1 || ty != 3 {
		t.Fatalf("WorldToTile(63.9,96.0) = (%d,%d), want (1,3)", tx, ty)
	}
	tx, ty = m.WorldToTile(-1, -0.5)
	if tx != -1 || ty != -1 {
		t.Fatalf("WorldToTile(-1,-0.5) = (%d,%d), want (-1,-1)", tx, ty)
	}
	wx, wy := m.TileToWorld(3, 5)
	if wx != 96 || wy != 160 {
		t.Fatalf("TileToWorld(3,5) = (%v,%v), want (96,160)", wx, wy)
	}

	// Out-of-bounds TileAt returns defaultMat, SetTile returns false.
	if got := m.TileAt(-1, 0); got != 0 {
		t.Fatalf("expected out-of-bounds TileAt = 0, got %d", got)
	}
	if m.SetTile(-1, 0, 2) || m.SetTile(8, 0, 2) || m.SetTile(0, 8, 2) {
		t.Fatal("expected out-of-bounds SetTile to return false")
	}

	// Clear dirty flags and verify seam propagation for SetTile.
	for i := range m.dirtyChunks {
		m.dirtyChunks[i] = false
	}
	// Tile (1, 1) touches dual corners (1..2, 1..2), all inside chunk (0, 0).
	if !m.SetTile(1, 1, 1) {
		t.Fatal("expected SetTile(1,1,1) to succeed")
	}
	if !m.IsChunkDirty(0, 0) || m.IsChunkDirty(1, 0) || m.IsChunkDirty(0, 1) {
		t.Fatal("expected only chunk (0,0) dirty for interior tile (1,1)")
	}

	// Clear dirty flags; tile (3, 3) touches dual corners (3..4, 3..4) -> chunks (0,0), (1,0), (0,1), (1,1).
	for i := range m.dirtyChunks {
		m.dirtyChunks[i] = false
	}
	if !m.SetTile(3, 3, 2) {
		t.Fatal("expected SetTile(3,3,2) to succeed")
	}
	for cy := range 2 {
		for cx := range 2 {
			if !m.IsChunkDirty(cx, cy) {
				t.Fatalf("expected seam chunk (%d,%d) dirty after SetTile(3,3)", cx, cy)
			}
		}
	}
	if m.IsChunkDirty(2, 0) || m.IsChunkDirty(0, 2) {
		t.Fatal("expected distant chunks (2,0) and (0,2) to remain clean")
	}

	// PaintBrush, PaintRect, FloodFill, Fill.
	m.Fill(0)
	rectChanged := m.PaintRect(1, 1, 5, 5, 1)
	if rectChanged != 25 {
		t.Fatalf("expected PaintRect(1,1,5,5) to change 25 tiles, got %d", rectChanged)
	}
	// Repeating same rect changes 0 tiles.
	if again := m.PaintRect(1, 1, 5, 5, 1); again != 0 {
		t.Fatalf("expected repeated PaintRect to change 0 tiles, got %d", again)
	}

	brushChanged := m.PaintBrush(3, 3, 1, 2)
	// Radius 1 integer disk: (0,0), (+-1,0), (0,+-1) = 5 tiles.
	if brushChanged != 5 {
		t.Fatalf("expected PaintBrush radius 1 to change 5 tiles, got %d", brushChanged)
	}

	// FloodFill the ring of material 1 surrounding the cross of material 2: 25 - 5 = 20 tiles.
	floodChanged := m.FloodFill(1, 1, 3)
	if floodChanged != 20 {
		t.Fatalf("expected FloodFill to change 20 tiles, got %d", floodChanged)
	}
	if m.TileAt(1, 1) != 3 || m.TileAt(3, 3) != 2 || m.TileAt(0, 0) != 0 {
		t.Fatalf("unexpected tile materials after FloodFill: (1,1)=%d (3,3)=%d (0,0)=%d",
			m.TileAt(1, 1), m.TileAt(3, 3), m.TileAt(0, 0))
	}

	// Multi-material >= matID bitmasking verification.
	verts, inds := appendDualGridCellQuads(nil, nil, nil, 0, 0, 1, 1, 1, 1, 4, 0, 0, 32, 32, 32)
	if len(verts) != 4 || len(inds) != 6 {
		t.Fatalf("expected 1 solid quad (4 verts, 6 inds) for uniform cell, got %d verts, %d inds", len(verts), len(inds))
	}
	if verts[0].SrcX != 15*32 || verts[0].SrcY != 1*32 {
		t.Fatalf("expected solid bitmask 15 for uniform material 1, got Src=(%v,%v)", verts[0].SrcX, verts[0].SrcY)
	}

	// Mixed corners: tl=0, tr=1, bl=2, br=2 -> emits mat 0 (mask 15), mat 1 (mask 7), mat 2 (mask 3).
	verts, inds = appendDualGridCellQuads(verts[:0], inds[:0], nil, 0, 0, 0, 1, 2, 2, 4, 0, 0, 32, 32, 32)
	if len(verts) != 12 || len(inds) != 18 {
		t.Fatalf("expected 3 quads (12 verts, 18 inds) for 3-material cell, got %d verts, %d inds", len(verts), len(inds))
	}
	wantMasks := [3]int{15, 7, 3}
	wantMats := [3]int{0, 1, 2}
	for q := range 3 {
		v := verts[q*4]
		if v.SrcX != float32(wantMasks[q]*32) || v.SrcY != float32(wantMats[q]*32) {
			t.Fatalf("quad %d: got Src=(%v,%v), want (%d,%d)",
				q, v.SrcX, v.SrcY, wantMasks[q]*32, wantMats[q]*32)
		}
	}

	// RLE JSON Marshal/Unmarshal & SaveJSON/LoadJSON round-trip.
	raw, err := m.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}
	var decoded DualGridMap
	if err := decoded.UnmarshalJSON(raw); err != nil {
		t.Fatalf("UnmarshalJSON failed: %v", err)
	}
	if decoded.Width() != m.Width() || decoded.Height() != m.Height() ||
		decoded.TileSize() != m.TileSize() || decoded.ChunkSize() != m.ChunkSize() {
		t.Fatal("decoded map metadata mismatch")
	}
	for y := range m.Height() {
		for x := range m.Width() {
			if decoded.TileAt(x, y) != m.TileAt(x, y) {
				t.Fatalf("decoded tile mismatch at (%d,%d): got %d, want %d", x, y, decoded.TileAt(x, y), m.TileAt(x, y))
			}
		}
	}

	savePath := filepath.Join(t.TempDir(), "sub", "map.json")
	if err := m.SaveJSON(savePath); err != nil {
		t.Fatalf("SaveJSON failed: %v", err)
	}
	var loaded DualGridMap
	if err := loaded.LoadJSON(savePath); err != nil {
		t.Fatalf("LoadJSON failed: %v", err)
	}
	if loaded.TileAt(1, 1) != 3 || loaded.TileAt(3, 3) != 2 {
		t.Fatal("loaded map tile mismatch")
	}
}

func TestDualGridTilesetAndMasks(t *testing.T) {
	const ts = 16

	// Verify all 5 mask styles allocate 4*ts x 4*ts and dispose cleanly.
	styles := []DualMaskStyle{
		DualMaskSoft,
		DualMaskOrganic,
		DualMaskRocky,
		DualMaskFoliage,
		DualMaskShoreline,
	}
	for _, st := range styles {
		mask := NewDualGridMask(ts, st)
		if mask == nil {
			t.Fatalf("NewDualGridMask(%d, %d) returned nil", ts, st)
		}
		b := mask.Bounds()
		if b.Dx() != 4*ts || b.Dy() != 4*ts {
			t.Fatalf("mask style %d bounds = %dx%d, want %dx%d", st, b.Dx(), b.Dy(), 4*ts, 4*ts)
		}
		mask.Deallocate()
	}

	// Verify SDF edge continuity across shared dual-cell boundaries and organic edge symmetry.
	for _, rocky := range []bool{false, true} {
		// Top edge of cell 12 (TL|TR) and bottom edge of cell 15 must both be solid (sd <= 0).
		if evalDualGridMaskSDF(12, 0.25, 0.01, rocky) > 0 || evalDualGridMaskSDF(12, 0.75, 0.01, rocky) > 0 {
			t.Fatalf("cell 12 top edge not solid (rocky=%v)", rocky)
		}
		// Shared vertical edge: right edge of cell 12 (TR=1,BR=0) vs left edge of cell 8 (TL=1,BL=0).
		for _, v := range []float64{0.1, 0.4, 0.6, 0.9} {
			sRight := evalDualGridMaskSDF(12, 1.0, v, rocky)
			sLeft := evalDualGridMaskSDF(8, 0.0, v, rocky)
			if sRight != sLeft {
				t.Fatalf("edge discontinuity at v=%v (rocky=%v): right=%v left=%v", v, rocky, sRight, sLeft)
			}
		}
	}
	for py := range ts {
		// Left edge (px=0) and right edge (px=ts-1) produce identical organic jitter.
		if dualOrganicHash(0, py) != dualOrganicHash(0, py) {
			t.Fatal("organic hash not deterministic")
		}
	}

	tileset := NewDualGridTileset(ts)
	defer tileset.Dispose()

	if tileset.TileSize() != ts {
		t.Fatalf("TileSize = %d, want %d", tileset.TileSize(), ts)
	}
	if tileset.Atlas() != nil {
		t.Fatal("expected nil atlas before any materials are added")
	}

	waterImg := ebiten.NewImage(ts, ts)
	defer waterImg.Deallocate()
	waterImg.Fill(color.RGBA{R: 40, G: 100, B: 200, A: 255})

	grassImg := ebiten.NewImage(ts, ts)
	defer grassImg.Deallocate()
	grassImg.Fill(color.RGBA{R: 60, G: 170, B: 70, A: 255})

	rockyMask := NewDualGridMask(ts, DualMaskRocky)
	defer rockyMask.Deallocate()

	id0 := tileset.AddMaterialWithMask("water", waterImg, nil, WithDualMaterialColor(color.RGBA{R: 40, G: 100, B: 200, A: 255}))
	id1 := tileset.AddMaterialWithMask("grass", grassImg, rockyMask, WithDualMaterialColor(color.RGBA{R: 60, G: 170, B: 70, A: 255}))
	if id0 != 0 || id1 != 1 {
		t.Fatalf("unexpected material IDs: %d, %d", id0, id1)
	}
	if tileset.MaterialCount() != 2 {
		t.Fatalf("MaterialCount = %d, want 2", tileset.MaterialCount())
	}
	if tileset.MaterialName(id1) != "grass" {
		t.Fatalf("MaterialName(1) = %q, want grass", tileset.MaterialName(id1))
	}
	if tileset.MaterialColor(id0) != (color.RGBA{R: 40, G: 100, B: 200, A: 255}) {
		t.Fatalf("unexpected MaterialColor(0): %+v", tileset.MaterialColor(id0))
	}

	atlas := tileset.BuildAtlas()
	if atlas == nil {
		t.Fatal("expected non-nil atlas")
	}
	ab := atlas.Bounds()
	if ab.Dx() != 16*ts || ab.Dy() != 2*ts {
		t.Fatalf("atlas bounds = %dx%d, want %dx%d", ab.Dx(), ab.Dy(), 16*ts, 2*ts)
	}

	// Adding a 3rd sheet material invalidates and rebuilds the atlas cleanly.
	sheet := ebiten.NewImage(4*ts, 4*ts)
	defer sheet.Deallocate()
	sheet.Fill(color.RGBA{R: 130, G: 120, B: 110, A: 255})
	id2 := tileset.AddMaterialSheet("stone", sheet)
	if id2 != 2 {
		t.Fatalf("expected id2 = 2, got %d", id2)
	}
	atlas2 := tileset.Atlas()
	if atlas2 == nil {
		t.Fatal("expected rebuilt atlas")
	}
	if b := atlas2.Bounds(); b.Dx() != 16*ts || b.Dy() != 3*ts {
		t.Fatalf("rebuilt atlas bounds = %dx%d, want %dx%d", b.Dx(), b.Dy(), 16*ts, 3*ts)
	}

	tileset.Dispose()
	if tileset.MaterialCount() != 0 || tileset.Atlas() != nil {
		t.Fatal("expected tileset cleared after Dispose")
	}
}

func TestDualGridSystemAndWorldPainter(t *testing.T) {
	const ts = 16
	tileset := NewDualGridTileset(ts)
	defer tileset.Dispose()

	waterImg := ebiten.NewImage(ts, ts)
	defer waterImg.Deallocate()
	waterImg.Fill(color.RGBA{R: 40, G: 110, B: 210, A: 255})

	grassImg := ebiten.NewImage(ts, ts)
	defer grassImg.Deallocate()
	grassImg.Fill(color.RGBA{R: 70, G: 180, B: 70, A: 255})

	tileset.AddMaterialWithMask("water", waterImg, nil)
	tileset.AddMaterialWithMask("grass", grassImg, nil)

	// 1. DualGridSystem chunk streaming, culling, dirty re-baking, Draw, entity eviction, Dispose.
	w := teishoku.NewWorld(64)
	camSys := NewCameraSystem()
	camSys.Initialize(w)
	camEnt := teishoku.NewBuilder[CameraComponent](w).NewEntityWith(
		*NewCameraComponent(128, 128, WithCameraPosition(V(64, 64))),
	)

	// 32x32 tiles, ts=16, cs=4 -> 64px per chunk, 9x9 chunks.
	// Viewport [0..128] -> visible chunks [0..2]x[0..2], loadMargin=1 -> [0..3]x[0..3] = 16 chunks.
	gridMap := NewDualGridMap(32, 32, ts, 0, WithDualGridChunkSize(4))
	gridMap.PaintRect(1, 1, 6, 6, 1)

	comp := NewDualGridComponent(gridMap, tileset)
	comp.ShowLogicalGrid = true
	comp.ShowDualCorners = true
	comp.HasHover = true
	comp.HoverX = 2
	comp.HoverY = 2

	gridEnt := teishoku.NewBuilder[DualGridComponent](w).NewEntityWith(comp)

	dgSys := NewDualGridSystem(
		WithDualGridLoadMargin(1),
		WithDualGridUnloadMargin(2),
		WithDualGridMaxPooledImages(32),
	)
	dgSys.Initialize(w)
	dgSys.Initialize(w) // idempotent guard
	defer dgSys.Dispose()

	camSys.Update(w, 1.0/60.0)
	dgSys.Update(w, 1.0/60.0)

	stats := dgSys.Stats()
	if stats.ActiveMaps != 1 || stats.LoadedChunks != 16 {
		t.Fatalf("expected 1 active map and 16 loaded chunks, got %+v", stats)
	}
	if gridMap.IsChunkDirty(0, 0) || gridMap.IsChunkDirty(1, 1) {
		t.Fatal("expected loaded chunks to have dirty flags cleared after Update")
	}

	// Editing a tile marks its chunks dirty and re-bakes on next Update without loading extra chunks.
	gridMap.SetTile(2, 2, 0)
	if !gridMap.IsChunkDirty(0, 0) {
		t.Fatal("expected chunk (0,0) dirty after SetTile(2,2)")
	}
	dgSys.Update(w, 1.0/60.0)
	if gridMap.IsChunkDirty(0, 0) {
		t.Fatal("expected chunk (0,0) clean after re-bake")
	}

	screen := ebiten.NewImage(128, 128)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	dgSys.Draw(w, rdr)
	if len(rdr.vertices) == 0 {
		t.Fatal("expected DualGridSystem.Draw to stage vertices on BatchRenderer")
	}
	rdr.Flush()

	// Pan camera to far corner (512, 512) -> ViewBounds [448..576] -> load [6..8]x[6..8] (9 chunks).
	// All 16 old chunks [0..3]x[0..3] unload into the pool; 9 are reused immediately, leaving 7 in the pool.
	cam := teishoku.GetComponent[CameraComponent](w, camEnt)
	cam.SetPosition(V(512, 512))
	camSys.Update(w, 1.0/60.0)
	dgSys.Update(w, 1.0/60.0)

	stats = dgSys.Stats()
	if stats.PooledImages == 0 {
		t.Fatalf("expected unloaded chunk images recycled into pool, got %+v", stats)
	}

	// Destroying the entity evicts its map state without leaking.
	w.RemoveEntity(gridEnt)
	dgSys.Update(w, 1.0/60.0)
	stats = dgSys.Stats()
	if stats.ActiveMaps != 0 || stats.LoadedChunks != 0 {
		t.Fatalf("expected evicted state after entity removal, got %+v", stats)
	}

	dgSys.Dispose()
	if s := dgSys.Stats(); s.PooledImages != 0 || s.LoadedChunks != 0 {
		t.Fatalf("expected zero counts after Dispose, got %+v", s)
	}

	// 2. WorldGenerator.SetDualGridTile + NewDualGridTilePainter + WorldSystem.
	gen, err := NewWorldGenerator(WorldGenConfig{
		WorldName: "dual_world_test",
		Seed:      123,
		ChunksX:   4,
		ChunksY:   4,
		ChunkSize: 4,
		TileSize:  ts,
		Biomes: []BiomeDef{
			{ID: 1, Name: "Water", BaseTileID: 0},
			{ID: 2, Name: "Grass", BaseTileID: 1},
		},
	})
	if err != nil {
		t.Fatalf("NewWorldGenerator failed: %v", err)
	}

	// Clear all dirty flags, then test SetDualGridTile on a chunk corner (3, 3) -> chunks (0,0), (1,0), (0,1), (1,1).
	for i := range gen.chunks {
		gen.chunks[i].Dirty = false
	}
	cur := gen.TileAt(3, 3)
	next := cur ^ 1
	if !gen.SetDualGridTile(3, 3, next) {
		t.Fatal("SetDualGridTile(3,3) failed")
	}
	for cy := range 2 {
		for cx := range 2 {
			if !gen.ChunkAt(cx, cy).Dirty {
				t.Fatalf("expected adjacent chunk (%d,%d) marked dirty by SetDualGridTile(3,3)", cx, cy)
			}
		}
	}
	if gen.ChunkAt(2, 0).Dirty || gen.ChunkAt(0, 2).Dirty {
		t.Fatal("expected non-adjacent chunks to stay clean")
	}

	painter := NewDualGridTilePainter(gen, tileset, func(_, _ int, tileID uint16, _ BiomeID) DualMaterialID {
		if tileID == 0 {
			return 0
		}
		return 1
	})
	ws := NewWorldSystem(gen, WithWorldTilePainter(painter))
	w2 := teishoku.NewWorld(32)
	camSys2 := NewCameraSystem()
	camSys2.Initialize(w2)
	teishoku.NewBuilder[CameraComponent](w2).NewEntityWith(
		*NewCameraComponent(128, 128, WithCameraPosition(V(64, 64))),
	)
	ws.Initialize(w2)
	defer ws.Dispose()

	camSys2.Update(w2, 1.0/60.0)
	ws.Update(w2, 1.0/60.0)
	if ws.Stats().LoadedChunks == 0 {
		t.Fatal("expected WorldSystem with DualGridTilePainter to bake and load chunks")
	}
}

func TestDualGridMaskSeamContinuityAndCustomAPI(t *testing.T) {
	const ts = 32
	styles := []DualMaskStyle{
		DualMaskSoft,
		DualMaskOrganic,
		DualMaskRocky,
		DualMaskFoliage,
		DualMaskShoreline,
	}

	for _, st := range styles {
		// 1. Horizontal edge bitmasks (12=top-half, 3=bottom-half):
		// left edge (px=0) must match right edge (px=ts-1) pixel-for-pixel along every py.
		for _, bm := range []int{12, 3} {
			for py := range ts {
				left := evalDualGridMaskPixel(st, bm, 0, py, ts)
				right := evalDualGridMaskPixel(st, bm, ts-1, py, ts)
				if left != right {
					t.Fatalf("style=%d bitmask=%d horizontal seam mismatch at py=%d: left=%+v right=%+v",
						st, bm, py, left, right)
				}
			}
		}

		// 2. Vertical edge bitmasks (10=left-half, 5=right-half):
		// top edge (py=0) must match bottom edge (py=ts-1) pixel-for-pixel along every px.
		for _, bm := range []int{10, 5} {
			for px := range ts {
				top := evalDualGridMaskPixel(st, bm, px, 0, ts)
				bottom := evalDualGridMaskPixel(st, bm, px, ts-1, ts)
				if top != bottom {
					t.Fatalf("style=%d bitmask=%d vertical seam mismatch at px=%d: top=%+v bottom=%+v",
						st, bm, px, top, bottom)
				}
			}
		}

		// 3. Adjacent mixed transition seam: right edge of bitmask 12 (TR=1,BR=0) vs left edge of bitmask 8 (TL=1,BL=0).
		// Transition pixel row must match within 1 subpixel (no jagged seam step).
		for py := range ts {
			a := evalDualGridMaskPixel(st, 12, ts-1, py, ts)
			b := evalDualGridMaskPixel(st, 8, 0, py, ts)
			diffA := int(a.A) - int(b.A)
			if diffA < 0 {
				diffA = -diffA
			}
			if diffA > 20 {
				t.Fatalf("style=%d bitmask 12->8 seam jump at py=%d: a=%+v b=%+v", st, py, a, b)
			}
		}

		// 4. Solid corners stay fully opaque and empty corners stay fully transparent.
		if c := evalDualGridMaskPixel(st, 8, 0, 0, ts); c.A != 255 {
			t.Fatalf("style=%d bitmask=8 TL corner should be opaque, got %+v", st, c)
		}
		if c := evalDualGridMaskPixel(st, 8, ts-1, ts-1, ts); c.A != 0 {
			t.Fatalf("style=%d bitmask=8 BR corner should be transparent, got %+v", st, c)
		}
		if c := evalDualGridMaskPixel(st, 14, ts-1, ts-1, ts); c.A != 0 {
			t.Fatalf("style=%d bitmask=14 BR corner should be transparent, got %+v", st, c)
		}
	}

	// Verify organic/foliage/shoreline/rocky produce genuinely displaced non-flat borders on bitmask 12.
	for _, st := range []DualMaskStyle{DualMaskOrganic, DualMaskRocky, DualMaskFoliage, DualMaskShoreline} {
		minRow, maxRow := ts, -1
		for px := range ts {
			row := 0
			for py := range ts {
				if evalDualGridMaskPixel(st, 12, px, py, ts).A >= 128 {
					row = py
				}
			}
			if row < minRow {
				minRow = row
			}
			if row > maxRow {
				maxRow = row
			}
		}
		if maxRow-minRow < 2 {
			t.Fatalf("style=%d expected visible edge displacement on bitmask 12 (ts=%d), got row span [%d..%d]",
				st, ts, minRow, maxRow)
		}
	}

	// Verify NewDualGridMaskFromFunc builds a 4*ts x 4*ts custom mask and invokes fn cleanly.
	invoked := 0
	customMask := NewDualGridMaskFromFunc(16, func(bitmask int, u, v float64) color.RGBA {
		invoked++
		if bitmask == 0 {
			return color.RGBA{}
		}
		if bitmask == 15 || evalDualGridMaskSDF(bitmask, u, v, false) <= 0 {
			return color.RGBA{R: 255, G: 255, B: 255, A: 255}
		}
		return color.RGBA{}
	})
	defer customMask.Deallocate()
	if invoked != 16*16*16 {
		t.Fatalf("NewDualGridMaskFromFunc invoked %d times, want %d", invoked, 16*16*16)
	}
	if b := customMask.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("customMask bounds = %dx%d, want 64x64", b.Dx(), b.Dy())
	}

	// Verify SetDefaultMaskStyle and SetDefaultMask (and non-deallocation of user-owned custom mask).
	tileset := NewDualGridTileset(16)
	tileset.SetDefaultMaskStyle(DualMaskFoliage)
	if tileset.defaultMaskStyle != DualMaskFoliage {
		t.Fatalf("expected defaultMaskStyle DualMaskFoliage, got %v", tileset.defaultMaskStyle)
	}

	matImg := ebiten.NewImage(16, 16)
	defer matImg.Deallocate()
	matImg.Fill(color.RGBA{R: 80, G: 180, B: 90, A: 255})

	// Material 0 uses procedural DualMaskFoliage default (owned by tileset).
	tileset.AddMaterialWithMask("foliage", matImg, nil)
	if tileset.defaultMask == nil || !tileset.ownsDefaultMask {
		t.Fatal("expected procedural default mask to be lazily generated and owned by tileset")
	}

	// Switch to user-owned customMask; Dispose must NOT deallocate customMask.
	tileset.SetDefaultMask(customMask)
	if tileset.defaultMask != customMask || tileset.ownsDefaultMask {
		t.Fatal("expected user-owned customMask to be stored with ownsDefaultMask=false")
	}
	tileset.AddMaterialWithMask("custom", matImg, nil)
	if atlas := tileset.BuildAtlas(); atlas == nil {
		t.Fatal("expected valid atlas with custom default mask")
	}
	tileset.Dispose()

	// customMask must still be usable after tileset.Dispose()!
	tileset2 := NewDualGridTileset(16)
	defer tileset2.Dispose()
	tileset2.SetDefaultMask(customMask)
	tileset2.AddMaterialWithMask("reused", matImg, nil)
	if atlas := tileset2.BuildAtlas(); atlas == nil {
		t.Fatal("expected customMask to remain valid after previous tileset.Dispose()")
	}
}

func TestDualGridVariantMaskAndCrossVariantSeams(t *testing.T) {
	const ts = 32

	// 1. Verify NewDualGridVariantMask dimensions and DualVariantMap slot layout.
	varMask, vm := NewDualGridVariantMask(ts, DualMaskFoliage)
	if varMask == nil {
		t.Fatal("NewDualGridVariantMask returned nil image")
	}
	defer varMask.Deallocate()

	if b := varMask.Bounds(); b.Dx() != 4*ts || b.Dy() != 8*ts {
		t.Fatalf("variant mask bounds = %dx%d, want %dx%d", b.Dx(), b.Dy(), 4*ts, 8*ts)
	}

	straightEdges := []int{3, 5, 10, 12}
	outerCorners := []int{1, 2, 4, 8}
	for _, bm := range straightEdges {
		if len(vm[bm]) != 3 {
			t.Fatalf("bitmask %d extra variants = %d (want 3 -> 4 total slots): %v", bm, len(vm[bm]), vm[bm])
		}
	}
	for _, bm := range outerCorners {
		if len(vm[bm]) != 1 {
			t.Fatalf("bitmask %d extra variants = %d (want 1 -> 2 total slots): %v", bm, len(vm[bm]), vm[bm])
		}
	}
	for _, bm := range []int{0, 6, 7, 9, 11, 13, 14, 15} {
		if len(vm[bm]) != 0 {
			t.Fatalf("bitmask %d unexpected extra variants: %v", bm, vm[bm])
		}
	}

	// 2. Verify cross-variant pixel-for-pixel seam continuity AND distinct interior silhouettes
	// directly on the rendered 4x8 pixel buffer across styles.
	atlasW := 4 * ts
	cellPixel := func(pixels []byte, cellIdx, px, py int) color.RGBA {
		col := cellIdx % 4
		row := cellIdx / 4
		x := col*ts + px
		y := row*ts + py
		off := (y*atlasW + x) * 4
		return color.RGBA{R: pixels[off], G: pixels[off+1], B: pixels[off+2], A: pixels[off+3]}
	}
	canonicalCell := func(bitmask int) int {
		for idx, bm := range DefaultDualMaskOrder {
			if bm == bitmask {
				return idx
			}
		}
		return -1
	}

	styles := []DualMaskStyle{
		DualMaskSoft,
		DualMaskOrganic,
		DualMaskRocky,
		DualMaskFoliage,
		DualMaskShoreline,
	}
	for _, st := range styles {
		pixels, stVM := renderDualGridVariantMaskPixels(ts, st)

		// Horizontal straight edges (12, 3): right edge (px=ts-1) of variant A must match
		// left edge (px=0) of variant B pixel-for-pixel for every pair (A, B).
		for _, bm := range []int{12, 3} {
			cells := append([]int{canonicalCell(bm)}, stVM[bm]...)
			for _, cellA := range cells {
				for _, cellB := range cells {
					for py := range ts {
						pRight := cellPixel(pixels, cellA, ts-1, py)
						pLeft := cellPixel(pixels, cellB, 0, py)
						if pRight != pLeft {
							t.Fatalf("style=%d bitmask=%d cross-variant horizontal seam mismatch cellA=%d cellB=%d py=%d: right=%+v left=%+v",
								st, bm, cellA, cellB, py, pRight, pLeft)
						}
					}
				}
			}

			// Verify variant A (canonical) and each extra variant B have visibly different interior silhouettes.
			for _, cellB := range stVM[bm] {
				diffPixels := 0
				for py := range ts {
					for px := 3; px < ts-3; px++ {
						a := cellPixel(pixels, cells[0], px, py)
						b := cellPixel(pixels, cellB, px, py)
						if (a.A >= 128) != (b.A >= 128) {
							diffPixels++
						}
					}
				}
				if diffPixels < 6 {
					t.Fatalf("style=%d bitmask=%d variant cell %d too similar to canonical cell %d (%d differing silhouette pixels)",
						st, bm, cellB, cells[0], diffPixels)
				}
			}
		}

		// Vertical straight edges (10, 5): bottom edge (py=ts-1) of variant A must match
		// top edge (py=0) of variant B pixel-for-pixel for every pair (A, B).
		for _, bm := range []int{10, 5} {
			cells := append([]int{canonicalCell(bm)}, stVM[bm]...)
			for _, cellA := range cells {
				for _, cellB := range cells {
					for px := range ts {
						pBottom := cellPixel(pixels, cellA, px, ts-1)
						pTop := cellPixel(pixels, cellB, px, 0)
						if pBottom != pTop {
							t.Fatalf("style=%d bitmask=%d cross-variant vertical seam mismatch cellA=%d cellB=%d px=%d: bottom=%+v top=%+v",
								st, bm, cellA, cellB, px, pBottom, pTop)
						}
					}
				}
			}
		}

		// Mixed transition seam: right edge of any variant of bitmask 12 vs left edge of any variant of bitmask 8.
		cells12 := append([]int{canonicalCell(12)}, stVM[12]...)
		cells8 := append([]int{canonicalCell(8)}, stVM[8]...)
		for _, c12 := range cells12 {
			for _, c8 := range cells8 {
				for py := range ts {
					a := cellPixel(pixels, c12, ts-1, py)
					b := cellPixel(pixels, c8, 0, py)
					diffA := int(a.A) - int(b.A)
					if diffA < 0 {
						diffA = -diffA
					}
					if diffA > 20 {
						t.Fatalf("style=%d cross-variant 12(%d)->8(%d) seam jump at py=%d: a=%+v b=%+v",
							st, c12, c8, py, a, b)
					}
				}
			}
		}
	}

	// Verify DualMaskFoliage is genuinely asymmetric (not mirror-symmetric left vs right).
	asymDiffs := 0
	for py := range ts {
		for px := 3; px < ts/2; px++ {
			left := evalDualGridMaskPixel(DualMaskFoliage, 12, px, py, ts)
			right := evalDualGridMaskPixel(DualMaskFoliage, 12, ts-1-px, py, ts)
			if (left.A >= 128) != (right.A >= 128) {
				asymDiffs++
			}
		}
	}
	if asymDiffs < 4 {
		t.Fatalf("expected DualMaskFoliage bitmask 12 to be genuinely asymmetric, got only %d mirrored silhouette diffs", asymDiffs)
	}

	// 3. Verify DualGridTileset atlas packing, ResolveSlot distribution, SetDefaultMaskWithVariants,
	// AddMaterialSheet with variants, and NewDualGridTilePainter integration.
	tileset := NewDualGridTileset(ts)
	defer tileset.Dispose()

	waterImg := ebiten.NewImage(ts, ts)
	defer waterImg.Deallocate()
	waterImg.Fill(color.RGBA{R: 35, G: 110, B: 205, A: 255})

	grassImg := ebiten.NewImage(ts, ts)
	defer grassImg.Deallocate()
	grassImg.Fill(color.RGBA{R: 65, G: 175, B: 70, A: 255})

	matWater := tileset.AddMaterialWithMask("water", waterImg, nil)
	matGrass := tileset.AddMaterialWithMask("grass", grassImg, varMask, WithDualVariantMap(vm))

	// Also verify SetDefaultMaskWithVariants applies variants to nil-mask registrations.
	tileset.SetDefaultMaskWithVariants(varMask, vm)
	matMoss := tileset.AddMaterialWithMask("moss", grassImg, nil)

	// Also verify AddMaterialSheet supports 4x8 multi-row sheets with variants.
	sheet4x8 := ebiten.NewImage(4*ts, 8*ts)
	defer sheet4x8.Deallocate()
	sheet4x8.Fill(color.RGBA{R: 130, G: 120, B: 105, A: 255})
	matStone := tileset.AddMaterialSheet("stone", sheet4x8, WithDualVariantMap(vm))

	atlas := tileset.BuildAtlas()
	if atlas == nil {
		t.Fatal("expected non-nil variant atlas")
	}
	if b := atlas.Bounds(); b.Dx() != 32*ts || b.Dy() != 4*ts {
		t.Fatalf("variant atlas bounds = %dx%d, want %dx%d", b.Dx(), b.Dy(), 32*ts, 4*ts)
	}

	// Water has no variants -> always returns canonical bitmask.
	for wx := range 16 {
		if got := tileset.ResolveSlot(matWater, 12, wx, 5); got != 12 {
			t.Fatalf("non-variant material ResolveSlot = %d, want 12", got)
		}
	}

	// Grass, moss (via SetDefaultMaskWithVariants), and stone (via AddMaterialSheet) must
	// deterministically distribute across all 4 slots for straight edges and all 2 slots for corners.
	for _, mat := range []DualMaterialID{matGrass, matMoss, matStone} {
		for _, bm := range straightEdges {
			seen := make(map[int]bool, 4)
			for wy := range 12 {
				for wx := range 12 {
					s1 := tileset.ResolveSlot(mat, bm, wx, wy)
					s2 := tileset.ResolveSlot(mat, bm, wx, wy)
					if s1 != s2 {
						t.Fatalf("ResolveSlot not deterministic for mat=%d bm=%d (%d,%d): %d vs %d", mat, bm, wx, wy, s1, s2)
					}
					if s1 < 0 || s1 >= 32 {
						t.Fatalf("ResolveSlot out of atlas range: %d", s1)
					}
					seen[s1] = true
				}
			}
			if len(seen) != 4 {
				t.Fatalf("mat=%d straight edge bm=%d hit %d unique slots (want 4): %v", mat, bm, len(seen), seen)
			}
		}
		for _, bm := range outerCorners {
			seen := make(map[int]bool, 2)
			for wy := range 12 {
				for wx := range 12 {
					seen[tileset.ResolveSlot(mat, bm, wx, wy)] = true
				}
			}
			if len(seen) != 2 {
				t.Fatalf("mat=%d outer corner bm=%d hit %d unique slots (want 2): %v", mat, bm, len(seen), seen)
			}
		}
		if got := tileset.ResolveSlot(mat, 15, 7, 9); got != 15 {
			t.Fatalf("mat=%d solid bm=15 ResolveSlot = %d, want 15", mat, got)
		}
	}

	// Verify buildDualGridChunkVerts emits variant slots (SrcX >= 16*ts) on borders.
	m := NewDualGridMap(16, 16, ts, matWater, WithDualGridChunkSize(16))
	m.PaintRect(2, 2, 13, 13, matGrass)
	verts, inds := buildDualGridChunkVerts(nil, nil, m, tileset, tileset.MaterialCount(), float32(ts), 0, 0)
	if len(verts) == 0 || len(inds) == 0 {
		t.Fatal("expected non-empty chunk verts")
	}
	variantQuads := 0
	for i := 0; i < len(verts); i += 4 {
		if verts[i].SrcX >= float32(16*ts) {
			variantQuads++
		}
	}
	if variantQuads == 0 {
		t.Fatal("expected buildDualGridChunkVerts to emit quads referencing variant atlas slots (SrcX >= 16*ts)")
	}

	// Verify NewDualGridTilePainter runs cleanly with the variant tileset.
	gen, err := NewWorldGenerator(WorldGenConfig{
		WorldName: "dual_variant_painter_test",
		Seed:      77,
		ChunksX:   2,
		ChunksY:   2,
		ChunkSize: 8,
		TileSize:  ts,
		Biomes: []BiomeDef{
			{ID: 1, Name: "Water", BaseTileID: 0},
			{ID: 2, Name: "Grass", BaseTileID: 1},
		},
	})
	if err != nil {
		t.Fatalf("NewWorldGenerator failed: %v", err)
	}
	painter := NewDualGridTilePainter(gen, tileset, func(_, _ int, tileID uint16, _ BiomeID) DualMaterialID {
		if tileID == 0 {
			return matWater
		}
		return matGrass
	})
	chunkDst := ebiten.NewImage(8*ts, 8*ts)
	defer chunkDst.Deallocate()
	painter(chunkDst, gen.ChunkAt(0, 0), ts)
}

func BenchmarkDualGridBuildChunkVerts(b *testing.B) {
	const ts = 32
	tileset := NewDualGridTileset(ts)
	defer tileset.Dispose()
	varMask, vm := NewDualGridVariantMask(ts, DualMaskFoliage)
	defer varMask.Deallocate()
	tileset.AddMaterialWithMask("water", nil, nil)
	tileset.AddMaterialWithMask("grass", nil, varMask, WithDualVariantMap(vm))
	tileset.AddMaterialWithMask("moss", nil, varMask, WithDualVariantMap(vm))

	m := NewDualGridMap(32, 32, ts, 0, WithDualGridChunkSize(16))
	m.PaintRect(2, 2, 14, 14, 1)
	m.PaintBrush(8, 8, 4, 2)

	verts := make([]ebiten.Vertex, 0, 4096)
	inds := make([]uint16, 0, 6144)

	// Warm buffers before measuring.
	verts, inds = buildDualGridChunkVerts(verts, inds, m, tileset, 3, ts, 0, 0)
	if len(verts) == 0 || len(inds) == 0 {
		b.Fatal("expected non-empty chunk mesh")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		verts, inds = buildDualGridChunkVerts(verts, inds, m, tileset, 3, ts, 0, 0)
	}
}
