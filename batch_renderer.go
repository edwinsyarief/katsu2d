package katsu2d

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

const (
	maxVertices = 65532
)

// BatchRenderer batches 2D quad, mesh, and triangle-strip draw calls into
// minimal GPU submissions grouped by texture, blend mode, address mode, and anti-alias flag.
type BatchRenderer struct {
	screen           *ebiten.Image
	currentImage     *ebiten.Image
	currentBlend     ebiten.Blend
	currentAddress   ebiten.Address
	currentAntiAlias bool
	drawOpts         ebiten.DrawTrianglesOptions
	vertices         []ebiten.Vertex
	indices          []uint16
	viewMatrix       Matrix
	va, vb, vc       float64
	vd, vtx, vty     float64
	hasViewMatrix    bool
}

// NewBatchRenderer creates a new BatchRenderer with pre-allocated vertex and index buffers.
func NewBatchRenderer() *BatchRenderer {
	return &BatchRenderer{
		currentBlend:   ebiten.BlendSourceOver,
		currentAddress: ebiten.AddressUnsafe,
		vertices:       make([]ebiten.Vertex, 0, 4096),
		indices:        make([]uint16, 0, 6144),
	}
}

// GetScreen returns the current target image being rendered to.
func (r *BatchRenderer) GetScreen() *ebiten.Image {
	return r.screen
}

// SetViewMatrix flushes any pending geometry and applies m as the active camera view transform.
func (r *BatchRenderer) SetViewMatrix(m Matrix) {
	if len(r.vertices) > 0 {
		r.Flush()
	}
	r.viewMatrix = m
	r.hasViewMatrix = true
	r.va = m.Element(0, 0)
	r.vb = m.Element(0, 1)
	r.vtx = m.Element(0, 2)
	r.vc = m.Element(1, 0)
	r.vd = m.Element(1, 1)
	r.vty = m.Element(1, 2)
}

// ResetViewMatrix flushes any pending geometry if a view matrix is active and clears it.
func (r *BatchRenderer) ResetViewMatrix() {
	if r.hasViewMatrix && len(r.vertices) > 0 {
		r.Flush()
	}
	r.hasViewMatrix = false
	r.viewMatrix.Reset()
}

// GetViewMatrix returns the active view matrix and whether one is currently set.
func (r *BatchRenderer) GetViewMatrix() (Matrix, bool) {
	return r.viewMatrix, r.hasViewMatrix
}

// HasViewMatrix reports whether a view matrix is currently active.
func (r *BatchRenderer) HasViewMatrix() bool {
	return r.hasViewMatrix
}

// Begin prepares the renderer for a new frame on the given screen image.
func (r *BatchRenderer) Begin(screen *ebiten.Image) {
	r.screen = screen
	r.vertices = r.vertices[:0]
	r.indices = r.indices[:0]
	r.currentImage = nil
	r.currentBlend = ebiten.BlendSourceOver
	r.currentAddress = ebiten.AddressUnsafe
	r.currentAntiAlias = false
	r.hasViewMatrix = false
	r.viewMatrix.Reset()
}

// Flush submits all accumulated geometry to the target image and resets the batch.
func (r *BatchRenderer) Flush() {
	if len(r.vertices) == 0 || r.currentImage == nil {
		r.vertices = r.vertices[:0]
		r.indices = r.indices[:0]
		r.currentImage = nil
		return
	}
	r.drawOpts.Blend = r.currentBlend
	r.drawOpts.Address = r.currentAddress
	r.drawOpts.AntiAlias = r.currentAntiAlias
	r.screen.DrawTriangles(r.vertices, r.indices, r.currentImage, &r.drawOpts)
	r.vertices = r.vertices[:0]
	r.indices = r.indices[:0]
	r.currentImage = nil
}

func (r *BatchRenderer) ensureBatch(img *ebiten.Image, blend ebiten.Blend, address ebiten.Address, antiAlias bool, vertexCount int) {
	if (r.currentImage != nil && (img != r.currentImage || blend != r.currentBlend || address != r.currentAddress || antiAlias != r.currentAntiAlias)) ||
		len(r.vertices)+vertexCount >= maxVertices {
		r.Flush()
	}
	r.currentImage = img
	r.currentBlend = blend
	r.currentAddress = address
	r.currentAntiAlias = antiAlias
}

// AddCustomMeshes appends arbitrary vertices and triangle indices using BlendSourceOver.
func (r *BatchRenderer) AddCustomMeshes(verts []ebiten.Vertex, inds []uint16, img *ebiten.Image) {
	r.AddCustomMeshesWithOptions(verts, inds, img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false)
}

