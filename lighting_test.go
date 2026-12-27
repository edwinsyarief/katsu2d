package katsu2d

import (
	"errors"
	"image"
	"image/color"
	"math"
	"math/bits"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestLightingAmbientLightResourceAndCustomDrawSorting(t *testing.T) {
	w := teishoku.NewWorld(64)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(16, 16))
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		ViewBounds: NewRectangle(0, 0, 640, 360),
	})

	// 1. Generic AmbientLight resource syncs cleanly into LightingSystem.
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 60, G: 80, B: 120, A: 255}
	amb.DaylightFactor = 0.25
	amb.FlashBoost = 0.5
	amb.FlashColor = color.RGBA{R: 240, G: 248, B: 255, A: 255}

	ls := NewLightingSystem(WithLightingSyncAmbient(true))
	ls.Initialize(w)
	ls.Update(w, 1.0/60.0)
	gotAmb, gotDaylight := ls.resolveAmbientAndDaylight(w, nil)
	wantAmb := lerpAmbientRGBA(amb.Color, amb.FlashColor, amb.FlashBoost*0.72)
	if gotAmb != wantAmb {
		t.Fatalf("expected resolved AmbientColor=%+v (with flash blend), got %+v", wantAmb, gotAmb)
	}
	if math.Abs(gotDaylight-0.25) > 1e-6 {
		t.Fatalf("expected daylightFactor=0.25, got %v", gotDaylight)
	}
	ls.Dispose()

	// 2. Generic CustomDrawComponent Y-sorts properly between sprites in OrderedSpriteSystem.
	spriteB := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
	bgTree := spriteB.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 140}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		OrderableComponent{AutoSortY: true},
	)
	fgTree := spriteB.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 240}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		OrderableComponent{AutoSortY: true},
	)

	drawn := 0
	customB := teishoku.NewBuilder2[CustomDrawComponent, OrderableComponent](w)
	customEnt := customB.NewEntityWith(
		NewCustomDrawComponent(1, func(_ *teishoku.World, _ teishoku.Entity, _ *BatchRenderer) {
			drawn++
		}),
		OrderableComponent{Index: 190},
	)

	os := NewOrderedSpriteSystem()
	os.Initialize(w)
	os.Update(w, 1.0/60.0)

	bgIdx, customIdx, fgIdx := -1, -1, -1
	for i, e := range os.entries {
		switch {
		case e.kind == orderKindSprite && e.entity == bgTree:
			bgIdx = i
		case e.kind == orderKindCustomDraw && e.entity == customEnt:
			customIdx = i
		case e.kind == orderKindSprite && e.entity == fgTree:
			fgIdx = i
		}
	}
	if !(bgIdx >= 0 && bgIdx < customIdx && customIdx < fgIdx) {
		t.Fatalf("expected sort order bgTree(140) < customDraw(190) < fgTree(240), got indices %d, %d, %d",
			bgIdx, customIdx, fgIdx)
	}

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	os.Draw(w, rdr)
	rdr.Flush()
	if drawn != 1 {
		t.Fatalf("expected CustomDrawComponent callback to fire once during Draw, got %d", drawn)
	}
}

func TestLight2DShaderCompiles(t *testing.T) {
	sh, err := ebiten.NewShader(light2DShaderSrc)
	if err != nil {
		t.Fatalf("light2d.kage failed to compile: %v", err)
	}
	if sh == nil {
		t.Fatal("expected non-nil compiled shader")
	}
	if getLight2DShader() == nil {
		t.Fatal("expected getLight2DShader() to return cached shader")
	}
}

func TestLightingOccluderTangentAndPolygonShadows(t *testing.T) {
	// Verify nil-safety on Update & Dispose.
	var nilSys *LightingSystem
	nilSys.Update(nil, 0.016)
	nilSys.Dispose()

	ls := NewLightingSystem(
		WithLightingAmbient(color.RGBA{R: 34, G: 50, B: 92, A: 255}),
		WithLightingDownsample(0.5),
	)
	w := teishoku.NewWorld(32)
	ls.Initialize(w)
	ls.Update(w, 0.016)

	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}

	// 1. Circle occluder placed at (200, 100), radius 20, light at (100, 100), radius 250.
	circleT := TransformComponent{Position: Point{X: 200, Y: 100}, Scale: Point{X: 1, Y: 1}}
	circleOcc := NewCircleOccluder(20, WithOccluderOpacity(0.92), WithOccluderSelfShadowPadding(0.45))

	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &circleT, &circleOcc)

	pointLight := NewPointLight2D(250, color.RGBA{R: 255, G: 200, B: 120, A: 255},
		WithLightDaylightVisible(0.7),
		WithLightDaylightShadowStrength(0.4),
	)
	ls.buildLightShadows(V(100, 100), 100, &pointLight, V(1, 0), math.Pi, &lm, true, 1.0)

	// Infinite circle shadow: 5 soft root verts F[0..4] (A=0), 5 curved umbra verts U[5..9] (A=op),
	// 5 extruded tip verts E[10..14] (A=op), 2 outer penumbra tips P1/P2 [15..16] (A=0),
	// and 4 mid-penumbra rail verts M0L/MEL/M0R/MER [17..20] = 21 verts, 78 inds.
	if len(ls.shadowVerts) != 21 || len(ls.shadowInds) != 78 {
		t.Fatalf("expected 21 verts & 78 indices for 1 rounded circle occluder, got %d verts / %d inds",
			len(ls.shadowVerts), len(ls.shadowInds))
	}
	// Soft outer root arc F[0..4] must fade smoothly from alpha 0 and curve CONVEXLY around the base
	// (apex F[2].X < side F[0].X) without carving a bright notch behind the caster, while staying well
	// ahead of the light source (X > 100).
	for k := 0; k < 5; k++ {
		if ls.shadowVerts[k].ColorA != 0 {
			t.Fatalf("expected soft root arc F[%d] alpha 0, got %v", k, ls.shadowVerts[k].ColorA)
		}
		if ls.shadowVerts[k].DstX <= 150.0 {
			t.Fatalf("expected circle shadow root well ahead of light (X > 150), got F[%d].X=%v", k, ls.shadowVerts[k].DstX)
		}
	}
	if ls.shadowVerts[2].DstX >= ls.shadowVerts[0].DstX-5.0 {
		t.Fatalf("expected convex rounded shadow root cap (apex F[2].X=%v < side F[0].X=%v)",
			ls.shadowVerts[2].DstX, ls.shadowVerts[0].DstX)
	}
	// Full-umbra convex arc U[5..9] must sit behind the blurred outer halo F[0..4] with full opacity.
	if ls.shadowVerts[5].ColorA <= 0.9 || ls.shadowVerts[7].DstX <= ls.shadowVerts[2].DstX {
		t.Fatalf("expected feathered inner umbra arc behind soft root, got U[5].A=%v U[7].X=%v",
			ls.shadowVerts[5].ColorA, ls.shadowVerts[7].DstX)
	}
	// Extruded points (E[10..14]) must be strictly farther away from light (X > 400).
	if ls.shadowVerts[10].DstX <= 400.0 || ls.shadowVerts[14].DstX <= 400.0 {
		t.Fatalf("expected extruded circle shadow tips far behind occluder (X > 400), got E0.X=%v E4.X=%v",
			ls.shadowVerts[10].DstX, ls.shadowVerts[14].DstX)
	}
	// Penumbra outer tips (v15, v16) must have ColorA == 0.
	if ls.shadowVerts[15].ColorA != 0 || ls.shadowVerts[16].ColorA != 0 {
		t.Fatalf("expected penumbra outer vertices to fade to alpha 0, got %v / %v",
			ls.shadowVerts[15].ColorA, ls.shadowVerts[16].ColorA)
	}
	// Rounded daylight shadow should also be emitted with soft root (A=0) -> umbra (A>0) -> tip (A=0).
	if len(ls.dayShadowVerts) != 39 || len(ls.dayShadowInds) != 174 {
		t.Fatalf("expected 39 rounded daylight shadow verts & 174 indices, got %d / %d",
			len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}
	if ls.dayShadowVerts[0].ColorA != 0 || ls.dayShadowVerts[5].ColorA <= 0 || ls.dayShadowVerts[20].ColorA != 0 {
		t.Fatalf("expected daylight shadow to ramp 0 -> >0 -> 0, got root=%v umbra=%v tip=%v",
			ls.dayShadowVerts[0].ColorA, ls.dayShadowVerts[5].ColorA, ls.dayShadowVerts[20].ColorA)
	}

	// 2. Spotlight cone culling: aim spotlight to the LEFT (-X), occluder is to the RIGHT (+X) -> 0 shadows!
	spotLight := NewSpotLight2D(250, math.Pi/3, color.RGBA{R: 255, G: 255, B: 230, A: 255}, WithLightDirection(math.Pi))
	ls.buildLightShadows(V(100, 100), 100, &spotLight, V(-1, 0), math.Pi/6, &lm, false, 0.0)
	if len(ls.shadowVerts) != 0 || len(ls.shadowInds) != 0 {
		t.Fatalf("expected occluder behind spotlight cone to be culled, got %d verts", len(ls.shadowVerts))
	}

	// 3. Polygon (box) occluder projection for both CW and CCW vertex orders.
	boxCW := NewBoxOccluder(40, 40, WithOccluderOpacity(0.9))
	boxCCW := NewPolygonOccluder([]Vector{
		{X: -20, Y: 20},
		{X: 20, Y: 20},
		{X: 20, Y: -20},
		{X: -20, Y: -20},
	}, WithOccluderOpacity(0.9))

	for idx, occ := range []LightOccluderComponent{boxCW, boxCCW} {
		ls.occludersBuf = ls.occludersBuf[:0]
		ls.polyVertsBuf = ls.polyVertsBuf[:0]
		ls.appendCollectedOccluder(teishoku.Entity{}, &circleT, &occ) // centered at (200, 100), spans X=[180..220], Y=[80..120]

		ls.buildLightShadows(V(100, 100), 100, &pointLight, V(1, 0), math.Pi, &lm, false, 0.0)
		if len(ls.shadowInds) == 0 {
			t.Fatalf("polygon case %d: expected non-empty shadow geometry", idx)
		}
		// Every vertex must have X >= 180 (never extruded backwards toward the light at X=100).
		maxX := float32(-1e9)
		for _, v := range ls.shadowVerts {
			if v.DstX < 179.9 {
				t.Fatalf("polygon case %d: shadow vertex projected toward light: X=%v", idx, v.DstX)
			}
			if v.DstX > maxX {
				maxX = v.DstX
			}
		}
		if maxX <= 400.0 {
			t.Fatalf("polygon case %d: expected extruded shadow beyond X=400, got maxX=%v", idx, maxX)
		}
	}

	ls.Dispose()
}

func TestLightingIgnoreEntity(t *testing.T) {
	w := teishoku.NewWorld(32)
	occBuilder := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)

	// Player carries an occluder at (120, 100), radius 12 (casts shadows from other lights).
	playerEnt := occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(12, WithOccluderOpacity(0.92)),
	)

	// Tree occluder at (220, 100), radius 18 directly in the flashlight beam.
	treeEnt := occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 220, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(18, WithOccluderOpacity(0.94)),
	)
	_ = treeEnt

	ls := NewLightingSystem()
	ls.Initialize(w)
	ls.collectOccluders(nil)

	if len(ls.occludersBuf) != 2 {
		t.Fatalf("expected 2 collected occluders, got %d", len(ls.occludersBuf))
	}

	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}

	// 1. Flashlight ignoring playerEnt: only treeEnt casts shadows (6 shadow verts, 4 daylight verts).
	flashlight := NewSpotLight2D(320, math.Pi/3, color.RGBA{R: 255, G: 245, B: 215, A: 255},
		WithLightDirection(0),
		WithLightDaylightVisible(0.75),
		WithLightDaylightShadowStrength(0.65),
		WithLightIgnoreEntity(playerEnt),
	)
	if !flashlight.HasIgnoreEntity || flashlight.IgnoreEntity != playerEnt {
		t.Fatalf("expected WithLightIgnoreEntity to set HasIgnoreEntity=true and IgnoreEntity=playerEnt")
	}

	ls.buildLightShadows(V(100, 100), 100, &flashlight, V(1, 0), math.Pi/6, &lm, true, 1.0)
	if len(ls.shadowVerts) != 21 || len(ls.dayShadowVerts) != 39 {
		t.Fatalf("expected only treeEnt to cast shadows (21 shadow / 39 day verts), got %d / %d",
			len(ls.shadowVerts), len(ls.dayShadowVerts))
	}
	// Verify all emitted shadow rim verts come from treeEnt (X > 220), NOT playerEnt (X ~ 125).
	if ls.shadowVerts[0].DstX <= 220.0 {
		t.Fatalf("expected shadow rim from treeEnt (X > 220), got X=%v (playerEnt leaked!)", ls.shadowVerts[0].DstX)
	}

	// 2. Flashlight ignoring ONLY playerEnt when only playerEnt is present -> 0 shadow verts & 0 day shadow verts!
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	playerT := teishoku.GetComponent[TransformComponent](w, playerEnt)
	playerOcc := teishoku.GetComponent[LightOccluderComponent](w, playerEnt)
	ls.appendCollectedOccluder(playerEnt, playerT, playerOcc)

	ls.buildLightShadows(V(100, 100), 100, &flashlight, V(1, 0), math.Pi/6, &lm, true, 1.0)
	if len(ls.shadowVerts) != 0 || len(ls.shadowInds) != 0 || len(ls.dayShadowVerts) != 0 || len(ls.dayShadowInds) != 0 {
		t.Fatalf("expected 0 shadow/day verts when sole occluder is ignored, got %d/%d/%d/%d",
			len(ls.shadowVerts), len(ls.shadowInds), len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}

	// 3. Regular campfire light WITHOUT IgnoreEntity still receives shadows from playerEnt!
	campfire := NewPointLight2D(260, color.RGBA{R: 255, G: 180, B: 90, A: 255})
	ls.buildLightShadows(V(60, 100), 100, &campfire, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowVerts) != 21 || len(ls.shadowInds) != 78 {
		t.Fatalf("expected campfire to receive shadows from playerEnt (21 verts / 78 inds), got %d / %d",
			len(ls.shadowVerts), len(ls.shadowInds))
	}

	ls.Dispose()
}

func TestLightingOccluderChainContinuousShadows(t *testing.T) {
	// 1. Curved S-shaped snake spine in world space with tapered per-point radii.
	snakePts := []Vector{
		{X: 200, Y: 140},
		{X: 225, Y: 158},
		{X: 255, Y: 162},
		{X: 280, Y: 145},
		{X: 305, Y: 132},
		{X: 330, Y: 148},
	}
	snakeRadii := []float64{10, 9.5, 9.0, 8.0, 6.5, 4.5}

	occ := NewChainOccluder(snakePts, 8.0,
		WithOccluderChainRadii(snakeRadii),
		WithOccluderOpacity(0.95),
		WithOccluderSelfShadowPadding(0.45),
	)
	if occ.Shape != OccluderChain || !occ.ChainWorldSpace {
		t.Fatalf("expected OccluderChain with ChainWorldSpace=true, got shape=%v world=%v", occ.Shape, occ.ChainWorldSpace)
	}

	// Verify SetChainPoints reuses slice capacity (0 allocs when <= cap).
	updatedPts := make([]Vector, len(snakePts))
	copy(updatedPts, snakePts)
	allocs := testing.AllocsPerRun(100, func() {
		occ.SetChainPoints(updatedPts)
	})
	if allocs != 0 {
		t.Fatalf("expected SetChainPoints to allocate 0 times when reusing capacity, got %.2f", allocs)
	}

	w := teishoku.NewWorld(32)
	// Intentionally place TransformComponent.Position far away (-5000, -5000) to verify
	// world-space OccluderChain frustum culling uses the chain's tight bounding circle!
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: -5000, Y: -5000}, Scale: Point{X: 1, Y: 1}},
		occ,
	)

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()

	cam := &ActiveCamera{
		HasCamera:  true,
		Position:   V(250, 200),
		ViewBounds: NewRectangle(0, 0, 500, 400),
	}
	ls.collectOccluders(cam)
	if len(ls.occludersBuf) != 1 || ls.occludersBuf[0].chainCount != len(snakePts) {
		t.Fatalf("expected 1 collected world-space chain occluder with %d points, got %d occluders",
			len(snakePts), len(ls.occludersBuf))
	}

	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}

	// Shine a flashlight from (260, 290) upward (-Y) across the snake body.
	flashlight := NewSpotLight2D(360, math.Pi/2.0, color.RGBA{R: 255, G: 248, B: 225, A: 255},
		WithLightDirection(-math.Pi/2.0),
		WithLightDaylightVisible(0.75),
		WithLightDaylightShadowStrength(0.60),
	)
	ls.buildLightShadows(V(260, 290), 290, &flashlight, V(0, -1), math.Pi/4.0, &lm, true, 1.0)

	numSegs := len(snakePts) - 1
	const segVerts = 6 // 2 soft root + 2 umbra + 2 extruded tip verts per infinite spine segment
	minSegVerts := numSegs * segVerts
	if len(ls.shadowVerts) < minSegVerts+42 { // spine quads + at least head & tail rounded caps (21 verts each)
		t.Fatalf("expected at least %d chain shadow verts (spine + rounded caps), got %d", minSegVerts+42, len(ls.shadowVerts))
	}

	// Verify ZERO-GAP continuity between every consecutive spine segment quad:
	// quad k's end edge (v1=bSoft, v2=bUmbra, v4=eB) must match quad k+1's start edge (v0=aSoft, v3=aUmbra, v5=eA) exactly!
	for k := 0; k < numSegs-1; k++ {
		qA := ls.shadowVerts[k*segVerts : (k+1)*segVerts]
		qB := ls.shadowVerts[(k+1)*segVerts : (k+2)*segVerts]
		if qA[1].DstX != qB[0].DstX || qA[1].DstY != qB[0].DstY {
			t.Fatalf("gap at chain joint %d soft root edge: seg%d.v1=(%v,%v) != seg%d.v0=(%v,%v)",
				k+1, k, qA[1].DstX, qA[1].DstY, k+1, qB[0].DstX, qB[0].DstY)
		}
		if qA[2].DstX != qB[3].DstX || qA[2].DstY != qB[3].DstY {
			t.Fatalf("gap at chain joint %d umbra edge: seg%d.v2=(%v,%v) != seg%d.v3=(%v,%v)",
				k+1, k, qA[2].DstX, qA[2].DstY, k+1, qB[3].DstX, qB[3].DstY)
		}
		if qA[4].DstX != qB[5].DstX || qA[4].DstY != qB[5].DstY {
			t.Fatalf("gap at chain joint %d far edge: seg%d.v4=(%v,%v) != seg%d.v5=(%v,%v)",
				k+1, k, qA[4].DstX, qA[4].DstY, k+1, qB[5].DstX, qB[5].DstY)
		}
		// Soft root edge must fade from alpha 0 into full umbra behind the lit front ridge (Y < snakePts[k].Y).
		if qA[0].ColorA != 0 || qA[3].ColorA <= 0.9 {
			t.Fatalf("expected feathered chain root ramp 0 -> op at node %d, got soft=%v umbra=%v",
				k, qA[0].ColorA, qA[3].ColorA)
		}
		if float64(qA[0].DstY) >= snakePts[k].Y {
			t.Fatalf("expected self-shadow padding behind front ridge at node %d (Y < %v), got %v",
				k, snakePts[k].Y, qA[0].DstY)
		}
	}

	// Verify penumbra & soft root vertices (ColorA == 0) exist on the emitted head/tail rounded caps.
	zeroAlphaCount := 0
	for _, v := range ls.shadowVerts[minSegVerts:] {
		if v.ColorA == 0 {
			zeroAlphaCount++
		}
	}
	if zeroAlphaCount < 14 {
		t.Fatalf("expected at least 14 soft root & penumbra vertices (head+tail caps), got %d", zeroAlphaCount)
	}

	// Verify daylight directional shadow strip was emitted with soft root (0 -> >0 -> 0).
	if len(ls.dayShadowVerts) < numSegs*10 || len(ls.dayShadowInds) < numSegs*24 {
		t.Fatalf("expected continuous feathered daylight shadow strip (>=%d verts), got %d verts / %d inds",
			numSegs*10, len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}
	if ls.dayShadowVerts[0].ColorA != 0 || ls.dayShadowVerts[3].ColorA <= 0 || ls.dayShadowVerts[8].ColorA != 0 {
		t.Fatalf("expected daylight chain shadow ramp 0 -> >0 -> 0, got root=%v umbra=%v end=%v",
			ls.dayShadowVerts[0].ColorA, ls.dayShadowVerts[3].ColorA, ls.dayShadowVerts[8].ColorA)
	}

	// 2. Verify local-space OccluderChain (ChainWorldSpace=false) applies TransformComponent.Position + Offset.
	localOcc := NewChainOccluder(
		[]Vector{{X: -20, Y: 0}, {X: 0, Y: 0}, {X: 20, Y: 0}},
		6.0,
		WithOccluderChainWorldSpace(false),
		WithOccluderOffset(V(10, -5)),
	)
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.chainVertsBuf = ls.chainVertsBuf[:0]
	ls.chainRadiiBuf = ls.chainRadiiBuf[:0]
	tr := TransformComponent{Position: Point{X: 300, Y: 200}, Scale: Point{X: 1, Y: 1}}
	ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &localOcc)
	if len(ls.occludersBuf) != 1 || len(ls.chainVertsBuf) != 3 {
		t.Fatalf("expected 1 local chain occluder with 3 transformed points, got %d / %d",
			len(ls.occludersBuf), len(ls.chainVertsBuf))
	}
	if math.Abs(ls.chainVertsBuf[1].X-310) > 1e-6 || math.Abs(ls.chainVertsBuf[1].Y-195) > 1e-6 {
		t.Fatalf("expected local midpoint at (310, 195), got %+v", ls.chainVertsBuf[1])
	}
}

func TestLightingSplitLayerGroundAndObjectPass(t *testing.T) {
	w := teishoku.NewWorld(32)
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(220, color.RGBA{R: 255, G: 210, B: 140, A: 255},
			WithLightIntensity(1.2),
			WithLightCastShadows(true),
			WithLightDaylightVisible(0.6),
			WithLightDaylightShadowStrength(0.4),
		),
	)
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 180, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(14, WithOccluderOpacity(0.9), WithOccluderSelfShadowPadding(0.25)),
	)

	ls := NewLightingSystem(
		WithLightingAmbient(color.RGBA{R: 60, G: 72, B: 110, A: 255}),
		WithLightingDownsample(0.5),
		WithLightingSyncAmbient(false),
	)

	groundPass := ls.GroundPass()
	objectPass := ls.ObjectPass()
	if groundPass == nil || objectPass == nil {
		t.Fatal("expected GroundPass() and ObjectPass() to return non-nil DrawSystem adapters")
	}

	screen := ebiten.NewImage(320, 240)
	defer screen.Deallocate()

	rdr := NewBatchRenderer()
	rdr.Begin(screen)

	var wantVM Matrix
	wantVM.Scale(1.5, 1.5)
	wantVM.Translate(-42.5, 18.25)
	rdr.SetViewMatrix(wantVM)

	groundPass.Initialize(w)
	objectPass.Initialize(w)

	// 1. GroundPass redirects renderer to objectBuf and preserves ViewMatrix.
	groundPass.Draw(w, rdr)
	if !ls.splitActive {
		t.Fatal("expected splitActive=true after GroundPass.Draw")
	}
	if ls.objectBuf == nil || ls.objectLightmapBuf == nil {
		t.Fatal("expected objectBuf and objectLightmapBuf to be allocated by GroundPass.Draw")
	}
	if rdr.GetScreen() != ls.objectBuf {
		t.Fatal("expected BatchRenderer screen to be redirected to objectBuf after GroundPass.Draw")
	}
	if !rdr.HasViewMatrix() {
		t.Fatal("expected BatchRenderer to preserve ViewMatrix while redirected to objectBuf")
	}

	// 2. ObjectPass composites lit objectBuf back onto screen and restores exact screen + ViewMatrix.
	objectPass.Draw(w, rdr)
	if ls.splitActive {
		t.Fatal("expected splitActive=false after ObjectPass.Draw")
	}
	if ls.savedScreen != nil {
		t.Fatal("expected savedScreen to be cleared after ObjectPass.Draw")
	}
	if rdr.GetScreen() != screen {
		t.Fatal("expected BatchRenderer screen to be restored to original screen after ObjectPass.Draw")
	}
	gotVM, hasVM := rdr.GetViewMatrix()
	if !hasVM {
		t.Fatal("expected HasViewMatrix() == true after ObjectPass.Draw")
	}
	for r := 0; r < 2; r++ {
		for c := 0; c < 3; c++ {
			if math.Abs(gotVM.Element(r, c)-wantVM.Element(r, c)) > 1e-9 {
				t.Fatalf("restored ViewMatrix(%d,%d) = %v, want %v", r, c, gotVM.Element(r, c), wantVM.Element(r, c))
			}
		}
	}

	// 3. Verify no-ViewMatrix case stays without ViewMatrix after round-trip.
	rdr.Begin(screen)
	groundPass.Draw(w, rdr)
	if rdr.GetScreen() != ls.objectBuf {
		t.Fatal("expected redirect to objectBuf when no ViewMatrix is set")
	}
	objectPass.Draw(w, rdr)
	if rdr.GetScreen() != screen || rdr.HasViewMatrix() {
		t.Fatalf("expected original screen and HasViewMatrix()==false, got hasVM=%v", rdr.HasViewMatrix())
	}

	// 4. Verify disabled LightingSystem does not redirect rdr.
	ls.SetEnabled(false)
	rdr.Begin(screen)
	rdr.SetViewMatrix(wantVM)
	groundPass.Draw(w, rdr)
	if ls.splitActive || rdr.GetScreen() != screen {
		t.Fatal("expected disabled GroundPass not to redirect BatchRenderer")
	}
	objectPass.Draw(w, rdr)
	if rdr.GetScreen() != screen || !rdr.HasViewMatrix() {
		t.Fatal("expected disabled ObjectPass to keep BatchRenderer untouched")
	}

	// 5. Dispose must cleanly deallocate and nil all GPU buffers including objectBuf, objectLightmapBuf & casterLightmapBuf.
	ls.Dispose()
	if ls.lightmapBuf != nil || ls.objectLightmapBuf != nil || ls.casterLightmapBuf != nil || ls.objectBuf != nil ||
		ls.singleLightBuf != nil || ls.additiveBuf != nil || ls.daylightShadowBuf != nil ||
		ls.savedScreen != nil || ls.splitActive || ls.hasCasterSplit || ls.casterSplitDone {
		t.Fatal("expected Dispose() to release and nil all GPU buffers and clear split state")
	}
}

