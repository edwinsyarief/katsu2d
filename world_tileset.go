package katsu2d

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed default_world_tileset_32x32.png
var defaultWorldTilesetPNG []byte

// DualGridMaskPreset aliases DualMaskStyle for WorldTileset material definitions.
type DualGridMaskPreset = DualMaskStyle

// WorldMaterialSpec defines a custom terrain material registered in a WorldTileset.
type WorldMaterialSpec struct {
	Name       string
	Role       BiomeRole
	TileID     uint16
	TileImage  *ebiten.Image
	MaskPreset DualGridMaskPreset
	CustomMask *ebiten.Image
}

// WorldStripRoleSpec maps a horizontal strip column to a BiomeRole and DualGrid material.
type WorldStripRoleSpec struct {
	Name       string
	Role       BiomeRole
	Col        int
	TileID     uint16
	MaskPreset DualGridMaskPreset
	CustomMask *ebiten.Image
}

// WorldTileset bundles logical tile textures, role-to-DualGrid material indices,
// and the packed DualGridTileset atlas for zero-boilerplate WorldSystem rendering.
type WorldTileset struct {
	TileSize      int
	TileTextures  map[uint16]*ebiten.Image
	RoleMaterials map[BiomeRole]int
	DualTileset   *DualGridTileset

	ownedImages []*ebiten.Image
}

const defaultTilesetStripCols = 12

