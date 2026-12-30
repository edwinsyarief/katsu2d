package skel

import (
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

// DeformAndSubmit deforms every visible slot's SkinnedMesh into inst's reusable scratch buffers
// and invokes submit once per contiguous run of slots sharing the same *ebiten.Image texture.
// Strictly zero heap allocations when inst.VertScratch/IndScratch are pre-sized.
func DeformAndSubmit(
	inst *SkeletonInstance,
	rootX, rootY, scale float64,
	tint [4]float32,
	submit func(verts []ebiten.Vertex, inds []uint16, img *ebiten.Image),
) {
	if inst == nil || submit == nil {
		return
	}
	basis := inst.lastProj.basis()
	if !inst.hasLastProj {
		basis = CameraProj{PixelsPerUnit: 1}.basis()
	}

	var curImg *ebiten.Image
	verts := inst.VertScratch[:0]
	inds := inst.IndScratch[:0]

	sorted := inst.SortedSlots
	for i := range sorted {
		si := sorted[i].slotIdx
		if !inst.SlotVisible[si] {
			continue
		}
		att := inst.ResolveAttachment(si)
		if att == nil || !att.Visible || att.Mesh == nil || att.Mesh.Texture == nil {
			continue
		}
		mesh := att.Mesh
		if len(mesh.Vertices) == 0 || len(mesh.Indices) == 0 {
			continue
		}

		if curImg != nil && mesh.Texture != curImg {
			submit(verts, inds, curImg)
			verts = verts[:0]
			inds = inds[:0]
		}
		curImg = mesh.Texture

		// Combine entity tint, slot tint, and attachment tint.
		st := inst.SlotTints[si]
		at := att.Tint
		cr := tint[0] * st[0] * at[0]
		cg := tint[1] * st[1] * at[1]
		cb := tint[2] * st[2] * at[2]
		ca := tint[3] * st[3] * at[3]

		baseVert := uint16(len(verts))
		verts = appendDeformedMesh(inst, mesh, basis, rootX, rootY, scale, cr, cg, cb, ca, verts)
		for _, idx := range mesh.Indices {
			inds = append(inds, baseVert+idx)
		}
	}

	if curImg != nil && len(verts) > 0 && len(inds) > 0 {
		submit(verts, inds, curImg)
	}
	inst.VertScratch = verts[:0]
	inst.IndScratch = inds[:0]
}

// DeformAndDraw deforms every visible slot and draws consecutive same-texture batches straight
// to screen using inst's reused DrawTrianglesOptions (zero heap allocations).
func DeformAndDraw(
	screen *ebiten.Image,
	inst *SkeletonInstance,
	rootX, rootY, scale float64,
	tint [4]float32,
	filter ebiten.Filter,
) {
	if screen == nil || inst == nil {
		return
	}
	inst.drawOpts.Filter = filter
	inst.drawOpts.Address = ebiten.AddressUnsafe
	inst.drawOpts.Blend = ebiten.BlendSourceOver
	inst.drawOpts.AntiAlias = false

	DeformAndSubmit(inst, rootX, rootY, scale, tint, func(verts []ebiten.Vertex, inds []uint16, img *ebiten.Image) {
		screen.DrawTriangles(verts, inds, img, &inst.drawOpts)
	})
}

func appendDeformedMesh(
	inst *SkeletonInstance,
	mesh *SkinnedMesh,
	basis projBasis,
	rootX, rootY, scale float64,
	cr, cg, cb, ca float32,
	dst []ebiten.Vertex,
) []ebiten.Vertex {
	skinMat := inst.SkinMat
	skin2D := inst.skin2D
	bones := inst.data.Bones
	bulge := mesh.JointBulge

	for i := range mesh.Vertices {
		mv := &mesh.Vertices[i]
		var sx, sy float64

		if mv.Mode == BindMode2DPlane {
			var bx, by float64
			var activeCount int
			var b0, b1 int
			var w0, w1 float64
			var p0x, p0y, p1x, p1y float64

			for k := 0; k < MaxInfluences; k++ {
				w := float64(mv.Weights[k])
				if w <= 0 {
					continue
				}
				bi := int(mv.Bones[k])
				if bi < 0 || bi >= len(skin2D) {
					continue
				}
				px, py := evalBone2D(skin2D[bi], mv.Local2D[0], mv.Local2D[1])
				bx += px * w
				by += py * w
				if activeCount == 0 {
					b0, w0, p0x, p0y = bi, w, px, py
				} else if activeCount == 1 {
					b1, w1, p1x, p1y = bi, w, px, py
				}
				activeCount++
			}

			// 2D polar/dual-quaternion hinge skinning for 2-bone parent-child joints (elbow/knee):
			// smoothly interpolates angle and radius around the live joint pivot instead of linear
			// position averaging, eliminating both outer-rim pinching and inner-crease collapse.
			if bulge > 0 && activeCount == 2 && w0 > 0.005 && w1 > 0.005 {
				childIdx := -1
				if bones[b1].Parent == b0 {
					childIdx = b1
				} else if bones[b0].Parent == b1 {
					childIdx = b0
				}
				if childIdx >= 0 {
					jx, jy := skin2D[childIdx].curOrigin[0], skin2D[childIdx].curOrigin[1]
					v0x, v0y := p0x-jx, p0y-jy
					v1x, v1y := p1x-jx, p1y-jy
					r0 := math.Hypot(v0x, v0y)
					r1 := math.Hypot(v1x, v1y)
					if r0 > 1e-4 && r1 > 1e-4 {
						cross := v0x*v1y - v0y*v1x
						dot := v0x*v1x + v0y*v1y
						dTheta := math.Atan2(cross, dot)
						ang := w1 * dTheta
						s, c := math.Sincos(ang)
						dirX, dirY := v0x/r0, v0y/r0
						rotX := dirX*c - dirY*s
						rotY := dirX*s + dirY*c
						r := w0*r0 + w1*r1
						polarX := jx + rotX*r
						polarY := jy + rotY*r
						bx = Lerp(bx, polarX, bulge)
						by = Lerp(by, polarY, bulge)
					}
				}
			}

			sx = rootX + bx*scale
			sy = rootY + by*scale
		} else {
			// Exact 3D affine matrix Linear Blend Skinning followed by 2.5D orthographic projection.
			var wx, wy, wz float64
			bp := mv.BindPos
			for k := 0; k < MaxInfluences; k++ {
				w := float64(mv.Weights[k])
				if w <= 0 {
					continue
				}
				bi := int(mv.Bones[k])
				if bi < 0 || bi >= len(skinMat) {
					continue
				}
				m := skinMat[bi]
				wx += (m.M00*bp.X + m.M01*bp.Y + m.M02*bp.Z + m.M03) * w
				wy += (m.M10*bp.X + m.M11*bp.Y + m.M12*bp.Z + m.M13) * w
				wz += (m.M20*bp.X + m.M21*bp.Y + m.M22*bp.Z + m.M23) * w
			}
			px, py, _ := basis.project(Vec3{wx, wy, wz})
			sx = rootX + px*scale
			sy = rootY + py*scale
		}

		dst = append(dst, ebiten.Vertex{
			DstX:   float32(sx),
			DstY:   float32(sy),
			SrcX:   mv.U,
			SrcY:   mv.V,
			ColorR: cr,
			ColorG: cg,
			ColorB: cb,
			ColorA: ca,
		})
	}
	return dst
}

// evalBone2D transforms a 2D pixel coordinate from the bone's bind-projected frame
// into its live projected frame while preserving cross-section width under foreshortening.
func evalBone2D(bs boneSkin2D, px, py float64) (outX, outY float64) {
	rx := px - bs.bindOrigin[0]
	ry := py - bs.bindOrigin[1]
	uAlong := rx*bs.bindT[0] + ry*bs.bindT[1]
	vAcross := rx*bs.bindN[0] + ry*bs.bindN[1]
	scaledU := uAlong * bs.sAlong
	scaledV := vAcross * bs.sAcross
	return bs.curOrigin[0] + bs.curT[0]*scaledU + bs.curN[0]*scaledV,
		bs.curOrigin[1] + bs.curT[1]*scaledU + bs.curN[1]*scaledV
}

// DrawDebugBones renders the bone hierarchy, joint anchors, and active IK targets for visual QA.
func DrawDebugBones(screen *ebiten.Image, inst *SkeletonInstance, rootX, rootY, scale float64) {
	if screen == nil || inst == nil {
		return
	}
	boneClr := color.RGBA{90, 235, 160, 230}
	jointClr := color.RGBA{255, 220, 80, 255}
	ikClr := color.RGBA{255, 80, 120, 255}

	bones := inst.data.Bones
	for i := range bones {
		ox := float32(rootX + inst.ProjOrigin[i][0]*scale)
		oy := float32(rootY + inst.ProjOrigin[i][1]*scale)
		if p := bones[i].Parent; p >= 0 {
			px := float32(rootX + inst.ProjOrigin[p][0]*scale)
			py := float32(rootY + inst.ProjOrigin[p][1]*scale)
			vector.StrokeLine(screen, px, py, ox, oy, 1.5, boneClr, false)
		}
		if bones[i].Length > 0.01 {
			tip3 := inst.World[i].TransformPoint(Vec3{0, 0, bones[i].Length})
			tx, ty, _ := inst.lastProj.Project(tip3)
			vector.StrokeLine(screen, ox, oy, float32(rootX+tx*scale), float32(rootY+ty*scale), 1.0, boneClr, false)
		}
		vector.FillCircle(screen, ox, oy, 2.5, jointClr, false)
	}

	if inst.hasLastProj {
		for i := range inst.data.IKConstraints {
			if !inst.ikEnabled[i] {
				continue
			}
			tgt := inst.ikTargets[i]
			if tb := inst.data.IKConstraints[i].TargetBone; tb >= 0 && tb < len(inst.World) {
				tgt = inst.World[tb].Pos
			}
			tx, ty, _ := inst.lastProj.Project(tgt)
			cx, cy := float32(rootX+tx*scale), float32(rootY+ty*scale)
			vector.StrokeCircle(screen, cx, cy, 4.5, 1.5, ikClr, false)
		}
	}
}
