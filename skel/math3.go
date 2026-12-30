package skel

import "math"

const (
	degToRad = math.Pi / 180.0
	radToDeg = 180.0 / math.Pi
	mathEps  = 1e-9
)

// Vec3 is a 3D vector in right-handed character space:
// +X is character right, +Y is character forward, +Z is up.
type Vec3 struct {
	X, Y, Z float64
}

// Add returns a + b.
func (a Vec3) Add(b Vec3) Vec3 {
	return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z}
}

// Sub returns a - b.
func (a Vec3) Sub(b Vec3) Vec3 {
	return Vec3{a.X - b.X, a.Y - b.Y, a.Z - b.Z}
}

// Mul returns component-wise a * b.
func (a Vec3) Mul(b Vec3) Vec3 {
	return Vec3{a.X * b.X, a.Y * b.Y, a.Z * b.Z}
}

// Scale returns a * s.
func (a Vec3) Scale(s float64) Vec3 {
	return Vec3{a.X * s, a.Y * s, a.Z * s}
}

// Dot returns the dot product a . b.
func (a Vec3) Dot(b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

// Cross returns the cross product a x b.
func (a Vec3) Cross(b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

// LenSq returns the squared Euclidean length of a.
func (a Vec3) LenSq() float64 {
	return a.X*a.X + a.Y*a.Y + a.Z*a.Z
}

// Len returns the Euclidean length of a.
func (a Vec3) Len() float64 {
	return math.Sqrt(a.X*a.X + a.Y*a.Y + a.Z*a.Z)
}

// Normalize returns a unit vector in the direction of a, or zero if degenerate.
func (a Vec3) Normalize() Vec3 {
	l := a.Len()
	if l <= mathEps {
		return Vec3{}
	}
	inv := 1.0 / l
	return Vec3{a.X * inv, a.Y * inv, a.Z * inv}
}

// NormalizeOr returns a unit vector in the direction of a, or fallback if degenerate.
func (a Vec3) NormalizeOr(fallback Vec3) Vec3 {
	l := a.Len()
	if l <= mathEps {
		return fallback
	}
	inv := 1.0 / l
	return Vec3{a.X * inv, a.Y * inv, a.Z * inv}
}

// Lerp returns linear interpolation between a and b at parameter t.
func (a Vec3) Lerp(b Vec3, t float64) Vec3 {
	return Vec3{
		X: a.X + (b.X-a.X)*t,
		Y: a.Y + (b.Y-a.Y)*t,
		Z: a.Z + (b.Z-a.Z)*t,
	}
}

// Quat is a unit quaternion representing a gimbal-lock-free 3D rotation.
type Quat struct {
	X, Y, Z, W float64
}

// QuatIdentity returns the identity quaternion (no rotation).
func QuatIdentity() Quat {
	return Quat{0, 0, 0, 1}
}

// QuatFromAxisAngle builds a unit quaternion rotating by angleRad around axis.
func QuatFromAxisAngle(axis Vec3, angleRad float64) Quat {
	n := axis.Normalize()
	if n.LenSq() == 0 {
		return QuatIdentity()
	}
	half := angleRad * 0.5
	s, c := math.Sincos(half)
	return Quat{X: n.X * s, Y: n.Y * s, Z: n.Z * s, W: c}.Normalize()
}

// QuatFromEulerXYZ builds a unit quaternion from Euler angles (radians) in intrinsic XYZ order
// (applied as Rz * Ry * Rx).
func QuatFromEulerXYZ(rx, ry, rz float64) Quat {
	sx, cx := math.Sincos(rx * 0.5)
	sy, cy := math.Sincos(ry * 0.5)
	sz, cz := math.Sincos(rz * 0.5)
	return Quat{
		X: sx*cy*cz - cx*sy*sz,
		Y: cx*sy*cz + sx*cy*sz,
		Z: cx*cy*sz - sx*sy*cz,
		W: cx*cy*cz + sx*sy*sz,
	}.Normalize()
}

// QuatFromTo builds the shortest-arc quaternion rotating unit vector from onto unit vector to.
func QuatFromTo(from, to Vec3) Quat {
	f := from.Normalize()
	t := to.Normalize()
	if f.LenSq() == 0 || t.LenSq() == 0 {
		return QuatIdentity()
	}
	dot := f.Dot(t)
	if dot >= 1.0-1e-12 {
		return QuatIdentity()
	}
	if dot <= -1.0+1e-12 {
		// 180-degree rotation around any axis orthogonal to f.
		ortho := Vec3{1, 0, 0}.Cross(f)
		if ortho.LenSq() < 1e-8 {
			ortho = Vec3{0, 1, 0}.Cross(f)
		}
		ortho = ortho.Normalize()
		return Quat{X: ortho.X, Y: ortho.Y, Z: ortho.Z, W: 0}
	}
	c := f.Cross(t)
	return Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1.0 + dot}.Normalize()
}

// Normalize returns a unit-length quaternion, defaulting to identity if degenerate.
func (q Quat) Normalize() Quat {
	lsq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if lsq <= 1e-18 {
		return QuatIdentity()
	}
	inv := 1.0 / math.Sqrt(lsq)
	return Quat{q.X * inv, q.Y * inv, q.Z * inv, q.W * inv}
}

// Conjugate returns the conjugate quaternion (inverse for unit quaternions).
func (q Quat) Conjugate() Quat {
	return Quat{-q.X, -q.Y, -q.Z, q.W}
}

// Inverse returns the inverse of q.
func (q Quat) Inverse() Quat {
	lsq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if lsq <= 1e-18 {
		return QuatIdentity()
	}
	inv := 1.0 / lsq
	return Quat{-q.X * inv, -q.Y * inv, -q.Z * inv, q.W * inv}
}

// Dot returns the 4D dot product q . b.
func (q Quat) Dot(b Quat) float64 {
	return q.X*b.X + q.Y*b.Y + q.Z*b.Z + q.W*b.W
}

// Mul returns the Hamilton product q * b (applies b first, then q).
func (q Quat) Mul(b Quat) Quat {
	return Quat{
		X: q.W*b.X + q.X*b.W + q.Y*b.Z - q.Z*b.Y,
		Y: q.W*b.Y - q.X*b.Z + q.Y*b.W + q.Z*b.X,
		Z: q.W*b.Z + q.X*b.Y - q.Y*b.X + q.Z*b.W,
		W: q.W*b.W - q.X*b.X - q.Y*b.Y - q.Z*b.Z,
	}
}

// RotateVec rotates vector v by unit quaternion q using the fast Rodrigues expansion.
func (q Quat) RotateVec(v Vec3) Vec3 {
	tx := 2.0 * (q.Y*v.Z - q.Z*v.Y)
	ty := 2.0 * (q.Z*v.X - q.X*v.Z)
	tz := 2.0 * (q.X*v.Y - q.Y*v.X)
	return Vec3{
		X: v.X + q.W*tx + (q.Y*tz - q.Z*ty),
		Y: v.Y + q.W*ty + (q.Z*tx - q.X*tz),
		Z: v.Z + q.W*tz + (q.X*ty - q.Y*tx),
	}
}

// Nlerp performs normalized linear interpolation along the shortest arc.
func (q Quat) Nlerp(b Quat, t float64) Quat {
	if q.Dot(b) < 0 {
		b = Quat{-b.X, -b.Y, -b.Z, -b.W}
	}
	return Quat{
		X: q.X + (b.X-q.X)*t,
		Y: q.Y + (b.Y-q.Y)*t,
		Z: q.Z + (b.Z-q.Z)*t,
		W: q.W + (b.W-q.W)*t,
	}.Normalize()
}

// Slerp performs spherical linear interpolation along the shortest arc.
func (q Quat) Slerp(b Quat, t float64) Quat {
	dot := q.Dot(b)
	if dot < 0 {
		b = Quat{-b.X, -b.Y, -b.Z, -b.W}
		dot = -dot
	}
	if dot > 0.9995 {
		return q.Nlerp(b, t)
	}
	dot = Clamp(dot, -1.0, 1.0)
	theta0 := math.Acos(dot)
	theta := theta0 * t
	sinTheta0 := math.Sin(theta0)
	s0 := math.Cos(theta) - dot*math.Sin(theta)/sinTheta0
	s1 := math.Sin(theta) / sinTheta0
	return Quat{
		X: s0*q.X + s1*b.X,
		Y: s0*q.Y + s1*b.Y,
		Z: s0*q.Z + s1*b.Z,
		W: s0*q.W + s1*b.W,
	}.Normalize()
}

// Transform3 represents a 3D SRT affine transform (translation, rotation, scale).
type Transform3 struct {
	Pos   Vec3
	Rot   Quat
	Scale Vec3
}

// IdentityTransform3 returns the identity SRT transform.
func IdentityTransform3() Transform3 {
	return Transform3{
		Rot:   QuatIdentity(),
		Scale: Vec3{1, 1, 1},
	}
}

// Mul composes parent * child.
func (p Transform3) Mul(c Transform3) Transform3 {
	scaled := Vec3{
		X: p.Scale.X * c.Pos.X,
		Y: p.Scale.Y * c.Pos.Y,
		Z: p.Scale.Z * c.Pos.Z,
	}
	return Transform3{
		Pos: p.Pos.Add(p.Rot.RotateVec(scaled)),
		Rot: p.Rot.Mul(c.Rot).Normalize(),
		Scale: Vec3{
			X: p.Scale.X * c.Scale.X,
			Y: p.Scale.Y * c.Scale.Y,
			Z: p.Scale.Z * c.Scale.Z,
		},
	}
}

// Inverse returns the exact inverse SRT transform (assuming uniform or non-zero scale).
func (t Transform3) Inverse() Transform3 {
	invScale := Vec3{
		X: safeInv(t.Scale.X),
		Y: safeInv(t.Scale.Y),
		Z: safeInv(t.Scale.Z),
	}
	invRot := t.Rot.Conjugate().Normalize()
	negScaled := Vec3{
		X: -t.Pos.X * invScale.X,
		Y: -t.Pos.Y * invScale.Y,
		Z: -t.Pos.Z * invScale.Z,
	}
	return Transform3{
		Pos:   invRot.RotateVec(negScaled),
		Rot:   invRot,
		Scale: invScale,
	}
}

// TransformPoint transforms a 3D point by t.
func (t Transform3) TransformPoint(p Vec3) Vec3 {
	return t.Pos.Add(t.Rot.RotateVec(Vec3{
		X: p.X * t.Scale.X,
		Y: p.Y * t.Scale.Y,
		Z: p.Z * t.Scale.Z,
	}))
}

// ToMat3x4 converts t to a row-major 3x4 affine matrix suitable for fast Linear Blend Skinning.
func (t Transform3) ToMat3x4() Mat3x4 {
	q := t.Rot
	xx, yy, zz := q.X*q.X, q.Y*q.Y, q.Z*q.Z
	xy, xz, yz := q.X*q.Y, q.X*q.Z, q.Y*q.Z
	wx, wy, wz := q.W*q.X, q.W*q.Y, q.W*q.Z

	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	return Mat3x4{
		M00: (1 - 2*(yy+zz)) * sx, M01: (2 * (xy - wz)) * sy, M02: (2 * (xz + wy)) * sz, M03: t.Pos.X,
		M10: (2 * (xy + wz)) * sx, M11: (1 - 2*(xx+zz)) * sy, M12: (2 * (yz - wx)) * sz, M13: t.Pos.Y,
		M20: (2 * (xz - wy)) * sx, M21: (2 * (yz + wx)) * sy, M22: (1 - 2*(xx+yy)) * sz, M23: t.Pos.Z,
	}
}

// Mat3x4 is a compact row-major 3x4 affine matrix used for exact, branchless 3D Linear Blend Skinning.
type Mat3x4 struct {
	M00, M01, M02, M03 float64
	M10, M11, M12, M13 float64
	M20, M21, M22, M23 float64
}

// Mul composes affine matrices a * b.
func (a Mat3x4) Mul(b Mat3x4) Mat3x4 {
	return Mat3x4{
		M00: a.M00*b.M00 + a.M01*b.M10 + a.M02*b.M20,
		M01: a.M00*b.M01 + a.M01*b.M11 + a.M02*b.M21,
		M02: a.M00*b.M02 + a.M01*b.M12 + a.M02*b.M22,
		M03: a.M00*b.M03 + a.M01*b.M13 + a.M02*b.M23 + a.M03,

		M10: a.M10*b.M00 + a.M11*b.M10 + a.M12*b.M20,
		M11: a.M10*b.M01 + a.M11*b.M11 + a.M12*b.M21,
		M12: a.M10*b.M02 + a.M11*b.M12 + a.M12*b.M22,
		M13: a.M10*b.M03 + a.M11*b.M13 + a.M12*b.M23 + a.M13,

		M20: a.M20*b.M00 + a.M21*b.M10 + a.M22*b.M20,
		M21: a.M20*b.M01 + a.M21*b.M11 + a.M22*b.M21,
		M22: a.M20*b.M02 + a.M21*b.M12 + a.M22*b.M22,
		M23: a.M20*b.M03 + a.M21*b.M13 + a.M22*b.M23 + a.M23,
	}
}

// TransformPoint applies the affine matrix to point p.
func (m Mat3x4) TransformPoint(p Vec3) Vec3 {
	return Vec3{
		X: m.M00*p.X + m.M01*p.Y + m.M02*p.Z + m.M03,
		Y: m.M10*p.X + m.M11*p.Y + m.M12*p.Z + m.M13,
		Z: m.M20*p.X + m.M21*p.Y + m.M22*p.Z + m.M23,
	}
}

// CameraProj defines a 2.5D orthographic camera projection from character local 3D space
// (+X right, +Y forward, +Z up) into 2D screen pixels (+X right, +Y down, +depth toward camera).
//
// Facing yaw follows: 0° = N (facing away from camera), 180° = S (facing camera),
// 225° = SE, 270° = E (facing screen right), 315° = NE.
type CameraProj struct {
	YawDeg        float64
	ElevDeg       float64
	PixelsPerUnit float64
	FlipX         bool
}

type projBasis struct {
	sinY, cosY float64
	sinE, cosE float64
	ppu        float64
	flipSign   float64
}

func (c CameraProj) basis() projBasis {
	sinY, cosY := math.Sincos(c.YawDeg * degToRad)
	sinE, cosE := math.Sincos(c.ElevDeg * degToRad)
	ppu := c.PixelsPerUnit
	if ppu == 0 {
		ppu = 1.0
	}
	flip := 1.0
	if c.FlipX {
		flip = -1.0
	}
	return projBasis{
		sinY: sinY, cosY: cosY,
		sinE: sinE, cosE: cosE,
		ppu:      ppu,
		flipSign: flip,
	}
}

// Equal reports whether two camera projections have identical parameters.
func (c CameraProj) Equal(other CameraProj) bool {
	return c.YawDeg == other.YawDeg &&
		c.ElevDeg == other.ElevDeg &&
		c.PixelsPerUnit == other.PixelsPerUnit &&
		c.FlipX == other.FlipX
}

// Project transforms a character-space 3D position into 2D screen pixels (sx, sy)
// and orthographic camera depth (larger depth is closer to the camera).
func (c CameraProj) Project(pos Vec3) (sx, sy, depth float64) {
	return c.basis().project(pos)
}

func (b projBasis) project(pos Vec3) (sx, sy, depth float64) {
	// Rotate local (+X right, +Y forward) into world (+X East, +Y North).
	wx := pos.X*b.cosY - pos.Y*b.sinY
	wy := pos.X*b.sinY + pos.Y*b.cosY
	wz := pos.Z
	sx = wx * b.ppu * b.flipSign
	sy = -(wy*b.sinE + wz*b.cosE) * b.ppu
	depth = -wy*b.cosE + wz*b.sinE
	return sx, sy, depth
}

// ProjectVec projects a character-space 3D direction vector into screen-space delta (dx, dy, dz).
func (c CameraProj) ProjectVec(dir Vec3) (dx, dy, dz float64) {
	return c.basis().project(dir)
}

// LocalToWorldDir rotates a character-local horizontal/3D vector into world (+X East, +Y North, +Z Up) space.
func (c CameraProj) LocalToWorldDir(v Vec3) Vec3 {
	sinY, cosY := math.Sincos(c.YawDeg * degToRad)
	return Vec3{
		X: v.X*cosY - v.Y*sinY,
		Y: v.X*sinY + v.Y*cosY,
		Z: v.Z,
	}
}

// Direction8 maps a 2D screen-space facing angle in radians
// (0 = East/+X, +pi/2 = South/+Y, pi = West/-X, -pi/2 = North/-Y)
// to the canonical 5-angle skin name, facing yaw in degrees, and horizontal mirror flag.
func Direction8(worldAngleRad float64) (dirName string, yawDeg float64, flipX bool) {
	a := math.Mod(worldAngleRad, 2.0*math.Pi)
	if a < 0 {
		a += 2.0 * math.Pi
	}
	// Divide circle into 8 equal 45-degree sectors centered on cardinal/diagonal directions.
	sector := int(math.Floor((a+math.Pi/8.0)/(math.Pi/4.0))) & 7
	switch sector {
	case 0: // E (0)
		return "dir_e", 270, false
	case 1: // SE (+pi/4)
		return "dir_se", 225, false
	case 2: // S (+pi/2)
		return "dir_s", 180, false
	case 3: // SW (+3pi/4)
		return "dir_se", 225, true
	case 4: // W (pi)
		return "dir_e", 270, true
	case 5: // NW (-3pi/4)
		return "dir_ne", 315, true
	case 6: // N (-pi/2)
		return "dir_n", 0, false
	default: // NE (-pi/4)
		return "dir_ne", 315, false
	}
}

// Clamp restricts v to [lo, hi].
func Clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Lerp linearly interpolates between a and b at parameter t.
func Lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

// SmoothStep returns Hermite smooth interpolation in [0, 1] between edge0 and edge1.
func SmoothStep(edge0, edge1, x float64) float64 {
	if math.Abs(edge1-edge0) <= mathEps {
		if x >= edge1 {
			return 1.0
		}
		return 0.0
	}
	t := Clamp((x-edge0)/(edge1-edge0), 0.0, 1.0)
	return t * t * (3.0 - 2.0*t)
}

// WrapAngle wraps an angle in radians into (-pi, pi].
func WrapAngle(rad float64) float64 {
	for rad > math.Pi {
		rad -= 2.0 * math.Pi
	}
	for rad <= -math.Pi {
		rad += 2.0 * math.Pi
	}
	return rad
}

// CubicBezierEval evaluates a CSS/Spine-style cubic Bezier easing curve
// with control points (0, 0), (cx1, cy1), (cx2, cy2), (1, 1) at normalized time x in [0, 1].
func CubicBezierEval(x, cx1, cy1, cx2, cy2 float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	// Solve x(t) = x via Newton-Raphson with bisection fallback.
	lo, hi := 0.0, 1.0
	t := x
	for i := 0; i < 8; i++ {
		bx := cubicSample(t, cx1, cx2) - x
		if math.Abs(bx) < 1e-6 {
			break
		}
		if bx < 0 {
			lo = t
		} else {
			hi = t
		}
		dx := cubicDeriv(t, cx1, cx2)
		if math.Abs(dx) < 1e-6 {
			t = 0.5 * (lo + hi)
			continue
		}
		nt := t - bx/dx
		if nt <= lo || nt >= hi {
			t = 0.5 * (lo + hi)
		} else {
			t = nt
		}
	}
	return cubicSample(t, cy1, cy2)
}

func cubicSample(t, p1, p2 float64) float64 {
	inv := 1.0 - t
	return 3*inv*inv*t*p1 + 3*inv*t*t*p2 + t*t*t
}

func cubicDeriv(t, p1, p2 float64) float64 {
	inv := 1.0 - t
	return 3*inv*inv*p1 + 6*inv*t*(p2-p1) + 3*t*t*(1-p2)
}

func safeInv(v float64) float64 {
	if math.Abs(v) <= mathEps {
		return 0
	}
	return 1.0 / v
}
