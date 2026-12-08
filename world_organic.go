package katsu2d

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image/color"
	"math"

	"github.com/edwinsyarief/katsu2d/opensimplex"
)

// Supported world dimension constants in tiles (exact multiples of ChunkSize = 16).
const (
	WorldSizeTiny     = 64   // 4 chunks,  2,048 px (static sunlit intro forest / corridor)
	WorldSizeSmall    = 96   // 6 chunks,  3,072 px (intro valley / clearing)
	WorldSizeCompact  = 160  // 10 chunks, 5,120 px
	WorldSizeStandard = 224  // 14 chunks, 7,168 px
	WorldSizeLarge    = 400  // 25 chunks, 12,800 px
	WorldSizeHuge     = 512  // 32 chunks, 16,384 px
	WorldSizeMassive  = 768  // 48 chunks, 24,576 px
	WorldSizeMax      = 1024 // 64 chunks, 32,768 px (max safe 2x LUT = 2048x2048)
)

// SupportedWorldSizes lists all standard supported world side lengths in tiles.
var SupportedWorldSizes = []int{
	WorldSizeTiny,
	WorldSizeSmall,
	WorldSizeCompact,
	WorldSizeStandard,
	WorldSizeLarge,
	WorldSizeHuge,
	WorldSizeMassive,
	WorldSizeMax,
}

// NormalizeWorldTiles clamps tiles to [WorldSizeTiny, WorldSizeMax] and rounds
// cleanly to the nearest multiple of ChunkSize (16).
func NormalizeWorldTiles(tiles int) int {
	if tiles <= WorldSizeTiny {
		return WorldSizeTiny
	}
	if tiles >= WorldSizeMax {
		return WorldSizeMax
	}
	rounded := ((tiles + defaultChunkSize/2) / defaultChunkSize) * defaultChunkSize
	if rounded < WorldSizeTiny {
		return WorldSizeTiny
	}
	if rounded > WorldSizeMax {
		return WorldSizeMax
	}
	return rounded
}

// WorldBorderMode controls how the outer organic perimeter of a world is shaped.
type WorldBorderMode uint8

const (
	// BorderAuto resolves to BorderOcean when ocean roles are enabled, or
	// BorderOrganicRidge for landlocked worlds.
	BorderAuto WorldBorderMode = iota
	// BorderOcean wraps an irregular domain-warped island coastline in shallow water and deep ocean.
	BorderOcean
	// BorderOrganicRidge rings a landlocked world's organic non-square perimeter
	// with an impassable rocky cliff/boulder ridge and border forest.
	BorderOrganicRidge
	// BorderMistyAbyss rings a landlocked world with a dense impenetrable forest
	// edge transitioning into a misty void/chasm boundary.
	BorderMistyAbyss
)

// String returns a human-readable identifier for the border mode.
func (m WorldBorderMode) String() string {
	switch m {
	case BorderOcean:
		return "ocean"
	case BorderOrganicRidge:
		return "organic_ridge"
	case BorderMistyAbyss:
		return "misty_abyss"
	default:
		return "auto"
	}
}

// BiomeRole identifies a game-agnostic semantic terrain role used for organic
// classification, authored paths/clearings, and tileset binding.
type BiomeRole uint8

const (
	BiomeRoleDeepOcean BiomeRole = iota
	BiomeRoleShallowWater
	BiomeRoleBeach
	BiomeRoleGrass
	BiomeRoleForest
	BiomeRoleRocky
	BiomeRoleMud
	BiomeRoleTundra
	BiomeRoleSnow
	BiomeRoleIce
	BiomeRoleRiver
	BiomeRoleLake
)

const biomeRoleCount = 12

// String returns the canonical lowercase name of the BiomeRole.
func (r BiomeRole) String() string {
	switch r {
	case BiomeRoleDeepOcean:
		return "deep_ocean"
	case BiomeRoleShallowWater:
		return "shallow_water"
	case BiomeRoleBeach:
		return "beach"
	case BiomeRoleGrass:
		return "grass"
	case BiomeRoleForest:
		return "forest"
	case BiomeRoleRocky:
		return "rocky"
	case BiomeRoleMud:
		return "mud"
	case BiomeRoleTundra:
		return "tundra"
	case BiomeRoleSnow:
		return "snow"
	case BiomeRoleIce:
		return "ice"
	case BiomeRoleRiver:
		return "river"
	case BiomeRoleLake:
		return "lake"
	default:
		return "unknown"
	}
}

// BiomeRoleBinding binds a semantic BiomeRole to a game-chosen BiomeID,
// display name, tile palette, and minimap color.
type BiomeRoleBinding struct {
	Role           BiomeRole
	ID             BiomeID
	Name           string
	BaseTileID     uint16
	VariantTileIDs []uint16
	Color          color.RGBA
}

// AllDefaultRoles returns a freshly allocated role-enable map with all 12 BiomeRoles enabled.
func AllDefaultRoles() map[BiomeRole]bool {
	m := make(map[BiomeRole]bool, biomeRoleCount)
	for r := range BiomeRole(biomeRoleCount) {
		m[r] = true
	}
	return m
}

// LandlockedForestRoles returns a freshly allocated role-enable map containing
// only Rocky, Mud, Grass, and Forest (zero ocean, river, lake, beach, or polar roles).
func LandlockedForestRoles() map[BiomeRole]bool {
	return map[BiomeRole]bool{
		BiomeRoleRocky:  true,
		BiomeRoleMud:    true,
		BiomeRoleGrass:  true,
		BiomeRoleForest: true,
	}
}

// DefaultOrganicBiomeBindings returns the canonical 12-role biome binding set
// matching default_world_tileset_32x32.png and synthesized extended roles.
func DefaultOrganicBiomeBindings() []BiomeRoleBinding {
	return []BiomeRoleBinding{
		{
			Role:       BiomeRoleDeepOcean,
			ID:         BiomeID(BiomeRoleDeepOcean),
			Name:       "Deep Ocean",
			BaseTileID: 1,
			Color:      color.RGBA{R: 18, G: 52, B: 98, A: 255},
		},
		{
			Role:           BiomeRoleShallowWater,
			ID:             BiomeID(BiomeRoleShallowWater),
			Name:           "Shallow Water",
			BaseTileID:     2,
			VariantTileIDs: []uint16{3},
			Color:          color.RGBA{R: 42, G: 138, B: 168, A: 255},
		},
		{
			Role:           BiomeRoleBeach,
			ID:             BiomeID(BiomeRoleBeach),
			Name:           "Sandy Beach",
			BaseTileID:     4,
			VariantTileIDs: []uint16{5},
			Color:          color.RGBA{R: 230, G: 204, B: 132, A: 255},
		},
		{
			Role:           BiomeRoleGrass,
			ID:             BiomeID(BiomeRoleGrass),
			Name:           "Meadow Grass",
			BaseTileID:     6,
			VariantTileIDs: []uint16{7, 8},
			Color:          color.RGBA{R: 96, G: 178, B: 76, A: 255},
		},
		{
			Role:           BiomeRoleForest,
			ID:             BiomeID(BiomeRoleForest),
			Name:           "Woodland Forest",
			BaseTileID:     9,
			VariantTileIDs: []uint16{10},
			Color:          color.RGBA{R: 44, G: 122, B: 64, A: 255},
		},
		{
			Role:           BiomeRoleRocky,
			ID:             BiomeID(BiomeRoleRocky),
			Name:           "Rocky Highlands",
			BaseTileID:     11,
			VariantTileIDs: []uint16{12},
			Color:          color.RGBA{R: 136, G: 98, B: 64, A: 255},
		},
		{
			Role:       BiomeRoleMud,
			ID:         BiomeID(BiomeRoleMud),
			Name:       "Damp Mudlands",
			BaseTileID: 13,
			Color:      color.RGBA{R: 84, G: 66, B: 46, A: 255},
		},
		{
			Role:       BiomeRoleTundra,
			ID:         BiomeID(BiomeRoleTundra),
			Name:       "Frosted Tundra",
			BaseTileID: 14,
			Color:      color.RGBA{R: 98, G: 112, B: 106, A: 255},
		},
		{
			Role:       BiomeRoleSnow,
			ID:         BiomeID(BiomeRoleSnow),
			Name:       "Polar Snowfield",
			BaseTileID: 15,
			Color:      color.RGBA{R: 186, G: 196, B: 204, A: 255},
		},
		{
			Role:       BiomeRoleIce,
			ID:         BiomeID(BiomeRoleIce),
			Name:       "Glacial Ice",
			BaseTileID: 16,
			Color:      color.RGBA{R: 112, G: 148, B: 168, A: 255},
		},
		{
			Role:       BiomeRoleRiver,
			ID:         BiomeID(BiomeRoleRiver),
			Name:       "Flowing River",
			BaseTileID: 17,
			Color:      color.RGBA{R: 48, G: 112, B: 124, A: 255},
		},
		{
			Role:       BiomeRoleLake,
			ID:         BiomeID(BiomeRoleLake),
			Name:       "Calm Lake",
			BaseTileID: 18,
			Color:      color.RGBA{R: 34, G: 82, B: 98, A: 255},
		},
	}
}

