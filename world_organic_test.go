package katsu2d

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestSupportedWorldSizesAndNormalize(t *testing.T) {
	want := []int{64, 96, 160, 224, 400, 512, 768, 1024}
	if len(SupportedWorldSizes) != len(want) {
		t.Fatalf("SupportedWorldSizes len = %d, want %d", len(SupportedWorldSizes), len(want))
	}
	for i, s := range SupportedWorldSizes {
		if s != want[i] {
			t.Fatalf("SupportedWorldSizes[%d] = %d, want %d", i, s, want[i])
		}
		if s%defaultChunkSize != 0 {
			t.Fatalf("SupportedWorldSizes[%d] = %d is not a multiple of %d", i, s, defaultChunkSize)
		}
		if got := NormalizeWorldTiles(s); got != s {
			t.Fatalf("NormalizeWorldTiles(%d) = %d, want %d", s, got, s)
		}
	}

	cases := []struct {
		in   int
		want int
	}{
		{-100, WorldSizeTiny},
		{0, WorldSizeTiny},
		{32, WorldSizeTiny},
		{64, WorldSizeTiny},
		{71, 64},
		{72, 80},
		{95, 96},
		{159, 160},
		{225, 224},
		{399, 400},
		{1020, WorldSizeMax},
		{2048, WorldSizeMax},
	}
	for _, tc := range cases {
		if got := NormalizeWorldTiles(tc.in); got != tc.want {
			t.Errorf("NormalizeWorldTiles(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestOrganicWorldNonSquareGenerationAndPixelSize(t *testing.T) {
	var nilGen *WorldGenerator
	if nw, nh := nilGen.WorldPixelSize(); nw != 0 || nh != 0 {
		t.Fatalf("nil WorldGenerator.WorldPixelSize() = (%v, %v), want (0, 0)", nw, nh)
	}
	if ntW, ntH := nilGen.WorldTileSize(); ntW != 0 || ntH != 0 {
		t.Fatalf("nil WorldGenerator.WorldTileSize() = (%d, %d), want (0, 0)", ntW, ntH)
	}

	profile := NewOrganicWorldProfile(OrganicWorldSpec{
		WorldName:    "nonsquare_realm",
		Seed:         1337,
		FixedSeed:    true,
		WidthTiles:   64,
		HeightTiles:  128,
		TileSize:     32,
		EnabledRoles: AllDefaultRoles(),
		RiverCount:   1,
		LakeCount:    1,
	})

	cfg := profile.BuildWorldGenConfig()
	if cfg.ChunksX != 4 || cfg.ChunksY != 8 {
		t.Fatalf("expected ChunksX=4 ChunksY=8, got %dx%d", cfg.ChunksX, cfg.ChunksY)
	}

	gen, err := NewWorldGenerator(cfg)
	if err != nil {
		t.Fatalf("NewWorldGenerator failed: %v", err)
	}

	tw, th := gen.WorldTileSize()
	if tw != 64 || th != 128 {
		t.Fatalf("WorldTileSize() = (%d, %d), want (64, 128)", tw, th)
	}
	pw, ph := gen.WorldPixelSize()
	if pw != 2048 || ph != 4096 {
		t.Fatalf("WorldPixelSize() = (%v, %v), want (2048, 4096)", pw, ph)
	}

	minimap := gen.BuildMinimap()
	if minimap == nil {
		t.Fatal("BuildMinimap returned nil")
	}
	defer minimap.Deallocate()
	if b := minimap.Bounds(); b.Dx() != 64 || b.Dy() != 128 {
		t.Fatalf("minimap bounds = %dx%d, want 64x128", b.Dx(), b.Dy())
	}

	// Verify WorldSystem streams and draws chunks cleanly on a non-square 64x128 world.
	w := teishoku.NewWorld(64)
	teishoku.AddResource(w.Resources(), &ActiveCamera{
		HasCamera:  true,
		Position:   V(1024, 3584),
		Zoom:       1.0,
		ViewBounds: NewRectangle(800, 3200, 1280, 3960),
	})
	ws := NewWorldSystem(gen)
	ws.Initialize(w)
	defer ws.Dispose()
	ws.Update(w, 1.0/60.0)
	if ws.Stats().TotalChunks != 32 || ws.Stats().LoadedChunks == 0 {
		t.Fatalf("unexpected WorldSystem stats on 64x128 world: %+v", ws.Stats())
	}

	screen := ebiten.NewImage(480, 320)
	defer screen.Deallocate()
	rdr := NewBatchRenderer()
	rdr.Begin(screen)
	ws.Draw(w, rdr)
	if len(rdr.vertices) == 0 {
		t.Fatal("expected WorldSystem.Draw to emit vertices for visible non-square southern chunks")
	}
	rdr.Flush()
}

func TestOrganicBorderModesNonRectangularAndClamp(t *testing.T) {
	modes := []struct {
		name string
		mode WorldBorderMode
	}{
		{"BorderOrganicRidge", BorderOrganicRidge},
		{"BorderMistyAbyss", BorderMistyAbyss},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			profile := NewOrganicWorldProfile(OrganicWorldSpec{
				WorldName:    "landlocked_" + tc.name,
				Seed:         90210,
				FixedSeed:    true,
				WidthTiles:   160,
				HeightTiles:  96,
				TileSize:     32,
				BorderMode:   tc.mode,
				EnabledRoles: LandlockedForestRoles(),
			})
			if profile.BorderMode() != tc.mode {
				t.Fatalf("resolved BorderMode = %v, want %v", profile.BorderMode(), tc.mode)
			}

			wTiles, hTiles := profile.WidthTiles(), profile.HeightTiles()
			// Center is strictly inside playable basin; all 4 corners are outside.
			if !profile.IsInPlayableBasin(wTiles/2, hTiles/2) {
				t.Fatal("expected world center to be inside playable basin")
			}
			corners := [][2]int{{0, 0}, {wTiles - 1, 0}, {0, hTiles - 1}, {wTiles - 1, hTiles - 1}}
			for _, c := range corners {
				if profile.IsInPlayableBasin(c[0], c[1]) {
					t.Fatalf("expected corner (%d,%d) to lie outside organic playable basin", c[0], c[1])
				}
				wx := (float64(c[0]) + 0.5) * float64(profile.TileSize())
				wy := (float64(c[1]) + 0.5) * float64(profile.TileSize())
				if d := profile.BorderDistanceAtWorld(wx, wy); d > 0 {
					t.Fatalf("expected corner (%d,%d) BorderDistanceAtWorld <= 0, got %v", c[0], c[1], d)
				}
			}

			// Measure border contour radius across 36 angles; non-rectangular & non-circular
			// warping must create noticeable angular radius variation (> 8% spread).
			halfW := float64(wTiles) * 0.5
			halfH := float64(hTiles) * 0.5
			minNormR := math.Inf(1)
			maxNormR := 0.0
			for step := range 36 {
				ang := float64(step) * (2.0 * math.Pi / 36.0)
				cosA, sinA := math.Cos(ang), math.Sin(ang)
				lo, hi := 0.2, 1.35
				for range 28 {
					mid := 0.5 * (lo + hi)
					sd := profile.BasinSignedDistTiles(halfW+cosA*mid*halfW, halfH+sinA*mid*halfH)
					if sd < 0 {
						lo = mid
					} else {
						hi = mid
					}
				}
				rEdge := 0.5 * (lo + hi)
				if rEdge < minNormR {
					minNormR = rEdge
				}
				if rEdge > maxNormR {
					maxNormR = rEdge
				}
			}
			if maxNormR-minNormR < 0.08 {
				t.Fatalf("expected organic angular perimeter variation >= 0.08, got [%.4f..%.4f]", minNormR, maxNormR)
			}

			// Generate world and check edge biome ring matches border mode.
			gen, err := NewWorldGenerator(profile.BuildWorldGenConfig())
			if err != nil {
				t.Fatalf("NewWorldGenerator failed: %v", err)
			}
			rockyBinding, _ := profile.BindingForRole(BiomeRoleRocky)
			forestBinding, _ := profile.BindingForRole(BiomeRoleForest)
			if tc.mode == BorderOrganicRidge {
				if b := gen.BiomeAt(0, 0); b != rockyBinding.ID {
					t.Fatalf("BorderOrganicRidge corner biome = %d, want Rocky (%d)", b, rockyBinding.ID)
				}
			} else {
				// Just outside basin boundary (sd in [0..2.5]) in BorderMistyAbyss should be dense Forest.
				edgeSamples := 0
				forestHits := 0
				for ty := range hTiles {
					for tx := range wTiles {
						sd := profile.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5)
						if sd >= 0.2 && sd <= 2.2 {
							edgeSamples++
							if gen.BiomeAt(tx, ty) == forestBinding.ID {
								forestHits++
							}
						}
					}
				}
				if edgeSamples == 0 || forestHits*10 < edgeSamples*8 {
					t.Fatalf("BorderMistyAbyss expected dense forest edge ring, got %d/%d", forestHits, edgeSamples)
				}
			}

			// Verify ClampToOrganicBasin behavior inside center vs outside corners & edges.
			worldW, worldH := gen.WorldPixelSize()
			if cx, cy, moved := profile.ClampToOrganicBasin(worldW*0.5, worldH*0.5, 48); moved || cx != worldW*0.5 || cy != worldH*0.5 {
				t.Fatalf("expected center not clamped, got (%v,%v) moved=%v", cx, cy, moved)
			}

			testPoints := [][2]float64{
				{16, 16},
				{worldW - 16, 16},
				{16, worldH - 16},
				{worldW - 16, worldH - 16},
				{worldW * 0.5, 8},
				{8, worldH * 0.5},
			}
			const marginPx = 48.0
			for _, pt := range testPoints {
				nx, ny, moved := profile.ClampToOrganicBasin(pt[0], pt[1], marginPx)
				if !moved {
					t.Fatalf("expected ClampToOrganicBasin(%v, %v) to clamp back inside", pt[0], pt[1])
				}
				if d := profile.BorderDistanceAtWorld(nx, ny); d < marginPx-1.0 {
					t.Fatalf("after clamping (%v,%v) -> (%v,%v), BorderDistanceAtWorld = %v < %v",
						pt[0], pt[1], nx, ny, d, marginPx)
				}
			}
		})
	}
}

