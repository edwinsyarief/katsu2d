package katsu2d

import (
	"image/color"
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestDayNightCycleProgressionAndSync(t *testing.T) {
	w := teishoku.NewWorld(32)

	var phaseTransitions []string
	dnEnt := teishoku.NewBuilder[DayNightComponent](w).NewEntityWith(
		NewDayNightComponent(
			WithDayNightTime(23.5),
			WithDayNightCycleDuration(24.0), // 1 real second == 1 in-game hour
			WithDayNightSpeed(1.0),
			WithDayNightShadowOpacity(0.42, 0.14),
			WithDayNightOnPhaseChanged(func(phase string, timeOfDay float64) {
				phaseTransitions = append(phaseTransitions, phase)
			}),
		),
	)

	lightEnt := teishoku.NewBuilder[ShadowLightComponent](w).NewEntityWith(
		NewShadowLightComponent(0.0, 0.5, 0.4),
	)

	shadowSys := NewShadowRenderSystem(WithShadowComposited(true))
	dnSys := NewDayNightSystem(WithDayNightShadowSystem(shadowSys))
	dnSys.Initialize(w)

	// Step 1.0s => 23.5 + 1.0 wraps cleanly to 0.5 (Midnight).
	dnSys.Update(w, 1.0)
	dn := teishoku.GetComponent[DayNightComponent](w, dnEnt)
	if math.Abs(dn.TimeOfDay-0.5) > 1e-6 {
		t.Fatalf("expected wrapped TimeOfDay 0.5, got %v", dn.TimeOfDay)
	}
	if dn.FormattedClock() != "00:30" {
		t.Fatalf("expected formatted clock 00:30, got %q", dn.FormattedClock())
	}

	// Negative wrapping check.
	dn.SetTimeOfDay(-2.0)
	if math.Abs(dn.TimeOfDay-22.0) > 1e-6 {
		t.Fatalf("expected negative wrap -2.0 -> 22.0, got %v", dn.TimeOfDay)
	}

	// Verify all 8 phase names.
	phaseCases := []struct {
		hour float64
		want string
	}{
		{0.0, "Midnight"},
		{5.5, "Dawn"},
		{9.0, "Morning"},
		{12.0, "Midday"},
		{15.5, "Afternoon"},
		{18.0, "Sunset"},
		{20.0, "Twilight"},
		{22.0, "Night"},
	}
	for _, tc := range phaseCases {
		dn.SetTimeOfDay(tc.hour)
		if got := dn.PhaseName(); got != tc.want {
			t.Errorf("hour %.1f: expected phase %q, got %q", tc.hour, tc.want, got)
		}
	}

	// Verify DaylightFactor at midnight, dawn, noon, sunset.
	dn.SetTimeOfDay(0.0)
	if f := dn.DaylightFactor(); f != 0.0 {
		t.Fatalf("expected midnight DaylightFactor 0.0, got %v", f)
	}
	dn.SetTimeOfDay(6.5)
	if f := dn.DaylightFactor(); f <= 0.1 || f >= 0.9 {
		t.Fatalf("expected intermediate dawn DaylightFactor in (0.1, 0.9), got %v", f)
	}
	dn.SetTimeOfDay(12.0)
	if f := dn.DaylightFactor(); f != 1.0 {
		t.Fatalf("expected noon DaylightFactor 1.0, got %v", f)
	}
	dn.SetTimeOfDay(18.5)
	if f := dn.DaylightFactor(); f <= 0.1 || f >= 0.9 {
		t.Fatalf("expected intermediate sunset DaylightFactor in (0.1, 0.9), got %v", f)
	}

	// Verify AmbientColor warmth at sunset vs cool blue at midnight.
	dn.SetTimeOfDay(0.0)
	nightAmb := dn.AmbientColor()
	if nightAmb.B <= nightAmb.R {
		t.Fatalf("expected cool blue-dominant midnight ambient, got %+v", nightAmb)
	}
	dn.SetTimeOfDay(17.8)
	sunsetAmb := dn.AmbientColor()
	if sunsetAmb.R <= sunsetAmb.B {
		t.Fatalf("expected warm red/orange-dominant sunset ambient, got %+v", sunsetAmb)
	}

	// Verify sun shadow arc & smooth zero-crossing dip at horizon handoffs.
	dn.SetTimeOfDay(7.5)
	morningAngle, morningLen, morningOp := dn.SunShadowParams()
	dn.SetTimeOfDay(12.25)
	noonAngle, noonLen, noonOp := dn.SunShadowParams()
	dn.SetTimeOfDay(17.0)
	eveningAngle, _, _ := dn.SunShadowParams()

	if morningAngle >= 0 || eveningAngle <= 0 || math.Abs(noonAngle) > 0.08 {
		t.Fatalf("expected morning<0, noon~0, evening>0 shadow angles, got %.3f / %.3f / %.3f",
			morningAngle, noonAngle, eveningAngle)
	}
	if morningLen >= 0 || noonLen >= 0 {
		t.Fatalf("expected default grounded negative shadow lengths, got morning=%.3f noon=%.3f", morningLen, noonLen)
	}
	if math.Abs(morningLen) <= math.Abs(noonLen) {
		t.Fatalf("expected longer morning shadow magnitude (%.3f) than compact noon shadow (%.3f)", morningLen, noonLen)
	}
	if morningOp <= 0 || noonOp <= 0 {
		t.Fatalf("expected positive daytime shadow opacities, got %.3f / %.3f", morningOp, noonOp)
	}

	// Verify explicit +1.0 ShadowProjectionSign override projects downward (+Y).
	dnPos := NewDayNightComponent(WithDayNightTime(7.5), WithDayNightShadowProjectionSign(1.0))
	_, posMorningLen, _ := dnPos.SunShadowParams()
	dnPos.SetTimeOfDay(12.25)
	_, posNoonLen, _ := dnPos.SunShadowParams()
	if posMorningLen <= 0 || posNoonLen <= 0 || posMorningLen <= posNoonLen {
		t.Fatalf("expected +1.0 ShadowProjectionSign positive lengths with morning>noon, got morning=%.3f noon=%.3f",
			posMorningLen, posNoonLen)
	}

	dn.SetTimeOfDay(5.5)
	_, _, handoffOp1 := dn.SunShadowParams()
	dn.SetTimeOfDay(19.0)
	_, _, handoffOp2 := dn.SunShadowParams()
	if handoffOp1 > 1e-6 || handoffOp2 > 1e-6 {
		t.Fatalf("expected zero shadow opacity at horizon handoffs, got %.6f / %.6f", handoffOp1, handoffOp2)
	}

	// Verify automatic ShadowLightComponent, ShadowRenderSystem, ActiveDayNight, and phase callback sync.
	dn.SetTimeOfDay(10.5)
	dnSys.Update(w, 0.0) // sync current Morning state
	phaseTransitions = phaseTransitions[:0]

	dnSys.Update(w, 1.5) // 10.5 -> 12.0 (Morning -> Midday)
	if len(phaseTransitions) != 1 || phaseTransitions[0] != "Midday" {
		t.Fatalf("expected OnPhaseChanged(['Midday']), got %v", phaseTransitions)
	}

	active := GetActiveDayNight(w)
	if active == nil || !active.Active {
		t.Fatal("expected ActiveDayNight resource to be active")
	}
	if active.PhaseName != "Midday" || active.DaylightFactor != 1.0 {
		t.Fatalf("unexpected ActiveDayNight state: %+v", active)
	}

	sl := teishoku.GetComponent[ShadowLightComponent](w, lightEnt)
	wantAngle, wantLen, wantOp := dn.SunShadowParams()
	if math.Abs(sl.Angle-wantAngle) > 1e-6 || math.Abs(sl.Length-wantLen) > 1e-6 || math.Abs(sl.Opacity-wantOp) > 1e-6 {
		t.Fatalf("ShadowLightComponent not synced: got (%v,%v,%v), want (%v,%v,%v)",
			sl.Angle, sl.Length, sl.Opacity, wantAngle, wantLen, wantOp)
	}
	if math.Abs(shadowSys.globalOpacity-wantOp) > 1e-6 {
		t.Fatalf("ShadowRenderSystem globalOpacity not synced: got %v, want %v", shadowSys.globalOpacity, wantOp)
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
	ls.buildLightShadows(V(100, 100), &pointLight, V(1, 0), math.Pi, &lm, true, 1.0)

	if len(ls.shadowVerts) != 6 || len(ls.shadowInds) != 12 {
		t.Fatalf("expected 6 verts & 12 indices for 1 circle occluder, got %d verts / %d inds",
			len(ls.shadowVerts), len(ls.shadowInds))
	}
	// Rim points (v0, v1) must lie strictly behind the occluder center (X > 200 due to SelfShadowPadding 0.45*20 = 9).
	if ls.shadowVerts[0].DstX <= 200.0 || ls.shadowVerts[1].DstX <= 200.0 {
		t.Fatalf("expected circle shadow rim behind front face (X > 200), got v0.X=%v v1.X=%v",
			ls.shadowVerts[0].DstX, ls.shadowVerts[1].DstX)
	}
	// Extruded points (v2, v3) must be strictly farther away from light (X > 400).
	if ls.shadowVerts[2].DstX <= 400.0 || ls.shadowVerts[3].DstX <= 400.0 {
		t.Fatalf("expected extruded circle shadow tips far behind occluder (X > 400), got v2.X=%v v3.X=%v",
			ls.shadowVerts[2].DstX, ls.shadowVerts[3].DstX)
	}
	// Penumbra outer tips (v4, v5) must have ColorA == 0.
	if ls.shadowVerts[4].ColorA != 0 || ls.shadowVerts[5].ColorA != 0 {
		t.Fatalf("expected penumbra outer vertices to fade to alpha 0, got %v / %v",
			ls.shadowVerts[4].ColorA, ls.shadowVerts[5].ColorA)
	}
	// Daylight shadow quad should also be emitted and fade to alpha 0 at tip.
	if len(ls.dayShadowVerts) != 4 || len(ls.dayShadowInds) != 6 {
		t.Fatalf("expected 4 daylight shadow verts & 6 indices, got %d / %d",
			len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}
	if ls.dayShadowVerts[0].ColorA <= 0 || ls.dayShadowVerts[2].ColorA != 0 {
		t.Fatalf("expected daylight shadow to fade from >0 to 0, got start=%v end=%v",
			ls.dayShadowVerts[0].ColorA, ls.dayShadowVerts[2].ColorA)
	}

	// 2. Spotlight cone culling: aim spotlight to the LEFT (-X), occluder is to the RIGHT (+X) -> 0 shadows!
	spotLight := NewSpotLight2D(250, math.Pi/3, color.RGBA{R: 255, G: 255, B: 230, A: 255}, WithLightDirection(math.Pi))
	ls.buildLightShadows(V(100, 100), &spotLight, V(-1, 0), math.Pi/6, &lm, false, 0.0)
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

		ls.buildLightShadows(V(100, 100), &pointLight, V(1, 0), math.Pi, &lm, false, 0.0)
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

	ls.buildLightShadows(V(100, 100), &flashlight, V(1, 0), math.Pi/6, &lm, true, 1.0)
	if len(ls.shadowVerts) != 6 || len(ls.dayShadowVerts) != 4 {
		t.Fatalf("expected only treeEnt to cast shadows (6 shadow / 4 day verts), got %d / %d",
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

	ls.buildLightShadows(V(100, 100), &flashlight, V(1, 0), math.Pi/6, &lm, true, 1.0)
	if len(ls.shadowVerts) != 0 || len(ls.shadowInds) != 0 || len(ls.dayShadowVerts) != 0 || len(ls.dayShadowInds) != 0 {
		t.Fatalf("expected 0 shadow/day verts when sole occluder is ignored, got %d/%d/%d/%d",
			len(ls.shadowVerts), len(ls.shadowInds), len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}

	// 3. Regular campfire light WITHOUT IgnoreEntity still receives shadows from playerEnt!
	campfire := NewPointLight2D(260, color.RGBA{R: 255, G: 180, B: 90, A: 255})
	ls.buildLightShadows(V(60, 100), &campfire, V(1, 0), math.Pi, &lm, false, 0.0)
	if len(ls.shadowVerts) != 6 || len(ls.shadowInds) != 12 {
		t.Fatalf("expected campfire to receive shadows from playerEnt (6 verts / 12 inds), got %d / %d",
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
	ls.buildLightShadows(V(260, 290), &flashlight, V(0, -1), math.Pi/4.0, &lm, true, 1.0)

	numSegs := len(snakePts) - 1
	minSegVerts := numSegs * 4
	if len(ls.shadowVerts) < minSegVerts+12 { // spine quads + at least head & tail caps (6 verts each)
		t.Fatalf("expected at least %d chain shadow verts (spine + caps), got %d", minSegVerts+12, len(ls.shadowVerts))
	}

	// Verify ZERO-GAP continuity between every consecutive spine segment quad:
	// quad k's end edge (v1, v2) must match quad k+1's start edge (v0, v3) exactly!
	for k := 0; k < numSegs-1; k++ {
		qA := ls.shadowVerts[k*4 : k*4+4]
		qB := ls.shadowVerts[(k+1)*4 : (k+1)*4+4]
		if qA[1].DstX != qB[0].DstX || qA[1].DstY != qB[0].DstY {
			t.Fatalf("gap at chain joint %d near edge: seg%d.v1=(%v,%v) != seg%d.v0=(%v,%v)",
				k+1, k, qA[1].DstX, qA[1].DstY, k+1, qB[0].DstX, qB[0].DstY)
		}
		if qA[2].DstX != qB[3].DstX || qA[2].DstY != qB[3].DstY {
			t.Fatalf("gap at chain joint %d far edge: seg%d.v2=(%v,%v) != seg%d.v3=(%v,%v)",
				k+1, k, qA[2].DstX, qA[2].DstY, k+1, qB[3].DstX, qB[3].DstY)
		}
		// Start rim must be pushed behind the lit front ridge (Y < snakePts[k].Y since light is below at Y=290).
		if float64(qA[0].DstY) >= snakePts[k].Y {
			t.Fatalf("expected self-shadow padding behind front ridge at node %d (Y < %v), got %v",
				k, snakePts[k].Y, qA[0].DstY)
		}
	}

	// Verify penumbra vertices (ColorA == 0) exist on the emitted head/tail caps.
	zeroAlphaCount := 0
	for _, v := range ls.shadowVerts[minSegVerts:] {
		if v.ColorA == 0 {
			zeroAlphaCount++
		}
	}
	if zeroAlphaCount < 4 {
		t.Fatalf("expected at least 4 soft penumbra tip vertices (head+tail), got %d", zeroAlphaCount)
	}

	// Verify daylight directional shadow strip was emitted and fades smoothly to alpha 0.
	if len(ls.dayShadowVerts) < numSegs*4 || len(ls.dayShadowInds) < numSegs*6 {
		t.Fatalf("expected continuous daylight shadow strip (>=%d verts), got %d verts / %d inds",
			numSegs*4, len(ls.dayShadowVerts), len(ls.dayShadowInds))
	}
	if ls.dayShadowVerts[0].ColorA <= 0 || ls.dayShadowVerts[2].ColorA != 0 {
		t.Fatalf("expected daylight chain shadow fade from >0 to 0, got start=%v end=%v",
			ls.dayShadowVerts[0].ColorA, ls.dayShadowVerts[2].ColorA)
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
		WithLightingSyncDayNight(false),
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

	// 5. Dispose must cleanly deallocate and nil all GPU buffers including objectBuf & objectLightmapBuf.
	ls.Dispose()
	if ls.lightmapBuf != nil || ls.objectLightmapBuf != nil || ls.objectBuf != nil ||
		ls.singleLightBuf != nil || ls.additiveBuf != nil || ls.daylightShadowBuf != nil ||
		ls.savedScreen != nil || ls.splitActive {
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
	ls.buildLightShadows(lightPos, &light, spotDir, math.Pi, &lm, true, 0.8)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ls.buildLightShadows(lightPos, &light, spotDir, math.Pi, &lm, true, 0.8)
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
	ls.buildLightShadows(lightPos, &light, spotDir, math.Pi, &lm, true, 0.8)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ls.buildLightShadows(lightPos, &light, spotDir, math.Pi, &lm, true, 0.8)
	}
}