// WorldPathSpec defines an authored trail or corridor stamped in tile coordinates.
type WorldPathSpec struct {
	Points        []Point
	WidthTiles    float64
	Role          BiomeRole
	OrganicJitter float64
}

// WorldClearingSpec defines an authored circular/organic clearing stamped in tile coordinates.
type WorldClearingSpec struct {
	Center        Point
	RadiusTiles   float64
	Role          BiomeRole
	OrganicJitter float64
}

// OrganicWorldSpec configures an organic, non-square capable procedural or authored world.
type OrganicWorldSpec struct {
	WorldName  string
	StorageDir string
	Seed       int64
	FixedSeed  bool

	WidthTiles  int
	HeightTiles int
	ChunkSize   int
	TileSize    int

	BorderMode   WorldBorderMode
	EnabledRoles map[BiomeRole]bool
	Bindings     []BiomeRoleBinding

	PolarCapsEnabled bool
	IceLat           float64
	SnowLat          float64
	TundraLat        float64

	SeaLevel       float64
	DeepSeaLevel   float64
	BeachBand      float64
	RockyThresh    float64
	ForestMoistCut float64
	MudMoistCut    float64
	ElevBias       float64
	EdgeRadius     float64
	EdgeDrop       float64

	ElevationScale   float64
	MoistureScale    float64
	TemperatureScale float64
	Octaves          int

	RiverCount       int
	LakeCount        int
	TreeDensityScale float64

	AuthoredPaths     []WorldPathSpec
	AuthoredClearings []WorldClearingSpec
	ExtraPostGenerate func(g *WorldGenerator)
}

// OrganicWorldProfile holds a normalized OrganicWorldSpec, resolved role bindings,
// deterministic perimeter noise samplers, and zero-allocation runtime basin queries.
type OrganicWorldProfile struct {
	spec        OrganicWorldSpec
	borderMode  WorldBorderMode
	widthTiles  int
	heightTiles int
	chunksX     int
	chunksY     int
	chunkSize   int
	tileSize    int

	enabled     [biomeRoleCount]bool
	hasBinding  [biomeRoleCount]bool
	bindings    [biomeRoleCount]BiomeRoleBinding
	biomeToRole [256]int8

	basinNoiseA opensimplex.Noise
	basinNoiseB opensimplex.Noise
	basinNoiseC opensimplex.Noise
	paramsHash  string
}

// NewOrganicWorldProfile normalizes spec, resolves border defaults and role bindings,
// and precomputes the deterministic ParamsHash and basin noise samplers.
func NewOrganicWorldProfile(spec OrganicWorldSpec) *OrganicWorldProfile {
	norm := normalizeOrganicWorldSpec(spec)

	p := &OrganicWorldProfile{
		spec:        norm,
		chunkSize:   norm.ChunkSize,
		tileSize:    norm.TileSize,
		basinNoiseA: opensimplex.NewNormalized(mixSeed(norm.Seed, 0x243f6a8885a308d3)),
		basinNoiseB: opensimplex.NewNormalized(mixSeed(norm.Seed, 0x13198a2e03707344)),
		basinNoiseC: opensimplex.NewNormalized(mixSeed(norm.Seed, 0xa4093822299f31d0)),
	}

	for i := range p.biomeToRole {
		p.biomeToRole[i] = -1
	}

	// Register bindings first (ordered by spec.Bindings).
	for _, b := range norm.Bindings {
		if int(b.Role) >= biomeRoleCount {
			continue
		}
		if !p.hasBinding[b.Role] {
			cp := b
			if len(b.VariantTileIDs) > 0 {
				cp.VariantTileIDs = make([]uint16, len(b.VariantTileIDs))
				copy(cp.VariantTileIDs, b.VariantTileIDs)
			}
			p.bindings[b.Role] = cp
			p.hasBinding[b.Role] = true
			p.biomeToRole[b.ID] = int8(b.Role)
		}
	}

	// Fill any unbound roles from DefaultOrganicBiomeBindings so fallback lookup never misses.
	for _, def := range DefaultOrganicBiomeBindings() {
		if !p.hasBinding[def.Role] {
			p.bindings[def.Role] = def
			p.hasBinding[def.Role] = true
			if p.biomeToRole[def.ID] == -1 {
				p.biomeToRole[def.ID] = int8(def.Role)
			}
		}
	}

	// Resolve enabled roles.
	if spec.EnabledRoles == nil {
		for _, b := range norm.Bindings {
			if int(b.Role) < biomeRoleCount {
				p.enabled[b.Role] = true
			}
		}
	} else {
		anyEnabled := false
		for role, on := range spec.EnabledRoles {
			if on && int(role) < biomeRoleCount {
				p.enabled[role] = true
				anyEnabled = true
			}
		}
		if !anyEnabled {
			p.enabled[BiomeRoleGrass] = true
		}
	}

	// Resolve BorderMode default.
	if norm.BorderMode == BorderAuto {
		if p.enabled[BiomeRoleDeepOcean] || p.enabled[BiomeRoleShallowWater] {
			p.borderMode = BorderOcean
		} else {
			p.borderMode = BorderOrganicRidge
		}
	} else {
		p.borderMode = norm.BorderMode
	}

	// Resolve exact chunk counts and tile counts.
	if norm.ChunkSize == defaultChunkSize {
		p.chunksX = norm.WidthTiles / p.chunkSize
		p.chunksY = norm.HeightTiles / p.chunkSize
	} else {
		p.chunksX = max(1, (norm.WidthTiles+p.chunkSize-1)/p.chunkSize)
		p.chunksY = max(1, (norm.HeightTiles+p.chunkSize-1)/p.chunkSize)
	}
	p.widthTiles = p.chunksX * p.chunkSize
	p.heightTiles = p.chunksY * p.chunkSize
	p.spec.WidthTiles = p.widthTiles
	p.spec.HeightTiles = p.heightTiles
	p.paramsHash = p.computeParamsHash()

	return p
}

