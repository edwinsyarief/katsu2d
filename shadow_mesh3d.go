package katsu2d

import (
	"math"
	"sort"
)

// ShadowVertex3D is a local-space 3D vertex relative to the entity's ground anchor
// (X right, Y down on ground plane, Z >= 0 upward above ground).
type ShadowVertex3D struct {
	X, Y, Z float32
}

// ShadowMesh3D holds immutable 3D shadow geometry projected onto z=0 by ShadowRenderSystem.
type ShadowMesh3D struct {
	Vertices  []ShadowVertex3D
	Indices   []uint16
	MaxZ      float32
	MaxR      float32
	Footprint []Vector // Immutable CCW 2D convex hull of ground vertices (Z <= 0.5).
}

// ShadowMeshRegistry stores immutable 3D shadow meshes indexed by positive 1-based IDs.
// Meshes should be registered during initialization; Get is allocation-free for per-frame use.
type ShadowMeshRegistry struct {
	meshes []ShadowMesh3D
}

// NewShadowMeshRegistry creates an empty ShadowMeshRegistry.
func NewShadowMeshRegistry() *ShadowMeshRegistry {
	return &ShadowMeshRegistry{}
}

// Register stores a copy of mesh and returns its positive 1-based ID (1, 2, 3...).
// Returns 0 if mesh has 0 vertices, fewer than 3 indices, or exceeds uint16 vertex limits.
func (r *ShadowMeshRegistry) Register(mesh ShadowMesh3D) int32 {
	if r == nil || len(mesh.Vertices) == 0 || len(mesh.Indices) < 3 || len(mesh.Vertices) > math.MaxUint16 {
		return 0
	}
	verts := make([]ShadowVertex3D, len(mesh.Vertices))
	copy(verts, mesh.Vertices)
	inds := make([]uint16, len(mesh.Indices))
	copy(inds, mesh.Indices)
	maxZ, maxR := mesh.MaxZ, mesh.MaxR
	if maxZ <= 0 && maxR <= 0 {
		maxZ, maxR = computeShadowMeshBounds(verts)
	}
	m := ShadowMesh3D{
		Vertices: verts,
		Indices:  inds,
		MaxZ:     maxZ,
		MaxR:     maxR,
	}
	if len(mesh.Footprint) > 0 {
		fp := make([]Vector, len(mesh.Footprint))
		copy(fp, mesh.Footprint)
		m.Footprint = fp
	} else {
		m.Footprint = m.GroundFootprint(0)
	}
	r.meshes = append(r.meshes, m)
	return int32(len(r.meshes))
}

// Get returns a pointer to the registered mesh for a 1-based ID, or nil if invalid.
func (r *ShadowMeshRegistry) Get(id int32) *ShadowMesh3D {
	if r == nil || id <= 0 || int(id) > len(r.meshes) {
		return nil
	}
	return &r.meshes[int(id)-1]
}

// Count returns the number of registered meshes.
func (r *ShadowMeshRegistry) Count() int {
	if r == nil {
		return 0
	}
	return len(r.meshes)
}

func computeShadowMeshBounds(verts []ShadowVertex3D) (maxZ, maxR float32) {
	for i := range verts {
		v := verts[i]
		if v.Z > maxZ {
			maxZ = v.Z
		}
		if r := float32(math.Hypot(float64(v.X), float64(v.Y))); r > maxR {
			maxR = r
		}
	}
	return maxZ, maxR
}

// ShadowMesh3DBuilder accumulates local-space 3D shadow geometry and computes exact bounds on Build.
type ShadowMesh3DBuilder struct {
	verts []ShadowVertex3D
	inds  []uint16
}

// NewShadowMesh3DBuilder creates a new ShadowMesh3DBuilder.
func NewShadowMesh3DBuilder() *ShadowMesh3DBuilder {
	return &ShadowMesh3DBuilder{}
}

