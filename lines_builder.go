package katsu2d

import (
	"image"
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// Rect is a 2D rectangle defined by a position and a size.
type Rect struct {
	Position Vector
	Size     Vector
}

// LineSegmentSlice describes the contiguous vertex and index sub-range belonging to a
// single generated polyline segment (including any attached cap or joint triangles)
// along with its Y-depth sorting key.
type LineSegmentSlice struct {
	VertStart int
	VertCount int
	IndStart  int
	IndCount  int
	SortY     float64
}

// LineBuilder is responsible for generating the vertices and indices for a line
// based on a series of points and various styling parameters.
type LineBuilder struct {
	points             []Vector
	widths             []float64
	colors             []color.RGBA
	rolls              []float64
	vertices           []ebiten.Vertex
	indices            []uint16
	segments           []LineSegmentSlice
	jointMode          LineJointMode
	beginCapMode       LineCapMode
	endCapMode         LineCapMode
	width              float64
	textureMode        LineTextureMode
	texBounds          image.Rectangle
	sharpLimit         float64
	roundPrecision     int
	tileAspect         float64
	textureScale       float64
	textureOffset      float64
	defaultColor       color.RGBA
	closed             bool
	interpolateColor   bool
	cylindricalShading bool
	cylHighlightBoost  float32
	cylShadowDepth     float32
}

// NewLineBuilder creates a new LineBuilder initialized with default styling values.
func NewLineBuilder() *LineBuilder {
	return &LineBuilder{
		sharpLimit:     2.0,
		roundPrecision: 8,
		tileAspect:     1.0,
		textureScale:   1.0,
		width:          10.0,
		defaultColor:   color.RGBA{R: 102, G: 128, B: 255, A: 255},
	}
}

// SetPointRolls assigns per-point roll angles (in radians) along the polyline.
// When textured, roll shifts the V-axis UV coordinate by (roll / (2*pi)) * texH
// so scale/stripe patterns visually rotate around the tube body.
func (b *LineBuilder) SetPointRolls(rolls []float64) {
	b.rolls = rolls
}

// SetCylindricalShading enables or disables 6-strip (7-row) 3D cylindrical cross-section
// projection and lighting across the tube width with configurable highlight boost and underside shadow depth.
func (b *LineBuilder) SetCylindricalShading(enabled bool, highlightBoost, shadowDepth float32) {
	b.cylindricalShading = enabled
	b.cylHighlightBoost = highlightBoost
	b.cylShadowDepth = shadowDepth
}

// GetSegments returns the recorded per-segment vertex/index slices from the most recent Build.
func (b *LineBuilder) GetSegments() []LineSegmentSlice {
	return b.segments
}

// Reset clears the builder's geometry buffers and input references while retaining
// slice capacity so the builder can be reused across rebuilds without reallocating.
func (b *LineBuilder) Reset() {
	b.points = nil
	b.widths = nil
	b.colors = nil
	b.rolls = nil
	b.vertices = b.vertices[:0]
	b.indices = b.indices[:0]
	b.segments = b.segments[:0]
	b.interpolateColor = false
}

type lineUVMapper struct {
	texMinY  float64
	texH     float64
	vCenter  float32
	textured bool
	hasRolls bool
}

func (m lineUVMapper) v(vFrac, roll float64) float32 {
	if !m.textured {
		return 0
	}
	if m.texH <= 1 {
		return m.vCenter
	}
	if m.hasRolls {
		const invTwoPi = 1.0 / (2.0 * math.Pi)
		return float32(m.texMinY + (vFrac+roll*invTwoPi)*m.texH)
	}
	return float32(m.texMinY + 0.5 + vFrac*(m.texH-1.0))
}

func clampCylShade(v float32) float32 {
	if v < 0.05 {
		return 0.05
	}
	if v > 2.0 {
		return 2.0
	}
	return v
}

// Build generates the vertices, indices, and per-segment slices based on the LineBuilder's properties.
// It handles line segments, 3D cylindrical shading, roll UVs, caps, and joints.
func (b *LineBuilder) Build() {
	b.vertices = b.vertices[:0]
	b.indices = b.indices[:0]
	b.segments = b.segments[:0]

	if len(b.points) < 2 {
		return
	}

	b.interpolateColor = len(b.colors) > 1
	interpolateWidth := len(b.widths) > 1
	hasRolls := len(b.rolls) > 0
	cyl := b.cylindricalShading
	textured := b.textureMode != LineTextureNone && !b.texBounds.Empty()

	var texMinX, texW, texMinY, texH float64
	var vTop, vBot, vCenter float32
	if textured {
		texMinX = float64(b.texBounds.Min.X)
		texW = float64(b.texBounds.Dx())
		texMinY = float64(b.texBounds.Min.Y)
		texH = float64(b.texBounds.Dy())
		if texH <= 1 {
			vCenter = float32(texMinY + texH*0.5)
			vTop = vCenter
			vBot = vCenter
		} else {
			vTop = float32(texMinY + 0.5)
			vBot = float32(float64(b.texBounds.Max.Y) - 0.5)
			vCenter = (vTop + vBot) * 0.5
		}
	}

	uv := lineUVMapper{
		texMinY:  texMinY,
		texH:     texH,
		vCenter:  vCenter,
		textured: textured,
		hasRolls: hasRolls,
	}

	texScale := b.textureScale
	if texScale <= 0 {
		texScale = 1.0
	}
	tileAspect := b.tileAspect
	if tileAspect <= 0 {
		tileAspect = 1.0
	}

	var totalDistance float64
	n := len(b.points)
	nSegments := n - 1
	isClosed := b.closed && n > 2
	if isClosed {
		nSegments = n
	}
	if b.interpolateColor || interpolateWidth || textured || hasRolls {
		for i := range nSegments {
			p1 := b.points[i%n]
			p2 := b.points[(i+1)%n]
			totalDistance += p1.DistanceTo(p2)
		}
	}

	halfThickness := b.width / 2.0
	var currentDistance float64
	currentU := texMinX + b.textureOffset*texW
	var uStart float32
	if textured {
		uStart = float32(currentU)
	}

	// Track begin cap range so it attaches cleanly to the first emitted segment slice.
	pendingVertStart := 0
	pendingIndStart := 0

	// Begin Cap for open lines.
	if !isClosed && b.beginCapMode != LineCapNone {
		pA := b.points[0]
		pB := b.points[1]
		dir := pB.Sub(pA).Normalize()
		normal := dir.Orthogonal()
		width := halfThickness
		if interpolateWidth {
			width = b.lerpWidth(0) * halfThickness
		}
		clr := b.lerpColor(0)
		roll0 := 0.0
		if hasRolls {
			roll0 = b.lerpRoll(0, 0)
		}
		v1 := pA.Add(normal.ScaleF(width))
		v2 := pA.Sub(normal.ScaleF(width))
		if cyl {
			shades := b.computeRowShades(normal)
			switch b.beginCapMode {
			case LineCapBox:
				b.addCylindricalBoxCap(pA, pA.Sub(dir.ScaleF(width)), normal, width, clr, uStart, roll0, shades, uv)
			case LineCapRound:
				b.newCylindricalArc(pA, v1.Sub(pA), math.Pi, clr, uStart, normal, roll0, shades, uv)
			}
		} else {
			vTop0, vBot0, vCen0 := vTop, vBot, vCenter
			if hasRolls {
				vTop0 = uv.v(0.0, roll0)
				vCen0 = uv.v(0.5, roll0)
				vBot0 = uv.v(1.0, roll0)
			}
			switch b.beginCapMode {
			case LineCapBox:
				v1Box := v1.Sub(dir.ScaleF(width))
				v2Box := v2.Sub(dir.ScaleF(width))
				b.addTriangle(v1, v2, v1Box, clr, clr, clr, uStart, vTop0, uStart, vBot0, uStart, vTop0)
				b.addTriangle(v2, v2Box, v1Box, clr, clr, clr, uStart, vBot0, uStart, vBot0, uStart, vTop0)
			case LineCapRound:
				b.newArc(pA, v1.Sub(pA), math.Pi, clr, uStart, vCen0, vTop0, vBot0)
			}
		}
	}

	roundPrec := b.roundPrecision
	if roundPrec <= 0 {
		roundPrec = 8
	}
	angleStep := math.Pi / float64(roundPrec)

	// Main segment and joint loop.
	for i := range nSegments {
		paIndex := i % n
		pbIndex := (i + 1) % n
		pA := b.points[paIndex]
		pB := b.points[pbIndex]
		if pB.Equals(pA) {
			continue
		}
		dirAB := pB.Sub(pA)
		lenAB := dirAB.Length()
		if lenAB < 1e-6 {
			continue
		}

		segVertStart := len(b.vertices)
		segIndStart := len(b.indices)
		if pendingVertStart >= 0 {
			segVertStart = pendingVertStart
			segIndStart = pendingIndStart
			pendingVertStart = -1
		}

		tA := 0.0
		tB := 0.0
		if totalDistance > 0 {
			tA = currentDistance / totalDistance
			currentDistance += lenAB
			tB = currentDistance / totalDistance
		}

		colorA := b.lerpColor(tA)
		colorB := b.lerpColor(tB)
		widthA := halfThickness
		widthB := halfThickness
		if interpolateWidth {
			widthA = b.lerpWidth(tA) * halfThickness
			widthB = b.lerpWidth(tB) * halfThickness
		}
		var rollA, rollB float64
		if hasRolls {
			rollA = b.lerpRoll(paIndex, tA)
			rollB = b.lerpRoll(pbIndex, tB)
		}

		var uA, uB float32
		if textured {
			if b.textureMode == LineTextureStretch {
				uA = float32(texMinX + (tA+b.textureOffset)*texW)
				uB = float32(texMinX + (tB+b.textureOffset)*texW)
			} else {
				segWidth := widthA + widthB
				du := (lenAB / math.Max(1e-4, segWidth*tileAspect)) * texW * texScale
				uA = float32(currentU)
				currentU += du
				uB = float32(currentU)
			}
		}

		normal := dirAB.Normalize().Orthogonal()
		vA1 := pA.Add(normal.ScaleF(widthA))
		vA2 := pA.Sub(normal.ScaleF(widthA))
		vB1 := pB.Add(normal.ScaleF(widthB))
		vB2 := pB.Sub(normal.ScaleF(widthB))

		var shades [7]float32
		if cyl {
			shades = b.computeRowShades(normal)
			b.addCylindricalSegment(pA, pB, normal, widthA, widthB, colorA, colorB, uA, uB, rollA, rollB, shades, uv)
		} else if hasRolls {
			vTopA, vBotA := uv.v(0.0, rollA), uv.v(1.0, rollA)
			vTopB, vBotB := uv.v(0.0, rollB), uv.v(1.0, rollB)
			b.addTriangle(vA1, vA2, vB1, colorA, colorA, colorB, uA, vTopA, uA, vBotA, uB, vTopB)
			b.addTriangle(vA2, vB2, vB1, colorA, colorB, colorB, uA, vBotA, uB, vBotB, uB, vTopB)
		} else {
			b.addTriangle(vA1, vA2, vB1, colorA, colorA, colorB, uA, vTop, uA, vBot, uB, vTop)
			b.addTriangle(vA2, vB2, vB1, colorA, colorB, colorB, uA, vBot, uB, vBot, uB, vTop)
		}

		// Joint to next segment (attached to this segment's LineSegmentSlice).
		if isClosed || i < n-2 {
			pcIndex := (i + 2) % n
			pC := b.points[pcIndex]
			if !pC.Equals(pB) {
				dirBC := pC.Sub(pB)
				if dirBC.Length() >= 1e-6 {
					normalB := dirBC.Normalize().Orthogonal()
					zCross := dirAB.Cross(dirBC)
					if math.Abs(zCross) > 1e-6 {
						vB1Next := pB.Add(normalB.ScaleF(widthB))
						vB2Next := pB.Sub(normalB.ScaleF(widthB))
						vTopJ, vBotJ, vCenJ := vTop, vBot, vCenter
						if cyl {
							vTopJ = uv.v(cylRowVFracs[6], rollB)
							vCenJ = uv.v(cylRowVFracs[3], rollB)
							vBotJ = uv.v(cylRowVFracs[0], rollB)
						} else if hasRolls {
							vTopJ = uv.v(0.0, rollB)
							vCenJ = uv.v(0.5, rollB)
							vBotJ = uv.v(1.0, rollB)
						}
						var shadeCenter, shadeTop, shadeBot float32 = 1, 1, 1
						var shadeTopNext, shadeBotNext float32 = 1, 1
						if cyl {
							shadesNext := b.computeRowShades(normalB)
							shadeCenter = 0.5 * (shades[3] + shadesNext[3])
							shadeTop = shades[6]
							shadeBot = shades[0]
							shadeTopNext = shadesNext[6]
							shadeBotNext = shadesNext[0]
						}

						switch b.jointMode {
						case LineJointBevel:
							if zCross < 0 {
								if cyl {
									b.addShadedTriangle(pB, vB1, vB1Next, colorB, shadeCenter, shadeTop, shadeTopNext, uB, vCenJ, uB, vTopJ, uB, vTopJ)
								} else {
									b.addTriangle(pB, vB1, vB1Next, colorB, colorB, colorB, uB, vCenJ, uB, vTopJ, uB, vTopJ)
								}
							} else {
								if cyl {
									b.addShadedTriangle(pB, vB2, vB2Next, colorB, shadeCenter, shadeBot, shadeBotNext, uB, vCenJ, uB, vBotJ, uB, vBotJ)
								} else {
									b.addTriangle(pB, vB2, vB2Next, colorB, colorB, colorB, uB, vCenJ, uB, vBotJ, uB, vBotJ)
								}
							}
						case LineJointRound:
							vStart, vEnd := vB2, vB2Next
							vEdge := vBotJ
							shadeEdge, shadeEdgeNext := shadeBot, shadeBotNext
							if zCross < 0 {
								vStart, vEnd = vB1, vB1Next
								vEdge = vTopJ
								shadeEdge, shadeEdgeNext = shadeTop, shadeTopNext
							}
							v1 := vStart.Sub(pB)
							v2 := vEnd.Sub(pB)
							angle := math.Atan2(v1.Cross(v2), v1.Dot(v2))
							if math.Abs(angle) < angleStep {
								if cyl {
									b.addShadedTriangle(pB, vStart, vEnd, colorB, shadeCenter, shadeEdge, shadeEdgeNext, uB, vCenJ, uB, vEdge, uB, vEdge)
								} else {
									b.addTriangle(pB, vStart, vEnd, colorB, colorB, colorB, uB, vCenJ, uB, vEdge, uB, vEdge)
								}
							} else if cyl {
								b.newShadedArc(pB, v1, angle, colorB, shadeCenter, shadeEdge, shadeEdgeNext, uB, vCenJ, vEdge, vEdge)
							} else {
								b.newArc(pB, v1, angle, colorB, uB, vCenJ, vEdge, vEdge)
							}
						case LineJointSharp:
							vBOuter, vBOuterNext := vB2, vB2Next
							vEdge := vBotJ
							shadeEdge, shadeEdgeNext := shadeBot, shadeBotNext
							if zCross < 0 {
								vBOuter, vBOuterNext = vB1, vB1Next
								vEdge = vTopJ
								shadeEdge, shadeEdgeNext = shadeTop, shadeTopNext
							}
							d := vBOuterNext.Sub(vBOuter)
							denom := dirAB.Cross(dirBC)
							if math.Abs(denom) >= 1e-6 {
								t := d.Cross(dirBC) / denom
								miter := vBOuter.Add(dirAB.ScaleF(t))
								dist := pB.DistanceTo(miter)
								if widthB <= 0 || dist/widthB > b.sharpLimit {
									if cyl {
										b.addShadedTriangle(pB, vBOuter, vBOuterNext, colorB, shadeCenter, shadeEdge, shadeEdgeNext, uB, vCenJ, uB, vEdge, uB, vEdge)
									} else {
										b.addTriangle(pB, vBOuter, vBOuterNext, colorB, colorB, colorB, uB, vCenJ, uB, vEdge, uB, vEdge)
									}
								} else {
									if cyl {
										shadeMid := 0.5 * (shadeEdge + shadeEdgeNext)
										b.addShadedTriangle(pB, vBOuter, miter, colorB, shadeCenter, shadeEdge, shadeMid, uB, vCenJ, uB, vEdge, uB, vEdge)
										b.addShadedTriangle(pB, miter, vBOuterNext, colorB, shadeCenter, shadeMid, shadeEdgeNext, uB, vCenJ, uB, vEdge, uB, vEdge)
									} else {
										b.addTriangle(pB, vBOuter, miter, colorB, colorB, colorB, uB, vCenJ, uB, vEdge, uB, vEdge)
										b.addTriangle(pB, miter, vBOuterNext, colorB, colorB, colorB, uB, vCenJ, uB, vEdge, uB, vEdge)
									}
								}
							}
						}
					}
				}
			}
		}

		b.segments = append(b.segments, LineSegmentSlice{
			VertStart: segVertStart,
			VertCount: len(b.vertices) - segVertStart,
			IndStart:  segIndStart,
			IndCount:  len(b.indices) - segIndStart,
			SortY:     0.5 * (pA.Y + pB.Y),
		})
	}

	// End Cap for open lines (attached to the last recorded LineSegmentSlice).
	if !isClosed && b.endCapMode != LineCapNone {
		pA := b.points[len(b.points)-2]
		pB := b.points[len(b.points)-1]
		dir := pB.Sub(pA).Normalize()
		normal := dir.Orthogonal()
		width := halfThickness
		if interpolateWidth {
			width = b.lerpWidth(1.0) * halfThickness
		}
		clr := b.lerpColor(1.0)
		rollEnd := 0.0
		if hasRolls {
			rollEnd = b.lerpRoll(len(b.points)-1, 1.0)
		}
		var uEnd float32
		if textured {
			if b.textureMode == LineTextureStretch {
				if totalDistance > 0 {
					uEnd = float32(texMinX + (1.0+b.textureOffset)*texW)
				} else {
					uEnd = uStart
				}
			} else {
				uEnd = float32(currentU)
			}
		}
		v1 := pB.Add(normal.ScaleF(width))
		v2 := pB.Sub(normal.ScaleF(width))
		if cyl {
			shades := b.computeRowShades(normal)
			switch b.endCapMode {
			case LineCapBox:
				b.addCylindricalBoxCap(pB, pB.Add(dir.ScaleF(width)), normal, width, clr, uEnd, rollEnd, shades, uv)
			case LineCapRound:
				b.newCylindricalArc(pB, v1.Sub(pB), -math.Pi, clr, uEnd, normal, rollEnd, shades, uv)
			}
		} else {
			vTopE, vBotE, vCenE := vTop, vBot, vCenter
			if hasRolls {
				vTopE = uv.v(0.0, rollEnd)
				vCenE = uv.v(0.5, rollEnd)
				vBotE = uv.v(1.0, rollEnd)
			}
			switch b.endCapMode {
			case LineCapBox:
				v1Box := v1.Add(dir.ScaleF(width))
				v2Box := v2.Add(dir.ScaleF(width))
				b.addTriangle(v1, v2, v1Box, clr, clr, clr, uEnd, vTopE, uEnd, vBotE, uEnd, vTopE)
				b.addTriangle(v2, v2Box, v1Box, clr, clr, clr, uEnd, vBotE, uEnd, vBotE, uEnd, vTopE)
			case LineCapRound:
				b.newArc(pB, v1.Sub(pB), -math.Pi, clr, uEnd, vCenE, vTopE, vBotE)
			}
		}

		if len(b.segments) > 0 {
			last := &b.segments[len(b.segments)-1]
			last.VertCount = len(b.vertices) - last.VertStart
			last.IndCount = len(b.indices) - last.IndStart
		}
	}
}

const (
	cylRowCount = 7
	// Normalized world-space top-left sunlight vector L = normalize(-0.26, -0.68, 0.685)
	cylLightX = -0.26010080886600137
	cylLightY = -0.6802636539572344
	cylLightZ = 0.6852655925892728
	// Normalized Blinn-Phong halfway vector H = normalize(L + (0, 0, 1))
	cylHalfX = -0.1416749860161419
	cylHalfY = -0.37053457881144807
	cylHalfZ = 0.9179504017603727
)

var (
	// True cylindrical cross-section offsets s = sin(theta) for theta in [-pi/2, -pi/3, -pi/6, 0, +pi/6, +pi/3, +pi/2].
	cylRowOffsets = [cylRowCount]float64{
		-1.0,
		-0.8660254037844386,
		-0.5,
		0.0,
		0.5,
		0.8660254037844386,
		1.0,
	}
	// True cylindrical cross-section depths cz = cos(theta) for the 7 arc rows.
	cylRowDepths = [cylRowCount]float64{
		0.0,
		0.5,
		0.8660254037844386,
		1.0,
		0.8660254037844386,
		0.5,
		0.0,
	}
	// Visible front 180-degree hemisphere UV V-fractions: vFrac = 0.5 + theta / (2*pi) in [0.25..0.75].
	cylRowVFracs = [cylRowCount]float64{
		0.25,
		1.0 / 3.0,
		5.0 / 12.0,
		0.5,
		7.0 / 12.0,
		2.0 / 3.0,
		0.75,
	}
)

func (b *LineBuilder) computeRowShades(normal Vector) [cylRowCount]float32 {
	shadowDepth := float64(b.cylShadowDepth)
	highlightBoost := float64(b.cylHighlightBoost)
	var out [cylRowCount]float32
	for r := range cylRowCount {
		s := cylRowOffsets[r]
		cz := cylRowDepths[r]
		nx := normal.X * s
		ny := normal.Y * s
		nz := cz

		ndotl := nx*cylLightX + ny*cylLightY + nz*cylLightZ
		if ndotl < 0 {
			ndotl = 0
		}
		ndoth := nx*cylHalfX + ny*cylHalfY + nz*cylHalfZ
		var spec float64
		if ndoth > 0 {
			s2 := ndoth * ndoth
			spec = s2 * s2 * s2
		}

		// Combine world-space diffuse, upper-left specular ridge, and subtle silhouette limb darkening.
		diffuse := (1.0 - shadowDepth) + shadowDepth*ndotl
		limb := 1.0 - (1.0-cz)*0.12
		shade := (diffuse + spec*highlightBoost) * limb
		out[r] = clampCylShade(float32(shade))
	}
	return out
}

func (b *LineBuilder) addCylindricalSegment(
	pA, pB, normal Vector,
	widthA, widthB float64,
	colorA, colorB color.RGBA,
	uA, uB float32,
	rollA, rollB float64,
	shades [cylRowCount]float32,
	uv lineUVMapper,
) {
	const inv255 = float32(1.0 / 255.0)

	ar, ag, ab, aa := float32(colorA.R)*inv255, float32(colorA.G)*inv255, float32(colorA.B)*inv255, float32(colorA.A)*inv255
	br, bg, bb, ba := float32(colorB.R)*inv255, float32(colorB.G)*inv255, float32(colorB.B)*inv255, float32(colorB.A)*inv255

	base := uint16(len(b.vertices))
	for r := range cylRowCount {
		off := cylRowOffsets[r] * widthA
		sh := shades[r]
		b.vertices = append(b.vertices, ebiten.Vertex{
			DstX:   float32(pA.X + normal.X*off),
			DstY:   float32(pA.Y + normal.Y*off),
			SrcX:   uA,
			SrcY:   uv.v(cylRowVFracs[r], rollA),
			ColorR: ar * sh,
			ColorG: ag * sh,
			ColorB: ab * sh,
			ColorA: aa,
		})
	}
	for r := range cylRowCount {
		off := cylRowOffsets[r] * widthB
		sh := shades[r]
		b.vertices = append(b.vertices, ebiten.Vertex{
			DstX:   float32(pB.X + normal.X*off),
			DstY:   float32(pB.Y + normal.Y*off),
			SrcX:   uB,
			SrcY:   uv.v(cylRowVFracs[r], rollB),
			ColorR: br * sh,
			ColorG: bg * sh,
			ColorB: bb * sh,
			ColorA: ba,
		})
	}
	for r := uint16(0); r < cylRowCount-1; r++ {
		a0 := base + r
		a1 := a0 + 1
		b0 := base + cylRowCount + r
		b1 := b0 + 1
		b.indices = append(b.indices, a0, a1, b0, a1, b1, b0)
	}
}

func (b *LineBuilder) addCylindricalBoxCap(
	pA, pB, normal Vector,
	width float64,
	clr color.RGBA,
	u float32,
	roll float64,
	shades [cylRowCount]float32,
	uv lineUVMapper,
) {
	b.addCylindricalSegment(pA, pB, normal, width, width, clr, clr, u, u, roll, roll, shades, uv)
}

func (b *LineBuilder) newCylindricalArc(
	center, vbegin Vector,
	angleDelta float64,
	clr color.RGBA,
	u float32,
	normal Vector,
	roll float64,
	shades [cylRowCount]float32,
	uv lineUVMapper,
) {
	const inv255 = float32(1.0 / 255.0)
	const invTwoPi = 1.0 / (2.0 * math.Pi)
	prec := b.roundPrecision
	if prec <= 0 {
		prec = 8
	}
	radius := vbegin.Length()
	if radius <= 1e-6 {
		return
	}
	angleStep := math.Pi / float64(prec)
	steps := int(math.Abs(angleDelta) / angleStep)
	if steps <= 0 {
		steps = 1
	}
	if angleDelta < 0 {
		angleStep = -angleStep
	}
	t := vbegin.Angle()
	cr := float32(clr.R) * inv255
	cg := float32(clr.G) * inv255
	cb := float32(clr.B) * inv255
	ca := float32(clr.A) * inv255

	invRadius := 1.0 / radius
	vi := len(b.vertices)
	shCenter := shades[3]
	b.vertices = append(b.vertices, ebiten.Vertex{
		DstX:   float32(center.X),
		DstY:   float32(center.Y),
		SrcX:   u,
		SrcY:   uv.v(0.5, roll),
		ColorR: cr * shCenter,
		ColorG: cg * shCenter,
		ColorB: cb * shCenter,
		ColorA: ca,
	})
	for i := 0; i <= steps; i++ {
		angle := t + angleStep*float64(i)
		if i == steps {
			angle = t + angleDelta
		}
		s, c := math.Sincos(angle)
		ox, oy := c*radius, s*radius
		proj := Clamp((ox*normal.X+oy*normal.Y)*invRadius, -1.0, 1.0)
		theta := math.Asin(proj)
		vFrac := 0.5 + theta*invTwoPi
		sh := sampleRowShade(shades, theta)
		b.vertices = append(b.vertices, ebiten.Vertex{
			DstX:   float32(center.X + ox),
			DstY:   float32(center.Y + oy),
			SrcX:   u,
			SrcY:   uv.v(vFrac, roll),
			ColorR: cr * sh,
			ColorG: cg * sh,
			ColorB: cb * sh,
			ColorA: ca,
		})
	}
	for i := range steps {
		b.indices = append(b.indices, uint16(vi), uint16(vi+i+1), uint16(vi+i+2))
	}
}

func sampleRowShade(shades [cylRowCount]float32, theta float64) float32 {
	pos := Clamp((theta+math.Pi*0.5)/math.Pi, 0.0, 1.0) * float64(cylRowCount-1)
	idx := int(pos)
	if idx >= cylRowCount-1 {
		return shades[cylRowCount-1]
	}
	t := float32(pos - float64(idx))
	return shades[idx] + (shades[idx+1]-shades[idx])*t
}

func (b *LineBuilder) addShadedTriangle(v1, v2, v3 Vector, c color.RGBA, s1, s2, s3 float32, u1, sv1, u2, sv2, u3, sv3 float32) {
	const inv255 = float32(1.0 / 255.0)
	cr := float32(c.R) * inv255
	cg := float32(c.G) * inv255
	cb := float32(c.B) * inv255
	ca := float32(c.A) * inv255
	idx := uint16(len(b.vertices))
	b.vertices = append(b.vertices,
		ebiten.Vertex{DstX: float32(v1.X), DstY: float32(v1.Y), SrcX: u1, SrcY: sv1, ColorR: cr * s1, ColorG: cg * s1, ColorB: cb * s1, ColorA: ca},
		ebiten.Vertex{DstX: float32(v2.X), DstY: float32(v2.Y), SrcX: u2, SrcY: sv2, ColorR: cr * s2, ColorG: cg * s2, ColorB: cb * s2, ColorA: ca},
		ebiten.Vertex{DstX: float32(v3.X), DstY: float32(v3.Y), SrcX: u3, SrcY: sv3, ColorR: cr * s3, ColorG: cg * s3, ColorB: cb * s3, ColorA: ca},
	)
	b.indices = append(b.indices, idx, idx+1, idx+2)
}

func (b *LineBuilder) newShadedArc(center, vbegin Vector, angleDelta float64, clr color.RGBA, shadeCenter, shadeEdgeStart, shadeEdgeEnd, u, vCenter, vStart, vEnd float32) {
	const inv255 = float32(1.0 / 255.0)
	prec := b.roundPrecision
	if prec <= 0 {
		prec = 8
	}
	radius := vbegin.Length()
	angleStep := math.Pi / float64(prec)
	steps := int(math.Abs(angleDelta) / angleStep)
	if angleDelta < 0 {
		angleStep = -angleStep
	}
	t := vbegin.Angle()
	cr := float32(clr.R) * inv255
	cg := float32(clr.G) * inv255
	cb := float32(clr.B) * inv255
	ca := float32(clr.A) * inv255

	invSteps := float32(0)
	if steps > 0 {
		invSteps = 1.0 / float32(steps)
	}

	vi := len(b.vertices)
	b.vertices = append(b.vertices, ebiten.Vertex{
		DstX: float32(center.X), DstY: float32(center.Y),
		SrcX: u, SrcY: vCenter,
		ColorR: cr * shadeCenter, ColorG: cg * shadeCenter, ColorB: cb * shadeCenter, ColorA: ca,
	})
	for i := 0; i <= steps; i++ {
		angle := t + angleStep*float64(i)
		frac := float32(i) * invSteps
		if i == steps {
			angle = t + angleDelta
			frac = 1
		}
		v := vStart + (vEnd-vStart)*frac
		sh := shadeEdgeStart + (shadeEdgeEnd-shadeEdgeStart)*frac
		s, c := math.Sincos(angle)
		b.vertices = append(b.vertices, ebiten.Vertex{
			DstX: float32(center.X + c*radius), DstY: float32(center.Y + s*radius),
			SrcX: u, SrcY: v,
			ColorR: cr * sh, ColorG: cg * sh, ColorB: cb * sh, ColorA: ca,
		})
	}
	for i := range steps {
		b.indices = append(b.indices, uint16(vi), uint16(vi+i+1), uint16(vi+i+2))
	}
}

func (b *LineBuilder) addTriangle(v1, v2, v3 Vector, c1, c2, c3 color.RGBA, u1, sv1, u2, sv2, u3, sv3 float32) {
	const inv255 = float32(1.0 / 255.0)
	idx := uint16(len(b.vertices))
	b.vertices = append(b.vertices,
		ebiten.Vertex{
			DstX: float32(v1.X), DstY: float32(v1.Y),
			SrcX: u1, SrcY: sv1,
			ColorR: float32(c1.R) * inv255, ColorG: float32(c1.G) * inv255, ColorB: float32(c1.B) * inv255, ColorA: float32(c1.A) * inv255,
		},
		ebiten.Vertex{
			DstX: float32(v2.X), DstY: float32(v2.Y),
			SrcX: u2, SrcY: sv2,
			ColorR: float32(c2.R) * inv255, ColorG: float32(c2.G) * inv255, ColorB: float32(c2.B) * inv255, ColorA: float32(c2.A) * inv255,
		},
		ebiten.Vertex{
			DstX: float32(v3.X), DstY: float32(v3.Y),
			SrcX: u3, SrcY: sv3,
			ColorR: float32(c3.R) * inv255, ColorG: float32(c3.G) * inv255, ColorB: float32(c3.B) * inv255, ColorA: float32(c3.A) * inv255,
		},
	)
	b.indices = append(b.indices, idx, idx+1, idx+2)
}

func (b *LineBuilder) lerpWidth(t float64) float64 {
	n := len(b.widths)
	if n < 2 {
		return 1.0
	}
	segments := n - 1
	if b.closed {
		segments = n
	}
	pos := t * float64(segments)
	idx1 := int(pos)
	if idx1 < 0 {
		return b.widths[0]
	}
	if idx1 >= segments {
		if b.closed {
			return b.widths[0]
		}
		return b.widths[n-1]
	}
	idx2 := (idx1 + 1) % n
	localT := pos - float64(idx1)
	return b.widths[idx1] + (b.widths[idx2]-b.widths[idx1])*localT
}

func (b *LineBuilder) lerpRoll(pointIdx int, t float64) float64 {
	n := len(b.rolls)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return b.rolls[0]
	}
	if n == len(b.points) && pointIdx >= 0 && pointIdx < n {
		return b.rolls[pointIdx]
	}
	segments := n - 1
	if b.closed {
		segments = n
	}
	pos := t * float64(segments)
	idx1 := int(pos)
	if idx1 < 0 {
		return b.rolls[0]
	}
	if idx1 >= segments {
		if b.closed {
			return b.rolls[0]
		}
		return b.rolls[n-1]
	}
	idx2 := (idx1 + 1) % n
	localT := pos - float64(idx1)
	return b.rolls[idx1] + (b.rolls[idx2]-b.rolls[idx1])*localT
}