func normalizeOrganicWorldSpec(spec OrganicWorldSpec) OrganicWorldSpec {
	if spec.WorldName == "" {
		spec.WorldName = "organic_world"
	}
	if spec.WidthTiles <= 0 {
		spec.WidthTiles = WorldSizeCompact
	} else {
		spec.WidthTiles = NormalizeWorldTiles(spec.WidthTiles)
	}
	if spec.HeightTiles <= 0 {
		spec.HeightTiles = spec.WidthTiles
	} else {
		spec.HeightTiles = NormalizeWorldTiles(spec.HeightTiles)
	}
	if spec.ChunkSize <= 0 {
		spec.ChunkSize = defaultChunkSize
	}
	if spec.TileSize <= 0 {
		spec.TileSize = defaultTileSize
	}
	if len(spec.Bindings) == 0 {
		spec.Bindings = DefaultOrganicBiomeBindings()
	} else {
		cp := make([]BiomeRoleBinding, len(spec.Bindings))
		copy(cp, spec.Bindings)
		spec.Bindings = cp
	}

	if spec.IceLat <= 0 {
		spec.IceLat = 0.68
	}
	if spec.SnowLat <= 0 {
		spec.SnowLat = 0.54
	}
	if spec.TundraLat <= 0 {
		spec.TundraLat = 0.42
	}
	if spec.SeaLevel <= 0 {
		spec.SeaLevel = 0.42
	}
	if spec.DeepSeaLevel <= 0 {
		spec.DeepSeaLevel = 0.34
	}
	if spec.DeepSeaLevel >= spec.SeaLevel {
		spec.DeepSeaLevel = max(0.05, spec.SeaLevel-0.06)
	}
	if spec.BeachBand <= 0 {
		spec.BeachBand = 0.045
	}
	if spec.RockyThresh <= 0 {
		spec.RockyThresh = 0.60
	}
	if spec.ForestMoistCut <= 0 {
		spec.ForestMoistCut = 0.52
	}
	if spec.MudMoistCut <= 0 {
		spec.MudMoistCut = 0.59
	}
	if spec.EdgeRadius <= 0 {
		spec.EdgeRadius = 0.78
	}
	if spec.EdgeDrop <= 0 {
		spec.EdgeDrop = 0.52
	}
	if spec.ElevationScale <= 0 {
		spec.ElevationScale = 0.020
	}
	if spec.MoistureScale <= 0 {
		spec.MoistureScale = 0.017
	}
	if spec.TemperatureScale <= 0 {
		spec.TemperatureScale = 0.016
	}
	if spec.Octaves <= 0 {
		spec.Octaves = defaultOctaves
	}
	if spec.RiverCount < 0 {
		spec.RiverCount = 0
	}
	if spec.LakeCount < 0 {
		spec.LakeCount = 0
	}
	if spec.TreeDensityScale <= 0 {
		spec.TreeDensityScale = 1.0
	}
	if len(spec.AuthoredPaths) > 0 {
		paths := make([]WorldPathSpec, len(spec.AuthoredPaths))
		for i, ps := range spec.AuthoredPaths {
			paths[i] = ps
			if len(ps.Points) > 0 {
				pts := make([]Point, len(ps.Points))
				copy(pts, ps.Points)
				paths[i].Points = pts
			}
		}
		spec.AuthoredPaths = paths
	}
	if len(spec.AuthoredClearings) > 0 {
		clears := make([]WorldClearingSpec, len(spec.AuthoredClearings))
		copy(clears, spec.AuthoredClearings)
		spec.AuthoredClearings = clears
	}
	return spec
}

// WidthTiles returns the normalized world width in tiles.
func (p *OrganicWorldProfile) WidthTiles() int {
	if p == nil {
		return 0
	}
	return p.widthTiles
}

// HeightTiles returns the normalized world height in tiles.
func (p *OrganicWorldProfile) HeightTiles() int {
	if p == nil {
		return 0
	}
	return p.heightTiles
}

// TileSize returns the configured tile size in pixels.
func (p *OrganicWorldProfile) TileSize() int {
	if p == nil {
		return 0
	}
	return p.tileSize
}

// ChunkSize returns the configured chunk size in tiles.
func (p *OrganicWorldProfile) ChunkSize() int {
	if p == nil {
		return 0
	}
	return p.chunkSize
}

// BorderMode returns the resolved WorldBorderMode (never BorderAuto).
func (p *OrganicWorldProfile) BorderMode() WorldBorderMode {
	if p == nil {
		return BorderAuto
	}
	return p.borderMode
}

// IsRoleEnabled reports whether role is enabled in this profile.
func (p *OrganicWorldProfile) IsRoleEnabled(role BiomeRole) bool {
	if p == nil || int(role) >= biomeRoleCount {
		return false
	}
	return p.enabled[role]
}

// BindingForRole returns the resolved BiomeRoleBinding for role, if registered.
func (p *OrganicWorldProfile) BindingForRole(role BiomeRole) (BiomeRoleBinding, bool) {
	if p == nil || int(role) >= biomeRoleCount || !p.hasBinding[role] {
		return BiomeRoleBinding{}, false
	}
	return p.bindings[role], true
}

// RoleForBiome maps a BiomeID back to its semantic BiomeRole, or (0, false) if unbound.
func (p *OrganicWorldProfile) RoleForBiome(id BiomeID) (BiomeRole, bool) {
	if p == nil {
		return 0, false
	}
	r := p.biomeToRole[id]
	if r < 0 {
		return 0, false
	}
	return BiomeRole(r), true
}

// ParamsHash returns a deterministic 16-character lowercase hex digest covering all
// generation-relevant fields of OrganicWorldSpec.
func (p *OrganicWorldProfile) ParamsHash() string {
	if p == nil {
		return ""
	}
	return p.paramsHash
}

func (p *OrganicWorldProfile) computeParamsHash() string {
	h := sha256.New()
	var buf [8]byte

	writeStr := func(s string) {
		binary.LittleEndian.PutUint64(buf[:], uint64(len(s)))
		_, _ = h.Write(buf[:])
		_, _ = h.Write([]byte(s))
	}
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:], v)
		_, _ = h.Write(buf[:])
	}
	writeF64 := func(v float64) {
		if v == 0 {
			v = 0
		}
		writeU64(math.Float64bits(v))
	}
	writeBool := func(b bool) {
		if b {
			writeU64(1)
		} else {
			writeU64(0)
		}
	}

	writeStr("katsu2d-organic-v1")
	writeStr(p.spec.WorldName)
	writeU64(uint64(p.spec.Seed))
	writeBool(p.spec.FixedSeed)
	writeU64(uint64(p.widthTiles))
	writeU64(uint64(p.heightTiles))
	writeU64(uint64(p.chunkSize))
	writeU64(uint64(p.tileSize))
	writeU64(uint64(p.spec.BorderMode))
	writeU64(uint64(p.borderMode))

	for r := range BiomeRole(biomeRoleCount) {
		writeBool(p.enabled[r])
		if p.hasBinding[r] {
			b := p.bindings[r]
			writeU64(uint64(b.Role))
			writeU64(uint64(b.ID))
			writeStr(b.Name)
			writeU64(uint64(b.BaseTileID))
			writeU64(uint64(len(b.VariantTileIDs)))
			for _, vid := range b.VariantTileIDs {
				writeU64(uint64(vid))
			}
			writeU64(uint64(b.Color.R) | uint64(b.Color.G)<<8 | uint64(b.Color.B)<<16 | uint64(b.Color.A)<<24)
		}
	}

	writeBool(p.spec.PolarCapsEnabled)
	writeF64(p.spec.IceLat)
	writeF64(p.spec.SnowLat)
	writeF64(p.spec.TundraLat)

	writeF64(p.spec.SeaLevel)
	writeF64(p.spec.DeepSeaLevel)
	writeF64(p.spec.BeachBand)
	writeF64(p.spec.RockyThresh)
	writeF64(p.spec.ForestMoistCut)
	writeF64(p.spec.MudMoistCut)
	writeF64(p.spec.ElevBias)
	writeF64(p.spec.EdgeRadius)
	writeF64(p.spec.EdgeDrop)

	writeF64(p.spec.ElevationScale)
	writeF64(p.spec.MoistureScale)
	writeF64(p.spec.TemperatureScale)
	writeU64(uint64(p.spec.Octaves))

	writeU64(uint64(p.spec.RiverCount))
	writeU64(uint64(p.spec.LakeCount))
	writeF64(p.spec.TreeDensityScale)

	writeU64(uint64(len(p.spec.AuthoredPaths)))
	for _, ps := range p.spec.AuthoredPaths {
		writeU64(uint64(ps.Role))
		writeF64(ps.WidthTiles)
		writeF64(ps.OrganicJitter)
		writeU64(uint64(len(ps.Points)))
		for _, pt := range ps.Points {
			writeF64(pt.X)
			writeF64(pt.Y)
		}
	}

	writeU64(uint64(len(p.spec.AuthoredClearings)))
	for _, cs := range p.spec.AuthoredClearings {
		writeU64(uint64(cs.Role))
		writeF64(cs.Center.X)
		writeF64(cs.Center.Y)
		writeF64(cs.RadiusTiles)
		writeF64(cs.OrganicJitter)
	}

	writeBool(p.spec.ExtraPostGenerate != nil)

	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// HasWater reports whether the configured world can contain water (oceans, rivers, or lakes).