func BenchmarkLightingShadowBuild(b *testing.B) {
	ls := NewLightingSystem()
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 0.5, scaleY: 0.5,
		radiusScale: 0.5,
		lw:          640,
		lh:          360,
	}

	// Populate 24 mixed circle and box occluders surrounding the light source.
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	for i := 0; i < 24; i++ {
		ang := float64(i) * (2.0 * math.Pi / 24.0)
		dist := 70.0 + float64(i%4)*35.0
		pos := Point{X: 400 + math.Cos(ang)*dist, Y: 300 + math.Sin(ang)*dist}
		tr := TransformComponent{Position: pos, Scale: Point{X: 1, Y: 1}}
		if i%3 == 0 {
			occ := NewBoxOccluder(28, 28)
			ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &occ)
		} else {
			occ := NewCircleOccluder(14)
			ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &occ)
		}
	}

	light := NewPointLight2D(320, color.RGBA{R: 255, G: 210, B: 140, A: 255},
		WithLightDaylightVisible(0.65),
		WithLightDaylightShadowStrength(0.35),
	)
	lightPos := V(400, 300)
	spotDir := V(1, 0)

	// Warm up slice capacities once before timing.
	ls.buildLightShadows(lightPos, lightPos.Y, &light, spotDir, math.Pi, &lm, true, 0.8)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ls.buildLightShadows(lightPos, lightPos.Y, &light, spotDir, math.Pi, &lm, true, 0.8)
	}
}

func BenchmarkLightingChainShadowBuild(b *testing.B) {
	ls := NewLightingSystem()
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 0.5, scaleY: 0.5,
		radiusScale: 0.5,
		lw:          640,
		lh:          360,
	}

	// Build 4 curved 16-node snake/ribbon chain occluders surrounding the light source.
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.chainVertsBuf = ls.chainVertsBuf[:0]
	ls.chainRadiiBuf = ls.chainRadiiBuf[:0]
	tr := TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}}
	for c := 0; c < 4; c++ {
		baseAng := float64(c) * (math.Pi * 0.5)
		pts := make([]Vector, 16)
		radii := make([]float64, 16)
		for k := 0; k < 16; k++ {
			t := float64(k) / 15.0
			ang := baseAng + (t-0.5)*1.1
			r := 95.0 + math.Sin(t*math.Pi*2.0)*18.0
			pts[k] = Vector{X: 400 + math.Cos(ang)*r, Y: 300 + math.Sin(ang)*r}
			radii[k] = 10.0*(1.0-t*0.55) + 2.0
		}
		occ := NewChainOccluder(pts, 8.0, WithOccluderChainRadii(radii))
		ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &occ)
	}

	light := NewPointLight2D(320, color.RGBA{R: 255, G: 210, B: 140, A: 255},
		WithLightDaylightVisible(0.65),
		WithLightDaylightShadowStrength(0.45),
	)
	lightPos := V(400, 300)
	spotDir := V(1, 0)

	// Warm up slice capacities once before timing.
	ls.buildLightShadows(lightPos, lightPos.Y, &light, spotDir, math.Pi, &lm, true, 0.8)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ls.buildLightShadows(lightPos, lightPos.Y, &light, spotDir, math.Pi, &lm, true, 0.8)
	}
}

func TestLightingPerCanopySilhouetteOcclusion(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(80, 100))
	teishoku.AddResource(w.Resources(), tm)

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()

	occBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, LightOccluderComponent](w)

	// 1. Oak tree whose canopy covers the player when player stands at (200, 200) (oak baseY=240 > 200).
	oakT := NewTransformComponent()
	oakT.Position = Point{X: 200, Y: 240}
	oakT.Offset = Point{X: 40, Y: 96}
	oakEnt := occBuilder.NewEntityWith(
		oakT,
		NewSpriteComponent(texID, 80, 100),
		NewCircleOccluder(9.0, WithOccluderCanopy(true)),
	)

	// 2. Palm tree 120px off to the side in open air (baseY=240 > 200, NOT covering player -> must stay lit!).
	palmT := NewTransformComponent()
	palmT.Position = Point{X: 340, Y: 240}
	palmT.Offset = Point{X: 40, Y: 96}
	occBuilder.NewEntityWith(
		palmT,
		NewSpriteComponent(texID, 80, 100),
		NewCircleOccluder(9.0, WithOccluderCanopy(true)),
	)

	// 3. Low boulder right in front of the player (CanopyOccluder=false -> must NEVER carve!).
	rockT := NewTransformComponent()
	rockT.Position = Point{X: 200, Y: 220}
	rockT.Offset = Point{X: 20, Y: 28}
	occBuilder.NewEntityWith(
		rockT,
		NewSpriteComponent(texID, 40, 32),
		NewCircleOccluder(10.0),
	)

	ls.collectOccluders(nil)

	// Case A: Player behind oak tree (200, 200) -> ONLY oak tree is carved at full alpha 1.0.
	if !ls.collectHidingCanopies(V(200, 200), V(200, 195)) {
		t.Fatal("expected oak canopy covering player at (200,200) to be detected")
	}
	if len(ls.hidingCanopies) != 1 || ls.hidingCanopies[0].entity != oakEnt || ls.hidingCanopies[0].alpha < 0.99 {
		t.Fatalf("expected only oakEnt with alpha=1.0, got %+v", ls.hidingCanopies)
	}

	// Case B: Player steps south in front of oak tree (200, 250) -> baseY(240) <= 250 -> ZERO carving.
	if ls.collectHidingCanopies(V(200, 250), V(200, 245)) {
		t.Fatalf("expected no hiding canopies when player is south of oak tree, got %+v", ls.hidingCanopies)
	}

	// Case C: Player in open air aiming at distant palm (200, 200 -> moved west to 120, 200) -> ZERO carving.
	if ls.collectHidingCanopies(V(120, 200), V(130, 195)) {
		t.Fatalf("expected open-air trees not covering player to remain fully lit, got %+v", ls.hidingCanopies)
	}

	// Case D: Player stepping out across the 18px border (oak right edge is x=240; player at x=249) -> smooth partial fade.
	if !ls.collectHidingCanopies(V(249, 200), V(249, 195)) {
		t.Fatal("expected smooth partial carve within 18px fade margin of oak canopy")
	}
	if a := ls.hidingCanopies[0].alpha; a <= 0.1 || a >= 0.9 {
		t.Fatalf("expected intermediate smoothstep alpha at 9px outside edge, got %.3f", a)
	}
}

func sampleMeshAlphaAt(verts []ebiten.Vertex, inds []uint16, px, py float64) float64 {
	// Evaluates exact barycentric Gouraud-interpolated alpha at (px, py) across non-overlapping shadow triangles.
	best := 0.0
	for i := 0; i+2 < len(inds); i += 3 {
		v0, v1, v2 := verts[inds[i]], verts[inds[i+1]], verts[inds[i+2]]
		x0, y0 := float64(v0.DstX), float64(v0.DstY)
		x1, y1 := float64(v1.DstX), float64(v1.DstY)
		x2, y2 := float64(v2.DstX), float64(v2.DstY)
		denom := (y1-y2)*(x0-x2) + (x2-x1)*(y0-y2)
		if math.Abs(denom) < 1e-9 {
			continue
		}
		w0 := ((y1-y2)*(px-x2) + (x2-x1)*(py-y2)) / denom
		w1 := ((y2-y0)*(px-x2) + (x0-x2)*(py-y2)) / denom
		w2 := 1.0 - w0 - w1
		if w0 >= -1e-6 && w1 >= -1e-6 && w2 >= -1e-6 {
			a := w0*float64(v0.ColorA) + w1*float64(v1.ColorA) + w2*float64(v2.ColorA)
			if a > best {
				best = a
			}
		}
	}
	return best
}

func TestLightingCircleShadowExactSymmetry(t *testing.T) {
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          640,
		lh:          360,
	}

	light := NewPointLight2D(360, color.RGBA{R: 255, G: 220, B: 160, A: 255},
		WithLightDaylightVisible(0.7),
		WithLightDaylightShadowStrength(0.5),
	)
	lightPos := V(100, 180)
	spotDir := V(1, 0)

	cases := []struct {
		name      string
		shadowLen float64
	}{
		{name: "FiniteShadow", shadowLen: 140},
		{name: "InfiniteShadow", shadowLen: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ls := NewLightingSystem()
			tr := TransformComponent{Position: Point{X: 200, Y: 180}, Scale: Point{X: 1, Y: 1}}
			occ := NewCircleOccluder(12.0,
				WithOccluderOpacity(0.90),
				WithOccluderSelfShadowPadding(0.14),
				WithOccluderShadowLength(tc.shadowLen),
				WithOccluderShadowSoftness(2.0),
			)
			ls.occludersBuf = ls.occludersBuf[:0]
			ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &occ)
			ls.buildLightShadows(lightPos, lightPos.Y, &light, spotDir, math.Pi, &lm, true, 0.8)

			nonZeroPenumbra := 0
			for _, x := range []float64{192, 200, 215, 240, 275, 310} {
				for _, dy := range []float64{4, 10, 16, 22, 30, 40} {
					aPos := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, x, 180+dy)
					aNeg := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, x, 180-dy)
					if math.Abs(aPos-aNeg) > 1e-4 {
						t.Fatalf("shadow asymmetric at x=%.0f dy=%.0f: +dy=%.5f vs -dy=%.5f", x, dy, aPos, aNeg)
					}
					if x >= 275 && dy >= 22 && aPos > 0.02 {
						nonZeroPenumbra++
					}
					if len(ls.dayShadowInds) > 0 {
						dPos := sampleMeshAlphaAt(ls.dayShadowVerts, ls.dayShadowInds, x, 180+dy)
						dNeg := sampleMeshAlphaAt(ls.dayShadowVerts, ls.dayShadowInds, x, 180-dy)
						if math.Abs(dPos-dNeg) > 1e-4 {
							t.Fatalf("daylight shadow asymmetric at x=%.0f dy=%.0f: +dy=%.5f vs -dy=%.5f", x, dy, dPos, dNeg)
						}
					}
				}
			}
			if nonZeroPenumbra == 0 {
				t.Fatalf("expected non-zero outer penumbra samples on both wings")
			}
		})
	}
}

func TestLightingCanopyMaskDrawerAndPointLightShadowFactor(t *testing.T) {
	// 1. 2.5D Ground-Root PointLightShadowFactor:
	//    - Foreground tree standing aside (Y_left > Y_right) stays 1.0 (zero diagonal screen-space shadow slice).
	//    - Bush/tree whose ground root sits behind right tree's trunk darkens to ~ambLum/(ambLum+lit).
	//    - Casting tree itself (ignoreEntity == rightTree) skips self -> 1.0.
	//    - Light's IgnoreEntity (e.g. player carrying flashlight) skips self -> 1.0 behind player.
	//    - Zero heap allocations after warmup.
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	teishoku.AddResource(w.Resources(), tm)
	viewBounds := NewRectangle(40, 20, 520, 290)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		ViewBounds: viewBounds,
	})
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 15, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	lsWorld := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	lsWorld.Initialize(w)
	defer lsWorld.Dispose()

	tb := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	playerEnt := tb.NewEntityWith(
		TransformComponent{Position: Point{X: 112, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(8.0, WithOccluderOpacity(0.90)),
	)
	rightTreeEnt := tb.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)
	fgTreeEnt := tb.NewEntityWith(
		TransformComponent{Position: Point{X: 150, Y: 220}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)
	behindBushEnt := tb.NewEntityWith(
		TransformComponent{Position: Point{X: 255, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(6.0, WithOccluderOpacity(0.85)),
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	// Non-YSorted shadow-casting flashlight at (100, 180) ignoring playerEnt.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(260, color.RGBA{R: 255, G: 200, B: 120, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.2),
			WithLightIgnoreEntity(playerEnt),
		),
	)
	// YSorted light (MUST invoke canopy drawer even with zero CanopyOccluder components)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 280, Y: 160}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(140, color.RGBA{R: 255, G: 220, B: 160, A: 255},
			WithLightCastShadows(false),
			WithLightYSorted(true),
		),
	)

	// Standalone evaluation before DrawGround + after renderLightmaps:
	if f := lsWorld.PointLightShadowFactor(w, fgTreeEnt, 150, 220); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("foreground tree (ray misses right tree) expected 1.0, got %.4f", f)
	}
	if f := lsWorld.PointLightShadowFactor(w, rightTreeEnt, 200, 180); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("casting tree itself (ignoreEntity == rightTree) expected 1.0, got %.4f", f)
	}
	if f := lsWorld.PointLightShadowFactor(w, behindBushEnt, 255, 180); f >= 0.30 {
		t.Fatalf("bush ground root behind right tree expected deep shadow (< 0.30), got %.4f", f)
	}
	// Player entity is in light.IgnoreEntity, so ground behind player (at (130, 180), in front of rightTree) stays 1.0!
	if f := lsWorld.PointLightShadowFactor(w, teishoku.Entity{}, 130, 180); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("expected light.IgnoreEntity (player) not to shadow ground at (130,180), got %.4f", f)
	}

	// Verify 0 heap allocations in PointLightShadowFactor after frame cache warmup.
	allocs := testing.AllocsPerRun(25, func() {
		_ = lsWorld.PointLightShadowFactor(w, behindBushEnt, 255, 180)
	})
	if allocs > 0 {
		t.Fatalf("expected 0 allocs in PointLightShadowFactor, got %.1f", allocs)
	}

	// 2. CanopyMaskDrawer runs ONLY for YSorted lights (even with 0 CanopyOccluder entities),
	//    passes live TextureManager + ViewBounds + valid camGeoM, and clears cleanly.
	var calls int
	var gotPos Vector
	var gotRadius float64
	var gotTM *TextureManager
	var gotBounds Rectangle
	var gotTarget *ebiten.Image
	lsWorld.AddCanopyMaskDrawer(func(
		_ *teishoku.World,
		target *ebiten.Image,
		camGeoM ebiten.GeoM,
		gotMgr *TextureManager,
		pos Vector,
		rad float64,
		vb Rectangle,
	) bool {
		calls++
		gotTarget = target
		gotTM = gotMgr
		gotPos = pos
		gotRadius = rad
		gotBounds = vb
		_ = camGeoM
		return true
	})

	cam := GetActiveCamera(w)
	var viewM Matrix
	viewM.Translate(-40, -20)
	lsWorld.renderLightmaps(w, screenRect480x270(), cam, viewM, true)

	if calls != 1 {
		t.Fatalf("expected CanopyMaskDrawer to be called once (only for YSorted light), got %d", calls)
	}
	if gotTarget == nil || gotTM != tm || gotPos != V(280, 160) || math.Abs(gotRadius-140) > 1e-6 || gotBounds != viewBounds {
		t.Fatalf("unexpected CanopyMaskDrawer args: target=%v tmMatch=%v pos=%+v rad=%.1f vb=%+v",
			gotTarget != nil, gotTM == tm, gotPos, gotRadius, gotBounds)
	}

	// Re-verify PointLightShadowFactor using frameShadowLights populated by renderLightmaps (zero allocs).
	if f := lsWorld.PointLightShadowFactor(w, fgTreeEnt, 150, 220); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("post-renderLightmaps foreground tree expected 1.0, got %.4f", f)
	}
	if f := lsWorld.PointLightShadowFactor(w, behindBushEnt, 255, 180); f >= 0.30 {
		t.Fatalf("post-renderLightmaps behind bush expected deep shadow (< 0.30), got %.4f", f)
	}

	lsWorld.ClearCanopyMaskDrawers()
	calls = 0
	lsWorld.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if calls != 0 {
		t.Fatalf("expected 0 CanopyMaskDrawer calls after ClearCanopyMaskDrawers, got %d", calls)
	}
}

func screenRect480x270() image.Rectangle {
	return image.Rect(0, 0, 480, 270)
}

func TestEngineQuitSignalsTermination(t *testing.T) {
	e := NewEngine()
	e.InitializeSystems()

	if err := e.Update(); err != nil {
		t.Fatalf("expected nil Update before Quit, got %v", err)
	}

	e.Quit()
	if err := e.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("expected ebiten.Termination after Quit, got %v", err)
	}

	var nilEng *Engine
	nilEng.Quit()
}

func TestOrderedSpriteSystemPointLightShadowFactor(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager(WithAtlas(false))
	img := ebiten.NewImage(16, 16)
	defer img.Deallocate()
	img.Fill(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	texID := tm.Add(img)
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 270),
	})

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 15, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(280, color.RGBA{R: 255, G: 220, B: 160, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.2)),
	)
	// Pine occluder at (180, 180).
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 180, Y: 180}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)

	// Dead tree behind pine shadow cone at (240, 180).
	sb := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
	behindTree := sb.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 180}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		NewOrderableComponent(180),
	)
	// Foreground dead tree at (150, 220) — ray from (100,180) misses pine.
	fgTree := sb.NewEntityWith(
		TransformComponent{Position: Point{X: 150, Y: 220}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		NewOrderableComponent(220),
	)
	// Grass blade and particle at (240, 180) — skipped by OrderedSpriteSystem 2.5D sprite darkening.
	teishoku.NewBuilder4[TransformComponent, SpriteComponent, GrassComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 180}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		GrassComponent{},
		NewOrderableComponent(181),
	)
	teishoku.NewBuilder4[TransformComponent, SpriteComponent, ParticleComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 180}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpriteComponent(texID, 16, 16),
		ParticleComponent{},
		NewOrderableComponent(221),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	ordSys := NewOrderedSpriteSystem()
	ordSys.SetLightingSystem(ls)
	ordSys.Initialize(w)
	ordSys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(480, 270)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ordSys.Draw(w, rdr)

	// Inspect the 4 quads emitted in order:
	// [0..3]=behindTree (order 180), [4..7]=grass (order 181), [8..11]=fgTree (order 220), [12..15]=particle (order 221).
	if len(rdr.vertices) != 16 {
		t.Fatalf("expected 16 vertices for 4 quads, got %d", len(rdr.vertices))
	}
	if rdr.vertices[0].ColorR >= 0.35 || rdr.vertices[0].ColorA < 0.99 {
		t.Fatalf("expected behindTree darkened with alpha=1, got RGBA=(%.3f,%.3f,%.3f,%.3f)",
			rdr.vertices[0].ColorR, rdr.vertices[0].ColorG, rdr.vertices[0].ColorB, rdr.vertices[0].ColorA)
	}
	if rdr.vertices[4].ColorR < 0.99 {
		t.Fatalf("expected GrassComponent sprite skipped from OrderedSpriteSystem darkening, got ColorR=%.3f", rdr.vertices[4].ColorR)
	}
	if rdr.vertices[8].ColorR < 0.99 {
		t.Fatalf("expected fgTree (outside shadow cone) unshadowed, got ColorR=%.3f", rdr.vertices[8].ColorR)
	}
	if rdr.vertices[12].ColorR < 0.99 {
		t.Fatalf("expected ParticleComponent sprite skipped from darkening, got ColorR=%.3f", rdr.vertices[12].ColorR)
	}
	if spBehind := teishoku.GetComponent[SpriteComponent](w, behindTree); spBehind.Color.R != 255 {
		t.Fatalf("expected behindTree SpriteComponent.Color.R restored to 255, got %d", spBehind.Color.R)
	}
	_ = fgTree

	if allocs := testing.AllocsPerRun(25, func() {
		rdr.Begin(screen)
		ordSys.Draw(w, rdr)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in OrderedSpriteSystem.Draw with LightingSystem, got %.1f", allocs)
	}
}

func TestLightingCollectAndCacheShadowLights(t *testing.T) {
	var nilLS *LightingSystem
	if got := nilLS.CollectFrameShadowLights(nil, nil); got != nil {
		t.Fatalf("expected nil CollectFrameShadowLights on nil receiver, got %v", got)
	}
	if got := nilLS.CachedShadowLights(); got != nil {
		t.Fatalf("expected nil CachedShadowLights on nil receiver, got %v", got)
	}

	w := teishoku.NewWorld(32)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	playerEnt := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 120}, Scale: Point{X: 1, Y: 1}},
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	// Active spotlight with offset, daylight config, and IgnoreEntity.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(240, math.Pi/3.0, color.RGBA{R: 255, G: 240, B: 200, A: 255},
			WithLightDirection(math.Pi/4.0),
			WithLightOffset(V(10, -5)),
			WithLightIntensity(1.4),
			WithLightFalloff(1.6),
			WithLightCastShadows(true),
			WithLightDaylightVisible(0.65),
			WithLightDaylightShadowStrength(0.85),
			WithLightIgnoreEntity(playerEnt),
		),
	)
	// Active point light.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 280, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(180, color.RGBA{R: 255, G: 180, B: 90, A: 255},
			WithLightIntensity(0.9),
			WithLightCastShadows(true),
		),
	)
	// Excluded lights: CastShadows=false, disabled, zero-intensity, and offscreen culled.
	whiteCol := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 150, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(150, whiteCol, WithLightCastShadows(false)),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 150, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(150, whiteCol, WithLightCastShadows(true), WithLightEnabled(false)),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 150, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(150, whiteCol, WithLightCastShadows(true), WithLightIntensity(0)),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 2000, Y: 2000}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(150, whiteCol, WithLightCastShadows(true), WithLightIntensity(1.5)),
	)

	ls := NewLightingSystem()
	defer ls.Dispose()

	lights := ls.CollectFrameShadowLights(w, cam)
	if len(lights) != 2 {
		t.Fatalf("expected exactly 2 active visible shadow lights, got %d (%+v)", len(lights), lights)
	}
	spot := lights[0]
	if !spot.IsSpot || spot.Pos != V(110, 115) || math.Abs(spot.Radius-240) > 1e-6 ||
		math.Abs(spot.Intensity-1.4) > 1e-6 || math.Abs(spot.Falloff-1.6) > 1e-6 ||
		math.Abs(spot.SpotDir.X-math.Cos(math.Pi/4.0)) > 1e-6 ||
		math.Abs(spot.SpotDir.Y-math.Sin(math.Pi/4.0)) > 1e-6 ||
		math.Abs(spot.CosHalfCone-math.Cos(math.Pi/6.0)) > 1e-6 ||
		math.Abs(spot.DaylightVisible-0.65) > 1e-6 ||
		math.Abs(spot.DaylightShadowStrength-0.85) > 1e-6 ||
		spot.IgnoreEntity != playerEnt {
		t.Fatalf("unexpected spotlight ShadowLightInfo: %+v", spot)
	}
	pt := lights[1]
	if pt.IsSpot || pt.Pos != V(280, 150) || pt.IgnoreEntity != (teishoku.Entity{}) {
		t.Fatalf("unexpected point ShadowLightInfo: %+v", pt)
	}

	cached := ls.CachedShadowLights()
	if len(cached) != 2 || cached[0] != spot || cached[1] != pt {
		t.Fatalf("expected CachedShadowLights() to match CollectFrameShadowLights(), got %+v", cached)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		got := ls.CollectFrameShadowLights(w, cam)
		if len(got) != 2 {
			t.Fatalf("unexpected count inside alloc test: %d", len(got))
		}
		_ = ls.CachedShadowLights()
	}); allocs != 0 {
		t.Fatalf("expected 0 heap allocations in CollectFrameShadowLights/CachedShadowLights, got %.1f", allocs)
	}
}