// AddCustomMeshesWithBlend appends arbitrary vertices and triangle indices with a custom blend mode.
func (r *BatchRenderer) AddCustomMeshesWithBlend(verts []ebiten.Vertex, inds []uint16, img *ebiten.Image, blend ebiten.Blend) {
	r.AddCustomMeshesWithOptions(verts, inds, img, blend, ebiten.AddressUnsafe, false)
}

// AddCustomMeshesWithOptions appends arbitrary vertices and triangle indices with custom
// blend mode, texture address mode, and anti-aliasing options.
func (r *BatchRenderer) AddCustomMeshesWithOptions(
	verts []ebiten.Vertex,
	inds []uint16,
	img *ebiten.Image,
	blend ebiten.Blend,
	address ebiten.Address,
	antiAlias bool,
) {
	r.AddCustomMeshesSliceWithOptions(verts, inds, 0, len(verts), 0, len(inds), img, blend, address, antiAlias)
}

// AddCustomMeshesSliceWithOptions appends a contiguous sub-slice of vertices and indices
// with custom blend, address, and anti-alias options, rebasing indices by -uint16(vertStart)
// with zero heap allocations.
func (r *BatchRenderer) AddCustomMeshesSliceWithOptions(
	verts []ebiten.Vertex,
	inds []uint16,
	vertStart, vertCount, indStart, indCount int,
	img *ebiten.Image,
	blend ebiten.Blend,
	address ebiten.Address,
	antiAlias bool,
) {
	if img == nil || vertCount <= 0 || indCount <= 0 ||
		vertStart < 0 || vertStart+vertCount > len(verts) ||
		indStart < 0 || indStart+indCount > len(inds) {
		return
	}
	r.ensureBatch(img, blend, address, antiAlias, vertCount)
	oldVLen := len(r.vertices)
	newVLen := oldVLen + vertCount
	if cap(r.vertices) < newVLen {
		grown := make([]ebiten.Vertex, newVLen, max(newVLen, cap(r.vertices)*2))
		copy(grown, r.vertices)
		r.vertices = grown
	} else {
		r.vertices = r.vertices[:newVLen]
	}
	dstVerts := r.vertices[oldVLen:newVLen]
	vertSlice := verts[vertStart : vertStart+vertCount]
	if r.hasViewMatrix {
		if r.vb == 0 && r.vc == 0 {
			va32 := float32(r.va)
			vtx32 := float32(r.vtx)
			vd32 := float32(r.vd)
			vty32 := float32(r.vty)
			_ = vertSlice[vertCount-1]
			_ = dstVerts[vertCount-1]
			for i := 0; i < vertCount; i++ {
				v := vertSlice[i]
				v.DstX = va32*v.DstX + vtx32
				v.DstY = vd32*v.DstY + vty32
				dstVerts[i] = v
			}
		} else {
			va, vb, vtx := r.va, r.vb, r.vtx
			vc, vd, vty := r.vc, r.vd, r.vty
			_ = vertSlice[vertCount-1]
			_ = dstVerts[vertCount-1]
			for i := 0; i < vertCount; i++ {
				v := vertSlice[i]
				x, y := float64(v.DstX), float64(v.DstY)
				v.DstX = float32(va*x + vb*y + vtx)
				v.DstY = float32(vc*x + vd*y + vty)
				dstVerts[i] = v
			}
		}
	} else {
		copy(dstVerts, vertSlice)
	}

	oldILen := len(r.indices)
	newILen := oldILen + indCount
	if cap(r.indices) < newILen {
		grown := make([]uint16, newILen, max(newILen, cap(r.indices)*2))
		copy(grown, r.indices)
		r.indices = grown
	} else {
		r.indices = r.indices[:newILen]
	}
	dstInds := r.indices[oldILen:newILen]
	indSlice := inds[indStart : indStart+indCount]
	offset := uint16(oldVLen) - uint16(vertStart)
	_ = indSlice[indCount-1]
	_ = dstInds[indCount-1]
	for i := 0; i < indCount; i++ {
		dstInds[i] = indSlice[i] + offset
	}
}

// AddQuad draws a transformed quad using BlendSourceOver.
// Transformation order matches Transform.Matrix(): Scale -> Offset pivot -> Rotate -> Translate(pos - origin).
func (r *BatchRenderer) AddQuad(
	pos, offset, origin, scale Vector, rotation float64,
	img *ebiten.Image, clr color.RGBA,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	destW, destH float64,
) {
	r.AddQuadWithBlend(
		pos, offset, origin, scale, rotation,
		img, clr, ebiten.BlendSourceOver,
		srcMinX, srcMinY, srcMaxX, srcMaxY,
		destW, destH,
	)
}