func (p *OrganicWorldProfile) HasWater() bool {
	if p == nil {
		return false
	}
	if p.enabled[BiomeRoleDeepOcean] || p.enabled[BiomeRoleShallowWater] {
		return true
	}
	if p.enabled[BiomeRoleRiver] && (p.spec.RiverCount > 0 || p.spec.ExtraPostGenerate != nil) {
		return true
	}
	if p.enabled[BiomeRoleLake] && (p.spec.LakeCount > 0 || p.spec.ExtraPostGenerate != nil) {
		return true
	}
	return false
}

// BasinSignedDistTiles evaluates the continuous signed distance in tile units from
// continuous tile position (tx, ty) to the irregular domain-warped playable basin edge.
// Values < 0 lie inside the playable basin; values >= 0 lie in the organic border.
func (p *OrganicWorldProfile) BasinSignedDistTiles(tx, ty float64) float64 {
	if p == nil || p.widthTiles <= 0 || p.heightTiles <= 0 {
		return 0
	}
	halfW := float64(p.widthTiles) * 0.5
	halfH := float64(p.heightTiles) * 0.5
	dx := (tx - halfW) / halfW
	dy := (ty - halfH) / halfH
	rBase := math.Hypot(dx, dy)

	baseLimit := Clamp(p.spec.EdgeRadius+0.06, 0.68, 0.88)
	if rBase < 1e-9 {
		return -baseLimit * min(halfW, halfH)
	}

	ux := dx / rBase
	uy := dy / rBase

	// Unit-circle angular warping (zero ±pi branch seam) + low-frequency spatial coves.
	nAng1 := p.basinNoiseA.Eval2(ux*2.15+3.7, uy*2.15-2.9) - 0.5
	nAng2 := p.basinNoiseB.Eval2(ux*4.40-1.3, uy*4.40+4.1) - 0.5
	spatScale := 4.5 / max(halfW, halfH)
	nSpat := p.basinNoiseC.Eval2((tx-halfW)*spatScale, (ty-halfH)*spatScale) - 0.5

	warp := Clamp(nAng1*0.17+nAng2*0.09+nSpat*0.12, -0.16, 0.14)
	rLimit := Clamp(baseLimit+warp, 0.56, 0.94)

	radialScale := math.Hypot(halfW*ux, halfH*uy)
	return (rBase - rLimit) * radialScale
}

// IsInPlayableBasin reports whether tile (tx, ty) lies strictly inside the organic playable basin.
func (p *OrganicWorldProfile) IsInPlayableBasin(tx, ty int) bool {
	if p == nil || tx < 0 || ty < 0 || tx >= p.widthTiles || ty >= p.heightTiles {
		return false
	}
	return p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) < 0
}

// BorderDistanceAtWorld returns the signed world-pixel distance from (wx, wy) to the
// organic perimeter (> 0 inside the playable basin, <= 0 inside the border ridge/abyss/sea).
func (p *OrganicWorldProfile) BorderDistanceAtWorld(wx, wy float64) float64 {
	if p == nil || p.tileSize <= 0 {
		return 0
	}
	invTS := 1.0 / float64(p.tileSize)
	return -p.BasinSignedDistTiles(wx*invTS, wy*invTS) * float64(p.tileSize)
}

// ClampToOrganicBasin pushes (wx, wy) smoothly inward by at least marginPx along the
// local organic perimeter gradient whenever it ventures within marginPx of (or outside)
// the irregular border, allowing actors to slide naturally along coves and ridges.
func (p *OrganicWorldProfile) ClampToOrganicBasin(wx, wy, marginPx float64) (float64, float64, bool) {
	if p == nil || p.tileSize <= 0 || p.widthTiles <= 0 || p.heightTiles <= 0 {
		return wx, wy, false
	}
	if marginPx < 0 {
		marginPx = 0
	}
	if p.BorderDistanceAtWorld(wx, wy) >= marginPx {
		return wx, wy, false
	}

	worldW := float64(p.widthTiles * p.tileSize)
	worldH := float64(p.heightTiles * p.tileSize)
	centerX := worldW * 0.5
	centerY := worldH * 0.5
	eps := max(2.0, float64(p.tileSize)*0.25)

	cx, cy := wx, wy
	for range 4 {
		d := p.BorderDistanceAtWorld(cx, cy)
		if d >= marginPx {
			break
		}
		gx := (p.BorderDistanceAtWorld(cx+eps, cy) - p.BorderDistanceAtWorld(cx-eps, cy)) / (2.0 * eps)
		gy := (p.BorderDistanceAtWorld(cx, cy+eps) - p.BorderDistanceAtWorld(cx, cy-eps)) / (2.0 * eps)
		gLen := math.Hypot(gx, gy)

		var nx, ny float64
		if gLen >= 1e-5 {
			nx = gx / gLen
			ny = gy / gLen
		} else {
			dx := centerX - cx
			dy := centerY - cy
			dCenter := math.Hypot(dx, dy)
			if dCenter < 1e-6 {
				break
			}
			nx = dx / dCenter
			ny = dy / dCenter
		}

		step := (marginPx - d) * 1.04
		cx += nx * step
		cy += ny * step
	}

	// Safety fallback if marginPx exceeds local curvature radius: pull directly toward center.
	if p.BorderDistanceAtWorld(cx, cy) < marginPx-0.5 {
		d := p.BorderDistanceAtWorld(cx, cy)
		dx := centerX - cx
		dy := centerY - cy
		dCenter := math.Hypot(dx, dy)
		if dCenter > 1e-6 {
			push := min(dCenter, marginPx-d)
			cx += (dx / dCenter) * push
			cy += (dy / dCenter) * push
		}
	}

	cx = Clamp(cx, 0, worldW)
	cy = Clamp(cy, 0, worldH)
	return cx, cy, true
}

// BuildWorldGenConfig constructs a complete WorldGenConfig bound to this profile's
// dimensions, ParamsHash, organic perimeter classifier, and post-generation pipeline.
func (p *OrganicWorldProfile) BuildWorldGenConfig() WorldGenConfig {
	biomes := make([]BiomeDef, 0, biomeRoleCount)
	for r := range BiomeRole(biomeRoleCount) {
		if !p.enabled[r] {
			continue
		}
		b := p.bindings[r]
		var variants []uint16
		if len(b.VariantTileIDs) > 0 {
			variants = make([]uint16, len(b.VariantTileIDs))
			copy(variants, b.VariantTileIDs)
		}
		biomes = append(biomes, BiomeDef{
			ID:             b.ID,
			Name:           b.Name,
			BaseTileID:     b.BaseTileID,
			VariantTileIDs: variants,
			Color:          b.Color,
		})
	}

	poolTarget := min(256, max(defaultMaxPooledImages, p.chunksX*p.chunksY))

	return WorldGenConfig{
		WorldName:          p.spec.WorldName,
		Seed:               p.spec.Seed,
		StorageDir:         p.spec.StorageDir,
		ChunksX:            p.chunksX,
		ChunksY:            p.chunksY,
		ChunkSize:          p.chunkSize,
		TileSize:           p.tileSize,
		LoadMarginChunks:   defaultLoadMargin,
		UnloadMarginChunks: defaultUnloadMargin,
		MaxPooledImages:    poolTarget,
		ElevationScale:     p.spec.ElevationScale,
		MoistureScale:      p.spec.MoistureScale,
		TemperatureScale:   p.spec.TemperatureScale,
		Octaves:            p.spec.Octaves,
		Biomes:             biomes,
		ParamsHash:         p.paramsHash,
		Classifier:         p.classifyTile,
		PostGenerate:       p.runPostGenerate,
	}
}