// NewDefaultWorldTileset decodes the built-in default_world_tileset_32x32.png
// (columns 0..11: Deep Ocean, Shallow Water, Sand Beach, Meadow, Forest, Highlands),
// synthesizes matching tileSize x tileSize tiles for extended roles (Mud, Tundra,
// Snow, Ice, River, Lake), and builds the packed DualGridTileset atlas.
func NewDefaultWorldTileset(tileSize int) (*WorldTileset, error) {
	if tileSize <= 0 {
		tileSize = defaultTileSize
	}

	decoded, err := png.Decode(bytes.NewReader(defaultWorldTilesetPNG))
	if err != nil {
		return nil, fmt.Errorf("katsu2d: decode embedded default world tileset: %w", err)
	}

	stripImg := ebiten.NewImageFromImage(decoded)
	sb := stripImg.Bounds()
	srcTS := max(1, sb.Dy())

	wt := &WorldTileset{
		TileSize:      tileSize,
		TileTextures:  make(map[uint16]*ebiten.Image, 18),
		RoleMaterials: make(map[BiomeRole]int, biomeRoleCount),
		DualTileset:   NewDualGridTileset(tileSize),
		ownedImages:   make([]*ebiten.Image, 0, 16),
	}
	wt.ownedImages = append(wt.ownedImages, stripImg)

	// Extract columns 0..11 as TileIDs 1..12.
	for col := range defaultTilesetStripCols {
		sx0 := sb.Min.X + col*srcTS
		if sx0+srcTS > sb.Max.X {
			break
		}
		sub := stripImg.SubImage(image.Rect(sx0, sb.Min.Y, sx0+srcTS, sb.Min.Y+srcTS)).(*ebiten.Image)
		if tileSize != srcTS {
			scaled := newOffscreenImage(tileSize, tileSize)
			var op ebiten.DrawImageOptions
			op.GeoM.Scale(float64(tileSize)/float64(srcTS), float64(tileSize)/float64(srcTS))
			scaled.DrawImage(sub, &op)
			wt.ownedImages = append(wt.ownedImages, scaled)
			sub = scaled
		}
		wt.TileTextures[uint16(col+1)] = sub
	}

	// Synthesize clean textured pixel-art tiles for the 6 extended BiomeRoles (TileIDs 13..18).
	type synthSpec struct {
		tileID  uint16
		base    color.RGBA
		dark    color.RGBA
		light   color.RGBA
		accent  color.RGBA
		pattern int
		seed    uint32
	}
	synthSpecs := []synthSpec{
		{
			tileID:  13, // Mud
			base:    color.RGBA{R: 84, G: 64, B: 44, A: 255},
			dark:    color.RGBA{R: 62, G: 47, B: 33, A: 255},
			light:   color.RGBA{R: 102, G: 78, B: 54, A: 255},
			accent:  color.RGBA{R: 72, G: 84, B: 46, A: 255},
			pattern: 0,
			seed:    101,
		},
		{
			tileID:  14, // Tundra
			base:    color.RGBA{R: 98, G: 112, B: 106, A: 255},
			dark:    color.RGBA{R: 78, G: 90, B: 85, A: 255},
			light:   color.RGBA{R: 120, G: 134, B: 126, A: 255},
			accent:  color.RGBA{R: 156, G: 170, B: 164, A: 255},
			pattern: 1,
			seed:    202,
		},
		{
			tileID:  15, // Snow
			base:    color.RGBA{R: 188, G: 198, B: 206, A: 255},
			dark:    color.RGBA{R: 164, G: 178, B: 190, A: 255},
			light:   color.RGBA{R: 214, G: 222, B: 228, A: 255},
			accent:  color.RGBA{R: 230, G: 236, B: 242, A: 255},
			pattern: 2,
			seed:    303,
		},
		{
			tileID:  16, // Ice
			base:    color.RGBA{R: 112, G: 148, B: 168, A: 255},
			dark:    color.RGBA{R: 88, G: 122, B: 142, A: 255},
			light:   color.RGBA{R: 146, G: 180, B: 196, A: 255},
			accent:  color.RGBA{R: 186, G: 214, B: 228, A: 255},
			pattern: 3,
			seed:    404,
		},
		{
			tileID:  17, // River
			base:    color.RGBA{R: 48, G: 112, B: 124, A: 255},
			dark:    color.RGBA{R: 36, G: 90, B: 102, A: 255},
			light:   color.RGBA{R: 62, G: 132, B: 146, A: 255},
			accent:  color.RGBA{R: 96, G: 168, B: 180, A: 255},
			pattern: 4,
			seed:    505,
		},
		{
			tileID:  18, // Lake
			base:    color.RGBA{R: 34, G: 82, B: 98, A: 255},
			dark:    color.RGBA{R: 25, G: 64, B: 78, A: 255},
			light:   color.RGBA{R: 46, G: 102, B: 120, A: 255},
			accent:  color.RGBA{R: 74, G: 132, B: 148, A: 255},
			pattern: 5,
			seed:    606,
		},
	}

	for _, sp := range synthSpecs {
		img := synthesizeTerrainTile(tileSize, sp.base, sp.dark, sp.light, sp.accent, sp.pattern, sp.seed)
		wt.ownedImages = append(wt.ownedImages, img)
		wt.TileTextures[sp.tileID] = img
	}

	softMask := NewDualGridMask(tileSize, DualMaskSoft)
	organicMask := NewDualGridMask(tileSize, DualMaskOrganic)
	rockyMask := NewDualGridMask(tileSize, DualMaskRocky)
	wt.ownedImages = append(wt.ownedImages, softMask, organicMask, rockyMask)

	// Bottom-to-top DualGrid render priority order (higher DualMaterialID overlaps lower).
	type defaultLayer struct {
		name   string
		role   BiomeRole
		tileID uint16
		mask   *ebiten.Image
		col    color.RGBA
	}
	layers := []defaultLayer{
		{name: "Deep Ocean", role: BiomeRoleDeepOcean, tileID: 1, mask: softMask, col: color.RGBA{R: 18, G: 52, B: 98, A: 255}},
		{name: "Calm Lake", role: BiomeRoleLake, tileID: 18, mask: softMask, col: color.RGBA{R: 34, G: 82, B: 98, A: 255}},
		{name: "Flowing River", role: BiomeRoleRiver, tileID: 17, mask: softMask, col: color.RGBA{R: 48, G: 112, B: 124, A: 255}},
		{name: "Shallow Water", role: BiomeRoleShallowWater, tileID: 2, mask: softMask, col: color.RGBA{R: 42, G: 138, B: 168, A: 255}},
		{name: "Glacial Ice", role: BiomeRoleIce, tileID: 16, mask: rockyMask, col: color.RGBA{R: 112, G: 148, B: 168, A: 255}},
		{name: "Sandy Beach", role: BiomeRoleBeach, tileID: 4, mask: softMask, col: color.RGBA{R: 230, G: 204, B: 132, A: 255}},
		{name: "Damp Mudlands", role: BiomeRoleMud, tileID: 13, mask: organicMask, col: color.RGBA{R: 84, G: 64, B: 44, A: 255}},
		{name: "Meadow Grass", role: BiomeRoleGrass, tileID: 6, mask: organicMask, col: color.RGBA{R: 96, G: 178, B: 76, A: 255}},
		{name: "Woodland Forest", role: BiomeRoleForest, tileID: 9, mask: organicMask, col: color.RGBA{R: 44, G: 122, B: 64, A: 255}},
		{name: "Frosted Tundra", role: BiomeRoleTundra, tileID: 14, mask: organicMask, col: color.RGBA{R: 98, G: 112, B: 106, A: 255}},
		{name: "Rocky Highlands", role: BiomeRoleRocky, tileID: 11, mask: rockyMask, col: color.RGBA{R: 136, G: 98, B: 64, A: 255}},
		{name: "Polar Snowfield", role: BiomeRoleSnow, tileID: 15, mask: softMask, col: color.RGBA{R: 188, G: 198, B: 206, A: 255}},
	}

	for _, l := range layers {
		tex := wt.TileTextures[l.tileID]
		matID := wt.DualTileset.AddMaterialWithMask(l.name, tex, l.mask, WithDualMaterialColor(l.col))
		wt.RoleMaterials[l.role] = int(matID)
	}
	wt.DualTileset.BuildAtlas()

	return wt, nil
}

