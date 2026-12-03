package katsu2d

import (
	"math"
	"testing"

	"github.com/edwinsyarief/teishoku"
)

func TestWindSystemAutoSyncToGrassFoliageAndCloth(t *testing.T) {
	w := teishoku.NewWorld(64)

	// 1. Unified WindControllerComponent.
	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(0.6, 0.8),
			WithWindStrength(1.2),
			WithWindSpeed(1.5),
			WithWindTurbulence(0.4),
		),
	)
	wc := GetWindController(w)
	if wc == nil {
		t.Fatal("expected GetWindController to find WindControllerComponent")
	}

	wc.AddGust(StrongWindGust{
		StartPos:        V(0, 50),
		EndPos:          V(200, 50),
		Width:           100,
		Length:          100,
		Strength:        6.0,
		Duration:        0.5,
		FadeInDuration:  0.1,
		FadeOutDuration: 0.1,
	})
	wc.SetForceSources(ForceSource{Position: V(64, 64), Radius: 48, Strength: 5.0})

	// 2. Streamed GrassControllerComponent with WithEmptyGrassArea + RegisterBlade + PruneDead.
	grassInit := NewGrassControllerComponent(
		w, nil, 256, 256, 0, 0,
		WithEmptyGrassArea(),
		WithGrassDensity(10),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)

	grassFilter := teishoku.NewFilter[GrassComponent](w)
	if grassFilter.Count() != 0 {
		t.Fatalf("expected 0 initial grass blades with WithEmptyGrassArea, got %d", grassFilter.Count())
	}

	bladeBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	blade1 := bladeBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 60, Y: 60}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 0.5},
	)
	blade2 := bladeBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 70, Y: 60}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 1.2},
	)
	gc.RegisterBlade(blade1, V(60, 60))
	gc.RegisterBlade(blade2, V(70, 60))

	if got := len(gc.Quadtree.Query(gc.Quadtree.Bounds())); got != 2 {
		t.Fatalf("expected 2 registered blades in quadtree, got %d", got)
	}

	// 3. FoliageControllerComponent.
	folInit := NewFoliageControllerComponent()
	folCtrlEnt := teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	fc := teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)

	// 4. ClothComponent + ClothSystem.
	clothEnt := teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, ClothComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 24),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 4, Rows: 3, IsDirty: true},
		NewClothComponent(4, 3),
	)
	clothSys := NewClothSystem()
	clothSys.Initialize(w)

	windSys := NewWindSystem(WithWindClothSystem(clothSys))
	windSys.Initialize(w)
	windSys.Update(w, 0.1)

	wc = teishoku.GetComponent[WindControllerComponent](w, windEnt)
	gc = teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)
	fc = teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)
	cc := teishoku.GetComponent[ClothComponent](w, clothEnt)

	if math.Abs(gc.WindDirection.X-0.6) > 1e-6 || math.Abs(gc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("grass WindDirection not synced: %+v", gc.WindDirection)
	}
	if math.Abs(fc.WindDirection.X-0.6) > 1e-6 || math.Abs(fc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("foliage WindDirection not synced: %+v", fc.WindDirection)
	}
	if math.Abs(cc.WindDirection.X-0.6) > 1e-6 || math.Abs(cc.WindDirection.Y-0.8) > 1e-6 {
		t.Fatalf("cloth WindDirection not synced: %+v", cc.WindDirection)
	}
	if len(gc.ExternalForceSources) != 1 || len(fc.ExternalForceSources) != 1 || len(clothSys.forceSources) != 1 {
		t.Fatalf("ForceSources not synced across grass/foliage/cloth: %d/%d/%d",
			len(gc.ExternalForceSources), len(fc.ExternalForceSources), len(clothSys.forceSources))
	}
	if len(gc.StrongWindGusts) != 1 || len(fc.StrongWindGusts) != 1 || len(clothSys.windGusts) != 1 {
		t.Fatalf("Gusts not synced across grass/foliage/cloth: %d/%d/%d",
			len(gc.StrongWindGusts), len(fc.StrongWindGusts), len(clothSys.windGusts))
	}

	// EffectiveWindAt at gust center should be stronger than base ambient EffectiveWind.
	baseWind := wc.EffectiveWind()
	gustWind := wc.EffectiveWindAt(V(40, 50))
	if gustWind.Length() <= baseWind.Length() {
		t.Fatalf("expected EffectiveWindAt inside gust (%v) > EffectiveWind (%v)", gustWind.Length(), baseWind.Length())
	}

	// Advance past gust duration -> expires cleanly in WindController and synced targets.
	windSys.Update(w, 0.5)
	if len(wc.Gusts) != 0 || len(gc.StrongWindGusts) != 0 || len(fc.StrongWindGusts) != 0 || len(clothSys.windGusts) != 0 {
		t.Fatalf("expected expired gusts to clear everywhere, got %d/%d/%d/%d",
			len(wc.Gusts), len(gc.StrongWindGusts), len(fc.StrongWindGusts), len(clothSys.windGusts))
	}

	// Test GrassControllerSystem auto-pruning dead blade from quadtree on despawn.
	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	grassSys.Update(w, 1.0/60.0)
	w.RemoveEntity(blade2)
	grassSys.Update(w, 1.0/60.0)

	remaining := gc.Quadtree.Query(gc.Quadtree.Bounds())
	if len(remaining) != 1 || remaining[0] != blade1 {
		t.Fatalf("expected auto-prune to leave only blade1 in quadtree, got %+v", remaining)
	}
}