func (b *LineBuilder) newArc(center, vbegin Vector, angleDelta float64, clr color.RGBA, u, vCenter, vStart, vEnd float32) {
	const inv255 = float32(1.0 / 255.0)
	prec := b.roundPrecision
	if prec <= 0 {
		prec = 8
	}
	radius := vbegin.Length()
	angleStep := math.Pi / float64(prec)
	steps := int(math.Abs(angleDelta) / angleStep)
	if angleDelta < 0 {
		angleStep = -angleStep
	}
	t := vbegin.Angle()
	cr := float32(clr.R) * inv255
	cg := float32(clr.G) * inv255
	cb := float32(clr.B) * inv255
	ca := float32(clr.A) * inv255

	invSteps := float32(0)
	if steps > 0 {
		invSteps = 1.0 / float32(steps)
	}

	vi := len(b.vertices)
	b.vertices = append(b.vertices, ebiten.Vertex{
		DstX: float32(center.X), DstY: float32(center.Y),
		SrcX: u, SrcY: vCenter,
		ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
	})
	for i := 0; i <= steps; i++ {
		angle := t + angleStep*float64(i)
		frac := float32(i) * invSteps
		if i == steps {
			angle = t + angleDelta
			frac = 1
		}
		v := vStart + (vEnd-vStart)*frac
		rpos := center.Add(V(math.Cos(angle), math.Sin(angle)).ScaleF(radius))
		b.vertices = append(b.vertices, ebiten.Vertex{
			DstX: float32(rpos.X), DstY: float32(rpos.Y),
			SrcX: u, SrcY: v,
			ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca,
		})
	}
	for i := range steps {
		b.indices = append(b.indices, uint16(vi), uint16(vi+i+1), uint16(vi+i+2))
	}
}

func (b *LineBuilder) lerpColor(t float64) color.RGBA {
	n := len(b.colors)
	if !b.interpolateColor || n == 0 {
		if n == 1 {
			return b.colors[0]
		}
		return b.defaultColor
	}
	if n == 1 {
		return b.colors[0]
	}
	segments := n - 1
	if b.closed {
		segments = n
	}
	pos := t * float64(segments)
	segment := int(pos)
	tInSegment := pos - float64(segment)
	if segment >= segments {
		segment = segments - 1
		tInSegment = 1.0
	}
	if segment < 0 {
		segment = 0
		tInSegment = 0.0
	}
	nextSegment := (segment + 1) % n
	return LerpPremultipliedRGBA(b.colors[segment], b.colors[nextSegment], tInSegment)
}