// AddVertex appends a vertex and returns its uint16 index.
func (mb *ShadowMesh3DBuilder) AddVertex(x, y, z float64) uint16 {
	idx := len(mb.verts)
	mb.verts = append(mb.verts, ShadowVertex3D{
		X: float32(x),
		Y: float32(y),
		Z: float32(z),
	})
	return uint16(idx)
}

// AddTriangle appends a single triangle from three 3D vertices.
func (mb *ShadowMesh3DBuilder) AddTriangle(a, b, c ShadowVertex3D) {
	base := uint16(len(mb.verts))
	mb.verts = append(mb.verts, a, b, c)
	mb.inds = append(mb.inds, base, base+1, base+2)
}

// AddQuad appends a quad split into triangles (a, b, c) and (a, c, d).
func (mb *ShadowMesh3DBuilder) AddQuad(a, b, c, d ShadowVertex3D) {
	base := uint16(len(mb.verts))
	mb.verts = append(mb.verts, a, b, c, d)
	mb.inds = append(mb.inds, base, base+1, base+2, base, base+2, base+3)
}

// AddBox appends an oriented 3D rectangular prism with bottom at z0, top at z1, and 4 side walls.
func (mb *ShadowMesh3DBuilder) AddBox(cx, cy, z0, z1, halfW, halfD, rotRad float64) {
	if halfW <= 0 || halfD <= 0 {
		return
	}
	if z1 < z0 {
		z0, z1 = z1, z0
	}
	sinR, cosR := 0.0, 1.0
	if rotRad != 0 {
		sinR, cosR = math.Sincos(rotRad)
	}
	corners := [4][2]float64{
		{-halfW, -halfD},
		{halfW, -halfD},
		{halfW, halfD},
		{-halfW, halfD},
	}
	base := uint16(len(mb.verts))
	fz0 := float32(z0)
	fz1 := float32(z1)
	for i := range 4 {
		lx, ly := corners[i][0], corners[i][1]
		wx := cx + lx*cosR - ly*sinR
		wy := cy + lx*sinR + ly*cosR
		mb.verts = append(mb.verts, ShadowVertex3D{X: float32(wx), Y: float32(wy), Z: fz0})
	}
	for i := range 4 {
		v := mb.verts[int(base)+i]
		mb.verts = append(mb.verts, ShadowVertex3D{X: v.X, Y: v.Y, Z: fz1})
	}
	// Bottom face (z0), top face (z1), and 4 side wall quads.
	mb.inds = append(mb.inds,
		base, base+3, base+2, base, base+2, base+1,
		base+4, base+5, base+6, base+4, base+6, base+7,
	)
	for i := range uint16(4) {
		j := (i + 1) % 4
		b0, b1 := base+i, base+j
		t0, t1 := base+4+i, base+4+j
		mb.inds = append(mb.inds, b0, b1, t1, b0, t1, t0)
	}
}

// AddPrism extrudes a convex or star-shaped XY polygon from z0 to z1 with bottom/top fan caps and side walls.
func (mb *ShadowMesh3DBuilder) AddPrism(baseXY []Vector, z0, z1 float64) {
	n := len(baseXY)
	if n < 3 {
		return
	}
	if z1 < z0 {
		z0, z1 = z1, z0
	}
	var sumX, sumY float64
	for i := range baseXY {
		sumX += baseXY[i].X
		sumY += baseXY[i].Y
	}
	cx := float32(sumX / float64(n))
	cy := float32(sumY / float64(n))
	fz0 := float32(z0)
	fz1 := float32(z1)

	botBase := uint16(len(mb.verts))
	for i := range baseXY {
		mb.verts = append(mb.verts, ShadowVertex3D{
			X: float32(baseXY[i].X),
			Y: float32(baseXY[i].Y),
			Z: fz0,
		})
	}
	topBase := botBase + uint16(n)
	for i := range baseXY {
		mb.verts = append(mb.verts, ShadowVertex3D{
			X: float32(baseXY[i].X),
			Y: float32(baseXY[i].Y),
			Z: fz1,
		})
	}
	botCenter := topBase + uint16(n)
	mb.verts = append(mb.verts, ShadowVertex3D{X: cx, Y: cy, Z: fz0})
	topCenter := botCenter + 1
	mb.verts = append(mb.verts, ShadowVertex3D{X: cx, Y: cy, Z: fz1})

	un := uint16(n)
	for i := range un {
		j := (i + 1) % un
		// Bottom fan, top fan, and side wall quad.
		mb.inds = append(mb.inds,
			botCenter, botBase+j, botBase+i,
			topCenter, topBase+i, topBase+j,
			botBase+i, botBase+j, topBase+j,
			botBase+i, topBase+j, topBase+i,
		)
	}
}

