package skel

import (
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

type slotSortItem struct {
	slotIdx   int
	depth     float64
	baseOrder int
}

// boneSkin2D stores the precomputed 2D projected affine basis for a bone in BindMode2DPlane skinning.
type boneSkin2D struct {
	bindOrigin [2]float64
	bindT      [2]float64
	bindN      [2]float64
	bindLen    float64
	curOrigin  [2]float64
	curT       [2]float64
	curN       [2]float64
	sAlong     float64
	sAcross    float64
	valid      bool
}

// SkeletonInstance holds all pre-allocated runtime pose, constraint, skinning, depth-sorting,
// and GPU scratch buffers for a single animated entity. After construction, every per-frame
// operation runs with zero heap allocations.
type SkeletonInstance struct {
	data *SkeletonData

	LocalPos   []Vec3
	LocalRot   []Quat
	LocalScale []Vec3
	World      []Transform3
	SkinMat    []Mat3x4

	ProjOrigin  [][2]float64
	ProjDepth   []float64
	ProjAxisX   [][2]float64
	ProjAxisY   [][2]float64
	ProjBoneLen []float64

	BindProjOrigin [][2]float64
	BindProjAxisX  [][2]float64
	BindProjAxisY  [][2]float64
	BindProjLen    []float64
	skin2D         []boneSkin2D

	hasBindProj      bool
	explicitBindProj bool
	bindProj         CameraProj
	lastProj         CameraProj
	hasLastProj      bool

	springState   []springBoneState
	ikTargets     []Vec3
	ikEnabled     []bool
	ikMix         []float64
	lookAtTargets []Vec3
	lookAtEnabled []bool
	lookAtMix     []float64
	Wind          Vec3

	BaseSkin      *Skin
	EquipSkin     *Skin
	SlotOverrides []*Attachment
	SlotVisible   []bool
	SlotTints     [][4]float32
	SortedSlots   []slotSortItem

	VertScratch  []ebiten.Vertex
	IndScratch   []uint16
	dirtyScratch []bool
	drawOpts     ebiten.DrawTrianglesOptions
}

// NewSkeletonInstance allocates all runtime buffers once for the given immutable SkeletonData.
func NewSkeletonInstance(data *SkeletonData) *SkeletonInstance {
	nBones := len(data.Bones)
	nSlots := len(data.Slots)

	inst := &SkeletonInstance{
		data:           data,
		LocalPos:       make([]Vec3, nBones),
		LocalRot:       make([]Quat, nBones),
		LocalScale:     make([]Vec3, nBones),
		World:          make([]Transform3, nBones),
		SkinMat:        make([]Mat3x4, nBones),
		ProjOrigin:     make([][2]float64, nBones),
		ProjDepth:      make([]float64, nBones),
		ProjAxisX:      make([][2]float64, nBones),
		ProjAxisY:      make([][2]float64, nBones),
		ProjBoneLen:    make([]float64, nBones),
		BindProjOrigin: make([][2]float64, nBones),
		BindProjAxisX:  make([][2]float64, nBones),
		BindProjAxisY:  make([][2]float64, nBones),
		BindProjLen:    make([]float64, nBones),
		skin2D:         make([]boneSkin2D, nBones),
		springState:    make([]springBoneState, len(data.SpringConstraints)),
		ikTargets:      make([]Vec3, len(data.IKConstraints)),
		ikEnabled:      make([]bool, len(data.IKConstraints)),
		ikMix:          make([]float64, len(data.IKConstraints)),
		lookAtTargets:  make([]Vec3, len(data.LookAtConstraints)),
		lookAtEnabled:  make([]bool, len(data.LookAtConstraints)),
		lookAtMix:      make([]float64, len(data.LookAtConstraints)),
		BaseSkin:       data.DefaultSkin,
		SlotOverrides:  make([]*Attachment, nSlots),
		SlotVisible:    make([]bool, nSlots),
		SlotTints:      make([][4]float32, nSlots),
		SortedSlots:    make([]slotSortItem, nSlots),
		VertScratch:    make([]ebiten.Vertex, 0, 1024),
		IndScratch:     make([]uint16, 0, 3072),
		dirtyScratch:   make([]bool, nBones),
	}

	for i := range data.Slots {
		inst.SlotVisible[i] = data.Slots[i].Visible
		inst.SlotTints[i] = data.Slots[i].Tint
		inst.SortedSlots[i] = slotSortItem{
			slotIdx:   i,
			baseOrder: data.Slots[i].BaseOrder,
		}
	}
	for i := range data.IKConstraints {
		inst.ikTargets[i] = data.IKConstraints[i].TargetPos
		inst.ikEnabled[i] = data.IKConstraints[i].Enabled
		inst.ikMix[i] = data.IKConstraints[i].Mix
	}
	for i := range data.LookAtConstraints {
		inst.lookAtTargets[i] = data.LookAtConstraints[i].TargetPos
		inst.lookAtEnabled[i] = data.LookAtConstraints[i].Enabled
		inst.lookAtMix[i] = data.LookAtConstraints[i].Mix
	}

	inst.ResetToBindPose()
	return inst
}

// Data returns the immutable SkeletonData driving this instance.
func (inst *SkeletonInstance) Data() *SkeletonData {
	if inst == nil {
		return nil
	}
	return inst.data
}

// BoneIndex returns the index of the named bone, or -1 if absent.
func (inst *SkeletonInstance) BoneIndex(name string) int {
	if inst == nil {
		return -1
	}
	return inst.data.BoneIndex(name)
}

// SlotIndex returns the index of the named slot, or -1 if absent.
func (inst *SkeletonInstance) SlotIndex(name string) int {
	if inst == nil {
		return -1
	}
	return inst.data.SlotIndex(name)
}

// EnsureMeshCapacity pre-grows vertex and index scratch buffers to prevent runtime reallocations.
func (inst *SkeletonInstance) EnsureMeshCapacity(maxVerts, maxInds int) {
	if cap(inst.VertScratch) < maxVerts {
		inst.VertScratch = make([]ebiten.Vertex, 0, maxVerts)
	}
	if cap(inst.IndScratch) < maxInds {
		inst.IndScratch = make([]uint16, 0, maxInds)
	}
}

// ResetToBindPose restores all bones' local TRS transforms to their bind pose.
func (inst *SkeletonInstance) ResetToBindPose() {
	bones := inst.data.Bones
	for i := range bones {
		inst.LocalPos[i] = bones[i].BindPos
		inst.LocalRot[i] = bones[i].BindRot
		inst.LocalScale[i] = bones[i].BindScale
	}
}

// SetBaseSkin sets the primary directional/character skin.
func (inst *SkeletonInstance) SetBaseSkin(skin *Skin) {
	if inst == nil {
		return
	}
	inst.BaseSkin = skin
	if skin != nil {
		if bp, ok := skin.BindProj(); ok {
			inst.SetBindProj(bp)
		}
	}
}

// SetBaseSkinByName switches BaseSkin to the named skin in SkeletonData if present.
func (inst *SkeletonInstance) SetBaseSkinByName(name string) bool {
	if inst == nil {
		return false
	}
	sk := inst.data.Skin(name)
	if sk == nil {
		return false
	}
	inst.SetBaseSkin(sk)
	return true
}

// SetEquipSkin sets an optional equipment overlay skin layered over BaseSkin.
func (inst *SkeletonInstance) SetEquipSkin(skin *Skin) {
	inst.EquipSkin = skin
}

// SetEquipSkinByName sets EquipSkin to the named skin (or nil if name is empty).
func (inst *SkeletonInstance) SetEquipSkinByName(name string) bool {
	if name == "" {
		inst.EquipSkin = nil
		return true
	}
	sk := inst.data.Skin(name)
	if sk == nil {
		return false
	}
	inst.EquipSkin = sk
	return true
}

// SetSlotOverride replaces a single slot's attachment without altering any shared Skin.
func (inst *SkeletonInstance) SetSlotOverride(slotName string, att *Attachment) bool {
	idx := inst.data.SlotIndex(slotName)
	if idx < 0 {
		return false
	}
	inst.SlotOverrides[idx] = att
	return true
}

// SetSlotVisible toggles visibility of a slot by name.
func (inst *SkeletonInstance) SetSlotVisible(slotName string, visible bool) bool {
	idx := inst.data.SlotIndex(slotName)
	if idx < 0 {
		return false
	}
	inst.SlotVisible[idx] = visible
	return true
}

// SetSlotTint sets the RGBA multiplier for a slot by name.
func (inst *SkeletonInstance) SetSlotTint(slotName string, tint [4]float32) bool {
	idx := inst.data.SlotIndex(slotName)
	if idx < 0 {
		return false
	}
	inst.SlotTints[idx] = tint
	return true
}

// SetIKTarget updates the runtime world target of IK constraint idx.
func (inst *SkeletonInstance) SetIKTarget(idx int, target Vec3) {
	if idx >= 0 && idx < len(inst.ikTargets) {
		inst.ikTargets[idx] = target
	}
}

// SetIKMix sets the runtime blend weight (0..1) and enabled state for IK constraint idx.
func (inst *SkeletonInstance) SetIKMix(idx int, mix float64, enabled bool) {
	if idx >= 0 && idx < len(inst.ikMix) {
		inst.ikMix[idx] = Clamp(mix, 0, 1)
		inst.ikEnabled[idx] = enabled
	}
}

// SetLookAtTarget updates the runtime world target of LookAt constraint idx.
func (inst *SkeletonInstance) SetLookAtTarget(idx int, target Vec3) {
	if idx >= 0 && idx < len(inst.lookAtTargets) {
		inst.lookAtTargets[idx] = target
	}
}

// SetLookAtMix sets the runtime blend weight (0..1) and enabled state for LookAt constraint idx.
func (inst *SkeletonInstance) SetLookAtMix(idx int, mix float64, enabled bool) {
	if idx >= 0 && idx < len(inst.lookAtMix) {
		inst.lookAtMix[idx] = Clamp(mix, 0, 1)
		inst.lookAtEnabled[idx] = enabled
	}
}

// SetWind updates the world-space wind vector applied to spring-damper physics bones.
func (inst *SkeletonInstance) SetWind(wind Vec3) {
	inst.Wind = wind
}

// SetBindProj locks the authoring CameraProj used to compute BindProj* frames for BindMode2DPlane skinning.
func (inst *SkeletonInstance) SetBindProj(proj CameraProj) {
	proj.FlipX = false
	if inst.explicitBindProj && inst.hasBindProj && inst.bindProj.Equal(proj) {
		return
	}
	inst.explicitBindProj = true
	inst.bindProj = proj
	inst.computeBindProjection(proj)
}

// ResetSprings clears velocity and snaps all secondary physics bones back to rest on the next update.
func (inst *SkeletonInstance) ResetSprings() {
	for i := range inst.springState {
		inst.springState[i] = springBoneState{}
	}
}

// ResolveAttachment returns the active attachment for slotIdx following override priority:
// SlotOverrides -> EquipSkin -> BaseSkin -> DefaultSkin.
func (inst *SkeletonInstance) ResolveAttachment(slotIdx int) *Attachment {
	if slotIdx < 0 || slotIdx >= len(inst.SlotOverrides) {
		return nil
	}
	if att := inst.SlotOverrides[slotIdx]; att != nil {
		return att
	}
	if inst.EquipSkin != nil {
		if att := inst.EquipSkin.Get(slotIdx); att != nil {
			return att
		}
	}
	if inst.BaseSkin != nil {
		if att := inst.BaseSkin.Get(slotIdx); att != nil {
			return att
		}
	}
	if inst.data.DefaultSkin != nil {
		return inst.data.DefaultSkin.Get(slotIdx)
	}
	return nil
}

// UpdateWorldPose evaluates FK -> IK -> Look-At -> Spring-Damper physics -> skinning matrices ->
// 2.5D projection -> back-to-front slot depth sort with zero heap allocations.
func (inst *SkeletonInstance) UpdateWorldPose(proj CameraProj, dt float64) {
	data := inst.data
	bones := data.Bones

	// 1. Evaluate Forward Kinematics in topological order.
	for _, bi := range data.BoneOrder {
		bd := &bones[bi]
		local := Transform3{
			Pos:   inst.LocalPos[bi],
			Rot:   inst.LocalRot[bi],
			Scale: inst.LocalScale[bi],
		}
		if bd.Parent < 0 {
			inst.World[bi] = local
		} else {
			inst.World[bi] = evalBoneWorld(inst.World[bd.Parent], local, bd.InheritRot, bd.InheritScale)
		}
	}

	// 2. Apply IK, Look-At, and Spring-Damper constraints.
	inst.applyConstraints(dt)

	// 3. Ensure bind-pose 2D projection matches active skin or projection parameters.
	if !inst.hasBindProj {
		bp := proj
		bp.FlipX = false
		if inst.BaseSkin != nil {
			if sbp, ok := inst.BaseSkin.BindProj(); ok {
				bp = sbp
				bp.FlipX = false
				inst.explicitBindProj = true
			}
		}
		inst.bindProj = bp
		inst.computeBindProjection(bp)
	} else if !inst.explicitBindProj {
		// Keep bind projection synced when elevation/scale changes (preserving yaw unless explicit).
		if inst.bindProj.ElevDeg != proj.ElevDeg || inst.bindProj.PixelsPerUnit != proj.PixelsPerUnit {
			inst.bindProj.ElevDeg = proj.ElevDeg
			inst.bindProj.PixelsPerUnit = proj.PixelsPerUnit
			inst.computeBindProjection(inst.bindProj)
		}
	}

	// 4. Precompute 3D Linear Blend Skinning matrices (World * InvBindWorld) and 2.5D projected bone frames.
	basis := proj.basis()
	flipSign := basis.flipSign

	for i := range bones {
		w := inst.World[i]
		inst.SkinMat[i] = w.ToMat3x4().Mul(data.InvBindMat[i])

		ox, oy, oz := basis.project(w.Pos)
		inst.ProjOrigin[i] = [2]float64{ox, oy}
		inst.ProjDepth[i] = oz

		segLen := bones[i].Length
		if segLen <= 1e-4 {
			segLen = 1.0
		}
		tip := w.TransformPoint(Vec3{0, 0, segLen})
		tx, ty, _ := basis.project(tip)
		dx, dy := tx-ox, ty-oy
		pLen := math.Hypot(dx, dy)
		inst.ProjBoneLen[i] = pLen

		var ux, uy float64
		if pLen > 1e-4 {
			inv := 1.0 / pLen
			ux, uy = dx*inv, dy*inv
		} else {
			// Extreme foreshortening fallback: keep previous tangent or bind tangent.
			ux, uy = inst.BindProjAxisX[i][0]*flipSign, inst.BindProjAxisX[i][1]
			if math.Hypot(ux, uy) <= 1e-4 {
				ux, uy = 0, 1
			}
		}
		// Maintain consistent handedness across horizontal mirror (FlipX).
		nx, ny := -uy*flipSign, ux*flipSign
		inst.ProjAxisX[i] = [2]float64{ux, uy}
		inst.ProjAxisY[i] = [2]float64{nx, ny}

		// Populate fast 2D skinning cache for BindMode2DPlane vertices.
		bLen := inst.BindProjLen[i]
		sAlong := 1.0
		if bLen > 1e-4 {
			sAlong = Clamp(pLen/bLen, 0.15, 4.0)
		}
		// Preserve realistic cross-section width on foreshortened painted sleeves/limbs.
		sAcross := Clamp(0.5*(math.Abs(w.Scale.X)+math.Abs(w.Scale.Y)), 0.1, 4.0)
		inst.skin2D[i] = boneSkin2D{
			bindOrigin: inst.BindProjOrigin[i],
			bindT:      inst.BindProjAxisX[i],
			bindN:      inst.BindProjAxisY[i],
			bindLen:    bLen,
			curOrigin:  [2]float64{ox, oy},
			curT:       [2]float64{ux, uy},
			curN:       [2]float64{nx, ny},
			sAlong:     sAlong,
			sAcross:    sAcross,
			valid:      true,
		}
	}

	inst.lastProj = proj
	inst.hasLastProj = true

	// 5. Dynamic back-to-front slot depth sort (in-place insertion sort, 0 allocs/op).
	slots := data.Slots
	sorted := inst.SortedSlots
	for i := range sorted {
		si := i
		slot := &slots[si]
		depth := inst.ProjDepth[slot.BoneIndex] + slot.DepthBias
		if att := inst.ResolveAttachment(si); att != nil {
			depth += att.DepthBias
			if att.Mesh != nil {
				depth += att.Mesh.DepthOffset
			}
		}
		sorted[i] = slotSortItem{
			slotIdx:   si,
			depth:     depth,
			baseOrder: slot.BaseOrder,
		}
	}
	for i := 1; i < len(sorted); i++ {
		key := sorted[i]
		j := i - 1
		for j >= 0 && slotComesAfter(sorted[j], key) {
			sorted[j+1] = sorted[j]
			j--
		}
		sorted[j+1] = key
	}
}

func slotComesAfter(a, b slotSortItem) bool {
	if a.depth != b.depth {
		return a.depth > b.depth
	}
	return a.baseOrder > b.baseOrder
}

func (inst *SkeletonInstance) computeBindProjection(proj CameraProj) {
	proj.FlipX = false
	basis := proj.basis()
	data := inst.data
	bones := data.Bones
	for i := range bones {
		bw := data.BindWorld[i]
		ox, oy, _ := basis.project(bw.Pos)
		inst.BindProjOrigin[i] = [2]float64{ox, oy}

		segLen := bones[i].Length
		if segLen <= 1e-4 {
			segLen = 1.0
		}
		tip := bw.TransformPoint(Vec3{0, 0, segLen})
		tx, ty, _ := basis.project(tip)
		dx, dy := tx-ox, ty-oy
		pLen := math.Hypot(dx, dy)
		inst.BindProjLen[i] = pLen

		ux, uy := 0.0, 1.0
		if pLen > 1e-4 {
			inv := 1.0 / pLen
			ux, uy = dx*inv, dy*inv
		}
		inst.BindProjAxisX[i] = [2]float64{ux, uy}
		inst.BindProjAxisY[i] = [2]float64{-uy, ux}
	}
	inst.hasBindProj = true
}

// SocketWorld2D returns the live screen-space pixel position (x, y), camera depth, and
// 2D tangent angle (radians) of the named bone anchored at (rootX, rootY).
func (inst *SkeletonInstance) SocketWorld2D(boneName string, rootX, rootY float64) (x, y, depth, angle float64) {
	return inst.SocketWorld2DByIndex(inst.data.BoneIndex(boneName), rootX, rootY)
}

// SocketWorld2DByIndex returns the live screen-space pixel position (x, y), camera depth, and
// 2D tangent angle (radians) of boneIdx anchored at (rootX, rootY).
func (inst *SkeletonInstance) SocketWorld2DByIndex(boneIdx int, rootX, rootY float64) (x, y, depth, angle float64) {
	if inst == nil || boneIdx < 0 || boneIdx >= len(inst.ProjOrigin) {
		return rootX, rootY, 0, 0
	}
	o := inst.ProjOrigin[boneIdx]
	t := inst.ProjAxisX[boneIdx]
	return rootX + o[0], rootY + o[1], inst.ProjDepth[boneIdx], math.Atan2(t[1], t[0])
}