func TestLightingNightFlashCarvesDaylightShadowBuf(t *testing.T) {
	w := teishoku.NewWorld(32)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 14, G: 18, B: 30, A: 255}
	amb.DaylightFactor = 0.0
	amb.FlashBoost = 0.0

	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 220, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(14, WithOccluderOpacity(0.95)),
	)
	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	flashEnt := lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(280, color.RGBA{R: 220, G: 235, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.6),
			WithLightDaylightVisible(0.85),
			WithLightDaylightShadowStrength(0.9),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	var viewM Matrix

	// 1. Normal night (FlashBoost = 0): daylightShadowBuf MUST stay inactive/unused.
	_, _, hasDayNight, _ := ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if hasDayNight || ls.daylightShadowBuf != nil || len(ls.dayShadowInds) != 0 {
		t.Fatalf("expected FlashBoost=0 at night not to trigger daylightShadowBuf (hasDay=%v buf=%v inds=%d)",
			hasDayNight, ls.daylightShadowBuf != nil, len(ls.dayShadowInds))
	}

	// 2. Night flash (FlashBoost = 0.85): shadow-casting light with DaylightVisible>0 & DaylightShadowStrength=0.9
	//    MUST populate daylightShadowBuf with dark ground occluder shadow triangles.
	amb.FlashBoost = 0.85
	_, _, hasDayFlash, _ := ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if !hasDayFlash || ls.daylightShadowBuf == nil || len(ls.dayShadowInds) == 0 || len(ls.dayShadowVerts) == 0 {
		t.Fatalf("expected FlashBoost=0.85 at night to carve daylightShadowBuf (hasDay=%v buf=%v verts=%d inds=%d)",
			hasDayFlash, ls.daylightShadowBuf != nil, len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}
	maxDayAlpha := float32(0)
	for i := range ls.dayShadowVerts {
		if ls.dayShadowVerts[i].ColorA > maxDayAlpha {
			maxDayAlpha = ls.dayShadowVerts[i].ColorA
		}
	}
	if maxDayAlpha <= 0.10 {
		t.Fatalf("expected substantial flash shadow alpha in dayShadowVerts, got %.4f", maxDayAlpha)
	}

	// 3. Campfire with DaylightVisible=0 during flash MUST NOT carve daylightShadowBuf.
	if _, fl := lightBuilder.Get(flashEnt); fl != nil {
		fl.DaylightVisible = 0.0
	}
	_, _, hasDayCampfire, _ := ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if hasDayCampfire {
		t.Fatal("expected light with DaylightVisible=0 not to carve daylightShadowBuf during flash")
	}
}

func TestLightingNorthSpotlightCarvesIgnoreEntitySprite(t *testing.T) {
	// 1. Verify light2d.kage compiles cleanly and tightens forwardW to clip rearward tipGlow behind SpotDir.
	if getLight2DShader() == nil {
		t.Fatal("expected compiled light2d.kage shader")
	}
	shaderSrc := string(light2DShaderSrc)
	if !strings.Contains(shaderSrc, "smoothstep(0.05, 0.45, cosA)") {
		t.Fatalf("expected tightened forwardW smoothstep(0.05, 0.45, cosA) in light2d.kage")
	}

	w := teishoku.NewWorld(64)
	tm := NewTextureManager(WithAtlas(false))
	sheetImg := ebiten.NewImage(64, 96)
	defer sheetImg.Deallocate()
	sheetImg.Fill(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	texID := tm.Add(sheetImg)
	teishoku.AddResource(w.Resources(), tm)

	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 135),
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 22, B: 38, A: 255}
	amb.DaylightFactor = 0.0

	// Caster sprite at (240, 180), 32x48 cell inside a 64x96 sheet, bottom-centered Offset(16, 44).
	// Also give the caster a LightOccluderComponent so we verify IgnoreEntity skips self-shadowing
	// while still carving its own silhouette out of objectLightmapBuf when aiming North.
	casterSP := NewSpriteComponent(texID, 32, 48)
	casterSP.Bound = Bound{Min: Point{X: 32, Y: 48}, Max: Point{X: 64, Y: 96}}
	casterEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 180}, Scale: Point{X: -1, Y: 1}, Offset: Point{X: 16, Y: 44}, Z: 1},
		casterSP,
		NewCircleOccluder(9.0, WithOccluderOpacity(0.90)),
		NewYOrderableComponent(0),
	)

	// Object ahead of the North-facing beam at (240, 100) — strictly outside caster sprite Y=[136..184].
	aheadBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
	aheadBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 100}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 12, Y: 28}, Z: 1},
		NewSpriteComponent(texID, 24, 32),
		NewYOrderableComponent(0),
	)

	// Spotlight carried by casterEnt with WithLightIgnoreEntity(casterEnt).
	spotComp := NewSpotLight2D(
		280,
		56.0*math.Pi/180.0,
		color.RGBA{R: 255, G: 245, B: 215, A: 255},
		WithLightDirection(-math.Pi/2.0),
		WithLightOffset(V(0, -18)),
		WithLightIntensity(1.35),
		WithLightCastShadows(true),
		WithLightIgnoreEntity(casterEnt),
	)
	lightBuilder := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	spotEnt := lightBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 180}, Scale: Point{X: 1, Y: 1}, Z: 1},
		spotComp,
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	// 2. Verify directional carveAlpha & gating for resolveCarvableIgnoreSprite:
	//    N / NE / NW (spotDir.Y < -0.15) -> (1.0, true);
	//    E / W / shallow-N (-0.15 <= spotDir.Y <= 0.25) -> (0.88, true);
	//    S / SE / SW (spotDir.Y > 0.25) -> smoothstep(0.88 -> 0.35).
	diagT := Clamp((math.Sin(math.Pi*0.25)-0.25)/0.55, 0.0, 1.0)
	diagS := diagT * diagT * (3.0 - 2.0*diagT)
	diagAlpha := float32(Lerp(0.88, 0.35, diagS))
	dirCases := []struct {
		name      string
		rad       float64
		wantAlpha float32
		wantOK    bool
	}{
		{name: "N", rad: -math.Pi * 0.5, wantAlpha: 1.0, wantOK: true},
		{name: "NE", rad: -math.Pi * 0.25, wantAlpha: 1.0, wantOK: true},
		{name: "NW", rad: -math.Pi * 0.75, wantAlpha: 1.0, wantOK: true},
		{name: "ShallowE", rad: -0.10, wantAlpha: 0.88, wantOK: true},
		{name: "E", rad: 0.0, wantAlpha: 0.88, wantOK: true},
		{name: "SE", rad: math.Pi * 0.25, wantAlpha: diagAlpha, wantOK: true},
		{name: "S", rad: math.Pi * 0.5, wantAlpha: 0.35, wantOK: true},
		{name: "SW", rad: math.Pi * 0.75, wantAlpha: diagAlpha, wantOK: true},
		{name: "W", rad: math.Pi, wantAlpha: 0.88, wantOK: true},
	}
	for _, tc := range dirCases {
		sinD, cosD := math.Sincos(tc.rad)
		_, _, _, gotAlpha, gotOK := ls.resolveCarvableIgnoreSprite(w, &spotComp, V(cosD, sinD))
		if gotOK != tc.wantOK || math.Abs(float64(gotAlpha-tc.wantAlpha)) > 1e-6 {
			t.Fatalf("resolveCarvableIgnoreSprite(%s): got (alpha=%.4f, ok=%v), want (alpha=%.4f, ok=%v)",
				tc.name, gotAlpha, gotOK, tc.wantAlpha, tc.wantOK)
		}
	}

	// PointLight or Light without IgnoreEntity must never trigger caster sprite carving.
	ptLight := NewPointLight2D(200, color.RGBA{R: 255, G: 255, B: 255, A: 255}, WithLightIgnoreEntity(casterEnt))
	if _, _, _, alpha, got := ls.resolveCarvableIgnoreSprite(w, &ptLight, V(0, -1)); got || alpha != 0 {
		t.Fatalf("expected PointLight2D not to trigger caster sprite carving, got (alpha=%.2f, ok=%v)", alpha, got)
	}
	noIgnoreSpot := NewSpotLight2D(200, math.Pi/3, color.RGBA{R: 255, G: 255, B: 255, A: 255}, WithLightDirection(-math.Pi/2))
	if _, _, _, alpha, got := ls.resolveCarvableIgnoreSprite(w, &noIgnoreSpot, V(0, -1)); got || alpha != 0 {
		t.Fatalf("expected SpotLight2D without IgnoreEntity not to trigger caster sprite carving, got (alpha=%.2f, ok=%v)", alpha, got)
	}

	// 3. Verify lightmap-space carve quad wraps caster sprite [224..256]x[136..184] -> [112..128]x[68..92] at 0.5x
	//    (even when Scale.X = -1 mirrored W/NW/SW and sp.Bound is a sub-rect), while keeping ahead object Y=[72..104] clear.
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 0.5, scaleY: 0.5,
		radiusScale: 0.5,
		lw:          240,
		lh:          135,
	}
	assertCarveQuad := func(label string, tr *TransformComponent, sp *SpriteComponent, img *ebiten.Image, alpha, wantMinX, wantMaxX, wantMinY, wantMaxY float32) {
		t.Helper()
		if !ls.buildSpriteCarveQuad(tr, sp, img, &lm, alpha) {
			t.Fatalf("expected buildSpriteCarveQuad to succeed for %s", label)
		}
		minDX, maxDX := float32(1e9), float32(-1e9)
		minDY, maxDY := float32(1e9), float32(-1e9)
		for _, v := range ls.spriteCarveVerts {
			if v.DstX < minDX {
				minDX = v.DstX
			}
			if v.DstX > maxDX {
				maxDX = v.DstX
			}
			if v.DstY < minDY {
				minDY = v.DstY
			}
			if v.DstY > maxDY {
				maxDY = v.DstY
			}
			if v.ColorA != alpha {
				t.Fatalf("expected carve vertex ColorA=%.2f for %s, got %.3f", alpha, label, v.ColorA)
			}
		}
		if minDX >= maxDX || minDY >= maxDY ||
			math.Abs(float64(minDX-wantMinX)) > 1e-4 || math.Abs(float64(maxDX-wantMaxX)) > 1e-4 ||
			math.Abs(float64(minDY-wantMinY)) > 1e-4 || math.Abs(float64(maxDY-wantMaxY)) > 1e-4 {
			t.Fatalf("unexpected %s carve quad bounds: X=[%.2f..%.2f] Y=[%.2f..%.2f], want X=[%.2f..%.2f] Y=[%.2f..%.2f]",
				label, minDX, maxDX, minDY, maxDY, wantMinX, wantMaxX, wantMinY, wantMaxY)
		}
	}

	ct, csp, cimg, alphaN, ok := ls.resolveCarvableIgnoreSprite(w, &spotComp, V(0, -1))
	if !ok || alphaN != 1.0 {
		t.Fatalf("expected valid carvable sprite (alpha=1.0) for North spotlight, got (alpha=%.2f, ok=%v)", alphaN, ok)
	}
	assertCarveQuad("North negative Scale.X", ct, csp, cimg, alphaN, 112, 128, 68, 92)
	// Ahead object at Y=[72..104] (lightmap Y=[36..52]) is strictly above minDY=68 (never carved).
	if float64(ls.spriteCarveVerts[0].DstY) <= 52.0 || float64(ls.spriteCarveVerts[2].DstY) <= 52.0 {
		t.Fatalf("expected ahead object lightmap Y<=52 to remain outside caster carve quad")
	}

	// Verify South resolve + buildSpriteCarveQuad with negative Scale.X carries alpha=0.35 and exact non-degenerate bounds.
	ctS, cspS, cimgS, alphaS, okS := ls.resolveCarvableIgnoreSprite(w, &spotComp, V(0, 1))
	if !okS || alphaS != float32(0.35) {
		t.Fatalf("expected valid carvable sprite (alpha=0.35) for South spotlight, got (alpha=%.2f, ok=%v)", alphaS, okS)
	}
	assertCarveQuad("South negative Scale.X", ctS, cspS, cimgS, alphaS, 112, 128, 68, 92)

	// Verify asymmetric Offset.X=10 with negative Scale.X=-1 mirrors cleanly without inverting quad bounds:
	// local X=[-(32-10), 10]=[-22..10] -> world X=[218..250] -> lightmap X=[109..125].
	asymT := *ctS
	asymT.Offset.X = 10
	assertCarveQuad("Asymmetric negative Scale.X", &asymT, cspS, cimgS, alphaS, 109, 125, 68, 92)

	// 4. End-to-end renderLightmaps across unshadowed (!hasCarvedShadows) and shadowed (hasCarvedShadows) paths,
	//    plus South-facing spotlight and single-pass ground rendering.
	var viewM Matrix
	// 4a. Unshadowed path (no external occluders; casterEnt itself is ignored for shadows):
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastCasterCarves != 1 {
		t.Fatalf("expected 1 caster carve on North unshadowed spotlight object pass, got %d", ls.lastCasterCarves)
	}
	// Single-pass (buildObjectLightmap=false) must NOT carve caster silhouette.
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, false)
	if ls.lastCasterCarves != 0 {
		t.Fatalf("expected 0 caster carves when buildObjectLightmap=false, got %d", ls.lastCasterCarves)
	}

	// 4b. Shadowed path (add an external occluder ahead in the beam at (240, 115) so hasCarvedShadows == true):
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 115}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastCasterCarves != 1 {
		t.Fatalf("expected 1 caster carve on North shadow-casting spotlight object pass, got %d", ls.lastCasterCarves)
	}

	// 4c. Full GroundPass -> OrderedSpriteSystem -> ObjectPass round-trip.
	ordSys := NewOrderedSpriteSystem()
	ordSys.SetLightingSystem(ls)
	ordSys.Initialize(w)
	ordSys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(480, 270)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ls.GroundPass().Draw(w, rdr)
	ordSys.Draw(w, rdr)
	ls.ObjectPass().Draw(w, rdr)
	rdr.Flush()
	if rdr.GetScreen() != screen {
		t.Fatal("expected BatchRenderer restored to screen after ObjectPass.Draw")
	}

	// 4d. Rotating spotlight South also carves caster silhouette (at 0.35 alpha) on both unshadowed
	//     and shadowed object passes so the front lower body retains warm bounce light instead of
	//     a dark cutout, while single-pass skips it.
	if _, fl := lightBuilder.Get(spotEnt); fl != nil {
		fl.Direction = math.Pi * 0.5
	}
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastCasterCarves != 1 {
		t.Fatalf("expected 1 caster carve for unshadowed South spotlight on object pass, got %d", ls.lastCasterCarves)
	}
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 225}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastCasterCarves != 1 {
		t.Fatalf("expected 1 caster carve for shadowed South spotlight on object pass, got %d", ls.lastCasterCarves)
	}
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, false)
	if ls.lastCasterCarves != 0 {
		t.Fatalf("expected 0 caster carves for South spotlight when buildObjectLightmap=false, got %d", ls.lastCasterCarves)
	}

	// 5. Verify 0 Go heap allocations in resolveCarvableIgnoreSprite + buildSpriteCarveQuad
	//    across both North (1.0) and South (0.35) even as sprite animation frame Bound varies every call.
	if _, fl := lightBuilder.Get(spotEnt); fl != nil {
		fl.Direction = -math.Pi * 0.5
	}
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	frameIdx := 0
	bounds := [2]Bound{
		{Min: Point{X: 0, Y: 0}, Max: Point{X: 32, Y: 48}},
		{Min: Point{X: 32, Y: 48}, Max: Point{X: 64, Y: 96}},
	}
	dirs := [2]Vector{V(0, -1), V(0, 1)}
	wantAlphas := [2]float32{1.0, 0.35}
	if _, spMut := ls.tsBuilder.Get(casterEnt); spMut != nil {
		allocsResolveBuild := testing.AllocsPerRun(50, func() {
			idx := frameIdx & 1
			spMut.Bound = bounds[idx]
			frameIdx++
			rt, rsp, rimg, ralpha, rok := ls.resolveCarvableIgnoreSprite(w, &spotComp, dirs[idx])
			if !rok || ralpha != wantAlphas[idx] || !ls.buildSpriteCarveQuad(rt, rsp, rimg, &lm, ralpha) {
				t.Fatal("expected valid resolve + quad build inside alloc check")
			}
		})
		if allocsResolveBuild != 0 {
			t.Fatalf("expected 0 allocations in resolveCarvableIgnoreSprite + buildSpriteCarveQuad, got %.1f", allocsResolveBuild)
		}
	}

	// Verify animated sp.Bound adds 0 Go heap allocations vs static sp.Bound during carveEntitySprite
	// (any baseline allocs come from Ebitengine's GPU queue outside RunGame).
	clip := image.Rect(0, 0, 240, 135)
	sub := ls.singleLightBuf.SubImage(clip).(*ebiten.Image)
	ls.carveEntitySprite(sub, ct, csp, cimg, &lm, 1.0)
	allocsStatic := testing.AllocsPerRun(25, func() {
		ls.carveEntitySprite(sub, ct, csp, cimg, &lm, 1.0)
	})
	allocsAnimated := testing.AllocsPerRun(25, func() {
		csp.Bound = bounds[frameIdx&1]
		frameIdx++
		ls.carveEntitySprite(sub, ct, csp, cimg, &lm, 1.0)
	})
	if allocsAnimated != allocsStatic {
		t.Fatalf("expected animated Bound carveEntitySprite to add 0 allocations vs static (static=%.1f anim=%.1f)",
			allocsStatic, allocsAnimated)
	}
}

func TestLightingElevationAwareOcclusion(t *testing.T) {
	// Verify default field values and option behavior.
	defLight := NewPointLight2D(200, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if defLight.Elevation != 0 {
		t.Fatalf("expected default Light2DComponent.Elevation == 0, got %v", defLight.Elevation)
	}
	defCircle := NewCircleOccluder(10)
	if defCircle.MaxElevation != 0 || defCircle.BlocksObjectLight {
		t.Fatalf("expected default MaxElevation=0 and BlocksObjectLight=false, got MaxElevation=%v BlocksObjectLight=%v",
			defCircle.MaxElevation, defCircle.BlocksObjectLight)
	}
	negElevOcc := NewChainOccluder([]Vector{{X: 0, Y: 0}, {X: 10, Y: 0}}, 4, WithOccluderMaxElevation(-15))
	if negElevOcc.MaxElevation != 0 {
		t.Fatalf("expected negative WithOccluderMaxElevation to clamp to 0, got %v", negElevOcc.MaxElevation)
	}

	w := teishoku.NewWorld(32)
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 15, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	// Cliff chain occluder at X=180 spanning Y=[60..240] with MaxElevation=20.
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(
			[]Vector{{X: 180, Y: 60}, {X: 180, Y: 150}, {X: 180, Y: 240}},
			4.0,
			WithOccluderOpacity(1.0),
			WithOccluderShadowLength(0),
			WithOccluderMaxElevation(20),
		),
	)
	// Low box occluder at (175, 225) and low circle occluder at (175, 75), both MaxElevation=20.
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 175, Y: 225}, Scale: Point{X: 1, Y: 1}},
		NewBoxOccluder(16, 16, WithOccluderOpacity(0.95), WithOccluderMaxElevation(20)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 175, Y: 75}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(8, WithOccluderOpacity(0.95), WithOccluderMaxElevation(20)),
	)
	// Hilltop tree occluder at (240, 150) with MaxElevation=0 (infinite height).
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(12, WithOccluderOpacity(0.95), WithOccluderMaxElevation(0)),
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightEnt := lb.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(320, color.RGBA{R: 255, G: 220, B: 160, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
			WithLightElevation(0),
		),
	)

	ls := NewLightingSystem(WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	ls.collectOccluders(nil)
	if len(ls.occludersBuf) != 4 {
		t.Fatalf("expected 4 collected occluders, got %d", len(ls.occludersBuf))
	}

	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}

	// 1. Valley floor light (Elevation=0 < MaxElevation=20): blocked by BOTH cliff chain and hilltop tree.
	_, valleyLight := lb.Get(lightEnt)
	ls.buildLightShadows(V(100, 150), 150, valleyLight, V(1, 0), math.Pi, &lm, false, 0.0)
	if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 210, 105); a < 0.90 {
		t.Fatalf("expected valley floor light (Elevation=0) to be blocked behind cliff at (210,105), got alpha=%.3f", a)
	}
	if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 270, 150); a < 0.90 {
		t.Fatalf("expected valley floor light to be blocked behind tree at (270,150), got alpha=%.3f", a)
	}

	// PointLightShadowFactor for valley light is also shadowed behind cliff.
	ls.lightFrameValid = false
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 210, 105); f >= 0.35 {
		t.Fatalf("expected PointLightShadowFactor behind cliff for valley light < 0.35, got %.3f", f)
	}

	// 2. Just below cliff top (Elevation=19.5 < 20): cliff still blocks.
	justBelow := NewPointLight2D(320, color.RGBA{R: 255, G: 220, B: 160, A: 255}, WithLightElevation(19.5))
	ls.buildLightShadows(V(100, 150), 150, &justBelow, V(1, 0), math.Pi, &lm, false, 0.0)
	if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 210, 105); a < 0.90 {
		t.Fatalf("expected light at Elevation=19.5 (< 20) to be blocked behind cliff, got alpha=%.3f", a)
	}

	// 3. Exact boundary (Elevation=20.0 >= 20) and hilltop (Elevation=22.0 >= 20):
	//    cliff chain, box, and circle (MaxElevation=20) are ALL skipped, while MaxElevation=0 tree STILL blocks!
	for _, elev := range []float64{20.0, 22.0} {
		valleyLight.Elevation = elev
		ls.buildLightShadows(V(100, 150), 150, valleyLight, V(1, 0), math.Pi, &lm, false, 0.0)
		// Only the single hilltop tree (21 circle shadow verts) should emit shadow geometry.
		if len(ls.shadowVerts) != 21 || len(ls.shadowInds) != 78 {
			t.Fatalf("elev=%.1f: expected ONLY hilltop tree shadows (21 verts / 78 inds), got %d / %d",
				elev, len(ls.shadowVerts), len(ls.shadowInds))
		}
		if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 210, 105); a != 0 {
			t.Fatalf("elev=%.1f: expected light to pass unblocked over MaxElevation=20 cliff at (210,105), got alpha=%.3f", elev, a)
		}
		if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 270, 150); a < 0.90 {
			t.Fatalf("elev=%.1f: expected MaxElevation=0 hilltop tree to still cast shadow at (270,150), got alpha=%.3f", elev, a)
		}
	}

	// PointLightShadowFactor for hilltop light (Elevation=22): unblocked over cliff, still shadowed behind hilltop tree.
	valleyLight.Elevation = 22.0
	ls.lightFrameValid = false
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 210, 105); math.Abs(f-1.0) > 1e-6 {
		t.Fatalf("expected PointLightShadowFactor over cliff for hilltop light == 1.0, got %.3f", f)
	}
	if f := ls.PointLightShadowFactor(w, teishoku.Entity{}, 270, 150); f >= 0.35 {
		t.Fatalf("expected PointLightShadowFactor behind hilltop tree < 0.35, got %.3f", f)
	}
}

func TestLightingSolidWallBlocksObjectLight(t *testing.T) {
	w := teishoku.NewWorld(64)
	tm := NewTextureManager(WithAtlas(false))
	spriteImg := ebiten.NewImage(32, 48)
	defer spriteImg.Deallocate()
	spriteImg.Fill(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	texID := tm.Add(spriteImg)
	teishoku.AddResource(w.Resources(), tm)

	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 135),
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 22, B: 38, A: 255}
	amb.DaylightFactor = 0.0

	// Solid wall chain at X=220, Y=[50..220] with BlocksObjectLight=true, Opacity=1.0, ShadowLength=0.
	occBuilder := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	wallEnt := occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(
			[]Vector{{X: 220, Y: 50}, {X: 220, Y: 135}, {X: 220, Y: 220}},
			4.0,
			WithOccluderOpacity(1.0),
			WithOccluderShadowLength(0),
			WithOccluderBlocksObjectLight(true),
		),
	)
	// Regular ground-only tree occluder at (160, 195) with BlocksObjectLight=false.
	treeEnt := occBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 160, Y: 195}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95), WithOccluderBlocksObjectLight(false)),
	)

	// Caster sprite entity at (120, 135) for the IgnoreEntity spotlight compositeCustomObjectLight path.
	casterEnt := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 135}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 16, Y: 44}, Z: 1},
		NewSpriteComponent(texID, 32, 48),
		NewYOrderableComponent(0),
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lightEnt := lb.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(260, color.RGBA{R: 255, G: 235, B: 200, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	ls.collectOccluders(cam)
	_, ptLight := lb.Get(lightEnt)
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 0.5, scaleY: 0.5,
		radiusScale: 0.5,
		lw:          240,
		lh:          135,
	}

	// 1. buildLightShadows separates solid wall shadows (objShadowVerts) from ground-only tree shadows (shadowVerts).
	ls.buildLightShadows(V(120, 135), 135, ptLight, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.objShadowInds) == 0 || len(ls.shadowInds) != 78 {
		t.Fatalf("expected non-empty objShadowInds for wall and 78 shadowInds for tree, got obj=%d ground=%d",
			len(ls.objShadowInds), len(ls.shadowInds))
	}
	// Lightmap-scaled point behind wall: world (260, 135) -> lm (130, 67.5).
	if a := sampleMeshAlphaAt(ls.objShadowVerts, ls.objShadowInds, 130, 67.5); a < 0.99 {
		t.Fatalf("expected solid wall to emit full-opacity object-blocking shadow behind wall, got %.3f", a)
	}
	// Same point must NOT be duplicated in shadowVerts.
	if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 130, 67.5); a != 0 {
		t.Fatalf("expected wall shadow not to be duplicated in ground-only shadowVerts, got %.3f", a)
	}
	// Lightmap-scaled point behind tree: world (180, 225) -> lm (90, 112.5).
	if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 90, 112.5); a < 0.90 {
		t.Fatalf("expected regular tree to emit ground shadow behind tree, got %.3f", a)
	}
	if a := sampleMeshAlphaAt(ls.objShadowVerts, ls.objShadowInds, 90, 112.5); a != 0 {
		t.Fatalf("expected regular BlocksObjectLight=false tree NOT to emit into objShadowVerts, got %.3f", a)
	}

	var viewM Matrix
	// 2. Normal path (!needCustomObjCarve): carves wall into objectLightmapBuf.
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 1 || ls.lastCasterCarves != 0 {
		t.Fatalf("expected normal path to carve objShadow once (obj=%d caster=%d)",
			ls.lastObjShadowCarves, ls.lastCasterCarves)
	}

	// When wall has BlocksObjectLight=false, regular occluders must NOT carve objectLightmapBuf.
	_, wallOcc := occBuilder.Get(wallEnt)
	wallOcc.BlocksObjectLight = false
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 0 || len(ls.objShadowInds) != 0 {
		t.Fatalf("expected BlocksObjectLight=false occluders not to carve objectLightmapBuf, got carves=%d inds=%d",
			ls.lastObjShadowCarves, len(ls.objShadowInds))
	}

	// 3. compositeCustomObjectLight path (directional spotlight with IgnoreEntity pointing East through the wall).
	wallOcc.BlocksObjectLight = true
	*ptLight = NewSpotLight2D(280, math.Pi/2.0, color.RGBA{R: 255, G: 245, B: 215, A: 255},
		WithLightDirection(0),
		WithLightIntensity(1.35),
		WithLightCastShadows(true),
		WithLightIgnoreEntity(casterEnt),
	)
	// 3a. With both wall (BlocksObjectLight=true) and tree (BlocksObjectLight=false).
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 1 || ls.lastCasterCarves != 1 {
		t.Fatalf("expected compositeCustomObjectLight path to carve wall AND caster (obj=%d caster=%d)",
			ls.lastObjShadowCarves, ls.lastCasterCarves)
	}

	// 3b. With ONLY wall (no ground-only occluders) + IgnoreEntity spotlight.
	w.RemoveEntity(treeEnt)
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 1 || ls.lastCasterCarves != 1 {
		t.Fatalf("expected wall-only IgnoreEntity spotlight to carve objShadow AND caster (obj=%d caster=%d)",
			ls.lastObjShadowCarves, ls.lastCasterCarves)
	}

	// 3c. Single-pass (buildObjectLightmap=false) must report 0 object carves while still building ground lightmap.
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, false)
	if ls.lastObjShadowCarves != 0 || ls.lastCasterCarves != 0 {
		t.Fatalf("expected buildObjectLightmap=false to have 0 object/caster carves, got obj=%d caster=%d",
			ls.lastObjShadowCarves, ls.lastCasterCarves)
	}

	// 3d. A second unshadowed IgnoreEntity spotlight in the same frame must NOT reuse stale objShadowVerts from Light 1.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(220, math.Pi/3.0, color.RGBA{R: 255, G: 240, B: 210, A: 255},
			WithLightDirection(0),
			WithLightCastShadows(false),
			WithLightIgnoreEntity(casterEnt),
		),
	)
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 1 || ls.lastCasterCarves != 2 {
		t.Fatalf("expected unshadowed second spotlight not to reuse stale wall shadows (obj=%d caster=%d)",
			ls.lastObjShadowCarves, ls.lastCasterCarves)
	}

	// 4. Elevation + BlocksObjectLight combined: elevated light skips wall with MaxElevation=20.
	wallOcc.MaxElevation = 20
	ptLight.Elevation = 22
	ls.renderLightmaps(w, screenRect480x270(), cam, viewM, true)
	if ls.lastObjShadowCarves != 0 || len(ls.objShadowInds) != 0 {
		t.Fatalf("expected elevated light (>= MaxElevation) to skip solid wall object carve, got carves=%d inds=%d",
			ls.lastObjShadowCarves, len(ls.objShadowInds))
	}

	// 5. Full split-layer GroundPass -> OrderedSpriteSystem -> ObjectPass round-trip.
	ptLight.Elevation = 0
	ordSys := NewOrderedSpriteSystem()
	ordSys.SetLightingSystem(ls)
	ordSys.Initialize(w)
	ordSys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(480, 270)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ls.GroundPass().Draw(w, rdr)
	ordSys.Draw(w, rdr)
	ls.ObjectPass().Draw(w, rdr)
	rdr.Flush()
	if rdr.GetScreen() != screen {
		t.Fatal("expected BatchRenderer screen restored after GroundPass -> ObjectPass round-trip")
	}
}

func TestLightingPhase8ZeroAllocHotPaths(t *testing.T) {
	w := teishoku.NewWorld(64)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 150),
		ViewBounds: NewRectangle(0, 0, 480, 300),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 22, B: 38, A: 255}
	amb.DaylightFactor = 0.25

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(
			[]Vector{{X: 190, Y: 70}, {X: 200, Y: 150}, {X: 190, Y: 230}},
			5.0,
			WithOccluderOpacity(1.0),
			WithOccluderMaxElevation(20),
			WithOccluderBlocksObjectLight(true),
		),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 250, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(12.0, WithOccluderOpacity(0.95), WithOccluderMaxElevation(0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 160, Y: 110}, Scale: Point{X: 1, Y: 1}},
		NewBoxOccluder(22, 22, WithOccluderOpacity(0.9), WithOccluderMaxElevation(20), WithOccluderBlocksObjectLight(true)),
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(300, color.RGBA{R: 255, G: 215, B: 150, A: 255},
			WithLightCastShadows(true),
			WithLightDaylightVisible(0.6),
			WithLightDaylightShadowStrength(0.4),
			WithLightElevation(0),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 0.5, scaleY: 0.5,
		radiusScale: 0.5,
		lw:          240,
		lh:          150,
	}
	valleyLight := NewPointLight2D(300, color.RGBA{R: 255, G: 215, B: 150, A: 255},
		WithLightDaylightVisible(0.6),
		WithLightDaylightShadowStrength(0.4),
		WithLightElevation(0),
	)
	hilltopLight := NewPointLight2D(300, color.RGBA{R: 255, G: 215, B: 150, A: 255},
		WithLightDaylightVisible(0.6),
		WithLightDaylightShadowStrength(0.4),
		WithLightElevation(22),
	)

	// Warm up slice capacities before checking allocations.
	ls.collectOccluders(cam)
	ls.buildLightShadows(V(100, 150), 150, &valleyLight, V(1, 0), math.Pi, &lm, true, 0.5)
	ls.buildLightShadows(V(100, 150), 150, &hilltopLight, V(1, 0), math.Pi, &lm, true, 0.5)
	_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 150)

	if allocs := testing.AllocsPerRun(50, func() {
		ls.collectOccluders(cam)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in collectOccluders, got %.1f", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		ls.buildLightShadows(V(100, 150), 150, &valleyLight, V(1, 0), math.Pi, &lm, true, 0.5)
		ls.buildLightShadows(V(100, 150), 150, &hilltopLight, V(1, 0), math.Pi, &lm, true, 0.5)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in elevation + solid-wall buildLightShadows, got %.1f", allocs)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 150)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in PointLightShadowFactor with MaxElevation/BlocksObjectLight, got %.1f", allocs)
	}
}