func TestGrassAndFoliageWindPhaseMonotonic(t *testing.T) {
	w := teishoku.NewWorld(32)

	grassInit := NewGrassControllerComponent(
		w, nil, 128, 128, 0, 0,
		WithEmptyGrassArea(),
		WithGrassWindSpeed(1.2),
		WithGrassWindForce(0.6),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	blade := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 32, Y: 32}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 8, 16),
		GrassComponent{SwaySeed: 0.7},
	)
	teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt).RegisterBlade(blade, V(32, 32))

	folInit := NewFoliageControllerComponent(
		WithFoliageWindSpeed(1.5),
		WithFoliageWindForce(14.0),
	)
	folCtrlEnt := teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, FoliageComponent](w).NewEntityWith(
		TransformComponent{Position: Point{X: 64, Y: 64}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(1.1, V(0.5, 1.0)),
	)

	grassSys := NewGrassControllerSystem()
	grassSys.Initialize(w)
	folSys := NewFoliageSystem()
	folSys.Initialize(w)

	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)
	fc := teishoku.GetComponent[FoliageControllerComponent](w, folCtrlEnt)

	// Start with large elapsed WindTime to prove WindSpeed drops no longer cause massive phase reversals.
	gc.WindTime = 120.0
	fc.WindTime = 120.0

	const dt = 1.0 / 60.0
	prevGrassPhase := gc.WindPhase
	prevFolPhase := fc.WindPhase

	for frame := range 240 {
		// Strongly oscillating WindSpeed between 0.08 and 3.6.
		osc := 1.84 + 1.76*math.Sin(float64(frame)*0.17)
		if frame%40 == 20 {
			osc = 0.08 // abrupt gust drop
		}
		gc.WindSpeed = osc
		fc.WindSpeed = osc

		grassSys.Update(w, dt)
		folSys.Update(w, dt)

		if gc.WindPhase < prevGrassPhase {
			t.Fatalf("frame %d: grass WindPhase moved backward: %v -> %v", frame, prevGrassPhase, gc.WindPhase)
		}
		if fc.WindPhase < prevFolPhase {
			t.Fatalf("frame %d: foliage WindPhase moved backward: %v -> %v", frame, prevFolPhase, fc.WindPhase)
		}
		expectedStep := dt * osc
		if math.Abs((gc.WindPhase-prevGrassPhase)-expectedStep) > 1e-9 {
			t.Fatalf("frame %d: grass WindPhase step mismatch: got %v want %v", frame, gc.WindPhase-prevGrassPhase, expectedStep)
		}
		if math.Abs((fc.WindPhase-prevFolPhase)-expectedStep) > 1e-9 {
			t.Fatalf("frame %d: foliage WindPhase step mismatch: got %v want %v", frame, fc.WindPhase-prevFolPhase, expectedStep)
		}

		prevGrassPhase = gc.WindPhase
		prevFolPhase = fc.WindPhase
	}

	if gc.WindPhase <= 0 || fc.WindPhase <= 0 {
		t.Fatalf("expected positive accumulated WindPhase, got grass=%v foliage=%v", gc.WindPhase, fc.WindPhase)
	}
}