// AddLoft connects consecutive vertex rings of equal length with side quads and optional bottom/top fan caps.
func (mb *ShadowMesh3DBuilder) AddLoft(rings [][]ShadowVertex3D, capBottom, capTop bool) {
	if len(rings) == 0 {
		return
	}
	n := len(rings[0])
	if n < 2 {
		return
	}
	for r := 1; r < len(rings); r++ {
		if len(rings[r]) != n {
			return
		}
	}
	base := uint16(len(mb.verts))
	for r := range rings {
		mb.verts = append(mb.verts, rings[r]...)
	}
	un := uint16(n)
	for r := range len(rings) - 1 {
		r0 := base + uint16(r)*un
		r1 := r0 + un
		for i := range un {
			j := (i + 1) % un
			mb.inds = append(mb.inds, r0+i, r0+j, r1+j, r0+i, r1+j, r1+i)
		}
	}
	if n >= 3 && capBottom {
		mb.appendRingFan(base, rings[0], true)
	}
	if n >= 3 && capTop {
		lastIdx := len(rings) - 1
		mb.appendRingFan(base+uint16(lastIdx)*un, rings[lastIdx], false)
	}
}

func (mb *ShadowMesh3DBuilder) appendRingFan(ringBase uint16, ring []ShadowVertex3D, reverse bool) {
	var sx, sy, sz float64
	for i := range ring {
		sx += float64(ring[i].X)
		sy += float64(ring[i].Y)
		sz += float64(ring[i].Z)
	}
	inv := 1.0 / float64(len(ring))
	centerIdx := uint16(len(mb.verts))
	mb.verts = append(mb.verts, ShadowVertex3D{
		X: float32(sx * inv),
		Y: float32(sy * inv),
		Z: float32(sz * inv),
	})
	un := uint16(len(ring))
	for i := range un {
		j := (i + 1) % un
		if reverse {
			mb.inds = append(mb.inds, centerIdx, ringBase+j, ringBase+i)
		} else {
			mb.inds = append(mb.inds, centerIdx, ringBase+i, ringBase+j)
		}
	}
}