func (p *OrganicWorldProfile) classifyTile(tx, ty int, elev, moist, temp float64) BiomeID {
	sdTiles := p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5)
	lat := organicTileLatitude(ty, p.heightTiles)
	polarFactor := lat + (0.5-temp)*0.22 + (elev-0.5)*0.10
	e := elev + p.spec.ElevBias

	switch p.borderMode {
	case BorderOcean:
		transTiles := Clamp(float64(min(p.widthTiles, p.heightTiles))*0.06, 3.0, 12.0)
		if sdTiles >= 0 {
			targetWater := p.spec.SeaLevel - 0.01 - sdTiles*(0.055*p.spec.EdgeDrop/0.52)
			e = min(e, targetWater)
			if p.spec.PolarCapsEnabled && p.enabled[BiomeRoleIce] {
				if (lat >= p.spec.IceLat && polarFactor > 0.77) || (lat >= p.spec.IceLat-0.04 && e >= p.spec.DeepSeaLevel-0.02 && polarFactor > 0.74) {
					return p.bindings[BiomeRoleIce].ID
				}
			}
			if e < p.spec.DeepSeaLevel {
				return p.pickRoleID(BiomeRoleDeepOcean, BiomeRoleShallowWater, BiomeRoleRocky, BiomeRoleGrass)
			}
			return p.pickRoleID(BiomeRoleShallowWater, BiomeRoleDeepOcean, BiomeRoleRocky, BiomeRoleGrass)
		}
		if sdTiles > -transTiles {
			coastT := (sdTiles + transTiles) / transTiles
			coastT = coastT * coastT * (3.0 - 2.0*coastT)
			coastTarget := p.spec.SeaLevel + p.spec.BeachBand*0.45
			if e > coastTarget {
				e = Lerp(e, coastTarget, coastT*0.85)
			}
		}

	case BorderOrganicRidge:
		if sdTiles >= 0 {
			return p.pickRoleID(BiomeRoleRocky, BiomeRoleForest, BiomeRoleMud, BiomeRoleGrass)
		}
		if sdTiles >= -3.5 {
			edgeForestCut := 0.34 - (-sdTiles/3.5)*0.12
			if moist >= edgeForestCut && p.enabled[BiomeRoleForest] {
				return p.bindings[BiomeRoleForest].ID
			}
			if sdTiles >= -1.25 && p.enabled[BiomeRoleRocky] && elev > 0.45 {
				return p.bindings[BiomeRoleRocky].ID
			}
			return p.pickRoleID(BiomeRoleForest, BiomeRoleGrass, BiomeRoleRocky, BiomeRoleMud)
		}

	case BorderMistyAbyss:
		if sdTiles >= 3.0 {
			return p.pickRoleID(BiomeRoleRocky, BiomeRoleForest, BiomeRoleMud, BiomeRoleGrass)
		}
		if sdTiles >= -3.5 {
			return p.pickRoleID(BiomeRoleForest, BiomeRoleRocky, BiomeRoleMud, BiomeRoleGrass)
		}
	}

	// Polar caps when explicitly enabled and polar roles are enabled.
	if p.spec.PolarCapsEnabled {
		if e < p.spec.SeaLevel && (p.enabled[BiomeRoleDeepOcean] || p.enabled[BiomeRoleShallowWater]) {
			if p.enabled[BiomeRoleIce] && ((lat >= p.spec.IceLat && polarFactor > 0.77) || (lat >= p.spec.IceLat-0.04 && e >= p.spec.DeepSeaLevel-0.02 && polarFactor > 0.74)) {
				return p.bindings[BiomeRoleIce].ID
			}
			if e < p.spec.DeepSeaLevel {
				return p.pickRoleID(BiomeRoleDeepOcean, BiomeRoleShallowWater, BiomeRoleGrass)
			}
			return p.pickRoleID(BiomeRoleShallowWater, BiomeRoleDeepOcean, BiomeRoleGrass)
		}
		if p.enabled[BiomeRoleSnow] && lat >= p.spec.SnowLat && polarFactor > 0.73 {
			return p.bindings[BiomeRoleSnow].ID
		}
		if p.enabled[BiomeRoleTundra] && lat >= p.spec.TundraLat && polarFactor > 0.57 {
			return p.bindings[BiomeRoleTundra].ID
		}
	}

	// Inland ocean/beach bands only when those roles are enabled.
	if (p.enabled[BiomeRoleDeepOcean] || p.enabled[BiomeRoleShallowWater]) && e < p.spec.SeaLevel {
		if e < p.spec.DeepSeaLevel {
			return p.pickRoleID(BiomeRoleDeepOcean, BiomeRoleShallowWater, BiomeRoleMud, BiomeRoleGrass)
		}
		return p.pickRoleID(BiomeRoleShallowWater, BiomeRoleDeepOcean, BiomeRoleMud, BiomeRoleGrass)
	}
	if p.enabled[BiomeRoleBeach] && (p.enabled[BiomeRoleDeepOcean] || p.enabled[BiomeRoleShallowWater]) && e < p.spec.SeaLevel+p.spec.BeachBand {
		return p.bindings[BiomeRoleBeach].ID
	}

	// Core terrestrial biomes (strictly honoring EnabledRoles).
	if p.enabled[BiomeRoleRocky] && (e >= p.spec.RockyThresh || (e >= p.spec.RockyThresh-0.04 && temp < 0.47)) {
		return p.bindings[BiomeRoleRocky].ID
	}
	if p.enabled[BiomeRoleMud] && moist >= p.spec.MudMoistCut && e < p.spec.RockyThresh-0.03 {
		return p.bindings[BiomeRoleMud].ID
	}
	if p.enabled[BiomeRoleForest] && moist >= p.spec.ForestMoistCut {
		return p.bindings[BiomeRoleForest].ID
	}
	return p.pickRoleID(BiomeRoleGrass, BiomeRoleForest, BiomeRoleMud, BiomeRoleRocky, BiomeRoleBeach, BiomeRoleTundra, BiomeRoleSnow)
}

func (p *OrganicWorldProfile) pickRoleID(preferred ...BiomeRole) BiomeID {
	for _, r := range preferred {
		if int(r) < biomeRoleCount && p.enabled[r] {
			return p.bindings[r].ID
		}
	}
	for r := range BiomeRole(biomeRoleCount) {
		if p.enabled[r] {
			return p.bindings[r].ID
		}
	}
	return 0
}

func (p *OrganicWorldProfile) resolvePlayableRole(desired BiomeRole) BiomeRole {
	if int(desired) < biomeRoleCount && p.enabled[desired] {
		return desired
	}
	for _, cand := range []BiomeRole{
		BiomeRoleGrass,
		BiomeRoleForest,
		BiomeRoleMud,
		BiomeRoleBeach,
		BiomeRoleRocky,
		BiomeRoleTundra,
		BiomeRoleSnow,
	} {
		if p.enabled[cand] {
			return cand
		}
	}
	for r := range BiomeRole(biomeRoleCount) {
		if p.enabled[r] {
			return r
		}
	}
	return desired
}