func TestGrassPerlinWindProducesLivelyRollingMotion(t *testing.T) {
	w := teishoku.NewWorld(256)

	localBoostFn := func(x, y float64) float64 {
		if x >= 400 {
			return 1.2
		}
		return 0.0
	}

	windEnt := teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1, 0),
			WithWindStrength(0.55),
			WithWindSpeed(1.0),
			WithWindLocalBoost(localBoostFn),
		),
	)

	grassInit := NewGrassControllerComponent(
		w, nil, 800, 256, 0, 0,
		WithEmptyGrassArea(),
	)
	grassCtrlEnt := teishoku.NewBuilder[GrassControllerComponent](w).NewEntityWith(*grassInit)
	gc := teishoku.GetComponent[GrassControllerComponent](w, grassCtrlEnt)

	bladeBuilder := teishoku.NewBuilder3[TransformComponent, SpriteComponent, GrassComponent](w)
	var calmBlades, stormBlades []teishoku.Entity
	for i := range 16 {
		cx := 40.0 + float64(i)*20.0 // 40..340 (calm meadow, LocalWindBoost=0)
		sx := 440.0 + float64(i)*20.0 // 440..740 (storm zone, LocalWindBoost=1.2)
		seed := float64(i) * 0.41

		cb := bladeBuilder.NewEntityWith(
			TransformComponent{Position: Point{X: cx, Y: 120}, Scale: Point{X: 1, Y: 1}},
			NewSpriteComponent(0, 8, 16),
			GrassComponent{SwaySeed: seed},
		)
		gc.RegisterBlade(cb, V(cx, 120))
		calmBlades = append(calmBlades, cb)

		sb := bladeBuilder.NewEntityWith(
			TransformComponent{Position: Point{X: sx, Y: 120}, Scale: Point{X: 1, Y: 1}},
			NewSpriteComponent(0, 8, 16),
			GrassComponent{SwaySeed: seed},
		)
		gc.RegisterBlade(sb, V(sx, 120))
		stormBlades = append(stormBlades, sb)
	}

	// Also verify FoliageControllerComponent receives LocalWindBoost auto-sync and boosts storm bushes.
	folInit := NewFoliageControllerComponent()
	teishoku.NewBuilder[FoliageControllerComponent](w).NewEntityWith(*folInit)
	folBuilder := teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, FoliageComponent](w)
	calmBush := folBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 120, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(0.7, V(0.5, 1.0)),
	)
	stormBush := folBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 520, Y: 120}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 32),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 3, Rows: 3, IsDirty: true},
		NewFoliageComponent(0.7, V(0.5, 1.0)),
	)

	windSys := NewWindSystem()
	grassSys := NewGrassControllerSystem()
	folSys := NewFoliageSystem()
	windSys.Initialize(w)
	grassSys.Initialize(w)
	folSys.Initialize(w)

	// Verify EffectiveWindAt reflects world-space LocalWindBoost.
	wc := teishoku.GetComponent[WindControllerComponent](w, windEnt)
	calmWind := wc.EffectiveWindAt(V(120, 120))
	stormWind := wc.EffectiveWindAt(V(520, 120))
	if stormWind.Length() <= calmWind.Length()+1.0 {
		t.Fatalf("expected EffectiveWindAt in storm zone (%v) to exceed calm zone (%v) by >= 1.0", stormWind.Length(), calmWind.Length())
	}

	const dt = 1.0 / 60.0
	calmMin, calmMax := math.MaxFloat64, -math.MaxFloat64
	calmAbsSum, stormAbsSum := 0.0, 0.0
	calmPeak, stormPeak := 0.0, 0.0
	calmBushMaxDisp, stormBushMaxDisp := 0.0, 0.0
	samples := 0

	for frame := range 180 {
		windSys.Update(w, dt)
		grassSys.Update(w, dt)
		folSys.Update(w, dt)

		if frame < 20 {
			continue // allow initial sway lerp to settle
		}
		for _, e := range calmBlades {
			g := teishoku.GetComponent[GrassComponent](w, e)
			sway := g.CurrentSway
			if sway < calmMin {
				calmMin = sway
			}
			if sway > calmMax {
				calmMax = sway
			}
			a := math.Abs(sway)
			calmAbsSum += a
			if a > calmPeak {
				calmPeak = a
			}
		}
		for _, e := range stormBlades {
			g := teishoku.GetComponent[GrassComponent](w, e)
			a := math.Abs(g.CurrentSway)
			stormAbsSum += a
			if a > stormPeak {
				stormPeak = a
			}
		}
		samples += len(calmBlades)

		cbMesh := teishoku.GetComponent[MeshComponent](w, calmBush)
		sbMesh := teishoku.GetComponent[MeshComponent](w, stormBush)
		for v := range cbMesh.Vertices {
			if d := math.Abs(float64(cbMesh.Vertices[v].DstX - cbMesh.BaseVertices[v].DstX)); d > calmBushMaxDisp {
				calmBushMaxDisp = d
			}
			if d := math.Abs(float64(sbMesh.Vertices[v].DstX - sbMesh.BaseVertices[v].DstX)); d > stormBushMaxDisp {
				stormBushMaxDisp = d
			}
		}
	}

	calmSpan := calmMax - calmMin
	calmAvg := calmAbsSum / float64(samples)
	stormAvg := stormAbsSum / float64(samples)

	if calmSpan <= 0.08 {
		t.Fatalf("expected lively rolling Perlin sway at default 0.55 wind (span > 0.08 rad), got span=%v (min=%v max=%v)", calmSpan, calmMin, calmMax)
	}
	if stormAvg <= calmAvg*1.45 {
		t.Fatalf("expected storm zone grass (LocalWindBoost=1.2) to sway significantly stronger than calm meadow: stormAvg=%v calmAvg=%v", stormAvg, calmAvg)
	}
	if stormPeak <= calmPeak*1.25 {
		t.Fatalf("expected storm zone peak sway (%v) to significantly exceed calm peak sway (%v)", stormPeak, calmPeak)
	}
	if stormBushMaxDisp <= calmBushMaxDisp*1.4 {
		t.Fatalf("expected storm zone foliage bush displacement (%v) to exceed calm bush (%v)", stormBushMaxDisp, calmBushMaxDisp)
	}
}