func bruteForcePointLightShadowFactor(ls *LightingSystem, ignoreEntity teishoku.Entity, rx, ry float64) float64 {
	if len(ls.frameShadowLights) == 0 {
		return 1.0
	}
	var zeroEnt teishoku.Entity
	hasIgnoreArg := ignoreEntity != zeroEnt
	var totalLit, visibleLit float64
	for li := range ls.frameShadowLights {
		lt := &ls.frameShadowLights[li]
		ldx := rx - lt.posX
		ldy := ry - lt.posY
		distSq := ldx*ldx + ldy*ldy
		if distSq >= lt.radiusSq {
			continue
		}
		dist := math.Sqrt(distSq)
		u := 1.0 - dist*lt.invRadius
		if u <= 0 {
			continue
		}
		att := u * u * (3.0 - 2.0*u)
		if lt.falloff > 1.05 {
			att = math.Pow(att, math.Min(lt.falloff*0.75, 2.2))
		}
		coneW := 1.0
		if lt.isSpot && dist > 1e-4 {
			invDist := 1.0 / dist
			cosTheta := (ldx*lt.spotDirX + ldy*lt.spotDirY) * invDist
			if cosTheta <= lt.cosOuter {
				continue
			}
			t := Clamp((cosTheta-lt.cosOuter)*lt.invConeSpan, 0.0, 1.0)
			coneW = t * t * (3.0 - 2.0*t)
		}
		lit := lt.intensity * att * coneW
		if lit <= 0.001 {
			continue
		}

		vis := 1.0
		if dist > 1e-4 {
			invDist := 1.0 / dist
			ux := ldx * invDist
			uy := ldy * invDist
			for i := range ls.occludersBuf {
				occ := &ls.occludersBuf[i]
				if hasIgnoreArg && occ.entity == ignoreEntity {
					continue
				}
				if lt.hasIgnoreEntity && occ.entity == lt.ignoreEntity {
					continue
				}
				if occ.maxElevation > 0 && lt.elevation >= occ.maxElevation {
					continue
				}
				localVis := 1.0
				switch occ.shape {
				case OccluderCircle:
					ox := occ.cx - lt.posX
					oy := occ.cy - lt.posY
					proj := ox*ux + oy*uy
					if proj <= 0 || proj >= dist {
						continue
					}
					behindDist := dist - proj
					if occ.shadowLength > 0 && behindDist >= occ.shadowLength {
						continue
					}
					perp := math.Abs(ox*uy - oy*ux)
					localVis = evalGroundOccBlock(perp, occ.radius, behindDist, occ.shadowLength, occ.opacity)
				case OccluderPolygon:
					n := occ.polyCount
					if n < 2 {
						continue
					}
					verts := ls.polyVertsBuf[occ.polyStart : occ.polyStart+n]
					for j := 0; j < n; j++ {
						a := verts[j]
						b := verts[(j+1)%n]
						segVis := evalGroundRaySegmentVis(
							lt.posX, lt.posY, ux, uy, dist,
							a.X, a.Y, b.X, b.Y, 0, 0,
							occ.shadowLength, occ.opacity,
						)
						if segVis < localVis {
							localVis = segVis
						}
					}
				case OccluderChain:
					n := occ.chainCount
					if n < 2 {
						continue
					}
					pts := ls.chainVertsBuf[occ.chainStart : occ.chainStart+n]
					radii := ls.chainRadiiBuf[occ.chainStart : occ.chainStart+n]
					for k := 0; k < n-1; k++ {
						a := pts[k]
						b := pts[k+1]
						segVis := evalGroundRaySegmentVis(
							lt.posX, lt.posY, ux, uy, dist,
							a.X, a.Y, b.X, b.Y, radii[k], radii[k+1],
							occ.shadowLength, occ.opacity,
						)
						if segVis < localVis {
							localVis = segVis
						}
					}
				}
				vis *= localVis
				if vis <= 0.01 {
					vis = 0.0
					break
				}
			}
		}
		totalLit += lit
		visibleLit += lit * vis
	}
	if totalLit <= 0.001 {
		return 1.0
	}
	ambLum := ls.frameAmbientLum
	return Clamp((ambLum+visibleLit)/(ambLum+totalLit), 0.0, 1.0)
}

func TestLightingSpatialCullingEquivalenceAndBounds(t *testing.T) {
	w := teishoku.NewWorld(256)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(400, 300),
		ViewBounds: NewRectangle(0, 0, 800, 600),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 18, G: 24, B: 38, A: 255}
	amb.DaylightFactor = 0.1

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)

	// 1. 200-segment winding cliff chain with varying radii (including 0, <0.5, and >0.5 transitions).
	chainPts := make([]Vector, 201)
	chainRadii := make([]float64, 201)
	for i := 0; i < len(chainPts); i++ {
		tf := float64(i) / 200.0
		chainPts[i] = V(160+tf*520, 180+math.Sin(tf*math.Pi*4.0)*90.0)
		switch i % 4 {
		case 0:
			chainRadii[i] = 0.0
		case 1:
			chainRadii[i] = 0.4
		case 2:
			chainRadii[i] = 6.5
		default:
			chainRadii[i] = 2.0
		}
	}
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(chainPts, 4.0,
			WithOccluderChainRadii(chainRadii),
			WithOccluderOpacity(0.95),
			WithOccluderMaxElevation(20),
		),
	)

	// Offscreen 200-segment chain well beyond ViewBounds + defaultOccluderCullMargin (380).
	offPts := make([]Vector, 201)
	for i := range offPts {
		offPts[i] = V(1500+float64(i)*4, 1500+math.Cos(float64(i)*0.2)*20)
	}
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(offPts, 5.0, WithOccluderOpacity(1.0)),
	)

	// Finite-shadowLength short chain.
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder([]Vector{{X: 430, Y: 310}, {X: 455, Y: 355}, {X: 480, Y: 390}}, 3.0,
			WithOccluderOpacity(0.8),
			WithOccluderShadowLength(55),
		),
	)

	// Circle occluders (one ignored by point light, one grazing spotlight cone edge, one finite shadowLength, one far corner).
	ignoredCircleEnt := ob.NewEntityWith(
		TransformComponent{Position: Point{X: 280, Y: 360}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(14, WithOccluderOpacity(1.0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 465, Y: 255}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(12, WithOccluderOpacity(0.9)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 520, Y: 370}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(18, WithOccluderOpacity(0.85), WithOccluderShadowLength(70)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 90, Y: 520}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(16, WithOccluderOpacity(1.0)),
	)

	// Small circle placed slightly outside the horizontal spotlight cone whose penumbra can reach inside.
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 390, Y: 204}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(11, WithOccluderOpacity(0.9)),
	)

	// Rotated polygon occluder (ra=rb=0, tests 2.5 + 0.06*behindDist pad).
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 340, Y: 330}, Rotation: 0.45, Scale: Point{X: 1, Y: 1}},
		NewBoxOccluder(26, 18, WithOccluderOpacity(0.92), WithOccluderMaxElevation(20)),
	)

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	// Point light with ignored entity.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 360}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(220, color.RGBA{R: 255, G: 210, B: 140, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.2),
			WithLightIgnoreEntity(ignoredCircleEnt),
		),
	)
	// Diagonal spotlight (60° cone, cosOuter > 0).
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 310, Y: 290}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(260, math.Pi/3.0, color.RGBA{R: 240, G: 248, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.4),
			WithLightDirection(0.65),
		),
	)
	// Horizontal narrow spotlight (40° cone, tests cone-edge circle penumbra).
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 290, Y: 250}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(220, 40.0*math.Pi/180.0, color.RGBA{R: 255, G: 240, B: 200, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.1),
			WithLightDirection(0.0),
		),
	)
	// Wide-cone spotlight (240° cone, cosOuter < 0, includes cardinal extremes).
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 600, Y: 420}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(150, 240.0*math.Pi/180.0, color.RGBA{R: 180, G: 220, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.0),
			WithLightDirection(-2.2),
		),
	)
	// Elevated light above MaxElevation=20 cliff and box.
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 400, Y: 220}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(200, color.RGBA{R: 255, G: 230, B: 180, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(0.9),
			WithLightElevation(22),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	boundsBuf := make([]ShadowLightBounds, 0, 8)
	boundsBuf = ls.ActiveShadowLightBounds(w, boundsBuf)
	if len(boundsBuf) != 5 {
		t.Fatalf("expected 5 active shadow light bounds, got %d", len(boundsBuf))
	}

	// Offscreen 200-segment chain MUST have been rejected before copying into chainVertsBuf.
	if len(ls.chainVertsBuf) != 201+3 {
		t.Fatalf("expected offscreen chain rejected (204 verts), got %d", len(ls.chainVertsBuf))
	}
	if len(ls.chainBlocksBuf) != 13+1 {
		t.Fatalf("expected 13 blocks for 200-seg chain + 1 block for 2-seg chain = 14, got %d", len(ls.chainBlocksBuf))
	}

	// Verify exact tight bounds for point light [0], diagonal spot [1], and wide spot [3].
	if math.Abs(boundsBuf[0].MinX-20) > 1e-9 || math.Abs(boundsBuf[0].MaxX-460) > 1e-9 ||
		math.Abs(boundsBuf[0].MinY-140) > 1e-9 || math.Abs(boundsBuf[0].MaxY-580) > 1e-9 {
		t.Fatalf("unexpected point light bounds: %+v", boundsBuf[0])
	}
	// Diagonal spot at (310,290), r=260, dir=0.65, halfCone=pi/6 (~0.5236):
	// rays span [0.1264, 1.1736], strictly inside first quadrant -> no cardinal extremes.
	e1 := 0.65 - math.Pi/6.0
	e2 := 0.65 + math.Pi/6.0
	wantS1MaxX := 310 + 260*math.Cos(e1)
	wantS1MaxY := 290 + 260*math.Sin(e2)
	if math.Abs(boundsBuf[1].MinX-310) > 1e-9 || math.Abs(boundsBuf[1].MinY-290) > 1e-9 ||
		math.Abs(boundsBuf[1].MaxX-wantS1MaxX) > 1e-9 || math.Abs(boundsBuf[1].MaxY-wantS1MaxY) > 1e-9 {
		t.Fatalf("unexpected diagonal spotlight bounds: got %+v, want max=(%.4f, %.4f)",
			boundsBuf[1], wantS1MaxX, wantS1MaxY)
	}
	// Wide spot at (600,420), r=150, dir=-2.2, halfCone=2pi/3: contains (-1,0), (0,-1), (0,+1) cardinals? Check exact edges.
	w1 := -2.2 - 2.0*math.Pi/3.0
	w2 := -2.2 + 2.0*math.Pi/3.0
	wantWMinX := 600.0 - 150.0 // (-1,0) inside cone
	wantWMinY := 420.0 - 150.0 // (0,-1) inside cone
	wantWMaxX := math.Max(600.0, math.Max(600.0+150.0*math.Cos(w1), 600.0+150.0*math.Cos(w2)))
	wantWMaxY := math.Max(420.0, math.Max(420.0+150.0*math.Sin(w1), 420.0+150.0*math.Sin(w2)))
	if math.Abs(boundsBuf[3].MinX-wantWMinX) > 1e-9 || math.Abs(boundsBuf[3].MinY-wantWMinY) > 1e-9 ||
		math.Abs(boundsBuf[3].MaxX-wantWMaxX) > 1e-9 || math.Abs(boundsBuf[3].MaxY-wantWMaxY) > 1e-9 {
		t.Fatalf("unexpected wide spotlight bounds: got %+v, want [%.4f,%.4f..%.4f,%.4f]",
			boundsBuf[3], wantWMinX, wantWMinY, wantWMaxX, wantWMaxY)
	}

	// Verify per-light occluder pre-filtering actually pruned irrelevant occluders
	// and that every light with 1..256 occluders enabled its 32-sector angular mask.
	totalFiltered := 0
	for i := range ls.frameShadowLights {
		lt := &ls.frameShadowLights[i]
		totalFiltered += lt.occCount
		if lt.occCount > 0 && lt.occCount <= maxSectorMaskOccs && !lt.useSectorMask {
			t.Fatalf("expected light %d (occCount=%d) to enable useSectorMask", i, lt.occCount)
		}
	}
	if totalFiltered >= len(ls.frameShadowLights)*len(ls.occludersBuf) {
		t.Fatalf("expected per-light pre-filter to prune occluders, got %d/%d",
			totalFiltered, len(ls.frameShadowLights)*len(ls.occludersBuf))
	}

	// Verify zero allocs in ActiveShadowLightBounds.
	if allocs := testing.AllocsPerRun(50, func() {
		boundsBuf = ls.ActiveShadowLightBounds(w, boundsBuf)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in ActiveShadowLightBounds, got %.1f", allocs)
	}

	// Dense 2D equivalence sweep across entire viewport (including both zero and non-zero ignoreEntity).
	checked := 0
	shadowed := 0
	for y := 0; y <= 600; y += 8 {
		for x := 0; x <= 800; x += 8 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, teishoku.Entity{}, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
			if got < 0.999 {
				shadowed++
			}
			checked++
		}
	}
	if shadowed == 0 {
		t.Fatal("expected test scene to produce shadowed sample points")
	}
	// Also verify with non-zero ignoreEntity on a smaller grid.
	for y := 200; y <= 460; y += 10 {
		for x := 160; x <= 560; x += 10 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, ignoredCircleEnt, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, ignoredCircleEnt, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("ignoreEntity mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
		}
	}
	_ = checked
}

func BenchmarkPointLightShadowFactorWithCliffChains(b *testing.B) {
	w := teishoku.NewWorld(128)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 135),
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 12, G: 16, B: 28, A: 255}
	amb.DaylightFactor = 0.05

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	chainPts := make([]Vector, 201)
	for i := range chainPts {
		tf := float64(i) / 200.0
		chainPts[i] = V(20+tf*440, 60+math.Sin(tf*math.Pi*5)*45)
	}
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder(chainPts, 4.0, WithOccluderOpacity(0.95), WithOccluderMaxElevation(20)),
	)
	for i := 0; i < 40; i++ {
		cx := 30.0 + float64((i*73)%420)
		cy := 30.0 + float64((i*47)%210)
		ob.NewEntityWith(
			TransformComponent{Position: Point{X: cx, Y: cy}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(8.0+float64(i%5), WithOccluderOpacity(0.9)),
		)
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(210, math.Pi/3.0, color.RGBA{R: 255, G: 245, B: 220, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.3),
			WithLightDirection(0.2),
		),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(180, color.RGBA{R: 200, G: 220, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.0),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	// Warm up frame caches.
	_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 140)
	var sink float64

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rx := 180.0 + float64((i*13)%240)
		ry := 70.0 + float64((i*17)%140)
		sink += ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
	}
	if sink < 0 {
		b.Fatalf("impossible negative sink: %v", sink)
	}
}

func TestLightingSectorMaskLightning360Equivalence(t *testing.T) {
	// 1. Verify lightSector32 maps midpoints of all 32 sectors [0..31] accurately.
	for sec := 0; sec < lightSectorCount; sec++ {
		midAng := (float64(sec) + 0.5) * (math.Pi / 16.0)
		got := lightSector32(math.Cos(midAng), math.Sin(midAng))
		if got != sec {
			t.Fatalf("lightSector32(sector %d midpoint %.4f rad) = %d, want %d", sec, midAng, got, sec)
		}
	}

	// 2. 360-degree wide-radius lightning point light with 48 circle occluders (including
	//    overlapping light center, cardinal/diagonal sector boundaries, and finite shadowLength).
	w := teishoku.NewWorld(256)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(400, 300),
		ViewBounds: NewRectangle(0, 0, 800, 600),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.08

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	var ignoredEnt teishoku.Entity
	for i := 0; i < 48; i++ {
		var px, py, r, shLen float64
		if i == 0 {
			// Place occluder overlapping light center to test distSq <= br*br fallback (all 16 sectors).
			px, py, r = 403, 298, 12
		} else {
			ang := float64(i) * (2.0 * math.Pi / 48.0)
			dist := 95.0 + float64(i%5)*48.0
			px = 400 + math.Cos(ang)*dist
			py = 300 + math.Sin(ang)*dist
			r = 8.0 + float64(i%4)*3.0
			if i%3 == 0 {
				shLen = 90.0 + float64(i%2)*45.0
			}
		}
		ent := ob.NewEntityWith(
			TransformComponent{Position: Point{X: px, Y: py}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(r, WithOccluderOpacity(0.88), WithOccluderShadowLength(shLen)),
		)
		if i == 7 {
			ignoredEnt = ent
		}
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 400, Y: 300}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(520, color.RGBA{R: 220, G: 235, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(2.0),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	if !ls.ensureLightFrameValid(w) {
		t.Fatal("expected ensureLightFrameValid to succeed")
	}
	lt := &ls.frameShadowLights[0]
	if lt.occCount != 48 || !lt.useSectorMask {
		t.Fatalf("expected occCount=48 and useSectorMask=true, got occCount=%d useSectorMask=%v",
			lt.occCount, lt.useSectorMask)
	}
	totalBits := 0
	for sec := 0; sec < lightSectorCount; sec++ {
		for wIdx := uint8(0); wIdx < lt.sectorWordCount; wIdx++ {
			totalBits += bits.OnesCount64(lt.sectorMask[sec][wIdx])
		}
	}
	avgBits := float64(totalBits) / float64(lightSectorCount)
	if avgBits >= 32.0 {
		t.Fatalf("expected 32-sector mask to prune lightning occluders well below 48/sector, got avg %.2f", avgBits)
	}
	t.Logf("360 lightning 32-sector mask: avg %.2f / 48 occluders per sector", avgBits)

	// Dense viewport equivalence sweep (< 1e-9 vs brute-force) for zero and non-zero ignoreEntity.
	shadowed := 0
	for y := 0; y <= 600; y += 8 {
		for x := 0; x <= 800; x += 8 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, teishoku.Entity{}, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("lightning360 mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
			if got < 0.999 {
				shadowed++
			}
		}
	}
	if shadowed == 0 {
		t.Fatal("expected lightning360 scene to produce shadowed points")
	}
	for y := 100; y <= 500; y += 16 {
		for x := 160; x <= 640; x += 16 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, ignoredEnt, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, ignoredEnt, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("lightning360 ignoreEntity mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
		}
	}

	if allocs := testing.AllocsPerRun(50, func() {
		_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 512, 348)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in PointLightShadowFactor (sectorMask), got %.1f", allocs)
	}

	// 3. Verify 70 occluders stays on the 32x256 mask (2 words), and > 256 falls back cleanly.
	for i := 48; i < 70; i++ {
		ang := float64(i) * (2.0 * math.Pi / 22.0)
		dist := 140.0 + float64(i%3)*55.0
		ob.NewEntityWith(
			TransformComponent{Position: Point{X: 400 + math.Cos(ang)*dist, Y: 300 + math.Sin(ang)*dist}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(9.0, WithOccluderOpacity(0.9)),
		)
	}
	ls.lightFrameValid = false
	if !ls.ensureLightFrameValid(w) {
		t.Fatal("expected ensureLightFrameValid to succeed for 70 occluders")
	}
	lt70 := &ls.frameShadowLights[0]
	if lt70.occCount != 70 || !lt70.useSectorMask || lt70.sectorWordCount != 2 {
		t.Fatalf("expected occCount=70, useSectorMask=true, sectorWordCount=2; got occCount=%d useSectorMask=%v words=%d",
			lt70.occCount, lt70.useSectorMask, lt70.sectorWordCount)
	}
	for y := 60; y <= 540; y += 24 {
		for x := 80; x <= 720; x += 24 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, teishoku.Entity{}, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("mask70 mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
		}
	}
	for i := 70; i < 265; i++ {
		ang := float64(i) * 2.399963229728653
		dist := 110.0 + float64((i*37)%260)
		ob.NewEntityWith(
			TransformComponent{Position: Point{X: 400 + math.Cos(ang)*dist, Y: 300 + math.Sin(ang)*dist}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(9.0, WithOccluderOpacity(0.9)),
		)
	}
	ls.lightFrameValid = false
	if !ls.ensureLightFrameValid(w) {
		t.Fatal("expected ensureLightFrameValid to succeed for 265 occluders")
	}
	lt265 := &ls.frameShadowLights[0]
	if lt265.occCount != 265 || lt265.useSectorMask {
		t.Fatalf("expected occCount=265 and useSectorMask=false fallback, got occCount=%d useSectorMask=%v",
			lt265.occCount, lt265.useSectorMask)
	}
	for y := 60; y <= 540; y += 24 {
		for x := 80; x <= 720; x += 24 {
			rx, ry := float64(x), float64(y)
			got := ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
			want := bruteForcePointLightShadowFactor(ls, teishoku.Entity{}, rx, ry)
			if math.Abs(got-want) > 1e-9 {
				t.Fatalf("fallback265 mismatch at (%.0f, %.0f): got %.12f, want %.12f", rx, ry, got, want)
			}
		}
	}
}

func BenchmarkPointLightShadowFactorLightning360(b *testing.B) {
	w := teishoku.NewWorld(128)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 135),
		ViewBounds: NewRectangle(0, 0, 480, 270),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 12, G: 16, B: 28, A: 255}
	amb.DaylightFactor = 0.05

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	for i := 0; i < 48; i++ {
		ang := float64(i) * (2.0 * math.Pi / 48.0)
		dist := 65.0 + float64(i%5)*32.0
		cx := 240.0 + math.Cos(ang)*dist
		cy := 135.0 + math.Sin(ang)*dist
		ob.NewEntityWith(
			TransformComponent{Position: Point{X: cx, Y: cy}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(8.0+float64(i%5), WithOccluderOpacity(0.9)),
		)
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 135}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(420, color.RGBA{R: 220, G: 235, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(2.0),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	// Warm up frame caches.
	_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 280, 140)
	var sink float64

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rx := 30.0 + float64((i*13)%420)
		ry := 20.0 + float64((i*17)%230)
		sink += ls.PointLightShadowFactor(w, teishoku.Entity{}, rx, ry)
	}
	if sink < 0 {
		b.Fatalf("impossible negative sink: %v", sink)
	}
}

func TestPointLightShadowFactorAtHeight(t *testing.T) {
	defOcc := NewCircleOccluder(10)
	if defOcc.Height != 0 {
		t.Fatalf("expected default Height=0, got %v", defOcc.Height)
	}
	negOcc := NewCircleOccluder(10, WithOccluderHeight(-5.0))
	if negOcc.Height != 0 {
		t.Fatalf("expected negative WithOccluderHeight to clamp to 0, got %v", negOcc.Height)
	}

	w := teishoku.NewWorld(64)
	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(200, 150),
		ViewBounds: NewRectangle(0, 0, 400, 300),
	}
	teishoku.AddResource(w.Resources(), cam)

	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 10, G: 12, B: 20, A: 255}
	amb.DaylightFactor = 0.05

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(320, color.RGBA{R: 255, G: 230, B: 180, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(2.0),
		),
	)

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	// Five well-separated rays (minimum angular separation 45 deg) from light at (200, 150).
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 260, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95), WithOccluderHeight(8.0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 140, Y: 150}, Scale: Point{X: 1, Y: 1}},
		NewBoxOccluder(16.0, 20.0, WithOccluderOpacity(0.95), WithOccluderHeight(8.0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 210}, Scale: Point{X: 1, Y: 1}},
		NewChainOccluder([]Vector{{X: 186, Y: 210}, {X: 214, Y: 210}}, 6.0, WithOccluderOpacity(0.95), WithOccluderHeight(8.0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 90}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95), WithOccluderHeight(30.0)),
	)
	ob.NewEntityWith(
		TransformComponent{Position: Point{X: 242, Y: 192}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(10.0, WithOccluderOpacity(0.95)),
	)

	ls := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
	ls.Initialize(w)
	defer ls.Dispose()

	shortProbes := []struct {
		name string
		x, y float64
	}{
		{"shortCircle", 320, 150},
		{"shortBox", 80, 150},
		{"shortChain", 200, 270},
	}
	for _, p := range shortProbes {
		fGround := ls.PointLightShadowFactor(w, teishoku.Entity{}, p.x, p.y)
		f0 := ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, p.x, p.y, 0.0)
		f6 := ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, p.x, p.y, 6.0)
		f18 := ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, p.x, p.y, 18.0)
		if math.Abs(fGround-f0) > 1e-12 {
			t.Fatalf("%s: expected PointLightShadowFactor (%.6f) == PointLightShadowFactorAtHeight(0) (%.6f)", p.name, fGround, f0)
		}
		if f0 >= 0.35 {
			t.Fatalf("%s: expected occlusion at receiverHeight=0.0 (< 0.35), got %.3f", p.name, f0)
		}
		if f6 >= 0.35 {
			t.Fatalf("%s: expected occlusion at receiverHeight=6.0 (< 0.35), got %.3f", p.name, f6)
		}
		if math.Abs(f18-1.0) > 1e-6 {
			t.Fatalf("%s: expected no occlusion at receiverHeight=18.0 (== 1.0), got %.6f", p.name, f18)
		}
	}

	if fTall := ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, 200, 30, 18.0); fTall >= 0.35 {
		t.Fatalf("expected tall occluder (Height=30.0) to still occlude at receiverHeight=18.0 (< 0.35), got %.3f", fTall)
	}
	if fUnbounded := ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, 284, 234, 18.0); fUnbounded >= 0.35 {
		t.Fatalf("expected unbounded occluder (Height=0.0) to still occlude at receiverHeight=18.0 (< 0.35), got %.3f", fUnbounded)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		_ = ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, 320, 150, 6.0)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocations in PointLightShadowFactorAtHeight, got %.1f", allocs)
	}
}

type casterSplitGPURunner struct {
	frame int
	probe func(screen *ebiten.Image)
}

func (g *casterSplitGPURunner) Update() error {
	if g.frame >= 2 {
		return ebiten.Termination
	}
	return nil
}

func (g *casterSplitGPURunner) Draw(screen *ebiten.Image) {
	if g.frame == 0 {
		g.frame++
		g.probe(screen)
	}
	g.frame++
}

func (g *casterSplitGPURunner) Layout(_, _ int) (int, int) {
	return 480, 270
}

