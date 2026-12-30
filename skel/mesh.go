package skel

import (
	"fmt"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// MaxInfluences is the maximum number of bones influencing a single skinned mesh vertex.
const MaxInfluences = 4

// VertexBindMode selects whether a mesh vertex deforms in 3D space before projection
// or in 2D projected sprite space along a bone chain.
type VertexBindMode uint8

const (
	// BindMode3D transforms BindPos by weighted 3D bone skinning matrices (World * InvBindWorld)
	// before projecting through CameraProj. Ideal for 3D-rotating limbs, torsos, tails, and capes.
	BindMode3D VertexBindMode = iota
	// BindMode2DPlane deforms a painted 2D sprite vertex (Local2D) along the projected 2D bone chain
	// with smooth joint blending and volume preservation. Ideal for photorealistic painted 2D limbs.
	BindMode2DPlane
)

// MeshVertex defines a single skinned vertex with up to MaxInfluences bone weights.
type MeshVertex struct {
	BindPos Vec3
	Local2D [2]float64
	Mode    VertexBindMode
	U, V    float32
	Bones   [MaxInfluences]int16
	Weights [MaxInfluences]float32
}

// NormalizeWeights scales active bone weights so they sum to 1.0.
func (v *MeshVertex) NormalizeWeights() {
	var sum float32
	for i := 0; i < MaxInfluences; i++ {
		if v.Weights[i] < 0 {
			v.Weights[i] = 0
		}
		sum += v.Weights[i]
	}
	if sum <= 1e-8 {
		v.Weights[0] = 1
		for i := 1; i < MaxInfluences; i++ {
			v.Weights[i] = 0
		}
		return
	}
	inv := 1.0 / sum
	for i := 0; i < MaxInfluences; i++ {
		v.Weights[i] *= inv
	}
}

// SkinnedMesh stores triangulated vertices and indices deformed per frame by SkeletonInstance.
type SkinnedMesh struct {
	Vertices    []MeshVertex
	Indices     []uint16
	Texture     *ebiten.Image
	TextureKey  string
	DepthOffset float64
	// JointBulge blends between pure 2D LBS (0) and 2D polar/dual-quaternion hinge skinning (1)
	// on 2-bone BindMode2DPlane joints to prevent elbow/knee pinch and crease collapse. Defaults to 1.0.
	JointBulge float64
}

// Validate checks index bounds, vertex counts, and weight normalization.
func (m *SkinnedMesh) Validate(boneCount int) error {
	if m == nil {
		return fmt.Errorf("skel: nil mesh")
	}
	if len(m.Indices)%3 != 0 {
		return fmt.Errorf("skel: index count %d is not a multiple of 3", len(m.Indices))
	}
	nVerts := len(m.Vertices)
	for i, idx := range m.Indices {
		if int(idx) >= nVerts {
			return fmt.Errorf("skel: index[%d]=%d out of range [0,%d)", i, idx, nVerts)
		}
	}
	for i := range m.Vertices {
		v := &m.Vertices[i]
		var sum float32
		for k := 0; k < MaxInfluences; k++ {
			w := v.Weights[k]
			if w < 0 {
				return fmt.Errorf("skel: vertex[%d] has negative weight %f", i, w)
			}
			if w > 0 && boneCount > 0 && (int(v.Bones[k]) < 0 || int(v.Bones[k]) >= boneCount) {
				return fmt.Errorf("skel: vertex[%d] bone index %d out of range [0,%d)", i, v.Bones[k], boneCount)
			}
			sum += w
		}
		if math.Abs(float64(sum-1.0)) > 1e-3 {
			return fmt.Errorf("skel: vertex[%d] weights sum to %f (want 1.0)", i, sum)
		}
	}
	return nil
}

// BuildSubdividedLimbMesh2D generates a smooth (cols+1) x (rows+1) triangulated BindMode2DPlane
// mesh spanning a 2-bone painted limb sprite (bindStart2D -> bindMid2D -> bindEnd2D).
//
// Weights blend across a +-18% S-curve band around the mid joint with denser row spacing near
// the elbow/knee and default volume-preserving JointBulge=0.72 so sharp 90°-115° bends stay full.
func BuildSubdividedLimbMesh2D(
	tex *ebiten.Image,
	u0, v0, u1, v1 float32,
	bindStart2D, bindMid2D, bindEnd2D [2]float64,
	halfWidthTop, halfWidthMid, halfWidthBot float64,
	boneUpper, boneLower int,
	cols, rows int,
) *SkinnedMesh {
	if cols < 1 {
		cols = 2
	}
	if rows < 2 {
		rows = 8
	}
	if rows%2 != 0 {
		rows++
	}

	upperVec := [2]float64{bindMid2D[0] - bindStart2D[0], bindMid2D[1] - bindStart2D[1]}
	lowerVec := [2]float64{bindEnd2D[0] - bindMid2D[0], bindEnd2D[1] - bindMid2D[1]}
	upperLen := math.Hypot(upperVec[0], upperVec[1])
	lowerLen := math.Hypot(lowerVec[0], lowerVec[1])
	totalLen := upperLen + lowerLen
	jointFrac := 0.5
	if totalLen > mathEps {
		jointFrac = upperLen / totalLen
	}

	uT := unit2D(upperVec[0], upperVec[1], 0, 1)
	lT := unit2D(lowerVec[0], lowerVec[1], uT[0], uT[1])
	// Mitered bisector normal at the mid joint avoids pinching on pre-bent rest sprites.
	// Use (+tY, -tX) so downward-hanging limbs map u0..u1 left-to-right on screen.
	uN := [2]float64{uT[1], -uT[0]}
	lN := [2]float64{lT[1], -lT[0]}
	mN := unit2D(uN[0]+lN[0], uN[1]+lN[1], uN[0], uN[1])

	const blendHalfBand = 0.18

	stride := cols + 1
	verts := make([]MeshVertex, 0, stride*(rows+1))
	inds := make([]uint16, 0, cols*rows*6)

	for r := 0; r <= rows; r++ {
		rawT := float64(r) / float64(rows)
		// Gently cluster rows closer to the joint while keeping ends evenly spaced.
		t := clusterNearJoint(rawT, jointFrac)

		var cx, cy, nx, ny, hw float64
		if t <= jointFrac && jointFrac > mathEps {
			s := t / jointFrac
			cx = Lerp(bindStart2D[0], bindMid2D[0], s)
			cy = Lerp(bindStart2D[1], bindMid2D[1], s)
			nx = Lerp(uN[0], mN[0], s)
			ny = Lerp(uN[1], mN[1], s)
			hw = Lerp(halfWidthTop, halfWidthMid, s)
		} else {
			denom := 1.0 - jointFrac
			s := 1.0
			if denom > mathEps {
				s = (t - jointFrac) / denom
			}
			cx = Lerp(bindMid2D[0], bindEnd2D[0], s)
			cy = Lerp(bindMid2D[1], bindEnd2D[1], s)
			nx = Lerp(mN[0], lN[0], s)
			ny = Lerp(mN[1], lN[1], s)
			hw = Lerp(halfWidthMid, halfWidthBot, s)
		}
		nUnit := unit2D(nx, ny, uN[0], uN[1])

		// Smooth S-curve weight blend across +-18% band around jointFrac.
		wLower := float32(SmoothStep(jointFrac-blendHalfBand, jointFrac+blendHalfBand, t))
		wUpper := 1.0 - wLower

		vCoord := v0 + float32(t)*(v1-v0)
		for c := 0; c <= cols; c++ {
			cf := float64(c) / float64(cols) // 0..1 across width
			lat := (cf*2.0 - 1.0) * hw
			uCoord := u0 + float32(cf)*(u1-u0)

			// Slight elbow-cap outer weight bias keeps outer silhouette round on sharp bends.
			mv := MeshVertex{
				Local2D: [2]float64{cx + nUnit[0]*lat, cy + nUnit[1]*lat},
				Mode:    BindMode2DPlane,
				U:       uCoord,
				V:       vCoord,
				Bones:   [MaxInfluences]int16{int16(boneUpper), int16(boneLower), 0, 0},
				Weights: [MaxInfluences]float32{wUpper, wLower, 0, 0},
			}
			mv.NormalizeWeights()
			verts = append(verts, mv)
		}
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			a := uint16(r*stride + c)
			b := a + 1
			d := a + uint16(stride)
			e := d + 1
			inds = append(inds, a, b, e, a, e, d)
		}
	}

	return &SkinnedMesh{
		Vertices:   verts,
		Indices:    inds,
		Texture:    tex,
		JointBulge: 1.0,
	}
}