// NewWorldTilesetFromStrip builds a WorldTileset by slicing horizontal columns from strip
// according to specs and packing each material into a DualGridTileset atlas.
// The caller retains ownership of strip and any CustomMask images.
func NewWorldTilesetFromStrip(strip *ebiten.Image, tileSize int, specs []WorldStripRoleSpec) *WorldTileset {
	if tileSize <= 0 {
		tileSize = defaultTileSize
	}

	wt := &WorldTileset{
		TileSize:      tileSize,
		TileTextures:  make(map[uint16]*ebiten.Image, len(specs)),
		RoleMaterials: make(map[BiomeRole]int, len(specs)),
		DualTileset:   NewDualGridTileset(tileSize),
	}

	var stripBounds image.Rectangle
	cellSpan := tileSize
	if strip != nil {
		stripBounds = strip.Bounds()
		if stripBounds.Dy() > 0 {
			cellSpan = stripBounds.Dy()
		}
	}

	maskCache := make(map[DualMaskStyle]*ebiten.Image, 5)
	getMask := func(preset DualGridMaskPreset, custom *ebiten.Image) *ebiten.Image {
		if custom != nil {
			return custom
		}
		if m, ok := maskCache[preset]; ok {
			return m
		}
		m := NewDualGridMask(tileSize, preset)
		maskCache[preset] = m
		wt.ownedImages = append(wt.ownedImages, m)
		return m
	}

	for _, sp := range specs {
		var tileImg *ebiten.Image
		if strip != nil && sp.Col >= 0 {
			sx0 := stripBounds.Min.X + sp.Col*cellSpan
			if sx0+cellSpan <= stripBounds.Max.X && stripBounds.Min.Y+cellSpan <= stripBounds.Max.Y {
				tileImg = strip.SubImage(image.Rect(sx0, stripBounds.Min.Y, sx0+cellSpan, stripBounds.Min.Y+cellSpan)).(*ebiten.Image)
			}
		}
		if sp.TileID != 0 && tileImg != nil {
			wt.TileTextures[sp.TileID] = tileImg
		}
		mask := getMask(sp.MaskPreset, sp.CustomMask)
		matID := wt.DualTileset.AddMaterialWithMask(sp.Name, tileImg, mask)
		wt.RoleMaterials[sp.Role] = int(matID)
	}
	wt.DualTileset.BuildAtlas()

	return wt
}