func TestWindSystemRespectsClothIgnoreGlobalWind(t *testing.T) {
	w := teishoku.NewWorld(32)
	teishoku.NewBuilder[WindControllerComponent](w).NewEntityWith(
		NewWindControllerComponent(
			WithWindDirection(1.0, 0.0),
			WithWindStrength(0.8),
			WithWindSpeed(1.2),
			WithWindTurbulence(0.35),
		),
	)

	clothBuilder := teishoku.NewBuilder4[TransformComponent, SpriteComponent, MeshComponent, ClothComponent](w)
	flagEnt := clothBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 100, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 24),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 4, Rows: 3, IsDirty: true},
		NewClothComponent(4, 3),
	)
	garmentEnt := clothBuilder.NewEntityWith(
		TransformComponent{Position: Point{X: 200, Y: 100}, Scale: Point{X: 1, Y: 1}},
		NewSpriteComponent(0, 32, 24),
		MeshComponent{MeshType: MeshTypeGrid, Cols: 4, Rows: 3, IsDirty: true},
		NewClothComponent(
			4, 3,
			WithClothWind(V(-1.0, 0.0), 180, 2.5, 210),
			WithClothIgnoreGlobalWind(true),
		),
	)

	windSys := NewWindSystem()
	windSys.Initialize(w)
	windSys.Update(w, 0.016)

	flagCC := teishoku.GetComponent[ClothComponent](w, flagEnt)
	garmentCC := teishoku.GetComponent[ClothComponent](w, garmentEnt)

	if flagCC.WindDirection.X <= 0.9 {
		t.Fatalf("expected standard flag cloth to receive global +X wind, got %+v", flagCC.WindDirection)
	}
	if garmentCC.WindDirection.X != -1.0 || garmentCC.WindForce != 180 {
		t.Fatalf("expected IgnoreGlobalWind cloth to preserve custom local wind (-1,0,180), got dir=%+v force=%v",
			garmentCC.WindDirection, garmentCC.WindForce)
	}
}