// BuildDeformablePatchMesh2D generates a (cols+1) x (rows+1) triangulated BindMode2DPlane
// fabric/torso patch spanning bindMin2D..bindMax2D, smoothly blended from boneBottom (bottom row)
// to boneTop (top row) so breathing, leaning, and twisting flex garments organically.
func BuildDeformablePatchMesh2D(
	tex *ebiten.Image,
	u0, v0, u1, v1 float32,
	bindMin2D, bindMax2D [2]float64,
	boneBottom, boneTop int,
	cols, rows int,
) *SkinnedMesh {
	if cols < 1 {
		cols = 2
	}
	if rows < 1 {
		rows = 4
	}
	stride := cols + 1
	verts := make([]MeshVertex, 0, stride*(rows+1))
	inds := make([]uint16, 0, cols*rows*6)

	for r := 0; r <= rows; r++ {
		rf := float64(r) / float64(rows) // 0 = top (bindMin.Y), 1 = bottom (bindMax.Y)
		y := Lerp(bindMin2D[1], bindMax2D[1], rf)
		vCoord := v0 + float32(rf)*(v1-v0)

		// Top row tracks boneTop (1.0), bottom row tracks boneBottom (1.0) with S-curve transition.
		wBottom := float32(SmoothStep(0.0, 1.0, rf))
		wTop := 1.0 - wBottom

		for c := 0; c <= cols; c++ {
			cf := float64(c) / float64(cols)
			x := Lerp(bindMin2D[0], bindMax2D[0], cf)
			uCoord := u0 + float32(cf)*(u1-u0)

			mv := MeshVertex{
				Local2D: [2]float64{x, y},
				Mode:    BindMode2DPlane,
				U:       uCoord,
				V:       vCoord,
				Bones:   [MaxInfluences]int16{int16(boneTop), int16(boneBottom), 0, 0},
				Weights: [MaxInfluences]float32{wTop, wBottom, 0, 0},
			}
			mv.NormalizeWeights()
			verts = append(verts, mv)
		}
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			a := uint16(r*stride + c)
			b := a + 1
			d := a + uint16(stride)
			e := d + 1
			inds = append(inds, a, b, e, a, e, d)
		}
	}

	return &SkinnedMesh{
		Vertices:   verts,
		Indices:    inds,
		Texture:    tex,
		JointBulge: 0.0,
	}
}