func (p *OrganicWorldProfile) pickTileForRole(role BiomeRole, tx, ty int, detail opensimplex.Noise) uint16 {
	b := p.bindings[role]
	if len(b.VariantTileIDs) == 0 {
		return b.BaseTileID
	}
	n := detail.Eval2(float64(tx)*0.35, float64(ty)*0.35)
	if n > 0.68 {
		vIdx := int(((n - 0.68) / 0.32) * float64(len(b.VariantTileIDs)))
		if vIdx >= len(b.VariantTileIDs) {
			vIdx = len(b.VariantTileIDs) - 1
		}
		if vIdx < 0 {
			vIdx = 0
		}
		return b.VariantTileIDs[vIdx]
	}
	return b.BaseTileID
}

func (p *OrganicWorldProfile) runPostGenerate(g *WorldGenerator) {
	if g == nil {
		return
	}
	p.CleanupBiomeSpecks(g)
	p.StampAuthoredFeatures(g)
	if p.spec.ExtraPostGenerate != nil {
		p.spec.ExtraPostGenerate(g)
	} else {
		if p.spec.RiverCount > 0 && p.enabled[BiomeRoleRiver] {
			p.CarveGenericRivers(g)
		}
		if p.spec.LakeCount > 0 && p.enabled[BiomeRoleLake] {
			p.CarveGenericLakes(g)
		}
	}
}

// CleanupBiomeSpecks smooths isolated 1-3 tile specks using 3 passes of 8-neighbor
// majority filtering while strictly preserving enabled roles, polar latitude guards,
// and the outer organic border ring.
func (p *OrganicWorldProfile) CleanupBiomeSpecks(g *WorldGenerator) {
	if p == nil || g == nil {
		return
	}
	wTiles, hTiles := g.WorldTileSize()
	if wTiles < 3 || hTiles < 3 {
		return
	}

	detail := opensimplex.NewNormalized(mixSeed(g.Seed(), 0x85ebca77c2b2ae63))
	total := wTiles * hTiles
	prev := make([]BiomeID, total)
	next := make([]BiomeID, total)
	inBasin := make([]bool, total)

	for ty := range hTiles {
		rowOff := ty * wTiles
		for tx := range wTiles {
			idx := rowOff + tx
			prev[idx] = g.BiomeAt(tx, ty)
			inBasin[idx] = p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) < 0
		}
	}

	for range 3 {
		copy(next, prev)
		for ty := 1; ty < hTiles-1; ty++ {
			lat := organicTileLatitude(ty, hTiles)
			rowOff := ty * wTiles
			for tx := 1; tx < wTiles-1; tx++ {
				idx := rowOff + tx
				if !inBasin[idx] {
					continue
				}
				cur := prev[idx]
				var counts [256]int
				sameCount := 0
				for dy := -1; dy <= 1; dy++ {
					nRow := (ty + dy) * wTiles
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nb := prev[nRow+tx+dx]
						if nb == cur {
							sameCount++
						}
						counts[nb]++
					}
				}
				if sameCount > 2 {
					continue
				}

				best := cur
				bestCount := 0
				for bid, cnt := range counts {
					if cnt <= bestCount {
						continue
					}
					cand := BiomeID(bid)
					if cand == cur {
						continue
					}
					roleIdx := p.biomeToRole[cand]
					if roleIdx < 0 || !p.enabled[roleIdx] {
						continue
					}
					role := BiomeRole(roleIdx)
					if p.spec.PolarCapsEnabled {
						if (role == BiomeRoleSnow || role == BiomeRoleIce) && lat < p.spec.SnowLat {
							continue
						}
						if role == BiomeRoleTundra && lat < p.spec.TundraLat {
							continue
						}
					}
					bestCount = cnt
					best = cand
				}
				next[idx] = best
			}
		}
		prev, next = next, prev
	}

	for ty := range hTiles {
		rowOff := ty * wTiles
		for tx := range wTiles {
			b := prev[rowOff+tx]
			if b != g.BiomeAt(tx, ty) {
				role := BiomeRoleGrass
				if rIdx := p.biomeToRole[b]; rIdx >= 0 {
					role = BiomeRole(rIdx)
				}
				g.SetRawTileAndBiome(tx, ty, b, p.pickTileForRole(role, tx, ty, detail))
			}
		}
	}
}

// StampAuthoredFeatures stamps AuthoredClearings and AuthoredPaths in deterministic
// order with organic edge jitter onto g.
func (p *OrganicWorldProfile) StampAuthoredFeatures(g *WorldGenerator) {
	if p == nil || g == nil {
		return
	}
	wTiles, hTiles := g.WorldTileSize()
	if wTiles <= 0 || hTiles <= 0 {
		return
	}
	detail := opensimplex.NewNormalized(mixSeed(g.Seed(), 0x85ebca77c2b2ae63))
	edgeNoise := opensimplex.NewNormalized(mixSeed(g.Seed(), 0x517cc1b727220a95))

	for _, clr := range p.spec.AuthoredClearings {
		if clr.RadiusTiles <= 0 {
			continue
		}
		role := p.resolvePlayableRole(clr.Role)
		biomeID := p.bindings[role].ID
		jitter := max(0.0, clr.OrganicJitter)
		reach := clr.RadiusTiles + jitter + 1.5
		minX := max(0, int(math.Floor(clr.Center.X-reach)))
		maxX := min(wTiles-1, int(math.Ceil(clr.Center.X+reach)))
		minY := max(0, int(math.Floor(clr.Center.Y-reach)))
		maxY := min(hTiles-1, int(math.Ceil(clr.Center.Y+reach)))
		coreR := min(clr.RadiusTiles*0.65, max(0.5, clr.RadiusTiles-0.5))

		for ty := minY; ty <= maxY; ty++ {
			fy := float64(ty) + 0.5
			for tx := minX; tx <= maxX; tx++ {
				fx := float64(tx) + 0.5
				d := math.Hypot(fx-clr.Center.X, fy-clr.Center.Y)
				n := edgeNoise.Eval2(float64(tx)*0.27, float64(ty)*0.27) - 0.5
				effR := clr.RadiusTiles + n*2.0*jitter
				if d <= coreR || d <= effR {
					g.SetRawTileAndBiome(tx, ty, biomeID, p.pickTileForRole(role, tx, ty, detail))
				}
			}
		}
	}

	for _, ps := range p.spec.AuthoredPaths {
		if len(ps.Points) == 0 {
			continue
		}
		role := p.resolvePlayableRole(ps.Role)
		biomeID := p.bindings[role].ID
		hw := max(0.5, ps.WidthTiles*0.5)
		jitter := max(0.0, ps.OrganicJitter)
		coreHW := min(hw, 0.75)

		if len(ps.Points) == 1 {
			pt := ps.Points[0]
			reach := hw + jitter + 1.5
			minX := max(0, int(math.Floor(pt.X-reach)))
			maxX := min(wTiles-1, int(math.Ceil(pt.X+reach)))
			minY := max(0, int(math.Floor(pt.Y-reach)))
			maxY := min(hTiles-1, int(math.Ceil(pt.Y+reach)))
			for ty := minY; ty <= maxY; ty++ {
				for tx := minX; tx <= maxX; tx++ {
					d := math.Hypot(float64(tx)+0.5-pt.X, float64(ty)+0.5-pt.Y)
					n := edgeNoise.Eval2(float64(tx)*0.31, float64(ty)*0.31) - 0.5
					if d <= coreHW || d <= hw+n*2.0*jitter {
						g.SetRawTileAndBiome(tx, ty, biomeID, p.pickTileForRole(role, tx, ty, detail))
					}
				}
			}
			continue
		}

		minX, minY := wTiles-1, hTiles-1
		maxX, maxY := 0, 0
		pad := hw + jitter + 2.0
		for _, pt := range ps.Points {
			minX = min(minX, int(math.Floor(pt.X-pad)))
			maxX = max(maxX, int(math.Ceil(pt.X+pad)))
			minY = min(minY, int(math.Floor(pt.Y-pad)))
			maxY = max(maxY, int(math.Ceil(pt.Y+pad)))
		}
		minX = max(0, minX)
		minY = max(0, minY)
		maxX = min(wTiles-1, maxX)
		maxY = min(hTiles-1, maxY)

		for ty := minY; ty <= maxY; ty++ {
			py := float64(ty) + 0.5
			for tx := minX; tx <= maxX; tx++ {
				px := float64(tx) + 0.5
				minDist := math.Inf(1)
				for i := 0; i < len(ps.Points)-1; i++ {
					d := distPointToSegment(px, py, ps.Points[i], ps.Points[i+1])
					if d < minDist {
						minDist = d
					}
				}
				n := edgeNoise.Eval2(float64(tx)*0.31, float64(ty)*0.31) - 0.5
				if minDist <= coreHW || minDist <= hw+n*2.0*jitter {
					g.SetRawTileAndBiome(tx, ty, biomeID, p.pickTileForRole(role, tx, ty, detail))
				}
			}
		}
	}
}