func TestSpotlightCasterSplitContract(t *testing.T) {
	const sw, sh = 480, 270
	w := teishoku.NewWorld(64)
	tm := NewTextureManager(WithAtlas(false))
	solidImg := ebiten.NewImage(64, 64)
	defer solidImg.Deallocate()
	solidImg.Fill(color.RGBA{R: 220, G: 220, B: 220, A: 255})
	solidTexID := tm.Add(solidImg)
	teishoku.AddResource(w.Resources(), tm)

	cam := &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(240, 135),
		ViewBounds: NewRectangle(0, 0, sw, sh),
	}
	teishoku.AddResource(w.Resources(), cam)
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	spriteB := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
	// Caster sprite at sortY=140.
	casterEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 230, Y: 140}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 10, Y: 44}, Z: 1},
		NewSpriteComponent(solidTexID, 20, 48),
		NewCircleOccluder(7.0, WithOccluderOpacity(0.95)),
		OrderableComponent{AutoSortY: true},
	)
	// Foreground boulder strictly in front of caster (Y > casterEnt.Y).
	spriteB.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 160}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 50, Y: 30}, Z: 1},
		NewSpriteComponent(solidTexID, 100, 40),
		OrderableComponent{AutoSortY: true},
	)
	// External occluder to exercise shadowed spotlight path.
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 305, Y: 175}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(8.0, WithOccluderOpacity(0.95)),
	)

	lightB := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	spotEnt := lightB.NewEntityWith(
		TransformComponent{Position: Point{X: 240, Y: 140}, Scale: Point{X: 1, Y: 1}, Z: 1},
		NewSpotLight2D(220, 120.0*math.Pi/180.0, color.RGBA{R: 255, G: 255, B: 255, A: 255},
			WithLightDirection(math.Pi*0.5),
			WithLightOffset(V(0, -38)),
			WithLightSoftEdge(0.25),
			WithLightIntensity(1.6),
			WithLightCastShadows(true),
			WithLightIgnoreEntity(casterEnt),
		),
	)

	ls := NewLightingSystem(WithLightingDownsample(1.0), WithLightingSyncAmbient(true), WithLightingBloomStrength(0.0))
	ls.Initialize(w)

	ordSys := NewOrderedSpriteSystem()
	ordSys.SetLightingSystem(ls)
	ordSys.Initialize(w)
	ordSys.Update(w, 1.0/60.0)

	screen := ebiten.NewImage(sw, sh)
	defer screen.Deallocate()

	spAccess := teishoku.NewBuilder[SpriteComponent](w)
	_, spotLight := lightB.Get(spotEnt)
	rdr := NewBatchRenderer()

	verifyDir := func(name string, dir float64, offset Vector) {
		t.Helper()
		spotLight.Direction = dir
		spotLight.Offset = offset
		spAccess.Get(casterEnt).Opacity = 1.0

		ls.Update(w, 1.0/60.0)
		rdr.Begin(screen)
		ls.DrawGround(w, rdr)

		gotEnt, active := ls.ActiveCasterSplit()
		if !active || gotEnt != casterEnt {
			t.Fatalf("%s: expected ActiveCasterSplit() == (%+v, true) after DrawGround, got (%+v, %v)", name, casterEnt, gotEnt, active)
		}
		if ls.lastCasterCarves != 1 {
			t.Fatalf("%s: expected lastCasterCarves == 1, got %d", name, ls.lastCasterCarves)
		}
		if ls.casterLightmapBuf == nil || ls.objectLightmapBuf == nil {
			t.Fatalf("%s: expected non-nil casterLightmapBuf and objectLightmapBuf", name)
		}

		ordSys.Draw(w, rdr)
		if !ls.casterSplitDone {
			t.Fatalf("%s: expected casterSplitDone == true after OrderedSpriteSystem.Draw", name)
		}
		if gotAfter, activeAfter := ls.ActiveCasterSplit(); activeAfter || gotAfter != (teishoku.Entity{}) {
			t.Fatalf("%s: expected ActiveCasterSplit() == (zero, false) after OrderedSpriteSystem.Draw, got (%+v, %v)", name, gotAfter, activeAfter)
		}

		ls.DrawObjects(w, rdr)
		rdr.Flush()
	}

	verifyDir("South", math.Pi*0.5, V(0, -38))
	verifyDir("North", -math.Pi*0.5, V(0, 4))

	// Opacity=0 caster must skip carving completely.
	spAccess.Get(casterEnt).Opacity = 0.0
	ls.Update(w, 1.0/60.0)
	rdr.Begin(screen)
	ls.DrawGround(w, rdr)
	if ls.hasCasterSplit || ls.lastCasterCarves != 0 {
		t.Fatalf("expected Opacity=0 caster to skip carving, got hasCasterSplit=%v lastCasterCarves=%d", ls.hasCasterSplit, ls.lastCasterCarves)
	}
	if gotZero, activeZero := ls.ActiveCasterSplit(); activeZero || gotZero != (teishoku.Entity{}) {
		t.Fatalf("expected ActiveCasterSplit() == (zero, false) when Opacity=0, got (%+v, %v)", gotZero, activeZero)
	}
	ordSys.Draw(w, rdr)
	ls.DrawObjects(w, rdr)
	rdr.Flush()

	// Dispose must clean up casterLightmapBuf and reset split flags.
	ls.Dispose()
	if ls.casterLightmapBuf != nil || ls.hasCasterSplit || ls.casterSplitDone || ls.splitActive || ls.casterSplitEnt != (teishoku.Entity{}) {
		t.Fatalf("expected Dispose() to nil casterLightmapBuf and reset split flags, got buf=%v has=%v done=%v active=%v",
			ls.casterLightmapBuf != nil, ls.hasCasterSplit, ls.casterSplitDone, ls.splitActive)
	}
}

func TestSpotlightCasterSplitNoForegroundXRayBleed(t *testing.T) {
	if os.Getenv("CI") != "" || (runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "") {
		t.Skip("skipping live ebiten.RunGame GPU pixel-readback probe in headless CI (covered headlessly by TestSpotlightCasterSplitContract)")
	}
	// Run ebiten.RunGame in a child process so Ebitengine does not permanently shut down
	// NewImage for subsequent tests in the same `go test ./...` binary.
	const subEnv = "KATSU2D_CASTER_SPLIT_GPU_CHILD"
	if os.Getenv(subEnv) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatalf("os.Executable: %v", err)
		}
		cmd := exec.Command(exe, "-test.v", "-test.run=^TestSpotlightCasterSplitNoForegroundXRayBleed$")
		cmd.Env = append(os.Environ(), subEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GPU subprocess failed: %v\n%s", err, out)
		}
		return
	}
	absDiffU8 := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	maxRGBDiff := func(a, b color.RGBA) int {
		d := absDiffU8(a.R, b.R)
		if dg := absDiffU8(a.G, b.G); dg > d {
			d = dg
		}
		if db := absDiffU8(a.B, b.B); db > d {
			d = db
		}
		return d
	}
	pxAt := func(buf []byte, w, x, y int) color.RGBA {
		i := (y*w + x) * 4
		return color.RGBA{R: buf[i], G: buf[i+1], B: buf[i+2], A: buf[i+3]}
	}

	runner := &casterSplitGPURunner{
		probe: func(screen *ebiten.Image) {
			const sw, sh = 480, 270
			w := teishoku.NewWorld(64)
			tm := NewTextureManager(WithAtlas(false))
			solidImg := ebiten.NewImage(128, 128)
			defer solidImg.Deallocate()
			solidImg.Fill(color.RGBA{R: 220, G: 220, B: 220, A: 255})
			solidTexID := tm.Add(solidImg)
			teishoku.AddResource(w.Resources(), tm)

			cam := &ActiveCamera{
				HasCamera:  true,
				Zoom:       1.0,
				Position:   V(240, 135),
				ViewBounds: NewRectangle(0, 0, sw, sh),
			}
			teishoku.AddResource(w.Resources(), cam)
			amb := EnsureAmbientLight(w)
			amb.Active = true
			amb.Color = color.RGBA{R: 16, G: 20, B: 32, A: 255}
			amb.DaylightFactor = 0.0

			// Backdrop sprite strictly behind caster (Y=90) covering X=[180..300], Y=[80..150].
			spriteB := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](w)
			spriteB.NewEntityWith(
				TransformComponent{Position: Point{X: 240, Y: 90}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 60, Y: 10}, Z: 1},
				NewSpriteComponent(solidTexID, 120, 70),
				OrderableComponent{AutoSortY: true},
			)

			// Caster sprite centered at X=230 (X=[220..240], Y=[96..144], sortY=140) so symmetric X=250
			// receives identical beam intensity from the spotlight centered at X=240.
			casterEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](w).NewEntityWith(
				TransformComponent{Position: Point{X: 230, Y: 140}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 10, Y: 44}, Z: 1},
				NewSpriteComponent(solidTexID, 20, 48),
				NewCircleOccluder(7.0, WithOccluderOpacity(0.95)),
				OrderableComponent{AutoSortY: true},
			)

			// Solid opaque bright foreground boulder overlapping caster's lower body (X=[190..290], Y=[130..170], sortY=160).
			spriteB.NewEntityWith(
				TransformComponent{Position: Point{X: 240, Y: 160}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 50, Y: 30}, Z: 1},
				NewSpriteComponent(solidTexID, 100, 40),
				OrderableComponent{AutoSortY: true},
			)

			// External occluder off to the right (far from X=[220..260]) so spotlight uses the shadowed path.
			teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
				TransformComponent{Position: Point{X: 305, Y: 175}, Scale: Point{X: 1, Y: 1}},
				NewCircleOccluder(8.0, WithOccluderOpacity(0.95)),
			)

			lightB := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
			spotEnt := lightB.NewEntityWith(
				TransformComponent{Position: Point{X: 240, Y: 140}, Scale: Point{X: 1, Y: 1}, Z: 1},
				NewSpotLight2D(220, 120.0*math.Pi/180.0, color.RGBA{R: 255, G: 255, B: 255, A: 255},
					WithLightDirection(math.Pi*0.5),
					WithLightOffset(V(0, -38)),
					WithLightSoftEdge(0.25),
					WithLightIntensity(1.6),
					WithLightCastShadows(true),
					WithLightIgnoreEntity(casterEnt),
				),
			)

			ls := NewLightingSystem(WithLightingDownsample(1.0), WithLightingSyncAmbient(true), WithLightingBloomStrength(0.0))
			ls.Initialize(w)
			defer ls.Dispose()

			ordSys := NewOrderedSpriteSystem()
			ordSys.SetLightingSystem(ls)
			ordSys.Initialize(w)
			ordSys.Update(w, 1.0/60.0)

			spAccess := teishoku.NewBuilder[SpriteComponent](w)
			_, spotLight := lightB.Get(spotEnt)
			rdr := NewBatchRenderer()
			pixBuf := make([]byte, sw*sh*4)
			refBuf := make([]byte, sw*sh*4)

			renderFrame := func(dst []byte) {
				screen.Fill(color.RGBA{R: 80, G: 80, B: 80, A: 255})
				ls.Update(w, 1.0/60.0)
				rdr.Begin(screen)
				ls.GroundPass().Draw(w, rdr)
				ordSys.Draw(w, rdr)
				ls.ObjectPass().Draw(w, rdr)
				rdr.Flush()
				screen.ReadPixels(dst)
			}

			// 1. South-aiming spotlight with foreground boulder overlapping caster's lower body.
			spAccess.Get(casterEnt).Opacity = 0.0
			renderFrame(refBuf)
			if ls.lastCasterCarves != 0 {
				t.Fatalf("expected Opacity=0 caster to skip carving, got lastCasterCarves=%d", ls.lastCasterCarves)
			}
			spAccess.Get(casterEnt).Opacity = 1.0
			renderFrame(pixBuf)
			if ls.lastCasterCarves != 1 {
				t.Fatalf("expected South spotlight lastCasterCarves=1, got %d", ls.lastCasterCarves)
			}
			boulderOver := pxAt(pixBuf, sw, 230, 138)
			boulderAdj := pxAt(pixBuf, sw, 250, 138)
			boulderRef := pxAt(refBuf, sw, 230, 138)
			if boulderOver.R < 160 {
				t.Fatalf("expected brightly lit foreground boulder over hidden caster, got %+v", boulderOver)
			}
			if d := maxRGBDiff(boulderOver, boulderAdj); d > 2 {
				t.Fatalf("South spotlight X-ray bleed on boulder: over=%+v adj=%+v diff=%d", boulderOver, boulderAdj, d)
			}
			if d := maxRGBDiff(boulderOver, boulderRef); d > 2 {
				t.Fatalf("South spotlight boulder differs from uncarved ref: over=%+v ref=%+v diff=%d", boulderOver, boulderRef, d)
			}
			casterVis := pxAt(pixBuf, sw, 230, 118)
			bgVis := pxAt(pixBuf, sw, 250, 118)
			if int(casterVis.R)+45 >= int(bgVis.R) || casterVis.R < 100 {
				t.Fatalf("expected visible upper caster carved (~0.35 alpha) with warm bounce under South spotlight: caster=%+v bg=%+v", casterVis, bgVis)
			}

			// 2. North-aiming spotlight with foreground boulder overlapping caster's lower body.
			spotLight.Direction = -math.Pi * 0.5
			spotLight.Offset = V(0, 4)
			spAccess.Get(casterEnt).Opacity = 0.0
			renderFrame(refBuf)
			spAccess.Get(casterEnt).Opacity = 1.0
			renderFrame(pixBuf)
			if ls.lastCasterCarves != 1 {
				t.Fatalf("expected North spotlight lastCasterCarves=1, got %d", ls.lastCasterCarves)
			}
			boulderOverN := pxAt(pixBuf, sw, 230, 136)
			// Mirror around X=240.0 pixel center: 240.0 - 230.5 = 9.5 = 249.5 - 240.0.
			boulderAdjN := pxAt(pixBuf, sw, 249, 136)
			boulderRefN := pxAt(refBuf, sw, 230, 136)
			if boulderOverN.R < 160 {
				t.Fatalf("expected brightly lit foreground boulder under North spotlight, got %+v", boulderOverN)
			}
			if d := maxRGBDiff(boulderOverN, boulderAdjN); d > 2 {
				t.Fatalf("North spotlight X-ray bleed on boulder: over=%+v adj=%+v diff=%d", boulderOverN, boulderAdjN, d)
			}
			if d := maxRGBDiff(boulderOverN, boulderRefN); d > 2 {
				t.Fatalf("North spotlight boulder differs from uncarved ref: over=%+v ref=%+v diff=%d", boulderOverN, boulderRefN, d)
			}
			casterVisN := pxAt(pixBuf, sw, 230, 112)
			bgVisN := pxAt(pixBuf, sw, 250, 112)
			if casterVisN.R > 30 || bgVisN.R < 160 {
				t.Fatalf("expected visible upper caster fully back-masked under North spotlight: caster=%+v bg=%+v", casterVisN, bgVisN)
			}

			// 3. Campfire PointLight2D added AFTER spotlight must still illuminate caster across
			//    (a) unshadowed direct path, (b) shadowed path, and (c) YSorted custom canopy-drawer path.
			campEnt := lightB.NewEntityWith(
				TransformComponent{Position: Point{X: 240, Y: 112}, Scale: Point{X: 1, Y: 1}, Z: 1},
				NewPointLight2D(180, color.RGBA{R: 255, G: 160, B: 60, A: 255},
					WithLightIntensity(1.4),
					WithLightCastShadows(false),
				),
			)
			_, campLight := lightB.Get(campEnt)
			// (a) Unshadowed fast path.
			renderFrame(pixBuf)
			casterCamp := pxAt(pixBuf, sw, 230, 112)
			if casterCamp.R < 120 || casterCamp.R <= casterCamp.G || casterCamp.G <= casterCamp.B {
				t.Fatalf("expected unshadowed post-spotlight campfire to warmly light caster, got %+v", casterCamp)
			}
			if d := maxRGBDiff(pxAt(pixBuf, sw, 230, 136), pxAt(pixBuf, sw, 249, 136)); d > 2 {
				t.Fatalf("North+campfire X-ray bleed on boulder (unshadowed): diff=%d", d)
			}
			// (b) Shadowed path (!needCustomObjCarve).
			campLight.CastShadows = true
			renderFrame(pixBuf)
			casterCampSh := pxAt(pixBuf, sw, 230, 112)
			if casterCampSh.R < 120 || casterCampSh.R <= casterCampSh.G {
				t.Fatalf("expected shadowed post-spotlight campfire to warmly light caster, got %+v", casterCampSh)
			}
			// (c) Custom object carve path (YSorted campfire + canopy mask drawer).
			campLight.YSorted = true
			ls.AddCanopyMaskDrawer(func(_ *teishoku.World, _ *ebiten.Image, _ ebiten.GeoM, _ *TextureManager, _ Vector, _ float64, _ Rectangle) bool {
				return false
			})
			renderFrame(pixBuf)
			ls.ClearCanopyMaskDrawers()
			casterCampCustom := pxAt(pixBuf, sw, 230, 112)
			if casterCampCustom.R < 120 || casterCampCustom.R <= casterCampCustom.G {
				t.Fatalf("expected custom-carve post-spotlight campfire to warmly light caster, got %+v", casterCampCustom)
			}
		},
	}

	ebiten.SetWindowSize(480, 270)
	ebiten.SetWindowTitle("SpotlightCasterSplit GPU Probe")
	if err := ebiten.RunGame(runner); err != nil && err != ebiten.Termination {
		t.Fatalf("ebiten.RunGame: %v", err)
	}
}

func TestDirectionalBacklightFactorAndZeroAllocs(t *testing.T) {
	setupWorld := func(daylight float64, ambCol color.RGBA) (*teishoku.World, *LightingSystem) {
		w := teishoku.NewWorld(32)
		teishoku.AddResource(w.Resources(), &ActiveCamera{
			HasCamera:  true,
			Zoom:       1.0,
			ViewBounds: NewRectangle(0, 0, 480, 320),
		})
		amb := EnsureAmbientLight(w)
		amb.Active = true
		amb.Color = ambCol
		amb.DaylightFactor = daylight

		ls := NewLightingSystem()
		ls.Initialize(w)
		return w, ls
	}

	// 1. Default backlightStrength == 0.0 returns 1.0 everywhere.
	w, ls := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	if got := ls.BacklightShadeStrength(); got != 0.0 {
		t.Fatalf("expected default BacklightShadeStrength == 0.0, got %.4f", got)
	}
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(200, color.RGBA{R: 255, G: 220, B: 170, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.2)),
	)
	if f := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 200, 260); f != 1.0 {
		t.Fatalf("expected disabled DirectionalBacklightFactor == 1.0 behind light, got %.4f", f)
	}

	// Verify setter clamping.
	ls.SetBacklightShadeStrength(-0.5)
	if got := ls.BacklightShadeStrength(); got != 0.0 {
		t.Fatalf("expected negative strength clamped to 0.0, got %.4f", got)
	}
	ls.SetBacklightShadeStrength(1.2)
	if got := ls.BacklightShadeStrength(); math.Abs(got-0.65) > 1e-9 {
		t.Fatalf("expected excessive strength clamped to 0.65, got %.4f", got)
	}

	// 2. With 0.38 strength at Night: Front (S/SE/SW) & Side (E/W) stay 1.0; Back (N/NW/NE) darken symmetrically.
	ls.SetBacklightShadeStrength(0.38)
	frontAndSide := []struct {
		name string
		x, y float64
	}{
		{"S (light below receiver)", 200, 140},
		{"SE (light below-right)", 158, 158},
		{"SW (light below-left)", 242, 158},
		{"E (light right)", 140, 200},
		{"W (light left)", 260, 200},
	}
	for _, tc := range frontAndSide {
		if f := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, tc.x, tc.y); math.Abs(f-1.0) > 1e-6 {
			t.Fatalf("%s expected 1.0, got %.6f", tc.name, f)
		}
	}

	backN := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 200, 260)
	backNW := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 242, 242)
	backNE := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 158, 242)
	if backN < 0.62 || backN > 0.78 {
		t.Fatalf("back N expected in [0.62, 0.78], got %.4f", backN)
	}
	if backNW < 0.62 || backNW > 0.78 {
		t.Fatalf("back NW expected in [0.62, 0.78], got %.4f", backNW)
	}
	if backNE < 0.62 || backNE > 0.78 {
		t.Fatalf("back NE expected in [0.62, 0.78], got %.4f", backNE)
	}
	if math.Abs(backNW-backNE) >= 1e-6 {
		t.Fatalf("expected symmetric NW/NE backlight factors, got NW=%.8f NE=%.8f", backNW, backNE)
	}

	// 3. Zero heap allocations after warmup.
	allocs := testing.AllocsPerRun(50, func() {
		_ = ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 200, 260)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in DirectionalBacklightFactor, got %.1f", allocs)
	}

	// 4. Time-of-day scaling: middayBack > dawnBack > nightBack.
	evalAt := func(daylight float64, ambCol color.RGBA, flashBoost float64) float64 {
		wt, lst := setupWorld(daylight, ambCol)
		amb := EnsureAmbientLight(wt)
		amb.FlashBoost = flashBoost
		lst.SetBacklightShadeStrength(0.38)
		teishoku.NewBuilder2[TransformComponent, Light2DComponent](wt).NewEntityWith(
			TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
			NewPointLight2D(200, color.RGBA{R: 255, G: 220, B: 170, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.2)),
		)
		return lst.DirectionalBacklightFactor(wt, teishoku.Entity{}, 200, 260)
	}
	nightBack := evalAt(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255}, 0.0)
	dawnBack := evalAt(0.35, color.RGBA{R: 110, G: 95, B: 105, A: 255}, 0.0)
	middayBack := evalAt(1.0, color.RGBA{R: 225, G: 225, B: 230, A: 255}, 0.0)
	if !(middayBack > dawnBack && dawnBack > nightBack) {
		t.Fatalf("expected middayBack > dawnBack > nightBack, got midday=%.4f dawn=%.4f night=%.4f", middayBack, dawnBack, nightBack)
	}
	// Lightning flash at Night preserves backlit contrast.
	nightFlashBack := evalAt(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255}, 1.0)
	if nightFlashBack < 0.62 || nightFlashBack > 0.78 {
		t.Fatalf("expected night lightning flash backlight in [0.62, 0.78], got %.4f", nightFlashBack)
	}

	// 5. Multi-light fill: back light + front fill light is brighter than back light alone.
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 320}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(200, color.RGBA{R: 255, G: 220, B: 170, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.2)),
	)
	ls.lightFrameValid = false
	backPlusFill := ls.DirectionalBacklightFactor(w, teishoku.Entity{}, 200, 260)
	if backPlusFill <= backN {
		t.Fatalf("expected front fill light to brighten backlit factor: backPlusFill=%.4f backOnly=%.4f", backPlusFill, backN)
	}

	// 6. IgnoreEntity on spotlight skips backlighting the light owner.
	ws, lss := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	lss.SetBacklightShadeStrength(0.38)
	ownerEnt := teishoku.NewBuilder[TransformComponent](ws).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 260}, Scale: Point{X: 1, Y: 1}},
	)
	otherEnt := teishoku.NewBuilder[TransformComponent](ws).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 260}, Scale: Point{X: 1, Y: 1}},
	)
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](ws).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			220,
			0.75,
			color.RGBA{R: 255, G: 250, B: 230, A: 255},
			WithLightDirection(math.Pi*0.5), // shining South (+Y) toward (200, 260)
			WithLightSoftEdge(0.35),
			WithLightCastShadows(true),
			WithLightIntensity(1.4),
			WithLightIgnoreEntity(ownerEnt),
		),
	)
	if f := lss.DirectionalBacklightFactor(ws, ownerEnt, 200, 260); f != 1.0 {
		t.Fatalf("expected spotlight IgnoreEntity owner to skip backlighting (1.0), got %.4f", f)
	}
	if f := lss.DirectionalBacklightFactor(ws, otherEnt, 200, 260); f >= 0.90 {
		t.Fatalf("expected non-ignored entity inside spotlight cone to be backlit (< 0.90), got %.4f", f)
	}

	// 8. Distance-scaled smooth monotonic spotlight walk-around curve at orbitDist=60 (spanY=56).
	dys := []float64{0, 14, 28, 42, 56}
	factors := make([]float64, len(dys))
	const orbitDist = 60.0
	evalOrbitSpot := func(dy float64) float64 {
		wc, lsc := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
		lsc.SetBacklightShadeStrength(0.38)
		dx := math.Sqrt(orbitDist*orbitDist - dy*dy)
		lx, ly := 200.0+dx, 200.0+dy
		teishoku.NewBuilder2[TransformComponent, Light2DComponent](wc).NewEntityWith(
			TransformComponent{Position: Point{X: lx, Y: ly}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(
				220,
				0.75,
				color.RGBA{R: 255, G: 250, B: 230, A: 255},
				WithLightDirection(math.Atan2(-dy, -dx)), // aimed directly at (200, 200)
				WithLightSoftEdge(0.35),
				WithLightCastShadows(true),
				WithLightIntensity(1.4),
			),
		)
		return lsc.DirectionalBacklightFactor(wc, teishoku.Entity{}, 200, 200)
	}
	for i, dy := range dys {
		factors[i] = evalOrbitSpot(dy)
		if i > 0 && factors[i] <= factors[i-1] {
			t.Fatalf("expected monotonic spotlight ramp: dy=%.0f (%.4f) <= dy=%.0f (%.4f)", dy, factors[i], dys[i-1], factors[i-1])
		}
	}
	if backNeg := evalOrbitSpot(-20); math.Abs(backNeg-factors[0]) > 1e-6 {
		t.Fatalf("expected behind-light dy=-20 (%.6f) to match dy=0 (%.6f)", backNeg, factors[0])
	}
	if math.Abs(factors[len(factors)-1]-1.0) > 1e-6 {
		t.Fatalf("expected spotlight dy=+56 to be 1.0, got %.6f", factors[len(factors)-1])
	}

	// 9. DirectionalBacklightFactorForCanopy skips YSorted lights strictly when ry > anchorY and a CanopyMaskDrawer is registered.
	wcan, lscan := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	lscan.SetBacklightShadeStrength(0.38)
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wcan).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			220,
			0.75,
			color.RGBA{R: 255, G: 250, B: 230, A: 255},
			WithLightOffset(V(0, -4)), // lightPos.Y=196, anchorY=200 so ry=200 has dist=4 inside cone
			WithLightDirection(math.Pi*0.5),
			WithLightSoftEdge(0.35),
			WithLightCastShadows(true),
			WithLightIntensity(1.4),
			WithLightYSorted(true),
		),
	)
	// Without canopy mask drawers or canopy occluders, canopy query matches regular query.
	regularAtBack := lscan.DirectionalBacklightFactor(wcan, teishoku.Entity{}, 200, 260)
	if canopyAtBack := lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 260); math.Abs(canopyAtBack-regularAtBack) > 1e-9 {
		t.Fatalf("expected canopy factor to match regular when no canopy occlusion is active: canopy=%.6f regular=%.6f", canopyAtBack, regularAtBack)
	}
	// With a registered CanopyMaskDrawer, sole YSorted light with ry > anchorY (260 > 200 and 202 > 200) is skipped -> 1.0.
	lscan.AddCanopyMaskDrawer(func(
		_ *teishoku.World,
		_ *ebiten.Image,
		_ ebiten.GeoM,
		_ *TextureManager,
		_ Vector,
		_ float64,
		_ Rectangle,
	) bool {
		return true
	})
	if canopyAtBack := lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 260); canopyAtBack != 1.0 {
		t.Fatalf("expected YSorted light behind canopy (ry=260 > anchorY=200) to be skipped -> 1.0, got %.4f", canopyAtBack)
	}
	if canopyJustFront := lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 202); canopyJustFront != 1.0 {
		t.Fatalf("expected YSorted light with ry=202 > anchorY=200 to be skipped -> 1.0, got %.4f", canopyJustFront)
	}
	// When ry == anchorY (200), YSorted light is NOT skipped so handoff stays shaded.
	if canopyAtAnchor := lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 200); canopyAtAnchor >= 0.90 {
		t.Fatalf("expected YSorted light at ry==anchorY (200) to still shade canopy, got %.4f", canopyAtAnchor)
	}
	// A non-YSorted light behind the canopy still darkens even when the YSorted light is skipped.
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wcan).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 190}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(220, color.RGBA{R: 220, G: 230, B: 255, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.2)),
	)
	lscan.lightFrameValid = false
	if canopyMixed := lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 260); canopyMixed >= 0.90 {
		t.Fatalf("expected non-YSorted light behind canopy to still darken (< 0.90), got %.4f", canopyMixed)
	}
	// Zero allocs for DirectionalBacklightFactorForCanopy as well.
	canopyAllocs := testing.AllocsPerRun(50, func() {
		_ = lscan.DirectionalBacklightFactorForCanopy(wcan, teishoku.Entity{}, 200, 260)
	})
	if canopyAllocs != 0 {
		t.Fatalf("expected 0 allocs in DirectionalBacklightFactorForCanopy, got %.1f", canopyAllocs)
	}

	// 10. anchorY handoff for Offset.Y = -15 (t.Position.Y=200, lightPos.Y=185, anchorY=200).
	wanc, lsanc := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	lsanc.SetBacklightShadeStrength(0.50)
	lsanc.AddCanopyMaskDrawer(func(
		_ *teishoku.World,
		_ *ebiten.Image,
		_ ebiten.GeoM,
		_ *TextureManager,
		_ Vector,
		_ float64,
		_ Rectangle,
	) bool {
		return true
	})
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wanc).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			320,
			2.4,
			color.RGBA{R: 255, G: 250, B: 230, A: 255},
			WithLightOffset(V(0, -15)),
			WithLightDirection(-0.25),
			WithLightSoftEdge(0.20),
			WithLightCastShadows(true),
			WithLightIntensity(1.6),
			WithLightYSorted(true),
		),
	)
	if f201 := lsanc.DirectionalBacklightFactorForCanopy(wanc, teishoku.Entity{}, 320, 201); f201 != 1.0 {
		t.Fatalf("expected canopy ry=201 (> anchorY=200) to be skipped -> 1.0, got %.4f", f201)
	}
	f199 := lsanc.DirectionalBacklightFactorForCanopy(wanc, teishoku.Entity{}, 320, 199)
	f170 := lsanc.DirectionalBacklightFactorForCanopy(wanc, teishoku.Entity{}, 320, 170)
	f140 := lsanc.DirectionalBacklightFactorForCanopy(wanc, teishoku.Entity{}, 320, 140)
	f100 := lsanc.DirectionalBacklightFactorForCanopy(wanc, teishoku.Entity{}, 320, 100)
	if f199 < 0.45 || f199 > 0.65 {
		t.Fatalf("expected smooth backlit handoff at ry=199 in [0.45, 0.65], got %.4f", f199)
	}
	if !(f199 < f170 && f170 < f140 && f140 < f100) {
		t.Fatalf("expected brightening ry 199->170->140->100, got %.4f %.4f %.4f %.4f", f199, f170, f140, f100)
	}
	if math.Abs(f100-1.0) > 1e-6 {
		t.Fatalf("expected ry=100 (dyAnchor=+100 > spanY) to reach 1.0, got %.6f", f100)
	}

	// 11. Padded spotlight cone prevents pop just outside cosOuter (halfCone + 0.12 rad).
	wpad, lspad := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	lspad.SetBacklightShadeStrength(0.50)
	const padCone = 0.75
	const padHalf = padCone * 0.5
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wpad).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			220,
			padCone,
			color.RGBA{R: 255, G: 250, B: 230, A: 255},
			WithLightDirection(math.Pi*0.5),
			WithLightSoftEdge(0.35),
			WithLightCastShadows(true),
			WithLightIntensity(1.4),
		),
	)
	offAng := math.Pi*0.5 + (padHalf + 0.12)
	rxPad := 200.0 + 60.0*math.Cos(offAng)
	ryPad := 200.0 + 60.0*math.Sin(offAng)
	if fPad := lspad.DirectionalBacklightFactor(wpad, teishoku.Entity{}, rxPad, ryPad); fPad >= 0.72 {
		t.Fatalf("expected backlit entity just outside cosOuter (halfCone+0.12 rad) to stay shaded (< 0.72), got %.4f", fPad)
	}

	// 12. Front aim-away smooth dimming (dyAnchor = +60): 0 deg brighter than 25 deg off-axis.
	evalAim := func(offDeg float64) float64 {
		wa, lsa := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
		lsa.SetBacklightShadeStrength(0.50)
		dir := -math.Pi*0.5 + offDeg*math.Pi/180.0
		teishoku.NewBuilder2[TransformComponent, Light2DComponent](wa).NewEntityWith(
			TransformComponent{Position: Point{X: 200, Y: 260}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(
				220,
				1.2,
				color.RGBA{R: 255, G: 250, B: 230, A: 255},
				WithLightDirection(dir),
				WithLightSoftEdge(0.75),
				WithLightCastShadows(true),
				WithLightIntensity(1.4),
			),
		)
		return lsa.DirectionalBacklightFactor(wa, teishoku.Entity{}, 200, 200)
	}
	aim0 := evalAim(0)
	aim25 := evalAim(25)
	if aim25 >= aim0 {
		t.Fatalf("expected front entity aimed off-axis (25 deg=%.4f) dimmer than dead-on (0 deg=%.4f)", aim25, aim0)
	}

	// 13. Distance-scaled walk-around span: at dyAnchor=+35, dist=200 shades more than dist=40.
	evalDistSpan := func(dist float64) float64 {
		wd, lsd := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
		lsd.SetBacklightShadeStrength(0.50)
		const dyA = 35.0
		dx := math.Sqrt(dist*dist - dyA*dyA)
		teishoku.NewBuilder2[TransformComponent, Light2DComponent](wd).NewEntityWith(
			TransformComponent{Position: Point{X: 200 + dx, Y: 200 + dyA}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(
				360,
				0.9,
				color.RGBA{R: 255, G: 250, B: 230, A: 255},
				WithLightDirection(math.Atan2(-dyA, -dx)),
				WithLightSoftEdge(0.35),
				WithLightCastShadows(true),
				WithLightIntensity(1.4),
			),
		)
		return lsd.DirectionalBacklightFactor(wd, teishoku.Entity{}, 200, 200)
	}
	fNear := evalDistSpan(40.0)
	fFar := evalDistSpan(200.0)
	if fFar >= fNear {
		t.Fatalf("expected farther spotlight (dist=200: %.4f) to shade more at dyAnchor=+35 than close spotlight (dist=40: %.4f)", fFar, fNear)
	}

	// 14. With a registered CanopyMaskDrawer (true 100% Y-sorted canopy occlusion),
	// YSorted lights behind the canopy (ry > anchorY) are skipped (1.0, no double-darkening
	// below Night Ambient), while behind/level canopies (ry <= anchorY) still smoothly shade
	// and brighten (~0.50 -> 1.00) with 0 allocs.
	wmask, lsmask := setupWorld(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	lsmask.SetBacklightShadeStrength(0.50)
	lsmask.AddCanopyMaskDrawer(func(
		_ *teishoku.World,
		_ *ebiten.Image,
		_ ebiten.GeoM,
		_ *TextureManager,
		_ Vector,
		_ float64,
		_ Rectangle,
	) bool {
		return true
	})
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wmask).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			320,
			2.4,
			color.RGBA{R: 255, G: 250, B: 230, A: 255},
			WithLightOffset(V(0, -15)),
			WithLightDirection(-0.25),
			WithLightSoftEdge(0.20),
			WithLightCastShadows(true),
			WithLightIntensity(1.6),
			WithLightYSorted(true),
		),
	)
	if f201 := lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 201); f201 != 1.0 {
		t.Fatalf("expected canopyMaskDrawer to skip YSorted light at ry=201 (> anchorY=200) -> 1.0, got %.4f", f201)
	}
	m200 := lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 200)
	m170 := lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 170)
	m140 := lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 140)
	m100 := lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 100)
	if m200 < 0.45 || m200 > 0.65 {
		t.Fatalf("expected smooth backlit shade at ry=200 (== anchorY) in [0.45, 0.65], got %.4f", m200)
	}
	if !(m200 < m170 && m170 < m140 && m140 < m100) {
		t.Fatalf("expected brightening ry 200->170->140->100 with canopyMaskDrawer, got %.4f %.4f %.4f %.4f", m200, m170, m140, m100)
	}
	if math.Abs(m100-1.0) > 1e-6 {
		t.Fatalf("expected ry=100 (dyAnchor=+100 > spanY) to reach 1.0, got %.6f", m100)
	}
	maskAllocs := testing.AllocsPerRun(50, func() {
		_ = lsmask.DirectionalBacklightFactorForCanopy(wmask, teishoku.Entity{}, 320, 201)
	})
	if maskAllocs != 0 {
		t.Fatalf("expected 0 allocs in DirectionalBacklightFactorForCanopy with canopyMaskDrawer, got %.1f", maskAllocs)
	}
}