// AddBeam appends a capped 4-sided 3D prism/strut of thickness 2*halfWidth around segment a -> b.
// Vertical segments (dx == 0 && dy == 0) use the ground XY axes so poles/legs never collapse.
func (mb *ShadowMesh3DBuilder) AddBeam(a, b ShadowVertex3D, halfWidth float64) {
	if halfWidth <= 0 {
		return
	}
	dx := float64(b.X - a.X)
	dy := float64(b.Y - a.Y)
	dz := float64(b.Z - a.Z)
	segLen := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if segLen <= 1e-6 {
		return
	}
	invLen := 1.0 / segLen
	tx, ty, tz := dx*invLen, dy*invLen, dz*invLen

	var ux, uy, uz, vx, vy, vz float64
	horiz := math.Hypot(tx, ty)
	if horiz <= 1e-6 {
		ux, uy, uz = 1, 0, 0
		vx, vy, vz = 0, 1, 0
	} else {
		invH := 1.0 / horiz
		ux, uy, uz = ty*invH, -tx*invH, 0
		// v = t x u
		vx = ty*uz - tz*uy
		vy = tz*ux - tx*uz
		vz = tx*uy - ty*ux
	}
	ux *= halfWidth
	uy *= halfWidth
	uz *= halfWidth
	vx *= halfWidth
	vy *= halfWidth
	vz *= halfWidth

	offsets := [4][3]float32{
		{float32(-ux - vx), float32(-uy - vy), float32(-uz - vz)},
		{float32(ux - vx), float32(uy - vy), float32(uz - vz)},
		{float32(ux + vx), float32(uy + vy), float32(uz + vz)},
		{float32(-ux + vx), float32(-uy + vy), float32(-uz + vz)},
	}

	base := uint16(len(mb.verts))
	for i := range 4 {
		o := offsets[i]
		mb.verts = append(mb.verts, ShadowVertex3D{X: a.X + o[0], Y: a.Y + o[1], Z: a.Z + o[2]})
	}
	for i := range 4 {
		o := offsets[i]
		mb.verts = append(mb.verts, ShadowVertex3D{X: b.X + o[0], Y: b.Y + o[1], Z: b.Z + o[2]})
	}
	// End caps + 4 side walls.
	mb.inds = append(mb.inds,
		base, base+3, base+2, base, base+2, base+1,
		base+4, base+5, base+6, base+4, base+6, base+7,
	)
	for i := range uint16(4) {
		j := (i + 1) % 4
		b0, b1 := base+i, base+j
		t0, t1 := base+4+i, base+4+j
		mb.inds = append(mb.inds, b0, b1, t1, b0, t1, t0)
	}
}

// Scale scales all accumulated vertices in place.
func (mb *ShadowMesh3DBuilder) Scale(sx, sy, sz float64) {
	fsx, fsy, fsz := float32(sx), float32(sy), float32(sz)
	for i := range mb.verts {
		mb.verts[i].X *= fsx
		mb.verts[i].Y *= fsy
		mb.verts[i].Z *= fsz
	}
}

// Translate translates all accumulated vertices in place.
func (mb *ShadowMesh3DBuilder) Translate(dx, dy, dz float64) {
	fdx, fdy, fdz := float32(dx), float32(dy), float32(dz)
	for i := range mb.verts {
		mb.verts[i].X += fdx
		mb.verts[i].Y += fdy
		mb.verts[i].Z += fdz
	}
}

// Build returns a finalized immutable copy of the accumulated mesh with exact MaxZ and MaxR bounds.
func (mb *ShadowMesh3DBuilder) Build() ShadowMesh3D {
	if len(mb.verts) == 0 || len(mb.inds) < 3 {
		return ShadowMesh3D{}
	}
	verts := make([]ShadowVertex3D, len(mb.verts))
	copy(verts, mb.verts)
	inds := make([]uint16, len(mb.inds))
	copy(inds, mb.inds)
	maxZ, maxR := computeShadowMeshBounds(verts)
	m := ShadowMesh3D{
		Vertices: verts,
		Indices:  inds,
		MaxZ:     maxZ,
		MaxR:     maxR,
	}
	m.Footprint = m.GroundFootprint(0)
	return m
}

// GroundFootprint returns the positive-area (CCW) 2D convex hull of the mesh's ground-contact
// vertices (Z <= 0.5, falling back to all vertices if fewer than 3 distinct non-collinear points),
// optionally shrunk inward by inset world pixels.
func (m *ShadowMesh3D) GroundFootprint(inset float64) []Vector {
	return m.GroundFootprintScaled(1, 1, inset)
}