// NewWorldTilesetFromMaterials builds a WorldTileset from explicit WorldMaterialSpec entries
// and packs them into a DualGridTileset atlas. The caller retains ownership of passed
// TileImage and CustomMask images.
func NewWorldTilesetFromMaterials(tileSize int, materials []WorldMaterialSpec) *WorldTileset {
	if tileSize <= 0 {
		tileSize = defaultTileSize
	}

	wt := &WorldTileset{
		TileSize:      tileSize,
		TileTextures:  make(map[uint16]*ebiten.Image, len(materials)),
		RoleMaterials: make(map[BiomeRole]int, len(materials)),
		DualTileset:   NewDualGridTileset(tileSize),
	}

	maskCache := make(map[DualMaskStyle]*ebiten.Image, 5)
	getMask := func(preset DualGridMaskPreset, custom *ebiten.Image) *ebiten.Image {
		if custom != nil {
			return custom
		}
		if m, ok := maskCache[preset]; ok {
			return m
		}
		m := NewDualGridMask(tileSize, preset)
		maskCache[preset] = m
		wt.ownedImages = append(wt.ownedImages, m)
		return m
	}

	for _, mat := range materials {
		if mat.TileID != 0 && mat.TileImage != nil {
			wt.TileTextures[mat.TileID] = mat.TileImage
		}
		mask := getMask(mat.MaskPreset, mat.CustomMask)
		matID := wt.DualTileset.AddMaterialWithMask(mat.Name, mat.TileImage, mask)
		wt.RoleMaterials[mat.Role] = int(matID)
	}
	wt.DualTileset.BuildAtlas()

	return wt
}

// NewPainter creates a WorldSystem TilePainter backed by wt.DualTileset, using biomeToMat
// to map each tile's BiomeID to a DualGrid material index and optionally running overlay
// after baking each chunk's terrain.
func (wt *WorldTileset) NewPainter(
	gen *WorldGenerator,
	biomeToMat func(BiomeID) int,
	overlay func(dst *ebiten.Image, chunk *WorldChunk, tileSize int),
) func(dst *ebiten.Image, chunk *WorldChunk, tileSize int) {
	if wt == nil || gen == nil || wt.DualTileset == nil {
		return func(*ebiten.Image, *WorldChunk, int) {}
	}
	matCount := wt.DualTileset.MaterialCount()
	if matCount <= 0 {
		return func(*ebiten.Image, *WorldChunk, int) {}
	}
	if biomeToMat == nil {
		biomeToMat = func(b BiomeID) int { return int(b) }
	}

	basePainter := NewDualGridTilePainter(
		gen,
		wt.DualTileset,
		func(_, _ int, _ uint16, biome BiomeID) DualMaterialID {
			idx := biomeToMat(biome)
			if idx < 0 {
				idx = 0
			} else if idx >= matCount {
				idx = matCount - 1
			}
			return DualMaterialID(idx)
		},
	)

	if overlay == nil {
		return basePainter
	}
	return func(dst *ebiten.Image, chunk *WorldChunk, tileSize int) {
		basePainter(dst, chunk, tileSize)
		overlay(dst, chunk, tileSize)
	}
}

// BiomeToMaterialFunc builds a zero-allocation mapper converting a BiomeID generated under
// profile into the corresponding DualGrid material index registered in wt.
func (p *OrganicWorldProfile) BiomeToMaterialFunc(wt *WorldTileset) func(BiomeID) int {
	var lut [256]int
	if p != nil && wt != nil {
		fallback := 0
		if idx, ok := wt.RoleMaterials[BiomeRoleGrass]; ok {
			fallback = idx
		}
		for bid := range 256 {
			lut[bid] = fallback
			if role, ok := p.RoleForBiome(BiomeID(bid)); ok {
				if matIdx, hasMat := wt.RoleMaterials[role]; hasMat {
					lut[bid] = matIdx
				}
			}
		}
	}
	return func(b BiomeID) int {
		return lut[b]
	}
}