func TestMinPointLightShadowFactor(t *testing.T) {
	w := teishoku.NewWorld(32)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 320),
	})
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 8, G: 10, B: 18, A: 255}
	amb.DaylightFactor = 0.0

	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 160}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(300, color.RGBA{R: 255, G: 235, B: 190, A: 255}, WithLightCastShadows(true), WithLightIntensity(2.2)),
	)
	teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 250, Y: 160}, Scale: Point{X: 1, Y: 1}},
		NewCircleOccluder(14.0, WithOccluderOpacity(1.0)),
	)

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()

	defaultShadow := ls.PointLightShadowFactor(w, teishoku.Entity{}, 320, 160)
	if defaultShadow >= 0.25 {
		t.Fatalf("expected default shadowed factor deeply dark (< 0.25), got %.4f", defaultShadow)
	}

	ls.SetMinPointLightShadowFactor(0.32)
	flooredShadow := ls.PointLightShadowFactor(w, teishoku.Entity{}, 320, 160)
	if flooredShadow < 0.32-1e-9 {
		t.Fatalf("expected SetMinPointLightShadowFactor(0.32) to raise factor >= 0.32, got %.4f", flooredShadow)
	}

	// Verify clamping [0.0..0.60].
	ls.SetMinPointLightShadowFactor(-0.5)
	if got := ls.PointLightShadowFactor(w, teishoku.Entity{}, 320, 160); math.Abs(got-defaultShadow) > 1e-6 {
		t.Fatalf("expected negative clamp to restore default %.4f, got %.4f", defaultShadow, got)
	}
	ls.SetMinPointLightShadowFactor(0.9)
	if got := ls.PointLightShadowFactor(w, teishoku.Entity{}, 320, 160); math.Abs(got-0.60) > 1e-6 {
		t.Fatalf("expected upper clamp 0.60, got %.4f", got)
	}

	allocs := testing.AllocsPerRun(50, func() {
		_ = ls.PointLightShadowFactorAtHeight(w, teishoku.Entity{}, 320, 160, 4.0)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in PointLightShadowFactorAtHeight, got %.1f", allocs)
	}
}

func TestMiddaySpotlightZeroDarkening(t *testing.T) {
	setupSpot := func(daylight float64, ambCol color.RGBA) (*teishoku.World, *LightingSystem) {
		w := teishoku.NewWorld(32)
		teishoku.AddResource(w.Resources(), &ActiveCamera{
			HasCamera:  true,
			Zoom:       1.0,
			ViewBounds: NewRectangle(0, 0, 480, 320),
		})
		amb := EnsureAmbientLight(w)
		amb.Active = true
		amb.Color = ambCol
		amb.DaylightFactor = daylight

		teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
			TransformComponent{Position: Point{X: 200, Y: 160}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(
				260,
				0.9,
				color.RGBA{R: 255, G: 250, B: 230, A: 255},
				WithLightDirection(math.Pi*0.5),
				WithLightSoftEdge(0.35),
				WithLightCastShadows(true),
				WithLightIntensity(1.35),
			),
		)
		teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w).NewEntityWith(
			TransformComponent{Position: Point{X: 200, Y: 195}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(14.0, WithOccluderOpacity(1.0)),
		)

		ls := NewLightingSystem()
		ls.Initialize(w)
		ls.SetBacklightShadeStrength(0.38)
		return w, ls
	}

	wNight, lsNight := setupSpot(0.0, color.RGBA{R: 18, G: 22, B: 34, A: 255})
	defer lsNight.Dispose()
	wDawn, lsDawn := setupSpot(0.45, color.RGBA{R: 120, G: 110, B: 115, A: 255})
	defer lsDawn.Dispose()
	wThresh, lsThresh := setupSpot(0.72, color.RGBA{R: 190, G: 190, B: 195, A: 255})
	defer lsThresh.Dispose()
	wMid, lsMid := setupSpot(1.0, color.RGBA{R: 225, G: 225, B: 230, A: 255})
	defer lsMid.Dispose()

	// Receiver at (200, 230) is behind the spotlight (dy < 0) and directly behind the occluder at (200, 195).
	backNight := lsNight.DirectionalBacklightFactor(wNight, teishoku.Entity{}, 200, 230)
	backDawn := lsDawn.DirectionalBacklightFactor(wDawn, teishoku.Entity{}, 200, 230)
	backThresh := lsThresh.DirectionalBacklightFactor(wThresh, teishoku.Entity{}, 200, 230)
	backMid := lsMid.DirectionalBacklightFactor(wMid, teishoku.Entity{}, 200, 230)
	if !(backNight < backDawn && backDawn < backMid && backMid == 1.0) {
		t.Fatalf("expected spotlight backlight Night < Dawn < Midday == 1.0, got night=%.6f dawn=%.6f midday=%.6f", backNight, backDawn, backMid)
	}
	if backThresh != 1.0 {
		t.Fatalf("expected spotlight backlight at daylight=0.72 to be strictly 1.0, got %.6f", backThresh)
	}

	shadNight := lsNight.PointLightShadowFactorAtHeight(wNight, teishoku.Entity{}, 200, 230, 0.0)
	shadDawn := lsDawn.PointLightShadowFactorAtHeight(wDawn, teishoku.Entity{}, 200, 230, 0.0)
	shadThresh := lsThresh.PointLightShadowFactorAtHeight(wThresh, teishoku.Entity{}, 200, 230, 0.0)
	shadMid := lsMid.PointLightShadowFactorAtHeight(wMid, teishoku.Entity{}, 200, 230, 0.0)
	if !(shadNight < shadDawn && shadDawn < shadMid && shadMid == 1.0) {
		t.Fatalf("expected spotlight shadow Night < Dawn < Midday == 1.0, got night=%.6f dawn=%.6f midday=%.6f", shadNight, shadDawn, shadMid)
	}
	if shadThresh != 1.0 {
		t.Fatalf("expected spotlight shadow at daylight=0.72 to be strictly 1.0, got %.6f", shadThresh)
	}

	// Verify 0 allocs at both Night and Midday.
	if a := testing.AllocsPerRun(50, func() {
		_ = lsNight.DirectionalBacklightFactor(wNight, teishoku.Entity{}, 200, 230)
		_ = lsNight.PointLightShadowFactorAtHeight(wNight, teishoku.Entity{}, 200, 230, 0.0)
		_ = lsMid.DirectionalBacklightFactor(wMid, teishoku.Entity{}, 200, 230)
		_ = lsMid.PointLightShadowFactorAtHeight(wMid, teishoku.Entity{}, 200, 230, 0.0)
	}); a != 0 {
		t.Fatalf("expected 0 allocs in spotlight backlight/shadow queries, got %.1f", a)
	}

	// Non-spotlight point light at Midday retains light directional backlighting (< 1.0).
	wPt := teishoku.NewWorld(16)
	teishoku.AddResource(wPt.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		ViewBounds: NewRectangle(0, 0, 480, 320),
	})
	ambPt := EnsureAmbientLight(wPt)
	ambPt.Active = true
	ambPt.Color = color.RGBA{R: 225, G: 225, B: 230, A: 255}
	ambPt.DaylightFactor = 1.0
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](wPt).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 160}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(260, color.RGBA{R: 220, G: 232, B: 255, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.35)),
	)
	lsPt := NewLightingSystem()
	lsPt.Initialize(wPt)
	defer lsPt.Dispose()
	lsPt.SetBacklightShadeStrength(0.38)
	if fPt := lsPt.DirectionalBacklightFactor(wPt, teishoku.Entity{}, 200, 230); fPt >= 1.0 {
		t.Fatalf("expected non-spot point light at midday to retain light backlighting (< 1.0), got %.6f", fPt)
	}
}

func BenchmarkLightingQueriesCrowdedScene(b *testing.B) {
	w := teishoku.NewWorld(256)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(640, 360),
		ViewBounds: NewRectangle(0, 0, 1280, 720),
	})
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	ob := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
	for i := 0; i < 150; i++ {
		col := i % 15
		row := i / 15
		x := 100.0 + float64(col)*76.0 + float64((row%2)*24)
		y := 70.0 + float64(row)*62.0
		ob.NewEntityWith(
			TransformComponent{Position: Point{X: x, Y: y}, Scale: Point{X: 1, Y: 1}},
			NewCircleOccluder(14.0, WithOccluderOpacity(0.95), WithOccluderHeight(32.0)),
		)
	}

	lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 640, Y: 360}, Scale: Point{X: 1, Y: 1}},
		NewSpotLight2D(
			320,
			0.95,
			color.RGBA{R: 255, G: 245, B: 215, A: 255},
			WithLightOffset(V(0, -15)),
			WithLightDirection(0.4),
			WithLightSoftEdge(0.35),
			WithLightCastShadows(true),
			WithLightIntensity(1.5),
			WithLightYSorted(true),
		),
	)
	lb.NewEntityWith(
		TransformComponent{Position: Point{X: 520, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(
			900,
			color.RGBA{R: 210, G: 228, B: 255, A: 255},
			WithLightCastShadows(true),
			WithLightIntensity(1.4),
		),
	)

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()
	ls.SetMinPointLightShadowFactor(0.32)
	ls.SetBacklightShadeStrength(0.50)
	ls.AddCanopyMaskDrawer(func(
		_ *teishoku.World,
		_ *ebiten.Image,
		_ ebiten.GeoM,
		_ *TextureManager,
		_ Vector,
		_ float64,
		_ Rectangle,
	) bool {
		return false
	})

	type probe struct{ x, y float64 }
	probes := make([]probe, 200)
	for i := range probes {
		col := i % 20
		row := i / 20
		probes[i] = probe{
			x: 80.0 + float64(col)*58.0,
			y: 60.0 + float64(row)*60.0,
		}
	}

	// Pre-warm frame cache.
	_ = ls.PointLightShadowFactor(w, teishoku.Entity{}, 640, 360)

	var sink float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var acc float64
		for j := range probes {
			p := probes[j]
			acc += ls.PointLightShadowFactor(w, teishoku.Entity{}, p.x, p.y)
			acc += ls.DirectionalBacklightFactor(w, teishoku.Entity{}, p.x, p.y)
			acc += ls.DirectionalBacklightFactorForCanopy(w, teishoku.Entity{}, p.x, p.y)
		}
		sink = acc
	}
	if sink < 0 {
		b.Fatalf("unexpected negative sink: %v", sink)
	}
}

func TestYSortedFullCanopyAndMinObjectAmbient(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(80, 100))
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(200, 200),
		ViewBounds: NewRectangle(0, 0, 480, 320),
	})
	amb := EnsureAmbientLight(w)
	amb.Active = true
	amb.Color = color.RGBA{R: 16, G: 20, B: 32, A: 255}
	amb.DaylightFactor = 0.0

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()

	if ls.YSortedFullCanopyOcclusion() {
		t.Fatal("expected ySortedFullCanopyOcclusion default false")
	}
	if got := ls.MinObjectAmbient(); got != (color.RGBA{}) {
		t.Fatalf("expected minObjectAmbient default zero, got %+v", got)
	}

	occBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, LightOccluderComponent](w)

	// Foreground CanopyOccluder 100px away (baseY=230 > lightEntityPos.Y=200).
	fgT := NewTransformComponent()
	fgT.Position = Point{X: 300, Y: 230}
	fgT.Offset = Point{X: 40, Y: 96}
	fgEnt := occBuilder.NewEntityWith(
		fgT,
		NewSpriteComponent(texID, 80, 100),
		NewCircleOccluder(12.0, WithOccluderCanopy(true)),
	)

	// Background CanopyOccluder (baseY=200 <= lightEntityPos.Y=200 -> must NEVER be collected).
	bgT := NewTransformComponent()
	bgT.Position = Point{X: 200, Y: 200}
	bgT.Offset = Point{X: 40, Y: 96}
	occBuilder.NewEntityWith(
		bgT,
		NewSpriteComponent(texID, 80, 100),
		NewCircleOccluder(12.0, WithOccluderCanopy(true)),
	)

	// Foreground non-canopy occluder 50px away (CanopyOccluder=false -> must NEVER be collected).
	rockT := NewTransformComponent()
	rockT.Position = Point{X: 250, Y: 230}
	rockT.Offset = Point{X: 20, Y: 28}
	rockEnt := occBuilder.NewEntityWith(
		rockT,
		NewSpriteComponent(texID, 40, 32),
		NewCircleOccluder(10.0),
	)

	// YSorted light positioned at (200, 200).
	teishoku.NewBuilder2[TransformComponent, Light2DComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewPointLight2D(260, color.RGBA{R: 220, G: 232, B: 255, A: 255}, WithLightCastShadows(true), WithLightIntensity(1.35), WithLightYSorted(true)),
	)

	ls.collectOccluders(nil)

	// 1. Default mode (false) preserves 18px proximity fade margin (100px away is NOT collected).
	if ls.collectHidingCanopiesInRadius(V(200, 200), V(200, 200), 200) {
		t.Fatalf("expected default mode not to collect canopy 100px away, got %+v", ls.hidingCanopies)
	}

	// 2. Full-radius mode collects foreground CanopyOccluder 100px away at alpha 1.0,
	//    skips background sprites (baseY <= player.Y), and skips non-canopy occluders.
	ls.SetYSortedFullCanopyOcclusion(true)
	if !ls.YSortedFullCanopyOcclusion() {
		t.Fatal("expected YSortedFullCanopyOcclusion() to return true")
	}
	if !ls.collectHidingCanopiesInRadius(V(200, 200), V(200, 200), 200) {
		t.Fatal("expected foreground canopy 100px away to be collected in full-radius mode")
	}
	if len(ls.hidingCanopies) != 1 || ls.hidingCanopies[0].entity != fgEnt || ls.hidingCanopies[0].alpha != 1.0 {
		t.Fatalf("expected only fgEnt with alpha=1.0, got %+v", ls.hidingCanopies)
	}
	if ls.collectHidingCanopies(V(200, 200), V(200, 200)) {
		t.Fatalf("expected collectHidingCanopies (radius 0) to keep 18px proximity behavior, got %+v", ls.hidingCanopies)
	}

	// 3. directionalBacklightFactorForSprite routes CanopyOccluder entities through
	//    DirectionalBacklightFactorForCanopy (1.0 when ry > anchorY) while non-canopy
	//    sprites still receive normal backlighting (< 1.0), with 0 allocs.
	ls.SetBacklightShadeStrength(0.38)
	fgFactor := ls.directionalBacklightFactorForSprite(w, fgEnt, 200, 230)
	rockFactor := ls.directionalBacklightFactorForSprite(w, rockEnt, 200, 230)
	if fgFactor != 1.0 {
		t.Fatalf("expected CanopyOccluder sprite at ry > anchorY to return 1.0, got %.6f", fgFactor)
	}
	if rockFactor >= 1.0 {
		t.Fatalf("expected non-canopy sprite at ry > anchorY to be backlit (< 1.0), got %.6f", rockFactor)
	}
	if a := testing.AllocsPerRun(50, func() {
		_ = ls.directionalBacklightFactorForSprite(w, fgEnt, 200, 230)
		_ = ls.directionalBacklightFactorForSprite(w, rockEnt, 200, 230)
	}); a != 0 {
		t.Fatalf("expected 0 allocs in directionalBacklightFactorForSprite, got %.1f", a)
	}

	// 3b. pointLightShadowFactorForSprite skips a carved YSorted flashlight for a foreground
	//     CanopyOccluder (ry > anchorY) even when a separate arch occluder sits right in front
	//     of it, while front-lit CanopyOccluders (ry <= anchorY), non-canopy sprites, and default
	//     ySortedFullCanopyOcclusion==false mode still get shadowed normally, with 0 allocs.
	fgArchT := NewTransformComponent()
	fgArchT.Position = Point{X: 200, Y: 215}
	occBuilder.NewEntityWith(
		fgArchT,
		NewSpriteComponent(texID, 40, 32),
		NewCircleOccluder(10.0, WithOccluderOpacity(1.0), WithOccluderSelfShadowPadding(0.0)),
	)
	bgArchT := NewTransformComponent()
	bgArchT.Position = Point{X: 200, Y: 185}
	occBuilder.NewEntityWith(
		bgArchT,
		NewSpriteComponent(texID, 40, 32),
		NewCircleOccluder(10.0, WithOccluderOpacity(1.0), WithOccluderSelfShadowPadding(0.0)),
	)
	ls.SetMinPointLightShadowFactor(0.32)
	ls.collectOccluders(nil)
	ls.Update(w, 1.0/60.0)

	if got := ls.pointLightShadowFactorForSprite(w, fgEnt, 200, 230); got != 1.0 {
		t.Fatalf("expected carved foreground CanopyOccluder (ry > anchorY) shadow factor 1.0, got %.6f", got)
	}
	if got := ls.pointLightShadowFactorForSprite(w, fgEnt, 200, 170); got >= 0.50 {
		t.Fatalf("expected front-lit CanopyOccluder (ry <= anchorY) behind occluder to be shadowed (< 0.50), got %.6f", got)
	}
	if got := ls.pointLightShadowFactorForSprite(w, rockEnt, 200, 230); got >= 0.50 {
		t.Fatalf("expected non-canopy sprite behind occluder to be shadowed (< 0.50), got %.6f", got)
	}
	ls.SetYSortedFullCanopyOcclusion(false)
	if got := ls.pointLightShadowFactorForSprite(w, fgEnt, 200, 230); got >= 0.50 {
		t.Fatalf("expected default ySortedFullCanopyOcclusion=false to still shadow foreground CanopyOccluder (< 0.50), got %.6f", got)
	}
	ls.SetYSortedFullCanopyOcclusion(true)
	if a := testing.AllocsPerRun(50, func() {
		_ = ls.pointLightShadowFactorForSprite(w, fgEnt, 200, 230)
		_ = ls.pointLightShadowFactorForSprite(w, rockEnt, 200, 230)
	}); a != 0 {
		t.Fatalf("expected 0 allocs in pointLightShadowFactorForSprite, got %.1f", a)
	}

	// 4. SetMinObjectAmbient lifts dark night ambient per channel while leaving bright
	//    daytime ambient untouched, and zero floor preserves midnight unmodified.
	midnight := color.RGBA{R: 22, G: 28, B: 46, A: 255}
	daytime := color.RGBA{R: 238, G: 242, B: 236, A: 255}
	floor := color.RGBA{R: 36, G: 44, B: 62, A: 255}
	if got := maxAmbientRGBA(midnight, ls.MinObjectAmbient()); got != midnight {
		t.Fatalf("expected zero floor to leave midnight %+v untouched, got %+v", midnight, got)
	}
	ls.SetMinObjectAmbient(floor)
	if got := ls.MinObjectAmbient(); got != floor {
		t.Fatalf("expected MinObjectAmbient() == %+v, got %+v", floor, got)
	}
	if got := maxAmbientRGBA(midnight, ls.MinObjectAmbient()); got != floor {
		t.Fatalf("expected midnight lifted to floor %+v, got %+v", floor, got)
	}
	if got := maxAmbientRGBA(daytime, ls.MinObjectAmbient()); got != daytime {
		t.Fatalf("expected daytime %+v untouched by floor %+v, got %+v", daytime, floor, got)
	}
}