func TestEnabledRolesSubsetIsolationAndLarge400World(t *testing.T) {
	// Even with PolarCapsEnabled, RiverCount, and LakeCount non-zero, disabled roles
	// must NEVER appear and HasWater() must return false.
	profile := NewOrganicWorldProfile(OrganicWorldSpec{
		WorldName:        "rocky_mud_forest_400",
		Seed:             77777,
		FixedSeed:        true,
		WidthTiles:       WorldSizeLarge,
		HeightTiles:      WorldSizeLarge,
		TileSize:         32,
		EnabledRoles:     LandlockedForestRoles(), // Rocky + Mud + Grass + Forest
		PolarCapsEnabled: true,
		RiverCount:       3,
		LakeCount:        4,
	})

	if profile.BorderMode() != BorderOrganicRidge {
		t.Fatalf("expected unset BorderMode with landlocked roles to default to BorderOrganicRidge, got %v", profile.BorderMode())
	}
	if profile.HasWater() {
		t.Fatal("expected HasWater() == false when Ocean/River/Lake roles are disabled")
	}

	start := time.Now()
	gen, err := NewWorldGenerator(profile.BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("NewWorldGenerator(400x400) failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 10*time.Second {
		t.Fatalf("400x400 generation took too long: %v", elapsed)
	}

	tw, th := gen.WorldTileSize()
	if tw != 400 || th != 400 {
		t.Fatalf("WorldTileSize = (%d,%d), want (400,400)", tw, th)
	}
	pw, ph := gen.WorldPixelSize()
	if pw != 12800 || ph != 12800 {
		t.Fatalf("WorldPixelSize = (%v,%v), want (12800,12800)", pw, ph)
	}

	var counts [256]int
	for ty := range th {
		for tx := range tw {
			b := gen.BiomeAt(tx, ty)
			role, ok := profile.RoleForBiome(b)
			if !ok || !profile.IsRoleEnabled(role) {
				t.Fatalf("tile (%d,%d) emitted disabled/unknown biome %d (role=%v, ok=%v)", tx, ty, b, role, ok)
			}
			switch role {
			case BiomeRoleDeepOcean, BiomeRoleShallowWater, BiomeRoleBeach,
				BiomeRoleTundra, BiomeRoleSnow, BiomeRoleIce,
				BiomeRoleRiver, BiomeRoleLake:
				t.Fatalf("disabled water/beach/polar role %v appeared at (%d,%d)", role, tx, ty)
			}
			counts[role]++
		}
	}

	for _, wantRole := range []BiomeRole{BiomeRoleRocky, BiomeRoleMud, BiomeRoleGrass, BiomeRoleForest} {
		if counts[wantRole] == 0 {
			t.Fatalf("expected enabled role %v to appear in 400x400 world, got 0 tiles", wantRole)
		}
	}
}

func TestAuthoredPathsClearingsAndFixedSeedDeterminism(t *testing.T) {
	spec := OrganicWorldSpec{
		WorldName:    "intro_sunlit_forest",
		Seed:         424242,
		FixedSeed:    true,
		WidthTiles:   WorldSizeTiny,
		HeightTiles:  WorldSizeSmall,
		TileSize:     32,
		BorderMode:   BorderOrganicRidge,
		EnabledRoles: LandlockedForestRoles(),
		AuthoredClearings: []WorldClearingSpec{
			{
				Center:        Point{X: 32, Y: 48},
				RadiusTiles:   6.0,
				Role:          BiomeRoleGrass,
				OrganicJitter: 1.2,
			},
		},
		AuthoredPaths: []WorldPathSpec{
			{
				Points: []Point{
					{X: 32, Y: 18},
					{X: 32, Y: 48},
					{X: 46, Y: 72},
				},
				WidthTiles:    3.0,
				Role:          BiomeRoleMud,
				OrganicJitter: 0.4,
			},
		},
	}

	p1 := NewOrganicWorldProfile(spec)
	p2 := NewOrganicWorldProfile(spec)
	if p1.ParamsHash() != p2.ParamsHash() {
		t.Fatalf("ParamsHash not deterministic: %s vs %s", p1.ParamsHash(), p2.ParamsHash())
	}

	gen1, err := NewWorldGenerator(p1.BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("gen1 failed: %v", err)
	}
	gen2, err := NewWorldGenerator(p2.BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("gen2 failed: %v", err)
	}

	tw, th := gen1.WorldTileSize()
	if tw != 64 || th != 96 {
		t.Fatalf("unexpected size %dx%d", tw, th)
	}

	for ty := range th {
		for tx := range tw {
			if gen1.BiomeAt(tx, ty) != gen2.BiomeAt(tx, ty) || gen1.TileAt(tx, ty) != gen2.TileAt(tx, ty) {
				t.Fatalf("FixedSeed determinism mismatch at (%d,%d): gen1=(%d,%d) gen2=(%d,%d)",
					tx, ty, gen1.BiomeAt(tx, ty), gen1.TileAt(tx, ty), gen2.BiomeAt(tx, ty), gen2.TileAt(tx, ty))
			}
		}
	}

	mudBinding, _ := p1.BindingForRole(BiomeRoleMud)
	grassBinding, _ := p1.BindingForRole(BiomeRoleGrass)

	// Path waypoints and centerline must be stamped with Mud.
	for ty := 18; ty <= 48; ty++ {
		if got := gen1.BiomeAt(32, ty); got != mudBinding.ID {
			t.Fatalf("expected authored path tile (32,%d) to be Mud (%d), got %d", ty, mudBinding.ID, got)
		}
	}
	if got := gen1.BiomeAt(46, 72); got != mudBinding.ID {
		t.Fatalf("expected authored path endpoint (46,72) to be Mud (%d), got %d", mudBinding.ID, got)
	}

	// Clearing flanks outside the stamped mud path must be Grass.
	if got := gen1.BiomeAt(28, 48); got != grassBinding.ID {
		t.Fatalf("expected authored clearing tile (28,48) to be Grass (%d), got %d", grassBinding.ID, got)
	}
	if got := gen1.BiomeAt(36, 48); got != grassBinding.ID {
		t.Fatalf("expected authored clearing tile (36,48) to be Grass (%d), got %d", grassBinding.ID, got)
	}
}

func TestParamsHashCacheInvalidation(t *testing.T) {
	dir := t.TempDir()

	baseSpec := OrganicWorldSpec{
		WorldName:    "cache_test_world",
		StorageDir:   dir,
		Seed:         1001,
		FixedSeed:    true,
		WidthTiles:   WorldSizeTiny,
		HeightTiles:  WorldSizeTiny,
		TileSize:     32,
		BorderMode:   BorderOrganicRidge,
		EnabledRoles: LandlockedForestRoles(),
	}

	// 1. Cold build generates & saves.
	gen1, err := NewWorldGenerator(NewOrganicWorldProfile(baseSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("initial build failed: %v", err)
	}
	if gen1.LoadedFromCache() {
		t.Fatal("expected initial build LoadedFromCache() == false")
	}

	// 2. Matching spec hits cache.
	genHit, err := NewWorldGenerator(NewOrganicWorldProfile(baseSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("cache hit build failed: %v", err)
	}
	if !genHit.LoadedFromCache() {
		t.Fatal("expected matching spec LoadedFromCache() == true")
	}

	// 3. Changing Seed invalidates cache.
	seedSpec := baseSpec
	seedSpec.Seed = 2002
	genSeed, err := NewWorldGenerator(NewOrganicWorldProfile(seedSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("seed change build failed: %v", err)
	}
	if genSeed.LoadedFromCache() {
		t.Fatal("expected Seed change to invalidate cache")
	}
	if genSeed.Seed() != 2002 {
		t.Fatalf("expected regenerated seed 2002, got %d", genSeed.Seed())
	}

	// 4. Changing dimensions invalidates cache cleanly (no dimension mismatch error).
	sizeSpec := seedSpec
	sizeSpec.HeightTiles = WorldSizeSmall
	genSize, err := NewWorldGenerator(NewOrganicWorldProfile(sizeSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("size change build failed: %v", err)
	}
	if genSize.LoadedFromCache() {
		t.Fatal("expected size change to invalidate cache")
	}
	if tw, th := genSize.WorldTileSize(); tw != WorldSizeTiny || th != WorldSizeSmall {
		t.Fatalf("expected resized world %dx%d, got %dx%d", WorldSizeTiny, WorldSizeSmall, tw, th)
	}

	// 5. Changing BorderMode invalidates cache.
	borderSpec := sizeSpec
	borderSpec.BorderMode = BorderMistyAbyss
	genBorder, err := NewWorldGenerator(NewOrganicWorldProfile(borderSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("border change build failed: %v", err)
	}
	if genBorder.LoadedFromCache() {
		t.Fatal("expected BorderMode change to invalidate cache")
	}

	// 6. Changing EnabledRoles invalidates cache.
	rolesSpec := borderSpec
	rolesSpec.EnabledRoles = AllDefaultRoles()
	genRoles, err := NewWorldGenerator(NewOrganicWorldProfile(rolesSpec).BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("roles change build failed: %v", err)
	}
	if genRoles.LoadedFromCache() {
		t.Fatal("expected EnabledRoles change to invalidate cache")
	}

	// 7. Direct WorldGenConfig with matching ParamsHash string but different non-zero Seed rejects stale cache.
	manualDir := t.TempDir()
	biomes := testWorldBiomes()
	if gA, err := NewWorldGenerator(WorldGenConfig{
		WorldName:  "manual_hash",
		StorageDir: manualDir,
		Seed:       111,
		ChunksX:    4,
		ChunksY:    4,
		ChunkSize:  8,
		TileSize:   16,
		Biomes:     biomes,
		ParamsHash: "manual-v1",
	}); err != nil || gA.LoadedFromCache() {
		t.Fatalf("manual gA failed: err=%v cached=%v", err, gA != nil && gA.LoadedFromCache())
	}
	gB, err := NewWorldGenerator(WorldGenConfig{
		WorldName:  "manual_hash",
		StorageDir: manualDir,
		Seed:       222,
		ChunksX:    4,
		ChunksY:    4,
		ChunkSize:  8,
		TileSize:   16,
		Biomes:     biomes,
		ParamsHash: "manual-v1",
	})
	if err != nil {
		t.Fatalf("manual gB failed: %v", err)
	}
	if gB.LoadedFromCache() || gB.Seed() != 222 {
		t.Fatalf("expected seed mismatch with non-empty ParamsHash to regenerate seed=222, got cached=%v seed=%d",
			gB.LoadedFromCache(), gB.Seed())
	}
}

func TestWorldTilesetConstructorsAndPainter(t *testing.T) {
	// 1. NewDefaultWorldTileset(32)
	wt, err := NewDefaultWorldTileset(32)
	if err != nil {
		t.Fatalf("NewDefaultWorldTileset(32) failed: %v", err)
	}
	defer wt.Dispose()

	if wt.TileSize != 32 {
		t.Fatalf("TileSize = %d, want 32", wt.TileSize)
	}
	if len(wt.TileTextures) != 18 {
		t.Fatalf("expected 18 TileTextures (1..18), got %d", len(wt.TileTextures))
	}
	for id := uint16(1); id <= 18; id++ {
		img := wt.TileTextures[id]
		if img == nil {
			t.Fatalf("TileTextures[%d] is nil", id)
		}
		if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
			t.Fatalf("TileTextures[%d] bounds = %dx%d, want 32x32", id, b.Dx(), b.Dy())
		}
	}
	if len(wt.RoleMaterials) != biomeRoleCount {
		t.Fatalf("expected %d RoleMaterials, got %d", biomeRoleCount, len(wt.RoleMaterials))
	}
	if wt.DualTileset == nil || wt.DualTileset.MaterialCount() != biomeRoleCount {
		t.Fatalf("expected DualTileset with %d materials", biomeRoleCount)
	}
	atlas := wt.DualTileset.Atlas()
	if atlas == nil {
		t.Fatal("expected non-nil DualTileset atlas")
	}
	if b := atlas.Bounds(); b.Dx() != 16*32 || b.Dy() != biomeRoleCount*32 {
		t.Fatalf("default atlas bounds = %dx%d, want %dx%d", b.Dx(), b.Dy(), 16*32, biomeRoleCount*32)
	}

	// Verify profile + default tileset painter + overlay runs cleanly on a chunk image.
	profile := NewOrganicWorldProfile(OrganicWorldSpec{
		WorldName:    "tileset_paint_test",
		Seed:         555,
		FixedSeed:    true,
		WidthTiles:   WorldSizeTiny,
		HeightTiles:  WorldSizeTiny,
		TileSize:     32,
		EnabledRoles: AllDefaultRoles(),
		RiverCount:   1,
		LakeCount:    1,
	})
	gen, err := NewWorldGenerator(profile.BuildWorldGenConfig())
	if err != nil {
		t.Fatalf("NewWorldGenerator failed: %v", err)
	}

	overlayCalled := 0
	painter := wt.NewPainter(gen, profile.BiomeToMaterialFunc(wt), func(dst *ebiten.Image, chunk *WorldChunk, tileSize int) {
		overlayCalled++
	})
	chunkDst := ebiten.NewImage(16*32, 16*32)
	defer chunkDst.Deallocate()
	painter(chunkDst, gen.ChunkAt(1, 1), 32)
	if overlayCalled != 1 {
		t.Fatalf("expected painter overlay called once, got %d", overlayCalled)
	}

	// 2. NewWorldTilesetFromMaterials(32, ...)
	rockImg := ebiten.NewImage(32, 32)
	defer rockImg.Deallocate()
	rockImg.Fill(color.RGBA{R: 110, G: 105, B: 98, A: 255})

	grassImg := ebiten.NewImage(32, 32)
	defer grassImg.Deallocate()
	grassImg.Fill(color.RGBA{R: 64, G: 148, B: 68, A: 255})

	customMask := NewDualGridMask(32, DualMaskFoliage)
	defer customMask.Deallocate()

	matWT := NewWorldTilesetFromMaterials(32, []WorldMaterialSpec{
		{Name: "Rock", Role: BiomeRoleRocky, TileID: 1, TileImage: rockImg, MaskPreset: DualMaskRocky},
		{Name: "Grass", Role: BiomeRoleGrass, TileID: 2, TileImage: grassImg, CustomMask: customMask},
	})
	defer matWT.Dispose()
	if matWT.DualTileset == nil || matWT.DualTileset.MaterialCount() != 2 {
		t.Fatalf("expected 2 materials in custom tileset")
	}
	if b := matWT.DualTileset.Atlas().Bounds(); b.Dx() != 16*32 || b.Dy() != 2*32 {
		t.Fatalf("custom materials atlas bounds = %dx%d, want 512x64", b.Dx(), b.Dy())
	}
	if matWT.TileTextures[1] != rockImg || matWT.TileTextures[2] != grassImg {
		t.Fatal("expected TileTextures to reference registered material images")
	}

	// 3. NewWorldTilesetFromStrip
	strip := ebiten.NewImage(3*32, 32)
	defer strip.Deallocate()
	strip.Fill(color.RGBA{R: 80, G: 120, B: 90, A: 255})
	stripWT := NewWorldTilesetFromStrip(strip, 32, []WorldStripRoleSpec{
		{Name: "Mud", Role: BiomeRoleMud, Col: 0, TileID: 10, MaskPreset: DualMaskOrganic},
		{Name: "Grass", Role: BiomeRoleGrass, Col: 1, TileID: 11, MaskPreset: DualMaskOrganic},
		{Name: "Rocky", Role: BiomeRoleRocky, Col: 2, TileID: 12, MaskPreset: DualMaskRocky},
	})
	defer stripWT.Dispose()
	if stripWT.DualTileset.MaterialCount() != 3 {
		t.Fatalf("expected 3 materials in strip tileset, got %d", stripWT.DualTileset.MaterialCount())
	}
	if b := stripWT.DualTileset.Atlas().Bounds(); b.Dx() != 16*32 || b.Dy() != 3*32 {
		t.Fatalf("strip atlas bounds = %dx%d, want 512x96", b.Dx(), b.Dy())
	}
}

func BenchmarkClampToOrganicBasin(b *testing.B) {
	profile := NewOrganicWorldProfile(OrganicWorldSpec{
		WorldName:    "bench_organic",
		Seed:         123,
		FixedSeed:    true,
		WidthTiles:   WorldSizeLarge,
		HeightTiles:  WorldSizeLarge,
		TileSize:     32,
		BorderMode:   BorderOrganicRidge,
		EnabledRoles: LandlockedForestRoles(),
	})

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		_, _, _ = profile.ClampToOrganicBasin(64.0+float64(i&63), 64.0, 48.0)
	}
}