// CarveGenericRivers carves up to spec.RiverCount deterministic meandering rivers
// when BiomeRoleRiver is enabled.
func (p *OrganicWorldProfile) CarveGenericRivers(g *WorldGenerator) {
	if p == nil || g == nil || p.spec.RiverCount <= 0 || !p.enabled[BiomeRoleRiver] {
		return
	}
	wTiles, hTiles := g.WorldTileSize()
	if wTiles < 32 || hTiles < 32 {
		return
	}

	riverID := p.bindings[BiomeRoleRiver].ID
	detail := opensimplex.NewNormalized(mixSeed(g.Seed(), 0x85ebca77c2b2ae63))
	rng := RandomWithSeed(g.Seed()^0x31a5c9f1, g.Seed()^0x6d2b79f5)

	minSep := max(14.0, float64(min(wTiles, hTiles))/6.0)
	sources := make([]Vector, 0, p.spec.RiverCount)

	for rIdx := 0; rIdx < p.spec.RiverCount; rIdx++ {
		src, okSrc := p.pickGenericRiverSource(g, wTiles, hTiles, sources, minSep, rng)
		if !okSrc {
			break
		}
		dst, okDst := p.pickGenericRiverDestination(g, wTiles, hTiles, src, rng)
		if !okDst {
			continue
		}
		sources = append(sources, src)
		p.carveSingleGenericRiver(g, src, dst, riverID, detail, rng, rIdx, wTiles, hTiles)
	}
}

func (p *OrganicWorldProfile) pickGenericRiverSource(
	g *WorldGenerator,
	wTiles, hTiles int,
	avoid []Vector,
	minSep float64,
	rng *Rand,
) (Vector, bool) {
	preferred := []BiomeRole{BiomeRoleRocky, BiomeRoleTundra, BiomeRoleSnow, BiomeRoleForest, BiomeRoleGrass}
	var best Vector
	bestScore := -1e9
	found := false

	for _, role := range preferred {
		if !p.enabled[role] {
			continue
		}
		wantID := p.bindings[role].ID
		for ty := 4; ty < hTiles-4; ty += 3 {
			for tx := 4; tx < wTiles-4; tx += 3 {
				if p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) >= -6.0 {
					continue
				}
				if g.BiomeAt(tx, ty) != wantID {
					continue
				}
				pos := V(float64(tx), float64(ty))
				tooClose := false
				for _, a := range avoid {
					if pos.DistanceTo(a) < minSep {
						tooClose = true
						break
					}
				}
				if tooClose {
					continue
				}
				score := -p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) + rng.FloatRange(-2.0, 2.0)
				if score > bestScore {
					bestScore = score
					best = pos
					found = true
				}
			}
		}
		if found {
			return best, true
		}
	}
	return Vector{}, false
}

func (p *OrganicWorldProfile) pickGenericRiverDestination(
	g *WorldGenerator,
	wTiles, hTiles int,
	src Vector,
	rng *Rand,
) (Vector, bool) {
	minDist := max(14.0, float64(min(wTiles, hTiles))/4.0)
	if p.borderMode == BorderOcean && (p.enabled[BiomeRoleShallowWater] || p.enabled[BiomeRoleDeepOcean]) {
		shallowID := p.bindings[BiomeRoleShallowWater].ID
		deepID := p.bindings[BiomeRoleDeepOcean].ID
		bestDist := math.MaxFloat64
		var best Vector
		found := false
		for ty := 2; ty < hTiles-2; ty += 2 {
			for tx := 2; tx < wTiles-2; tx += 2 {
				b := g.BiomeAt(tx, ty)
				if (p.enabled[BiomeRoleShallowWater] && b == shallowID) || (!p.enabled[BiomeRoleShallowWater] && p.enabled[BiomeRoleDeepOcean] && b == deepID) {
					pos := V(float64(tx), float64(ty))
					d := pos.DistanceTo(src)
					if d >= minDist && d < bestDist {
						bestDist = d
						best = pos
						found = true
					}
				}
			}
		}
		if found {
			return best, true
		}
	}

	// Landlocked destination: pick an interior basin spot roughly opposite src around center.
	cx := float64(wTiles) * 0.5
	cy := float64(hTiles) * 0.5
	oppX := cx + (cx - src.X)*0.75 + rng.FloatRange(-6.0, 6.0)
	oppY := cy + (cy - src.Y)*0.75 + rng.FloatRange(-6.0, 6.0)
	tx := Clamp(int(math.Round(oppX)), 4, wTiles-5)
	ty := Clamp(int(math.Round(oppY)), 4, hTiles-5)
	if p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) < -3.0 && V(float64(tx), float64(ty)).DistanceTo(src) >= minDist {
		return V(float64(tx), float64(ty)), true
	}
	return V(cx, cy), V(cx, cy).DistanceTo(src) >= 12.0
}

func (p *OrganicWorldProfile) carveSingleGenericRiver(
	g *WorldGenerator,
	src, dst Vector,
	riverID BiomeID,
	detail opensimplex.Noise,
	rng *Rand,
	riverIdx int,
	wTiles, hTiles int,
) {
	span := dst.Sub(src)
	totalLen := span.Length()
	if totalLen < 10 {
		return
	}
	fwd := span.ScaleF(1.0 / totalLen)
	perp := V(-fwd.Y, fwd.X)

	phaseA := rng.FloatRange(0, 2*math.Pi) + float64(riverIdx)*1.7
	phaseB := rng.FloatRange(0, 2*math.Pi)
	cyclesA := rng.FloatRange(1.3, 2.1)
	cyclesB := rng.FloatRange(3.0, 4.4)
	ampA := Clamp(totalLen*0.16, 4.0, 16.0)
	ampB := Clamp(totalLen*0.06, 2.0, 6.5)

	steps := max(32, int(math.Ceil(totalLen*2.4)))
	oceanSteps := 0
	deepID := p.bindings[BiomeRoleDeepOcean].ID
	shallowID := p.bindings[BiomeRoleShallowWater].ID

	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		env := math.Sin(t * math.Pi)
		bend := (math.Sin(t*cyclesA*2*math.Pi+phaseA)*ampA +
			math.Sin(t*cyclesB*2*math.Pi+phaseB)*ampB) * env
		pt := src.Add(fwd.ScaleF(t * totalLen)).Add(perp.ScaleF(bend))

		cx := int(math.Round(pt.X))
		cy := int(math.Round(pt.Y))
		if cx < 1 || cy < 1 || cx >= wTiles-1 || cy >= hTiles-1 {
			break
		}
		if p.borderMode != BorderOcean && p.BasinSignedDistTiles(pt.X+0.5, pt.Y+0.5) >= -1.5 {
			break
		}

		centerBiome := g.BiomeAt(cx, cy)
		if (p.enabled[BiomeRoleShallowWater] && centerBiome == shallowID) ||
			(p.enabled[BiomeRoleDeepOcean] && centerBiome == deepID) {
			oceanSteps++
		} else {
			oceanSteps = 0
		}

		radius := 0.92 + 0.45*t
		minX := max(1, int(math.Floor(pt.X-radius-0.5)))
		maxX := min(wTiles-2, int(math.Ceil(pt.X+radius+0.5)))
		minY := max(1, int(math.Floor(pt.Y-radius-0.5)))
		maxY := min(hTiles-2, int(math.Ceil(pt.Y+radius+0.5)))
		rSq := radius * radius

		for ty := minY; ty <= maxY; ty++ {
			dy := (float64(ty) + 0.5) - (pt.Y + 0.5)
			for tx := minX; tx <= maxX; tx++ {
				dx := (float64(tx) + 0.5) - (pt.X + 0.5)
				if dx*dx+dy*dy <= rSq {
					if p.borderMode != BorderOcean && p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) >= -1.0 {
						continue
					}
					if p.enabled[BiomeRoleDeepOcean] && g.BiomeAt(tx, ty) == deepID {
						continue
					}
					g.SetRawTileAndBiome(tx, ty, riverID, p.pickTileForRole(BiomeRoleRiver, tx, ty, detail))
				}
			}
		}

		if oceanSteps >= 4 || (p.enabled[BiomeRoleDeepOcean] && centerBiome == deepID) {
			break
		}
	}
}