// GroundFootprintScaled returns the positive-area (CCW) 2D convex hull of the mesh's
// ground-contact vertices scaled by (scaleX, scaleY) (zero defaults to 1), optionally shrunk
// inward by inset pixels clamped safely below the polygon inradius so it never self-intersects.
func (m *ShadowMesh3D) GroundFootprintScaled(scaleX, scaleY, inset float64) []Vector {
	if m == nil || len(m.Vertices) == 0 {
		return nil
	}
	if scaleX == 0 {
		scaleX = 1
	}
	if scaleY == 0 {
		scaleY = 1
	}

	groundPts := make([]Vector, 0, len(m.Vertices))
	for i := range m.Vertices {
		v := m.Vertices[i]
		if v.Z <= 0.5 {
			groundPts = append(groundPts, Vector{X: float64(v.X) * scaleX, Y: float64(v.Y) * scaleY})
		}
	}
	hull := convexHull2D(groundPts)
	if len(hull) < 3 {
		allPts := make([]Vector, len(m.Vertices))
		for i := range m.Vertices {
			v := m.Vertices[i]
			allPts[i] = Vector{X: float64(v.X) * scaleX, Y: float64(v.Y) * scaleY}
		}
		hull = convexHull2D(allPts)
	}
	if inset > 0 && len(hull) >= 3 {
		hull = insetConvexPolygon(hull, inset)
	}
	return hull
}

// FitContactCapsuleFromFootprint computes the minimum-area oriented bounding box of footprint
// un-foreshortened by perspY (<= 0 defaults to 1.0) and returns the matching ShadowTypeContactCapsule
// parameters (halfLen, radius, offX, offY, rotation, coreRatio).
// rotation is normalized into (-math.Pi/2, math.Pi/2]. When feather > 0.001, coreRatio sets a
// flat full-opacity inner plateau covering the exact footprint half-width before feathering outward.
func FitContactCapsuleFromFootprint(footprint []Vector, perspY, feather float64) (halfLen, radius, offX, offY, rotation, coreRatio float64) {
	if len(footprint) == 0 {
		return 0, 0, 0, 0, 0, 0
	}
	if perspY <= 0 {
		perspY = 1.0
	}
	if feather < 0 {
		feather = 0
	}

	gp := make([]Vector, len(footprint))
	invPerspY := 1.0 / perspY
	for i := range footprint {
		gp[i] = Vector{X: footprint[i].X, Y: footprint[i].Y * invPerspY}
	}
	hull := convexHull2D(gp)
	if len(hull) == 0 {
		return 0, 0, 0, 0, 0, 0
	}
	if len(hull) == 1 {
		innerR := 1.0
		radius = innerR + feather
		if feather > 0.001 {
			coreRatio = Clamp(innerR/radius, 0.0, 0.95)
		}
		return 0, radius, hull[0].X, hull[0].Y * perspY, 0, coreRatio
	}

	bestArea := math.Inf(1)
	bestUX, bestUY := 1.0, 0.0
	var bestMinU, bestMaxU, bestMinV, bestMaxV float64
	tested := false

	evalDir := func(ux, uy float64) {
		vx, vy := -uy, ux
		minU, maxU := math.Inf(1), math.Inf(-1)
		minV, maxV := math.Inf(1), math.Inf(-1)
		for i := range hull {
			p := hull[i]
			u := p.X*ux + p.Y*uy
			v := p.X*vx + p.Y*vy
			if u < minU {
				minU = u
			}
			if u > maxU {
				maxU = u
			}
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
		area := (maxU - minU) * (maxV - minV)
		if !tested || area < bestArea-1e-9 {
			tested = true
			bestArea = area
			bestUX, bestUY = ux, uy
			bestMinU, bestMaxU = minU, maxU
			bestMinV, bestMaxV = minV, maxV
		}
	}

	if len(hull) == 2 {
		dx := hull[1].X - hull[0].X
		dy := hull[1].Y - hull[0].Y
		if segLen := math.Hypot(dx, dy); segLen > 1e-6 {
			evalDir(dx/segLen, dy/segLen)
		}
	} else {
		n := len(hull)
		for i := range n {
			p0 := hull[i]
			p1 := hull[(i+1)%n]
			dx := p1.X - p0.X
			dy := p1.Y - p0.Y
			if segLen := math.Hypot(dx, dy); segLen > 1e-6 {
				evalDir(dx/segLen, dy/segLen)
			}
		}
	}
	if !tested {
		evalDir(1, 0)
	}

	midU := 0.5 * (bestMinU + bestMaxU)
	midV := 0.5 * (bestMinV + bestMaxV)
	gcx := midU*bestUX - midV*bestUY
	gcy := midU*bestUY + midV*bestUX
	offX = gcx
	offY = gcy * perspY

	spanU := bestMaxU - bestMinU
	spanV := bestMaxV - bestMinV
	var halfL, halfW, longX, longY float64
	if spanU >= spanV {
		halfL = spanU * 0.5
		halfW = spanV * 0.5
		longX, longY = bestUX, bestUY
	} else {
		halfL = spanV * 0.5
		halfW = spanU * 0.5
		longX, longY = -bestUY, bestUX
	}

	rotation = math.Atan2(longY, longX)
	if rotation > math.Pi*0.5 {
		rotation -= math.Pi
	} else if rotation <= -math.Pi*0.5 {
		rotation += math.Pi
	}

	innerR := math.Max(1.0, halfW)
	halfLen = math.Max(0.0, halfL-innerR)
	radius = innerR + feather
	if feather > 0.001 {
		coreRatio = Clamp(innerR/radius, 0.0, 0.95)
	}
	return halfLen, radius, offX, offY, rotation, coreRatio
}

// NewContactCapsuleFromShadowMesh extracts mesh's ground footprint scaled by scale, fits the
// tightest isometric contact capsule around it with feather pixels of soft outer falloff, and
// applies opts afterwards so callers can override Opacity, CoreRatio, Offset, or PerspectiveY.
func NewContactCapsuleFromShadowMesh(mesh *ShadowMesh3D, scale Vector, perspY, feather float64, opts ...ShadowComponentOption) ShadowComponent {
	fp := mesh.GroundFootprintScaled(scale.X, scale.Y, 0)
	halfLen, radius, offX, offY, rotation, coreRatio := FitContactCapsuleFromFootprint(fp, perspY, feather)
	s := NewContactCapsuleShadow(
		halfLen, radius, rotation,
		WithShadowPerspectiveY(perspY),
		WithShadowCoreRatio(coreRatio),
		WithShadowOffset(V(offX, offY)),
	)
	for _, opt := range opts {
		if opt != nil {
			opt(&s)
		}
	}
	return s
}

func cross2D(o, a, b Vector) float64 {
	return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X)
}