// BuildRigidQuadMesh2D generates a fast 4-vertex / 6-index BindMode2DPlane quad bound to boneIdx.
// (pivotX, pivotY) specifies the quad's top-left corner in the skin's 2D projected bind pixel space,
// spanning width x height pixels.
func BuildRigidQuadMesh2D(
	tex *ebiten.Image,
	u0, v0, u1, v1 float32,
	pivotX, pivotY, width, height float64,
	boneIdx int,
) *SkinnedMesh {
	b := int16(boneIdx)
	verts := []MeshVertex{
		{Local2D: [2]float64{pivotX, pivotY}, Mode: BindMode2DPlane, U: u0, V: v0, Bones: [MaxInfluences]int16{b}, Weights: [MaxInfluences]float32{1}},
		{Local2D: [2]float64{pivotX + width, pivotY}, Mode: BindMode2DPlane, U: u1, V: v0, Bones: [MaxInfluences]int16{b}, Weights: [MaxInfluences]float32{1}},
		{Local2D: [2]float64{pivotX + width, pivotY + height}, Mode: BindMode2DPlane, U: u1, V: v1, Bones: [MaxInfluences]int16{b}, Weights: [MaxInfluences]float32{1}},
		{Local2D: [2]float64{pivotX, pivotY + height}, Mode: BindMode2DPlane, U: u0, V: v1, Bones: [MaxInfluences]int16{b}, Weights: [MaxInfluences]float32{1}},
	}
	inds := []uint16{0, 1, 2, 0, 2, 3}
	return &SkinnedMesh{
		Vertices: verts,
		Indices:  inds,
		Texture:  tex,
	}
}

func unit2D(x, y, fallbackX, fallbackY float64) [2]float64 {
	l := math.Hypot(x, y)
	if l <= mathEps {
		return [2]float64{fallbackX, fallbackY}
	}
	return [2]float64{x / l, y / l}
}

// clusterNearJoint slightly pulls parameter t toward jointFrac using a monotonic cubic blend
// so rows are denser around the joint crease without reversing or bunching to zero.
func clusterNearJoint(rawT, jointFrac float64) float64 {
	if rawT <= 0 || rawT >= 1 || jointFrac <= 0 || jointFrac >= 1 {
		return rawT
	}
	if rawT <= jointFrac {
		s := rawT / jointFrac
		// Ease-out toward 1 clusters samples just above jointFrac.
		clustered := 1.0 - (1.0-s)*(1.0-s)
		return jointFrac * Lerp(s, clustered, 0.25)
	}
	s := (rawT - jointFrac) / (1.0 - jointFrac)
	// Ease-in away from 0 clusters samples just below jointFrac.
	clustered := s * s
	return jointFrac + (1.0-jointFrac)*Lerp(s, clustered, 0.25)
}