// AddQuadWithBlend draws a transformed quad with a custom blend mode.
// Transformation order matches Transform.Matrix(): Scale -> Offset pivot -> Rotate -> Translate(pos - origin).
func (r *BatchRenderer) AddQuadWithBlend(
	pos, offset, origin, scale Vector, rotation float64,
	img *ebiten.Image, clr color.RGBA, blend ebiten.Blend,
	srcMinX, srcMinY, srcMaxX, srcMaxY float32,
	destW, destH float64,
) {
	if img == nil {
		return
	}
	r.ensureBatch(img, blend, ebiten.AddressUnsafe, false, 4)

	tx := pos.X - origin.X
	ty := pos.Y - origin.Y

	// Local corners after scaling and subtracting the scaled pivot offset.
	x0 := -offset.X * scale.X
	y0 := -offset.Y * scale.Y
	x1 := (destW - offset.X) * scale.X
	y1 := (destH - offset.Y) * scale.Y

	var p0x, p0y, p1x, p1y, p2x, p2y, p3x, p3y float64
	if rotation == 0 {
		p0x, p0y = x0+tx, y0+ty
		p1x, p1y = x1+tx, y0+ty
		p2x, p2y = x1+tx, y1+ty
		p3x, p3y = x0+tx, y1+ty
	} else {
		sin, cos := math.Sincos(rotation)
		x0c, x0s := x0*cos, x0*sin
		x1c, x1s := x1*cos, x1*sin
		y0c, y0s := y0*cos, y0*sin
		y1c, y1s := y1*cos, y1*sin

		p0x, p0y = x0c-y0s+tx, x0s+y0c+ty
		p1x, p1y = x1c-y0s+tx, x1s+y0c+ty
		p2x, p2y = x1c-y1s+tx, x1s+y1c+ty
		p3x, p3y = x0c-y1s+tx, x0s+y1c+ty
	}

	if r.hasViewMatrix {
		va, vb, vtx := r.va, r.vb, r.vtx
		vc, vd, vty := r.vc, r.vd, r.vty
		p0x, p0y = va*p0x+vb*p0y+vtx, vc*p0x+vd*p0y+vty
		p1x, p1y = va*p1x+vb*p1y+vtx, vc*p1x+vd*p1y+vty
		p2x, p2y = va*p2x+vb*p2y+vtx, vc*p2x+vd*p2y+vty
		p3x, p3y = va*p3x+vb*p3y+vtx, vc*p3x+vd*p3y+vty
	}

	const inv255 = float32(1.0 / 255.0)
	cr := float32(clr.R) * inv255
	cg := float32(clr.G) * inv255
	cb := float32(clr.B) * inv255
	ca := float32(clr.A) * inv255

	vertIndex := uint16(len(r.vertices))
	r.vertices = append(r.vertices,
		ebiten.Vertex{DstX: float32(p0x), DstY: float32(p0y), SrcX: srcMinX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: float32(p1x), DstY: float32(p1y), SrcX: srcMaxX, SrcY: srcMinY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: float32(p2x), DstY: float32(p2y), SrcX: srcMaxX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: float32(p3x), DstY: float32(p3y), SrcX: srcMinX, SrcY: srcMaxY, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
	)
	r.indices = append(r.indices,
		vertIndex, vertIndex+1, vertIndex+2,
		vertIndex, vertIndex+2, vertIndex+3,
	)
}

// AddTriangleStrip draws a triangle strip using BlendSourceOver.
func (r *BatchRenderer) AddTriangleStrip(verts []ebiten.Vertex, img *ebiten.Image) {
	if len(verts) < 3 || img == nil {
		return
	}
	r.ensureBatch(img, ebiten.BlendSourceOver, ebiten.AddressUnsafe, false, len(verts))
	offset := len(r.vertices)
	if r.hasViewMatrix {
		va, vb, vtx := r.va, r.vb, r.vtx
		vc, vd, vty := r.vc, r.vd, r.vty
		for _, v := range verts {
			x, y := float64(v.DstX), float64(v.DstY)
			v.DstX = float32(va*x + vb*y + vtx)
			v.DstY = float32(vc*x + vd*y + vty)
			r.vertices = append(r.vertices, v)
		}
	} else {
		r.vertices = append(r.vertices, verts...)
	}
	for i := 0; i < len(verts)-2; i++ {
		a := uint16(offset + i)
		b := uint16(offset + i + 1)
		c := uint16(offset + i + 2)
		if i%2 == 0 {
			r.indices = append(r.indices, a, b, c)
		} else {
			r.indices = append(r.indices, a, c, b)
		}
	}
}