func polygonSignedArea2(poly []Vector) float64 {
	n := len(poly)
	if n < 3 {
		return 0
	}
	area2 := 0.0
	for i := range n {
		j := (i + 1) % n
		area2 += poly[i].X*poly[j].Y - poly[j].X*poly[i].Y
	}
	return area2
}

// convexHull2D computes the positive-signed-area (CCW) 2D convex hull via Andrew's monotone chain.
func convexHull2D(pts []Vector) []Vector {
	if len(pts) == 0 {
		return nil
	}
	sorted := make([]Vector, len(pts))
	copy(sorted, pts)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].X != sorted[j].X {
			return sorted[i].X < sorted[j].X
		}
		return sorted[i].Y < sorted[j].Y
	})
	uniq := sorted[:1]
	for i := 1; i < len(sorted); i++ {
		prev := uniq[len(uniq)-1]
		if math.Abs(sorted[i].X-prev.X) > 1e-6 || math.Abs(sorted[i].Y-prev.Y) > 1e-6 {
			uniq = append(uniq, sorted[i])
		}
	}
	if len(uniq) <= 2 {
		out := make([]Vector, len(uniq))
		copy(out, uniq)
		return out
	}

	lower := make([]Vector, 0, len(uniq))
	for _, p := range uniq {
		for len(lower) >= 2 && cross2D(lower[len(lower)-2], lower[len(lower)-1], p) <= 1e-9 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	upper := make([]Vector, 0, len(uniq))
	for i := len(uniq) - 1; i >= 0; i-- {
		p := uniq[i]
		for len(upper) >= 2 && cross2D(upper[len(upper)-2], upper[len(upper)-1], p) <= 1e-9 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	hull := make([]Vector, 0, len(lower)+len(upper)-2)
	hull = append(hull, lower[:len(lower)-1]...)
	hull = append(hull, upper[:len(upper)-1]...)
	return hull
}

// insetConvexPolygon shifts each edge of a positive-area (CCW) convex polygon inward by inset
// (clamped to 75% of the centroid inradius) and intersects adjacent shifted lines.
func insetConvexPolygon(hull []Vector, inset float64) []Vector {
	n := len(hull)
	if n < 3 || inset <= 0 {
		return hull
	}
	var cx, cy float64
	for i := range n {
		cx += hull[i].X
		cy += hull[i].Y
	}
	invN := 1.0 / float64(n)
	cx *= invN
	cy *= invN

	edgeDir := make([]Vector, n)
	edgeNorm := make([]Vector, n)
	inradius := math.Inf(1)
	for i := range n {
		p0 := hull[i]
		p1 := hull[(i+1)%n]
		dx := p1.X - p0.X
		dy := p1.Y - p0.Y
		segLen := math.Hypot(dx, dy)
		if segLen <= 1e-6 {
			return hull
		}
		ux, uy := dx/segLen, dy/segLen
		// Positive-area hull: inward unit normal is (-uy, ux).
		nx, ny := -uy, ux
		edgeDir[i] = Vector{X: ux, Y: uy}
		edgeNorm[i] = Vector{X: nx, Y: ny}
		dist := (cx-p0.X)*nx + (cy-p0.Y)*ny
		if dist < inradius {
			inradius = dist
		}
	}
	if inradius <= 1e-6 {
		return hull
	}
	effInset := math.Min(inset, inradius*0.75)
	fallbackScale := (inradius - effInset) / inradius

	out := make([]Vector, n)
	for i := range n {
		prev := (i - 1 + n) % n
		dPrev := edgeDir[prev]
		dCurr := edgeDir[i]
		denom := dPrev.X*dCurr.Y - dPrev.Y*dCurr.X
		rx := hull[i].X - cx
		ry := hull[i].Y - cy
		fallback := Vector{X: cx + rx*fallbackScale, Y: cy + ry*fallbackScale}
		if math.Abs(denom) < 0.05 {
			out[i] = fallback
			continue
		}
		qPrev := Vector{X: hull[prev].X + edgeNorm[prev].X*effInset, Y: hull[prev].Y + edgeNorm[prev].Y*effInset}
		qCurr := Vector{X: hull[i].X + edgeNorm[i].X*effInset, Y: hull[i].Y + edgeNorm[i].Y*effInset}
		diffX := qCurr.X - qPrev.X
		diffY := qCurr.Y - qPrev.Y
		t := (diffX*dCurr.Y - diffY*dCurr.X) / denom
		inter := Vector{X: qPrev.X + dPrev.X*t, Y: qPrev.Y + dPrev.Y*t}
		ix := inter.X - cx
		iy := inter.Y - cy
		if ix*rx+iy*ry <= 0 || ix*ix+iy*iy > rx*rx+ry*ry {
			out[i] = fallback
			continue
		}
		out[i] = inter
	}
	if polygonSignedArea2(out) <= 1e-6 {
		for i := range n {
			out[i] = Vector{
				X: cx + (hull[i].X-cx)*fallbackScale,
				Y: cy + (hull[i].Y-cy)*fallbackScale,
			}
		}
	}
	return out
}