func TestCollectHidingCanopiesOrderableIndexAndTieBreakParity(t *testing.T) {
	w := teishoku.NewWorld(32)
	tm := NewTextureManager()
	texID := tm.Add(ebiten.NewImage(40, 60))
	teishoku.AddResource(w.Resources(), tm)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Zoom:       1.0,
		Position:   V(200, 200),
		ViewBounds: NewRectangle(0, 0, 480, 320),
	})

	ls := NewLightingSystem()
	ls.Initialize(w)
	defer ls.Dispose()
	ls.SetYSortedFullCanopyOcclusion(true)

	occB := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](w)
	ordB := teishoku.NewBuilder[OrderableComponent](w)

	makeCanopy := func(x, y float64, ord OrderableComponent) teishoku.Entity {
		tr := NewTransformComponent()
		tr.Position = Point{X: x, Y: y}
		tr.Offset = Point{X: 20, Y: 56}
		return occB.NewEntityWith(
			tr,
			NewSpriteComponent(texID, 40, 60),
			NewCircleOccluder(10.0, WithOccluderCanopy(true)),
			ord,
		)
	}

	// Created before playerEnt -> ID < playerEnt.ID (must NOT carve on exact Y tie).
	tieBeforeEnt := makeCanopy(210, 200, NewOrderableComponent(200))

	playerEnt := occB.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 200}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(texID, 40, 60),
		NewCircleOccluder(8.0, WithOccluderCanopy(true)),
		NewOrderableComponent(200),
	)

	// Created after playerEnt -> ID > playerEnt.ID (MUST carve on exact Y tie).
	tieAfterEnt := makeCanopy(220, 200, NewOrderableComponent(200))

	// Custom OrderableComponent.Index overrides Transform.Position.Y in both directions.
	customFgEnt := makeCanopy(190, 190, NewOrderableComponent(210))
	customBgEnt := makeCanopy(180, 220, NewOrderableComponent(195))

	// AutoSortY resolves fallbackY + YOffset even before OrderedSpriteSystem.Update runs.
	autoFgEnt := makeCanopy(230, 195, NewYOrderableComponent(10))
	autoBgEnt := makeCanopy(240, 205, NewYOrderableComponent(-10))

	ls.collectOccluders(nil)

	if !ls.collectHidingCanopiesInRadiusWithIgnore(V(200, 200), V(200, 200), 200, playerEnt) {
		t.Fatal("expected foreground canopies to be collected")
	}

	got := make(map[teishoku.Entity]bool, len(ls.hidingCanopies))
	for _, hc := range ls.hidingCanopies {
		got[hc.entity] = true
		if hc.alpha != 1.0 {
			t.Fatalf("expected alpha=1.0 for %+v, got %v", hc.entity, hc.alpha)
		}
	}
	want := []teishoku.Entity{tieAfterEnt, customFgEnt, autoFgEnt}
	for _, ent := range want {
		if !got[ent] {
			t.Fatalf("expected entity %+v to be carved, got %+v", ent, ls.hidingCanopies)
		}
	}
	notWant := []teishoku.Entity{tieBeforeEnt, playerEnt, customBgEnt, autoBgEnt}
	for _, ent := range notWant {
		if got[ent] {
			t.Fatalf("expected entity %+v NOT to be carved, got %+v", ent, ls.hidingCanopies)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d carved entities, got %d (%+v)", len(want), len(got), ls.hidingCanopies)
	}

	// Raising playerEnt's custom OrderableComponent.Index above all canopies suppresses carving.
	ordB.Set(playerEnt, NewOrderableComponent(215))
	if ls.collectHidingCanopiesInRadiusWithIgnore(V(200, 200), V(200, 200), 200, playerEnt) {
		t.Fatalf("expected no canopies carved when player OrderableComponent.Index=215, got %+v", ls.hidingCanopies)
	}

	// Restore playerEnt index and verify zero allocations in the hot path.
	ordB.Set(playerEnt, NewOrderableComponent(200))
	if allocs := testing.AllocsPerRun(50, func() {
		_ = ls.collectHidingCanopiesInRadiusWithIgnore(V(200, 200), V(200, 200), 200, playerEnt)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in collectHidingCanopiesInRadiusWithIgnore, got %.1f", allocs)
	}
}

func TestLightingCircleShadowStraightEdgesAndSmoothFalloff(t *testing.T) {
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}
	pointDistToLine := func(px, py, x0, y0, x1, y1 float64) float64 {
		dx, dy := x1-x0, y1-y0
		length := math.Hypot(dx, dy)
		if length <= 1e-9 {
			return math.Hypot(px-x0, py-y0)
		}
		return math.Abs((px-x0)*dy-(py-y0)*dx) / length
	}

	light := NewPointLight2D(360, color.RGBA{R: 255, G: 220, B: 160, A: 255},
		WithLightDaylightVisible(0.7),
		WithLightDaylightShadowStrength(0.5),
	)
	lightPos := V(100, 180)
	occPos := Point{X: 200, Y: 180}

	ls := NewLightingSystem()
	defer ls.Dispose()

	occ := NewCircleOccluder(14.0,
		WithOccluderOpacity(0.92),
		WithOccluderSelfShadowPadding(0.14),
		WithOccluderShadowLength(160.0),
		WithOccluderShadowSoftness(1.6),
	)
	tr := TransformComponent{Position: occPos, Scale: Point{X: 1, Y: 1}}
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &occ)
	ls.buildLightShadows(lightPos, lightPos.Y, &light, V(1, 0), math.Pi, &lm, true, 0.8)

	if len(ls.shadowVerts) != 39 || len(ls.shadowInds) != 174 {
		t.Fatalf("expected 39 verts / 174 inds for finite circle shadow, got %d / %d", len(ls.shadowVerts), len(ls.shadowInds))
	}
	if len(ls.dayShadowVerts) != 39 || len(ls.dayShadowInds) != 174 {
		t.Fatalf("expected 39 verts / 174 inds for finite daylight shadow, got %d / %d", len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}

	// 1. Straight-edge collinearity across inner umbra (U->B1->B2->E), mid-penumbra (M0->M1->M2->ME),
	//    and outer penumbra (F->P1->P2->PE) rails on both left (+p, k=0) and right (-p, k=4) sides.
	v := ls.shadowVerts
	checkCollinear := func(name string, i0, i1, i2, i3 int) {
		t.Helper()
		x0, y0 := float64(v[i0].DstX), float64(v[i0].DstY)
		x3, y3 := float64(v[i3].DstX), float64(v[i3].DstY)
		if d := pointDistToLine(float64(v[i1].DstX), float64(v[i1].DstY), x0, y0, x3, y3); d > 1e-4 {
			t.Fatalf("%s band1 deviates from straight line by %.6f px", name, d)
		}
		if d := pointDistToLine(float64(v[i2].DstX), float64(v[i2].DstY), x0, y0, x3, y3); d > 1e-4 {
			t.Fatalf("%s band2 deviates from straight line by %.6f px", name, d)
		}
	}
	checkCollinear("left umbra rail", 5, 10, 15, 20)
	checkCollinear("right umbra rail", 9, 14, 19, 24)
	checkCollinear("left mid-penumbra rail", 25, 26, 27, 28)
	checkCollinear("right mid-penumbra rail", 32, 33, 34, 35)
	checkCollinear("left outer penumbra rail", 0, 29, 30, 31)
	checkCollinear("right outer penumbra rail", 4, 36, 37, 38)

	// 2. Monotonic lateral penumbra blur falloff with smoothstep convexity (midPen < 0.50 * core) at multiple x slices.
	uCenterX := float64(v[7].DstX)
	eCenterX := float64(v[22].DstX)
	for _, frac := range []float64{0.15, 0.45, 0.72} {
		x := uCenterX + (eCenterX-uCenterX)*frac
		core := sampleMeshAlphaAt(v, ls.shadowInds, x, 180)
		// Interpolate exact left umbra rail, mid-penumbra rail, and outer rail y-coordinates at x.
		interpY := func(iStart, iEnd int) float64 {
			x0, y0 := float64(v[iStart].DstX), float64(v[iStart].DstY)
			x1, y1 := float64(v[iEnd].DstX), float64(v[iEnd].DstY)
			tRay := (x - x0) / (x1 - x0)
			return y0 + (y1-y0)*tRay
		}
		yUmbra := interpY(5, 20)
		yMid := interpY(25, 28)
		yOuter := interpY(0, 31)
		aUmbra := sampleMeshAlphaAt(v, ls.shadowInds, x, yUmbra)
		aMid := sampleMeshAlphaAt(v, ls.shadowInds, x, yMid)
		aOuter := sampleMeshAlphaAt(v, ls.shadowInds, x, yOuter)
		if !(core > 0.05 && aUmbra > aMid && aMid > aOuter && aOuter <= 1e-4) {
			t.Fatalf("frac=%.2f (x=%.1f): expected core/umbra > mid > outer ~= 0, got core=%.4f umbra=%.4f mid=%.4f outer=%.4f",
				frac, x, core, aUmbra, aMid, aOuter)
		}
		if aMid >= 0.50*aUmbra {
			t.Fatalf("frac=%.2f (x=%.1f): expected smoothstep convexity midPen (%.4f) < 0.50*umbra (%.4f)",
				frac, x, aMid, 0.50*aUmbra)
		}
		// Mirror symmetry check at mid-penumbra.
		dyMid := yMid - 180
		aMidNeg := sampleMeshAlphaAt(v, ls.shadowInds, x, 180-dyMid)
		if math.Abs(aMid-aMidNeg) > 1e-4 {
			t.Fatalf("frac=%.2f: asymmetric mid-penumbra +dy=%.5f vs -dy=%.5f", frac, aMid, aMidNeg)
		}
	}

	// 3. Monotonic longitudinal gradient falloff along centerline with smooth concave ease-out.
	ts := []float64{0.05, 0.25, 0.34, 0.55, 0.68, 0.85, 0.95}
	prevA := 2.0
	var a0, a1, a2, aTip float64
	for idx, f := range ts {
		x := uCenterX + (eCenterX-uCenterX)*f
		a := sampleMeshAlphaAt(v, ls.shadowInds, x, 180)
		if a >= prevA {
			t.Fatalf("centerline alpha not strictly decreasing at t=%.2f: %.5f >= %.5f", f, a, prevA)
		}
		prevA = a
		switch idx {
		case 0:
			a0 = a
		case 2:
			a1 = a
		case 4:
			a2 = a
		case 6:
			aTip = a
		}
	}
	slope1 := (a0 - a1) / (0.34 - 0.05)
	slope2 := (a1 - a2) / (0.68 - 0.34)
	slope3 := (a2 - aTip) / (0.95 - 0.68)
	if !(slope1 > slope2 && slope2 > slope3 && aTip > 0 && aTip < 0.08) {
		t.Fatalf("expected smooth concave ease-out longitudinal falloff slopes %.3f > %.3f > %.3f and tip %.4f near 0",
			slope1, slope2, slope3, aTip)
	}

	// 4. Light-radius margin clamping: when dist + shadowLength > lightRadius, finite tip stops strictly inside lightRadius.
	longOcc := NewCircleOccluder(12.0,
		WithOccluderOpacity(0.92),
		WithOccluderShadowLength(500.0),
		WithOccluderShadowSoftness(1.2),
	)
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &tr, &longOcc)
	ls.buildLightShadows(lightPos, lightPos.Y, &light, V(1, 0), math.Pi, &lm, true, 0.8)
	maxTipDist := 0.0
	for k := 20; k <= 24; k++ {
		if d := math.Hypot(float64(ls.shadowVerts[k].DstX)-lightPos.X, float64(ls.shadowVerts[k].DstY)-lightPos.Y); d > maxTipDist {
			maxTipDist = d
		}
	}
	if maxTipDist >= light.Radius {
		t.Fatalf("expected clamped finite shadow tip strictly inside lightRadius (%.1f), got %.2f", light.Radius, maxTipDist)
	}
	maxDayTipDist := 0.0
	for k := 20; k <= 24; k++ {
		if d := math.Hypot(float64(ls.dayShadowVerts[k].DstX)-lightPos.X, float64(ls.dayShadowVerts[k].DstY)-lightPos.Y); d > maxDayTipDist {
			maxDayTipDist = d
		}
	}
	if maxDayTipDist >= light.Radius {
		t.Fatalf("expected clamped daylight shadow tip strictly inside lightRadius (%.1f), got %.2f", light.Radius, maxDayTipDist)
	}

	// 5. Verify 0.00 allocs/run on buildLightShadows across finite circle, infinite circle, chain, and polygon occluders.
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	ls.chainVertsBuf = ls.chainVertsBuf[:0]
	ls.chainRadiiBuf = ls.chainRadiiBuf[:0]
	ls.chainBlocksBuf = ls.chainBlocksBuf[:0]

	finCircle := NewCircleOccluder(14, WithOccluderShadowLength(140), WithOccluderShadowSoftness(1.5))
	infCircle := NewCircleOccluder(12, WithOccluderShadowLength(0), WithOccluderShadowSoftness(1.5))
	polyOcc := NewBoxOccluder(26, 26, WithOccluderShadowLength(150), WithOccluderShadowSoftness(1.4))
	chainOcc := NewChainOccluder(
		[]Vector{{X: 210, Y: 120}, {X: 235, Y: 150}, {X: 255, Y: 185}},
		8.0,
		WithOccluderChainRadii([]float64{8, 7, 5}),
		WithOccluderShadowLength(130),
		WithOccluderShadowSoftness(1.3),
	)
	trFin := TransformComponent{Position: Point{X: 190, Y: 180}, Scale: Point{X: 1, Y: 1}}
	trInf := TransformComponent{Position: Point{X: 190, Y: 250}, Scale: Point{X: 1, Y: 1}}
	trPoly := TransformComponent{Position: Point{X: 185, Y: 110}, Scale: Point{X: 1, Y: 1}}
	trChain := TransformComponent{Position: Point{X: 0, Y: 0}, Scale: Point{X: 1, Y: 1}}
	ls.appendCollectedOccluder(teishoku.Entity{}, &trFin, &finCircle)
	ls.appendCollectedOccluder(teishoku.Entity{}, &trInf, &infCircle)
	ls.appendCollectedOccluder(teishoku.Entity{}, &trPoly, &polyOcc)
	ls.appendCollectedOccluder(teishoku.Entity{}, &trChain, &chainOcc)

	// Warm up slice capacities once.
	ls.buildLightShadows(lightPos, lightPos.Y, &light, V(1, 0), math.Pi, &lm, true, 0.8)
	allocs := testing.AllocsPerRun(50, func() {
		ls.buildLightShadows(lightPos, lightPos.Y, &light, V(1, 0), math.Pi, &lm, true, 0.8)
	})
	if allocs != 0 {
		t.Fatalf("expected 0.00 allocs/run in buildLightShadows (mixed finite/infinite/chain/polygon), got %.2f", allocs)
	}

	// 6. Verify SelfShadowPadding == 0 keeps the convex root cap tucked inside the occluder base
	//    with zero bright concave gap and no outer feather vertex protruding past 0.85*r toward the light.
	for _, tc := range []struct {
		name      string
		radius    float64
		soft      float64
		shadowLen float64
		dist      float64
	}{
		{name: "BoulderFinite", radius: 17.5, soft: 1.95, shadowLen: 160.0, dist: 120.0},
		{name: "BoulderInfinite", radius: 17.5, soft: 1.95, shadowLen: 0.0, dist: 120.0},
		{name: "HighSoftFinite", radius: 17.5, soft: 4.0, shadowLen: 160.0, dist: 120.0},
		{name: "SmallPropFinite", radius: 8.0, soft: 2.0, shadowLen: 90.0, dist: 80.0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capBulge, rootFeather, _ := circleShadowRootMetrics(tc.radius, tc.soft, tc.dist, 0.0, tc.shadowLen, tc.shadowLen > 0)
			if capBulge+rootFeather > 0.85*tc.radius {
				t.Fatalf("capBulge (%.3f) + rootFeather (%.3f) = %.3f exceeds 0.85*r (%.3f)",
					capBulge, rootFeather, capBulge+rootFeather, 0.85*tc.radius)
			}

			tcPos := Point{X: lightPos.X + tc.dist, Y: lightPos.Y}
			tcOcc := NewCircleOccluder(tc.radius,
				WithOccluderOpacity(0.92),
				WithOccluderSelfShadowPadding(0.0),
				WithOccluderShadowLength(tc.shadowLen),
				WithOccluderShadowSoftness(tc.soft),
			)
			tcTr := TransformComponent{Position: tcPos, Scale: Point{X: 1, Y: 1}}
			ls.occludersBuf = ls.occludersBuf[:0]
			ls.appendCollectedOccluder(teishoku.Entity{}, &tcTr, &tcOcc)
			ls.buildLightShadows(lightPos, lightPos.Y, &light, V(1, 0), math.Pi, &lm, false, 0.0)

			maxAllowed := 0.85 * tc.radius
			for k := 0; k < circleShadowArcSteps+1; k++ {
				protrusion := tcPos.X - float64(ls.shadowVerts[k].DstX)
				if protrusion > maxAllowed {
					t.Fatalf("root feather vertex F[%d] protrudes %.3f px toward light (> 0.85*r = %.3f px)",
						k, protrusion, maxAllowed)
				}
				umbraForward := tcPos.X - float64(ls.shadowVerts[circleShadowArcSteps+1+k].DstX)
				if umbraForward < -1e-4 {
					t.Fatalf("umbra root vertex U[%d] recessed %.3f px behind center (concave gap)", k, -umbraForward)
				}
			}
			centerUmbraForward := tcPos.X - float64(ls.shadowVerts[circleShadowArcSteps+1+circleShadowArcSteps/2].DstX)
			if centerUmbraForward <= 0.1*tc.radius {
				t.Fatalf("expected convex umbra cap behind center (> %.3f px), got %.3f px", 0.1*tc.radius, centerUmbraForward)
			}
		})
	}
}