// Dispose deallocates the packed DualGridTileset and all internally owned tile and mask images.
func (wt *WorldTileset) Dispose() {
	if wt == nil {
		return
	}
	if wt.DualTileset != nil {
		wt.DualTileset.Dispose()
		wt.DualTileset = nil
	}
	for i, img := range wt.ownedImages {
		if img != nil {
			img.Deallocate()
			wt.ownedImages[i] = nil
		}
	}
	wt.ownedImages = nil
	clear(wt.TileTextures)
	clear(wt.RoleMaterials)
}

func synthesizeTerrainTile(tileSize int, base, dark, light, accent color.RGBA, pattern int, seed uint32) *ebiten.Image {
	if tileSize <= 0 {
		tileSize = 1
	}
	pixels := make([]byte, tileSize*tileSize*4)
	twoPi := 2.0 * math.Pi
	invTS := 1.0 / float64(tileSize)

	for py := range tileSize {
		v := float64(py) * invTS
		row := py * tileSize
		for px := range tileSize {
			u := float64(px) * invTS
			h := tilePixelHash(px, py, tileSize, seed)
			col := base

			switch pattern {
			case 0: // Mud: mottled damp earth + puddles + subtle moss flecks
				blob := math.Sin(twoPi*u+0.7)*math.Cos(twoPi*v-0.4) + 0.5*math.Sin(twoPi*(2*u+v))
				if blob < -0.55 || h < 0.08 {
					col = dark
				} else if blob > 0.65 || h > 0.90 {
					col = light
				} else if h > 0.84 && h <= 0.89 {
					col = accent
				}
			case 1: // Tundra: lichen grain + stone + frost highlights
				grain := math.Sin(twoPi*(2*u-v)) * math.Cos(twoPi*(u+2*v))
				if h < 0.16 || grain < -0.50 {
					col = dark
				} else if h > 0.92 {
					col = accent
				} else if grain > 0.45 || h > 0.78 {
					col = light
				}
			case 2: // Snow: gentle snowdrift ripples + crisp frost sparkle
				drift := math.Sin(twoPi*(v*2.0 + 0.35*math.Sin(twoPi*u)))
				if drift < -0.55 || h < 0.07 {
					col = dark
				} else if drift > 0.55 || h > 0.86 {
					col = light
				}
				if h > 0.965 {
					col = accent
				}
			case 3: // Ice: glacial base + diagonal shear facets + specular glint
				shear := math.Sin(twoPi * (u + v*2.0))
				if shear < -0.68 || h < 0.06 {
					col = dark
				} else if shear > 0.72 || h > 0.88 {
					col = light
				}
				if (px+py*2)%tileSize == 5 && h > 0.45 {
					col = accent
				}
			case 4: // River: horizontal flowing ripples matching tileset water style
				wave := math.Sin(twoPi*(v*3.0 + 0.28*math.Sin(twoPi*u)))
				if wave < -0.55 {
					col = dark
				} else if wave > 0.55 {
					col = light
				}
				if h > 0.955 && (py%8 == 2 || py%8 == 5) {
					col = accent
				}
			case 5: // Lake: calm wide horizontal bands + subtle depth shimmer
				band := math.Sin(twoPi*(v*2.0 + 0.15*math.Cos(twoPi*u)))
				if band < -0.50 || h < 0.06 {
					col = dark
				} else if band > 0.62 {
					col = light
				}
				if h > 0.97 {
					col = accent
				}
			}

			idx := (row + px) * 4
			pixels[idx] = col.R
			pixels[idx+1] = col.G
			pixels[idx+2] = col.B
			pixels[idx+3] = col.A
		}
	}

	img := ebiten.NewImage(tileSize, tileSize)
	img.WritePixels(pixels)
	return img
}

func tilePixelHash(px, py, tileSize int, seed uint32) float64 {
	x := uint32((px%tileSize + tileSize) % tileSize)
	y := uint32((py%tileSize + tileSize) % tileSize)
	h := x*374761393 ^ y*668265263 ^ seed*2654435761
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h&0xFFFF) / 65535.0
}