// CarveGenericLakes carves up to spec.LakeCount organic multi-lobe inland lakes
// when BiomeRoleLake is enabled.
func (p *OrganicWorldProfile) CarveGenericLakes(g *WorldGenerator) {
	if p == nil || g == nil || p.spec.LakeCount <= 0 || !p.enabled[BiomeRoleLake] {
		return
	}
	wTiles, hTiles := g.WorldTileSize()
	if wTiles < 32 || hTiles < 32 {
		return
	}

	lakeID := p.bindings[BiomeRoleLake].ID
	deepID := p.bindings[BiomeRoleDeepOcean].ID
	shallowID := p.bindings[BiomeRoleShallowWater].ID
	riverID := p.bindings[BiomeRoleRiver].ID
	detail := opensimplex.NewNormalized(mixSeed(g.Seed(), 0x85ebca77c2b2ae63))
	rng := RandomWithSeed(g.Seed()^0x51a7e2c3, g.Seed()^0x9e3779b9)

	minSep := max(16.0, float64(min(wTiles, hTiles))/5.0)
	centers := make([]Vector, 0, p.spec.LakeCount)
	scaleBase := Clamp(float64(min(wTiles, hTiles))/160.0, 0.60, 1.15)

	for range p.spec.LakeCount {
		bestScore := -1e9
		var best Vector
		found := false

		for ty := 8; ty < hTiles-8; ty += 3 {
			lat := organicTileLatitude(ty, hTiles)
			if p.spec.PolarCapsEnabled && lat > p.spec.SnowLat {
				continue
			}
			for tx := 8; tx < wTiles-8; tx += 3 {
				if p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) >= -7.0 {
					continue
				}
				b := g.BiomeAt(tx, ty)
				if (p.enabled[BiomeRoleDeepOcean] && b == deepID) ||
					(p.enabled[BiomeRoleShallowWater] && b == shallowID) ||
					(p.enabled[BiomeRoleRiver] && b == riverID) ||
					b == lakeID {
					continue
				}
				pos := V(float64(tx), float64(ty))
				tooClose := false
				for _, c := range centers {
					if pos.DistanceTo(c) < minSep {
						tooClose = true
						break
					}
				}
				if tooClose {
					continue
				}
				// Ensure 3-tile dry buffer around water.
				nearWater := false
				for dy := -3; dy <= 3 && !nearWater; dy++ {
					for dx := -3; dx <= 3; dx++ {
						nb := g.BiomeAt(tx+dx, ty+dy)
						if (p.enabled[BiomeRoleDeepOcean] && nb == deepID) ||
							(p.enabled[BiomeRoleShallowWater] && nb == shallowID) ||
							(p.enabled[BiomeRoleRiver] && nb == riverID) ||
							nb == lakeID {
							nearWater = true
							break
						}
					}
				}
				if nearWater {
					continue
				}
				score := -p.BasinSignedDistTiles(float64(tx)+0.5, float64(ty)+0.5) + rng.FloatRange(-3.0, 3.0)
				if score > bestScore {
					bestScore = score
					best = pos
					found = true
				}
			}
		}
		if !found {
			break
		}
		centers = append(centers, best)

		type lobe struct{ ox, oy, r, p1, p2 float64 }
		baseR := rng.FloatRange(3.6, 5.2) * scaleBase
		baseAng := rng.FloatRange(0, 2*math.Pi)
		var lobes [4]lobe
		lobes[0] = lobe{ox: best.X, oy: best.Y, r: baseR, p1: rng.FloatRange(0, 2*math.Pi), p2: rng.FloatRange(0, 2*math.Pi)}
		for i := 1; i < len(lobes); i++ {
			ang := baseAng + float64(i-1)*(2*math.Pi/3.0) + rng.FloatRange(-0.45, 0.45)
			dist := baseR * rng.FloatRange(0.42, 0.70)
			lobes[i] = lobe{
				ox: best.X + math.Cos(ang)*dist,
				oy: best.Y + math.Sin(ang)*dist,
				r:  baseR * rng.FloatRange(0.48, 0.68),
				p1: rng.FloatRange(0, 2*math.Pi),
				p2: rng.FloatRange(0, 2*math.Pi),
			}
		}

		maxReach := int(math.Ceil(baseR*1.6)) + 2
		minX := max(2, int(math.Floor(best.X))-maxReach)
		maxX := min(wTiles-3, int(math.Ceil(best.X))+maxReach)
		minY := max(2, int(math.Floor(best.Y))-maxReach)
		maxY := min(hTiles-3, int(math.Ceil(best.Y))+maxReach)

		for ty := minY; ty <= maxY; ty++ {
			fy := float64(ty) + 0.5
			for tx := minX; tx <= maxX; tx++ {
				if p.BasinSignedDistTiles(float64(tx)+0.5, fy) >= -2.5 {
					continue
				}
				fx := float64(tx) + 0.5
				inside := false
				for _, lb := range lobes {
					dx := fx - (lb.ox + 0.5)
					dy := fy - (lb.oy + 0.5)
					ang := math.Atan2(dy, dx)
					rEff := lb.r * (1.0 + 0.12*math.Sin(2.0*ang+lb.p1) + 0.07*math.Cos(3.0*ang+lb.p2))
					if dx*dx+dy*dy <= rEff*rEff {
						inside = true
						break
					}
				}
				if !inside {
					continue
				}
				bordersWater := false
				for dy := -1; dy <= 1 && !bordersWater; dy++ {
					for dx := -1; dx <= 1; dx++ {
						nb := g.BiomeAt(tx+dx, ty+dy)
						if (p.enabled[BiomeRoleDeepOcean] && nb == deepID) ||
							(p.enabled[BiomeRoleShallowWater] && nb == shallowID) ||
							(p.enabled[BiomeRoleRiver] && nb == riverID) {
							bordersWater = true
							break
						}
					}
				}
				if bordersWater {
					continue
				}
				g.SetRawTileAndBiome(tx, ty, lakeID, p.pickTileForRole(BiomeRoleLake, tx, ty, detail))
			}
		}
	}
}

func organicTileLatitude(ty, worldH int) float64 {
	if worldH <= 1 {
		return 0
	}
	return math.Abs(float64(ty)/float64(worldH-1)-0.5) * 2.0
}

func distPointToSegment(px, py float64, a, b Point) float64 {
	dx := b.X - a.X
	dy := b.Y - a.Y
	lenSq := dx*dx + dy*dy
	if lenSq <= 1e-9 {
		return math.Hypot(px-a.X, py-a.Y)
	}
	t := Clamp(((px-a.X)*dx+(py-a.Y)*dy)/lenSq, 0.0, 1.0)
	cx := a.X + dx*t
	cy := a.Y + dy*t
	return math.Hypot(px-cx, py-cy)
}