func TestEntityLuminousSplitOcclusionAndZeroAllocs(t *testing.T) {
	// 1. Lifecycle contract (works headlessly in parent process).
	w := teishoku.NewWorld(32)
	entBldr := teishoku.NewBuilder[TransformComponent](w)
	entA := entBldr.NewEntityWith(TransformComponent{})
	entB := entBldr.NewEntityWith(TransformComponent{})
	entC := entBldr.NewEntityWith(TransformComponent{})
	ls := NewLightingSystem(WithLightingDownsample(1.0), WithLightingSyncAmbient(true), WithLightingBloomStrength(0.0))
	if ls.HasEntityLuminousDrawers() {
		t.Fatal("expected HasEntityLuminousDrawers() == false when empty")
	}
	calls := 0
	ls.SetEntityLuminousDrawer(entA, func(_ *teishoku.World, _ *BatchRenderer) { calls = 1 })
	ls.SetEntityLuminousDrawer(entB, func(_ *teishoku.World, _ *BatchRenderer) { calls = 2 })
	if len(ls.entityLuminous) != 2 {
		t.Fatalf("expected 2 drawers registered, got %d", len(ls.entityLuminous))
	}
	// Not active until split-layer rendering begins.
	if ls.HasEntityLuminousDrawers() {
		t.Fatal("expected HasEntityLuminousDrawers() == false when splitActive == false")
	}
	// Updating in-place must not duplicate entry.
	ls.SetEntityLuminousDrawer(entA, func(_ *teishoku.World, _ *BatchRenderer) { calls = 10 })
	if len(ls.entityLuminous) != 2 {
		t.Fatalf("expected in-place update to keep length 2, got %d", len(ls.entityLuminous))
	}
	// Passing nil removes entry cleanly and zeroes trailing ref.
	ls.SetEntityLuminousDrawer(entA, nil)
	if len(ls.entityLuminous) != 1 || ls.entityLuminous[0].entity != entB {
		t.Fatalf("expected only entB after nil removal, got len=%d", len(ls.entityLuminous))
	}
	if ls.entityLuminous[:cap(ls.entityLuminous)][1].draw != nil {
		t.Fatal("expected trailing draw ref to be nil'd on removal")
	}
	// Removing missing entity is a safe no-op.
	ls.RemoveEntityLuminousDrawer(entC)
	if len(ls.entityLuminous) != 1 {
		t.Fatalf("expected removing missing entity to keep length 1, got %d", len(ls.entityLuminous))
	}
	ls.ClearEntityLuminousDrawers()
	if len(ls.entityLuminous) != 0 || ls.entityLuminous[:cap(ls.entityLuminous)][0].draw != nil {
		t.Fatal("expected ClearEntityLuminousDrawers to empty slice and nil refs")
	}
	ls.SetEntityLuminousDrawer(entA, func(_ *teishoku.World, _ *BatchRenderer) { calls = 3 })
	ls.Dispose()
	if len(ls.entityLuminous) != 0 {
		t.Fatalf("expected Dispose() to clear entity luminous drawers, got %d", len(ls.entityLuminous))
	}
	_ = calls

	// 2. Contract & zero-alloc checks without needing live RunGame.
	{
		const sw, sh = 240, 200
		cw := teishoku.NewWorld(32)
		tm := NewTextureManager(WithAtlas(false))
		solid := ebiten.NewImage(64, 64)
		defer solid.Deallocate()
		solid.Fill(color.RGBA{R: 160, G: 160, B: 160, A: 255})
		texID := tm.Add(solid)
		teishoku.AddResource(cw.Resources(), tm)
		teishoku.AddResource(cw.Resources(), &ActiveCamera{
			HasCamera:  true,
			Zoom:       1.0,
			Position:   V(120, 100),
			ViewBounds: NewRectangle(0, 0, sw, sh),
		})
		amb := EnsureAmbientLight(cw)
		amb.Active = true
		amb.Color = color.RGBA{R: 128, G: 128, B: 128, A: 255}
		amb.DaylightFactor = 0.0

		spB := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](cw)
		bgEnt := spB.NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 50}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 30, Y: 20}, Z: 1},
			NewSpriteComponent(texID, 60, 80),
			OrderableComponent{AutoSortY: true},
		)
		midEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](cw).NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 12, Y: 20}, Z: 1},
			NewSpriteComponent(texID, 24, 32),
			NewCircleOccluder(7.0, WithOccluderOpacity(0.95)),
			OrderableComponent{AutoSortY: true},
		)
		spB.NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 140}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 30, Y: 40}, Z: 1},
			NewSpriteComponent(texID, 60, 48),
			OrderableComponent{AutoSortY: true},
		)
		teishoku.NewBuilder2[TransformComponent, Light2DComponent](cw).NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}, Z: 1},
			NewSpotLight2D(160, 120.0*math.Pi/180.0, color.RGBA{R: 255, G: 255, B: 255, A: 255},
				WithLightDirection(math.Pi*0.5),
				WithLightOffset(V(0, -18)),
				WithLightSoftEdge(0.25),
				WithLightIntensity(1.2),
				WithLightCastShadows(true),
				WithLightIgnoreEntity(midEnt),
			),
		)

		cls := NewLightingSystem(WithLightingDownsample(1.0), WithLightingSyncAmbient(true), WithLightingBloomStrength(0.0))
		cls.Initialize(cw)
		defer cls.Dispose()
		ordSys := NewOrderedSpriteSystem()
		ordSys.SetLightingSystem(cls)
		ordSys.Initialize(cw)
		ordSys.Update(cw, 1.0/60.0)

		screen := ebiten.NewImage(sw, sh)
		defer screen.Deallocate()
		rdr := NewBatchRenderer()
		luminousCalls := 0
		bgDrawer := func(_ *teishoku.World, _ *BatchRenderer) {
			luminousCalls++
		}
		midDrawer := func(_ *teishoku.World, r *BatchRenderer) {
			luminousCalls++
			r.AddQuadWithBlend(V(100, 100), V(20, 20), V(0, 0), V(1, 1), 0, solid, color.RGBA{R: 255, G: 255, B: 255, A: 255}, ebiten.BlendLighter, 0, 0, 64, 64, 40, 40)
		}

		// Background luminous drawer must NOT consume casterSplitDone before midEnt.
		cls.SetEntityLuminousDrawer(bgEnt, bgDrawer)
		cls.SetEntityLuminousDrawer(midEnt, midDrawer)
		cls.Update(cw, 1.0/60.0)
		rdr.Begin(screen)
		cls.DrawGround(cw, rdr)
		if !cls.HasEntityLuminousDrawers() {
			t.Fatal("expected HasEntityLuminousDrawers() == true during split-layer draw")
		}
		if gotEnt, active := cls.ActiveCasterSplit(); !active || gotEnt != midEnt {
			t.Fatalf("expected ActiveCasterSplit() == (%+v, true), got (%+v, %v)", midEnt, gotEnt, active)
		}
		ordSys.Draw(cw, rdr)
		if luminousCalls != 2 {
			t.Fatalf("expected 2 luminous callbacks invoked, got %d", luminousCalls)
		}
		if !cls.casterSplitDone {
			t.Fatal("expected combined luminous+caster flush to set casterSplitDone == true")
		}
		cls.DrawObjects(cw, rdr)
		rdr.Flush()

		// Verify 0 extra allocations in katsu2d on lookup miss, in-place update, and combined flush.
		cls.RemoveEntityLuminousDrawer(bgEnt)
		noSplitEnt := spB.NewEntityWith(
			TransformComponent{Position: Point{X: 20, Y: 20}, Scale: Point{X: 1, Y: 1}},
			NewSpriteComponent(texID, 4, 4),
			OrderableComponent{AutoSortY: true},
		)
		noopDrawer := func(_ *teishoku.World, _ *BatchRenderer) {}
		if allocs := testing.AllocsPerRun(50, func() {
			_ = cls.HasEntityLuminousDrawers()
			cls.SetEntityLuminousDrawer(midEnt, noopDrawer)
			_ = cls.FlushEntityLuminousSplit(cw, noSplitEnt, rdr)
		}); allocs != 0 {
			t.Fatalf("expected 0.00 allocs/run in HasEntityLuminousDrawers/Set(in-place)/Flush(miss), got %.2f", allocs)
		}

		cls.Update(cw, 1.0/60.0)
		rdr.Begin(screen)
		cls.DrawGround(cw, rdr)
		ordSys.Draw(cw, rdr)
		cls.DrawObjects(cw, rdr)
		rdr.Flush()

		// Baseline: caster-split path without luminous drawer (measures Ebitengine's internal DrawTriangles/Clear command queue allocs).
		cls.RemoveEntityLuminousDrawer(midEnt)
		casterOnlyAllocs := testing.AllocsPerRun(50, func() {
			rdr.Begin(screen)
			cls.splitActive = true
			cls.savedScreen = screen
			cls.savedScreenBounds = screen.Bounds()
			cls.hasCasterSplit = true
			cls.casterSplitEnt = midEnt
			cls.casterSplitDone = false
			ordSys.Draw(cw, rdr)
			cls.DrawObjects(cw, rdr)
			rdr.Flush()
		})

		// Combined caster + luminous split with no-op drawer must add 0.00 allocs over caster-split alone.
		cls.SetEntityLuminousDrawer(midEnt, noopDrawer)
		luminousNoopAllocs := testing.AllocsPerRun(50, func() {
			rdr.Begin(screen)
			cls.splitActive = true
			cls.savedScreen = screen
			cls.savedScreenBounds = screen.Bounds()
			cls.hasCasterSplit = true
			cls.casterSplitEnt = midEnt
			cls.casterSplitDone = false
			ordSys.Draw(cw, rdr)
			cls.DrawObjects(cw, rdr)
			rdr.Flush()
		})
		if delta := luminousNoopAllocs - casterOnlyAllocs; delta != 0 {
			t.Fatalf("expected 0.00 extra allocs/run for combined FlushEntityLuminousSplit over FlushCasterSplit, got %.2f (lum=%.2f base=%.2f)", delta, luminousNoopAllocs, casterOnlyAllocs)
		}

		// Single quad flush baseline vs active luminous quad drawer must also add 0.00 allocs.
		quadFlushAllocs := testing.AllocsPerRun(50, func() {
			rdr.Begin(screen)
			rdr.AddQuadWithBlend(V(100, 100), V(20, 20), V(0, 0), V(1, 1), 0, solid, color.RGBA{R: 255, G: 255, B: 255, A: 255}, ebiten.BlendLighter, 0, 0, 64, 64, 40, 40)
			rdr.Flush()
		})
		cls.SetEntityLuminousDrawer(midEnt, midDrawer)
		luminousQuadAllocs := testing.AllocsPerRun(50, func() {
			rdr.Begin(screen)
			cls.splitActive = true
			cls.savedScreen = screen
			cls.savedScreenBounds = screen.Bounds()
			cls.hasCasterSplit = true
			cls.casterSplitEnt = midEnt
			cls.casterSplitDone = false
			ordSys.Draw(cw, rdr)
			cls.DrawObjects(cw, rdr)
			rdr.Flush()
		})
		if delta := luminousQuadAllocs - (casterOnlyAllocs + quadFlushAllocs); delta != 0 {
			t.Fatalf("expected 0.00 extra allocs/run for luminous quad drawer, got %.2f (lum=%.2f base=%.2f quad=%.2f)", delta, luminousQuadAllocs, casterOnlyAllocs, quadFlushAllocs)
		}
	}

	if os.Getenv("CI") != "" || (runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "") {
		t.Skip("skipping live ebiten.RunGame GPU pixel-readback probe in headless CI")
	}
	const subEnv = "KATSU2D_LUMINOUS_SPLIT_GPU_CHILD"
	if os.Getenv(subEnv) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatalf("os.Executable: %v", err)
		}
		cmd := exec.Command(exe, "-test.v", "-test.run=^TestEntityLuminousSplitOcclusionAndZeroAllocs$")
		cmd.Env = append(os.Environ(), subEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("GPU subprocess failed: %v\n%s", err, out)
		}
		return
	}

	absDiffU8 := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	maxRGBDiff := func(a, b color.RGBA) int {
		d := absDiffU8(a.R, b.R)
		if dg := absDiffU8(a.G, b.G); dg > d {
			d = dg
		}
		if db := absDiffU8(a.B, b.B); db > d {
			d = db
		}
		return d
	}
	pxAt := func(buf []byte, w, x, y int) color.RGBA {
		i := (y*w + x) * 4
		return color.RGBA{R: buf[i], G: buf[i+1], B: buf[i+2], A: buf[i+3]}
	}

	runner := &casterSplitGPURunner{
		probe: func(screen *ebiten.Image) {
			const sw, sh = 480, 270
			gw := teishoku.NewWorld(64)
			tm := NewTextureManager(WithAtlas(false))

			bgImg := ebiten.NewImage(64, 64)
			defer bgImg.Deallocate()
			bgImg.Fill(color.RGBA{R: 90, G: 90, B: 90, A: 255})
			bgTexID := tm.Add(bgImg)

			playerImg := ebiten.NewImage(64, 64)
			defer playerImg.Deallocate()
			playerImg.Fill(color.RGBA{R: 110, G: 110, B: 110, A: 255})
			playerTexID := tm.Add(playerImg)

			fgImg := ebiten.NewImage(64, 64)
			defer fgImg.Deallocate()
			fgImg.Fill(color.RGBA{R: 180, G: 80, B: 80, A: 255})
			fgTexID := tm.Add(fgImg)

			whiteImg := ebiten.NewImage(16, 16)
			defer whiteImg.Deallocate()
			whiteImg.Fill(color.RGBA{R: 255, G: 255, B: 255, A: 255})

			teishoku.AddResource(gw.Resources(), tm)
			teishoku.AddResource(gw.Resources(), &ActiveCamera{
				HasCamera:  true,
				Zoom:       1.0,
				Position:   V(240, 135),
				ViewBounds: NewRectangle(0, 0, sw, sh),
			})
			amb := EnsureAmbientLight(gw)
			amb.Active = true
			amb.Color = color.RGBA{R: 180, G: 180, B: 180, A: 255}
			amb.DaylightFactor = 0.0

			spB := teishoku.NewBuilder3[TransformComponent, SpriteComponent, OrderableComponent](gw)
			// 1. Background entity at y = 50 covering X=[60..140], Y=[30..130].
			spB.NewEntityWith(
				TransformComponent{Position: Point{X: 100, Y: 50}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 40, Y: 20}, Z: 1},
				NewSpriteComponent(bgTexID, 80, 100),
				OrderableComponent{AutoSortY: true},
			)
			// 2. Player/caster entity at y = 100 covering X=[88..112], Y=[80..112].
			playerEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, LightOccluderComponent, OrderableComponent](gw).NewEntityWith(
				TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 12, Y: 20}, Z: 1},
				NewSpriteComponent(playerTexID, 24, 32),
				NewCircleOccluder(7.0, WithOccluderOpacity(0.95)),
				OrderableComponent{AutoSortY: true},
			)
			// 3. Opaque foreground occluder at y = 140 overlapping lower luminous rect: X=[60..140], Y=[100..150].
			spB.NewEntityWith(
				TransformComponent{Position: Point{X: 100, Y: 140}, Scale: Point{X: 1, Y: 1}, Offset: Point{X: 40, Y: 40}, Z: 1},
				NewSpriteComponent(fgTexID, 80, 50),
				OrderableComponent{AutoSortY: true},
			)

			gls := NewLightingSystem(WithLightingDownsample(1.0), WithLightingSyncAmbient(true), WithLightingBloomStrength(0.0))
			gls.Initialize(gw)
			defer gls.Dispose()

			ordSys := NewOrderedSpriteSystem()
			ordSys.SetLightingSystem(gls)
			ordSys.Initialize(gw)
			ordSys.Update(gw, 1.0/60.0)

			rdr := NewBatchRenderer()
			baseBuf := make([]byte, sw*sh*4)
			lumBuf := make([]byte, sw*sh*4)

			luminousDrawer := func(_ *teishoku.World, r *BatchRenderer) {
				// Covers X=[80..120], Y=[80..120], overlapping both unblocked player (y=92) and foreground occluder (y=108).
				r.AddQuadWithBlend(
					V(100, 100), V(20, 20), V(0, 0), V(1, 1), 0,
					whiteImg, color.RGBA{R: 255, G: 255, B: 255, A: 255}, ebiten.BlendLighter,
					0, 0, 16, 16, 40, 40,
				)
			}

			renderFrame := func(dst []byte) {
				screen.Fill(color.RGBA{R: 40, G: 40, B: 40, A: 255})
				gls.Update(gw, 1.0/60.0)
				rdr.Begin(screen)
				gls.GroundPass().Draw(gw, rdr)
				ordSys.Draw(gw, rdr)
				gls.ObjectPass().Draw(gw, rdr)
				rdr.Flush()
				screen.ReadPixels(dst)
			}

			checkOcclusion := func(label string, expectCasterSplit bool) {
				gls.ClearEntityLuminousDrawers()
				renderFrame(baseBuf)

				gls.SetEntityLuminousDrawer(playerEnt, luminousDrawer)
				gls.Update(gw, 1.0/60.0)
				rdr.Begin(screen)
				gls.GroundPass().Draw(gw, rdr)
				if _, active := gls.ActiveCasterSplit(); active != expectCasterSplit {
					t.Fatalf("%s: expected ActiveCasterSplit active=%v, got %v", label, expectCasterSplit, active)
				}
				ordSys.Draw(gw, rdr)
				if expectCasterSplit && !gls.casterSplitDone {
					t.Fatalf("%s: expected casterSplitDone == true after combined flush", label)
				}
				gls.ObjectPass().Draw(gw, rdr)
				rdr.Flush()
				screen.ReadPixels(lumBuf)

				// Unblocked player pixel at (100, 92): luminous overlay must brighten it dramatically.
				basePlayer := pxAt(baseBuf, sw, 100, 92)
				lumPlayer := pxAt(lumBuf, sw, 100, 92)
				if int(lumPlayer.R)-int(basePlayer.R) < 100 || lumPlayer.R < 230 || lumPlayer.G < 230 || lumPlayer.B < 230 {
					t.Fatalf("%s: expected bright luminous overlay on unblocked player (100,92): base=%+v lum=%+v", label, basePlayer, lumPlayer)
				}

				// Occluded foreground pixel at (100, 108): foreground sprite must completely occlude the luminous overlay.
				baseFg := pxAt(baseBuf, sw, 100, 108)
				lumFg := pxAt(lumBuf, sw, 100, 108)
				if d := maxRGBDiff(baseFg, lumFg); d > 1 {
					t.Fatalf("%s: foreground occluder (100,108) leaked luminous overlay: base=%+v lum=%+v diff=%d", label, baseFg, lumFg, d)
				}
				// Sanity check foreground sprite color is red-dominant (not bleached white).
				if lumFg.R <= lumFg.G+40 || lumFg.R <= lumFg.B+40 {
					t.Fatalf("%s: expected red-dominant foreground occluder at (100,108), got %+v", label, lumFg)
				}
			}

			// Case A: no spotlight carve (hasCasterSplit == false).
			checkOcclusion("NoCasterSplit", false)

			// Case B: spotlight active targeting playerEnt (hasCasterSplit == true, combined single flush).
			teishoku.NewBuilder2[TransformComponent, Light2DComponent](gw).NewEntityWith(
				TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}, Z: 1},
				NewSpotLight2D(200, 120.0*math.Pi/180.0, color.RGBA{R: 255, G: 255, B: 255, A: 255},
					WithLightDirection(math.Pi*0.5),
					WithLightOffset(V(0, -24)),
					WithLightSoftEdge(0.25),
					WithLightIntensity(1.2),
					WithLightCastShadows(true),
					WithLightIgnoreEntity(playerEnt),
				),
			)
			// External occluder off to the right so spotlight takes the shadowed caster-split path.
			teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](gw).NewEntityWith(
				TransformComponent{Position: Point{X: 180, Y: 150}, Scale: Point{X: 1, Y: 1}},
				NewCircleOccluder(8.0, WithOccluderOpacity(0.95)),
			)
			checkOcclusion("WithCasterSplit", true)
		},
	}

	ebiten.SetWindowSize(480, 270)
	ebiten.SetWindowTitle("EntityLuminousSplit GPU Probe")
	if err := ebiten.RunGame(runner); err != nil && err != ebiten.Termination {
		t.Fatalf("ebiten.RunGame: %v", err)
	}
}

func TestPolygonOccluderInteriorLightFallbackAndZeroAllocs(t *testing.T) {
	ls := NewLightingSystem()
	lm := lightmapTransform{
		va: 1, vd: 1,
		scaleX: 1, scaleY: 1,
		radiusScale: 1,
		lw:          800,
		lh:          600,
	}

	assertVertsEqual := func(t *testing.T, label string, got, want []ebiten.Vertex) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: vertex count mismatch got=%d want=%d", label, len(got), len(want))
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: vert[%d] mismatch got=%+v want=%+v", label, i, got[i], want[i])
			}
		}
	}

	tentBoxCW := NewBoxOccluder(80, 40, WithOccluderOpacity(0.92), WithOccluderShadowSoftness(1.0))
	tentPolyCCW := NewPolygonOccluder([]Vector{
		{X: -40, Y: 20},
		{X: 40, Y: 20},
		{X: 40, Y: -20},
		{X: -40, Y: -20},
	}, WithOccluderOpacity(0.92), WithOccluderShadowSoftness(1.0))
	tentATr := TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}}

	for _, winding := range []struct {
		name string
		occ  LightOccluderComponent
	}{
		{name: "CW", occ: tentBoxCW},
		{name: "CCW", occ: tentPolyCCW},
	} {
		t.Run(winding.name, func(t *testing.T) {
			ls.occludersBuf = ls.occludersBuf[:0]
			ls.polyVertsBuf = ls.polyVertsBuf[:0]
			ls.appendCollectedOccluder(teishoku.Entity{}, &tentATr, &winding.occ)
			occ := &ls.occludersBuf[0]
			verts := ls.polyVertsBuf[occ.polyStart : occ.polyStart+occ.polyCount]

			if !isPointInsidePolygonOccluder(verts, occ.area2, V(100, 108)) {
				t.Fatal("expected (100,108) to be strictly inside Tent A polygon")
			}
			if isPointInsidePolygonOccluder(verts, occ.area2, V(100, 120)) {
				t.Fatal("expected boundary point (100,120) not to count as strictly inside")
			}
			if isPointInsidePolygonOccluder(verts, occ.area2, V(100, 128)) {
				t.Fatal("expected (100,128) to be outside Tent A polygon")
			}

			// 1. Non-YSorted light strictly inside convex polygon -> 0 shadow triangles (no inverted self-shadow).
			insidePt := NewPointLight2D(260, color.RGBA{R: 255, G: 230, B: 190, A: 255},
				WithLightDaylightVisible(0.8),
				WithLightDaylightShadowStrength(0.6),
			)
			ls.buildLightShadows(V(100, 100), 128, &insidePt, V(1, 0), math.Pi, &lm, true, 1.0)
			if len(ls.shadowInds) != 0 || len(ls.objShadowInds) != 0 || len(ls.dayShadowInds) != 0 {
				t.Fatalf("expected 0 shadows for non-YSorted interior light, got ground=%d obj=%d day=%d",
					len(ls.shadowInds), len(ls.objShadowInds), len(ls.dayShadowInds))
			}

			// Direct appendPolygonShadows check for both non-YSorted interior and YSorted with anchor also inside.
			ls.shadowVerts = ls.shadowVerts[:0]
			ls.shadowInds = ls.shadowInds[:0]
			ls.appendPolygonShadows(&ls.shadowVerts, &ls.shadowInds, occ, V(100, 100), false, 128, 260, 400, &lm, false, V(1, 0), -1, 0, false, 0)
			if len(ls.shadowInds) != 0 {
				t.Fatalf("expected appendPolygonShadows to emit 0 inds for non-YSorted interior light, got %d", len(ls.shadowInds))
			}
			ls.appendPolygonShadows(&ls.shadowVerts, &ls.shadowInds, occ, V(100, 100), true, 110, 260, 400, &lm, false, V(1, 0), -1, 0, false, 0)
			if len(ls.shadowInds) != 0 {
				t.Fatalf("expected appendPolygonShadows to emit 0 inds when YSorted anchor is also inside, got %d", len(ls.shadowInds))
			}

			// 2. YSorted light whose elevated hand lightPos=(100,108) is inside Tent A while anchorY=128 is South of Tent A.
			southSpot := NewSpotLight2D(280, math.Pi*0.5, color.RGBA{R: 255, G: 245, B: 215, A: 255},
				WithLightDirection(math.Pi*0.5),
				WithLightYSorted(true),
				WithLightDaylightVisible(0.8),
				WithLightDaylightShadowStrength(0.6),
			)
			ls.buildLightShadows(V(100, 108), 128, &southSpot, V(0, 1), math.Pi*0.25, &lm, true, 1.0)
			for i, v := range ls.shadowVerts {
				if v.DstY > 120.01 {
					t.Fatalf("aiming South: Tent A leaked shadow South at vert[%d]=(%.2f,%.2f)", i, v.DstX, v.DstY)
				}
			}
			for _, pt := range []Vector{{100, 130}, {100, 160}, {75, 145}, {125, 145}, {65, 125}, {135, 125}} {
				if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, pt.X, pt.Y); a != 0 {
					t.Fatalf("aiming South: expected 0 shadow at (%.0f,%.0f), got %.3f", pt.X, pt.Y, a)
				}
			}

			// Aiming North into Tent A: rear walls cast shadow North behind Tent A, 0 leak South.
			northSpot := NewSpotLight2D(280, math.Pi*0.5, color.RGBA{R: 255, G: 245, B: 215, A: 255},
				WithLightDirection(-math.Pi*0.5),
				WithLightYSorted(true),
				WithLightDaylightVisible(0.8),
				WithLightDaylightShadowStrength(0.6),
			)
			ls.buildLightShadows(V(100, 108), 128, &northSpot, V(0, -1), math.Pi*0.25, &lm, true, 1.0)
			if len(ls.shadowInds) == 0 {
				t.Fatal("aiming North: expected Tent A to cast shadow North")
			}
			if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 100, 60); a < 0.85 {
				t.Fatalf("aiming North: expected strong shadow behind Tent A at (100,60), got %.3f", a)
			}
			if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 100, 150); a != 0 {
				t.Fatalf("aiming North: expected 0 shadow South of Tent A at (100,150), got %.3f", a)
			}

			// Sandwiched between Tent A (behind) and Rock B (in front at Y=[165..195]), aiming South.
			rockB := NewBoxOccluder(40, 30, WithOccluderOpacity(0.95), WithOccluderShadowSoftness(1.0))
			rockBTr := TransformComponent{Position: Point{X: 100, Y: 180}, Scale: Point{X: 1, Y: 1}}
			ls.appendCollectedOccluder(teishoku.Entity{}, &rockBTr, &rockB)
			ls.buildLightShadows(V(100, 108), 128, &southSpot, V(0, 1), math.Pi*0.25, &lm, true, 1.0)
			if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 100, 140); a != 0 {
				t.Fatalf("sandwiched: expected Tent A to cast 0 shadow South at (100,140), got %.3f", a)
			}
			if a := sampleMeshAlphaAt(ls.shadowVerts, ls.shadowInds, 100, 220); a < 0.85 {
				t.Fatalf("sandwiched: expected Rock B to cast full shadow South at (100,220), got %.3f", a)
			}
		})
	}

	// 3. YSorted light strictly OUTSIDE polygon: geometry must match non-YSorted lightPos identically.
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &tentATr, &tentBoxCW) // [60..140] x [80..120]
	for _, tc := range []struct {
		name    string
		pos     Vector
		anchorY float64
		dir     Vector
		ang     float64
	}{
		{name: "BehindAimSouth", pos: V(100, 60), anchorY: 75, dir: V(0, 1), ang: math.Pi * 0.5},
		{name: "InFrontAimNorth", pos: V(100, 128), anchorY: 148, dir: V(0, -1), ang: -math.Pi * 0.5},
		{name: "WestAimEast", pos: V(40, 100), anchorY: 120, dir: V(1, 0), ang: 0},
	} {
		t.Run("OutsideIdentical/"+tc.name, func(t *testing.T) {
			ref := NewSpotLight2D(280, math.Pi*0.6, color.RGBA{R: 255, G: 245, B: 215, A: 255},
				WithLightDirection(tc.ang),
				WithLightYSorted(false),
				WithLightDaylightVisible(0.8),
				WithLightDaylightShadowStrength(0.6),
			)
			ls.buildLightShadows(tc.pos, tc.anchorY, &ref, tc.dir, math.Pi*0.3, &lm, true, 1.0)
			wantVerts := append([]ebiten.Vertex(nil), ls.shadowVerts...)
			wantDay := append([]ebiten.Vertex(nil), ls.dayShadowVerts...)

			ySorted := ref
			ySorted.YSorted = true
			ls.buildLightShadows(tc.pos, tc.anchorY, &ySorted, tc.dir, math.Pi*0.3, &lm, true, 1.0)
			assertVertsEqual(t, "shadowVerts", ls.shadowVerts, wantVerts)
			assertVertsEqual(t, "dayShadowVerts", ls.dayShadowVerts, wantDay)
		})
	}

	// 4. PointLightShadowFactor consistency with ground lightmap.
	t.Run("PointLightShadowFactor", func(t *testing.T) {
		w := teishoku.NewWorld(32)
		cam := &ActiveCamera{
			HasCamera:  true,
			Zoom:       1.0,
			Position:   V(200, 150),
			ViewBounds: NewRectangle(0, 0, 480, 300),
		}
		teishoku.AddResource(w.Resources(), cam)
		amb := EnsureAmbientLight(w)
		amb.Active = true
		amb.Color = color.RGBA{R: 16, G: 22, B: 38, A: 255}
		amb.DaylightFactor = 0.0

		occB := teishoku.NewBuilder2[TransformComponent, LightOccluderComponent](w)
		// Tent A at [60..140] x [80..120].
		occB.NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
			NewBoxOccluder(80, 40, WithOccluderOpacity(0.95)),
		)
		// Tent B at [260..340] x [120..160].
		occB.NewEntityWith(
			TransformComponent{Position: Point{X: 300, Y: 140}, Scale: Point{X: 1, Y: 1}},
			NewBoxOccluder(80, 40, WithOccluderOpacity(0.95)),
		)

		// Explorer A standing in front of Tent A at feet Y=128, hand light at (100,108) inside Tent A.
		expA := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 128}, Scale: Point{X: 1, Y: 1}},
		)
		lb := teishoku.NewBuilder2[TransformComponent, Light2DComponent](w)
		_, lightA := lb.Get(lb.NewEntityWith(
			TransformComponent{Position: Point{X: 100, Y: 128}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(240, math.Pi, color.RGBA{R: 255, G: 245, B: 215, A: 255},
				WithLightOffset(V(0, -20)),
				WithLightDirection(math.Pi*0.5),
				WithLightYSorted(true),
				WithLightCastShadows(true),
				WithLightIgnoreEntity(expA),
			),
		))

		sys := NewLightingSystem(WithLightingDownsample(0.5), WithLightingSyncAmbient(true))
		sys.Initialize(w)
		defer sys.Dispose()

		// South of Tent A: Explorer A stands in front -> unshadowed (~1.0).
		sys.lightFrameValid = false
		if f := sys.PointLightShadowFactor(w, teishoku.Entity{}, 100, 155); f < 0.99 {
			t.Fatalf("expected South of Tent A to be unshadowed (~1.0), got %.3f", f)
		}

		// Aiming North from same stance inside Tent A: North of Tent A is shadowed.
		lightA.Direction = -math.Pi * 0.5
		sys.lightFrameValid = false
		if f := sys.PointLightShadowFactor(w, teishoku.Entity{}, 100, 50); f >= 0.35 {
			t.Fatalf("expected North of Tent A to be shadowed (< 0.35), got %.3f", f)
		}

		// Non-YSorted light strictly inside Tent A skips self-shadow (unshadowed in all directions).
		lightA.YSorted = false
		sys.lightFrameValid = false
		if f := sys.PointLightShadowFactor(w, teishoku.Entity{}, 100, 50); f < 0.99 {
			t.Fatalf("expected non-YSorted interior light not to self-shadow North, got %.3f", f)
		}

		// Explorer B standing strictly OUTSIDE behind Tent B at (300,100), aiming South -> behind Tent B shadowed.
		lightA.Enabled = false
		expB := teishoku.NewBuilder[TransformComponent](w).NewEntityWith(
			TransformComponent{Position: Point{X: 300, Y: 100}, Scale: Point{X: 1, Y: 1}},
		)
		lb.NewEntityWith(
			TransformComponent{Position: Point{X: 300, Y: 100}, Scale: Point{X: 1, Y: 1}},
			NewSpotLight2D(240, math.Pi, color.RGBA{R: 255, G: 245, B: 215, A: 255},
				WithLightDirection(math.Pi*0.5),
				WithLightYSorted(true),
				WithLightCastShadows(true),
				WithLightIgnoreEntity(expB),
			),
		)
		sys.lightFrameValid = false
		if f := sys.PointLightShadowFactor(w, teishoku.Entity{}, 300, 190); f >= 0.35 {
			t.Fatalf("expected behind Tent B (light strictly outside) to be shadowed (< 0.35), got %.3f", f)
		}

		// 5. Verify 0 allocs/run for PointLightShadowFactor with interior fallback active.
		lightA.Enabled = true
		lightA.YSorted = true
		lightA.Direction = math.Pi * 0.5
		sys.lightFrameValid = false
		_ = sys.PointLightShadowFactor(w, teishoku.Entity{}, 100, 155)
		if allocs := testing.AllocsPerRun(50, func() {
			_ = sys.PointLightShadowFactor(w, teishoku.Entity{}, 100, 155)
		}); allocs != 0 {
			t.Fatalf("expected 0 allocs in PointLightShadowFactor with interior fallback, got %.2f", allocs)
		}
	})

	// 5. Verify 0 allocs/run for isPointInsidePolygonOccluder, appendPolygonShadows, and buildLightShadows.
	ls.occludersBuf = ls.occludersBuf[:0]
	ls.polyVertsBuf = ls.polyVertsBuf[:0]
	ls.appendCollectedOccluder(teishoku.Entity{}, &tentATr, &tentBoxCW)
	occ := &ls.occludersBuf[0]
	verts := ls.polyVertsBuf[occ.polyStart : occ.polyStart+occ.polyCount]
	southSpot := NewSpotLight2D(280, math.Pi*0.5, color.RGBA{R: 255, G: 245, B: 215, A: 255},
		WithLightDirection(math.Pi*0.5),
		WithLightYSorted(true),
		WithLightDaylightVisible(0.8),
		WithLightDaylightShadowStrength(0.6),
	)
	_ = isPointInsidePolygonOccluder(verts, occ.area2, V(100, 108))
	ls.buildLightShadows(V(100, 108), 128, &southSpot, V(0, 1), math.Pi*0.25, &lm, true, 1.0)
	if allocs := testing.AllocsPerRun(100, func() {
		_ = isPointInsidePolygonOccluder(verts, occ.area2, V(100, 108))
		_ = isPointInsidePolygonOccluder(verts, occ.area2, V(100, 128))
		ls.shadowVerts = ls.shadowVerts[:0]
		ls.shadowInds = ls.shadowInds[:0]
		ls.appendPolygonShadows(&ls.shadowVerts, &ls.shadowInds, occ, V(100, 108), true, 128, 280, 400, &lm, true, V(0, 1), 0.707, 0.9, false, 0)
		ls.appendPolygonShadows(&ls.shadowVerts, &ls.shadowInds, occ, V(100, 108), false, 128, 280, 400, &lm, false, V(1, 0), -1, 0, false, 0)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in isPointInsidePolygonOccluder / appendPolygonShadows, got %.2f", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		ls.buildLightShadows(V(100, 108), 128, &southSpot, V(0, 1), math.Pi*0.25, &lm, true, 1.0)
	}); allocs != 0 {
		t.Fatalf("expected 0 allocs in buildLightShadows with interior polygon fallback, got %.2f", allocs)
	}
}
