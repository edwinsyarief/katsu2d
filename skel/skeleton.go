package skel

import "fmt"

// BoneDef describes a single bone in a SkeletonData hierarchy.
// Convention: right-handed character space (+X right, +Y forward, +Z up).
// A bone's segment extends from its origin along local +Z by Length.
type BoneDef struct {
	Name         string
	Index        int
	Parent       int
	Length       float64
	BindPos      Vec3
	BindRot      Quat
	BindScale    Vec3
	InheritRot   bool
	InheritScale bool
}

// SlotDef describes a drawable attachment slot anchored to a primary bone for Z-depth sorting.
type SlotDef struct {
	Name              string
	Index             int
	BoneIndex         int
	BaseOrder         int
	DepthBias         float64
	DefaultAttachment string
	Tint              [4]float32
	Visible           bool
}

// SkeletonData is an immutable, shareable skeletal rig definition shared across any number
// of SkeletonInstance runtime objects.
type SkeletonData struct {
	Bones             []BoneDef
	BoneByName        map[string]int
	BoneOrder         []int // Topological evaluation order (parents before children).
	Slots             []SlotDef
	SlotByName        map[string]int
	BindWorld         []Transform3
	InvBindWorld      []Transform3
	InvBindMat        []Mat3x4
	IKConstraints     []IKConstraintDef
	LookAtConstraints []LookAtConstraintDef
	SpringConstraints []SpringConstraintDef
	Skins             map[string]*Skin
	DefaultSkin       *Skin
}

// BoneIndex returns the index of the named bone, or -1 if not found.
func (d *SkeletonData) BoneIndex(name string) int {
	if d == nil {
		return -1
	}
	idx, ok := d.BoneByName[name]
	if !ok {
		return -1
	}
	return idx
}

// SlotIndex returns the index of the named slot, or -1 if not found.
func (d *SkeletonData) SlotIndex(name string) int {
	if d == nil {
		return -1
	}
	idx, ok := d.SlotByName[name]
	if !ok {
		return -1
	}
	return idx
}

// Skin returns the named skin, or nil if absent.
func (d *SkeletonData) Skin(name string) *Skin {
	if d == nil || d.Skins == nil {
		return nil
	}
	return d.Skins[name]
}

// SkeletonBuilder constructs a validated, immutable SkeletonData declaratively.
type SkeletonBuilder struct {
	bones             []pendingBone
	slots             []pendingSlot
	ikConstraints     []pendingIK
	lookAtConstraints []pendingLookAt
	springConstraints []pendingSpring
	skins             map[string]*pendingSkin
	defaultSkinName   string
}

type pendingBone struct {
	name         string
	parentName   string
	length       float64
	bindPos      Vec3
	bindRot      Quat
	bindScale    Vec3
	inheritRot   bool
	inheritScale bool
}

type pendingSlot struct {
	name              string
	boneName          string
	baseOrder         int
	depthBias         float64
	defaultAttachment string
	tint              [4]float32
	visible           bool
}

type pendingIK struct {
	name       string
	upperName  string
	lowerName  string
	endName    string
	targetPos  Vec3
	targetName string
	poleDir    Vec3
	mix        float64
	softness   float64
	enabled    bool
}

type pendingLookAt struct {
	name         string
	boneName     string
	targetPos    Vec3
	targetName   string
	localForward Vec3
	localUp      Vec3
	maxYawDeg    float64
	maxPitchDeg  float64
	mix          float64
	enabled      bool
}

type pendingSpring struct {
	name          string
	boneName      string
	stiffness     float64
	damping       float64
	gravity       Vec3
	windInfluence float64
	maxAngleDeg   float64
	restDir       Vec3
	enabled       bool
}

type pendingSkin struct {
	name        string
	attachments map[string]*Attachment
	hasBindProj bool
	bindProj    CameraProj
}

// NewSkeletonBuilder returns a fresh builder for constructing a SkeletonData.
func NewSkeletonBuilder() *SkeletonBuilder {
	return &SkeletonBuilder{
		skins: make(map[string]*pendingSkin),
	}
}

// AddBone appends a bone with default InheritRot=true, InheritScale=true, and unit scale.
func (b *SkeletonBuilder) AddBone(name, parentName string, bindPos Vec3, bindRot Quat, length float64) *SkeletonBuilder {
	if bindRot.X == 0 && bindRot.Y == 0 && bindRot.Z == 0 && bindRot.W == 0 {
		bindRot = QuatIdentity()
	} else {
		bindRot = bindRot.Normalize()
	}
	b.bones = append(b.bones, pendingBone{
		name:         name,
		parentName:   parentName,
		length:       length,
		bindPos:      bindPos,
		bindRot:      bindRot,
		bindScale:    Vec3{1, 1, 1},
		inheritRot:   true,
		inheritScale: true,
	})
	return b
}

// SetBoneOptions adjusts scale and inheritance flags on the named bone if present.
func (b *SkeletonBuilder) SetBoneOptions(name string, bindScale Vec3, inheritRot, inheritScale bool) *SkeletonBuilder {
	for i := range b.bones {
		if b.bones[i].name == name {
			if bindScale.X == 0 && bindScale.Y == 0 && bindScale.Z == 0 {
				bindScale = Vec3{1, 1, 1}
			}
			b.bones[i].bindScale = bindScale
			b.bones[i].inheritRot = inheritRot
			b.bones[i].inheritScale = inheritScale
			break
		}
	}
	return b
}

// AddSlot appends a drawable attachment slot bound to boneName.
func (b *SkeletonBuilder) AddSlot(name, boneName string, baseOrder int, depthBias float64) *SkeletonBuilder {
	b.slots = append(b.slots, pendingSlot{
		name:      name,
		boneName:  boneName,
		baseOrder: baseOrder,
		depthBias: depthBias,
		tint:      [4]float32{1, 1, 1, 1},
		visible:   true,
	})
	return b
}

// SetSlotOptions configures default tint, visibility, and default attachment name on a slot.
func (b *SkeletonBuilder) SetSlotOptions(name, defaultAttachment string, tint [4]float32, visible bool) *SkeletonBuilder {
	for i := range b.slots {
		if b.slots[i].name == name {
			b.slots[i].defaultAttachment = defaultAttachment
			b.slots[i].tint = tint
			b.slots[i].visible = visible
			break
		}
	}
	return b
}

// AddIK registers an analytical 2-bone 3D IK constraint.
func (b *SkeletonBuilder) AddIK(name, upperBone, lowerBone, endBone, targetBone string, targetPos, poleDir Vec3, mix, softness float64) *SkeletonBuilder {
	if poleDir.LenSq() == 0 {
		poleDir = Vec3{0, 1, 0}
	}
	b.ikConstraints = append(b.ikConstraints, pendingIK{
		name:       name,
		upperName:  upperBone,
		lowerName:  lowerBone,
		endName:    endBone,
		targetPos:  targetPos,
		targetName: targetBone,
		poleDir:    poleDir.Normalize(),
		mix:        Clamp(mix, 0, 1),
		softness:   Clamp(softness, 0, 0.5),
		enabled:    true,
	})
	return b
}

// AddLookAt registers a clamped Look-At constraint aiming boneName toward a target bone or position.
func (b *SkeletonBuilder) AddLookAt(name, boneName, targetBone string, targetPos, localForward, localUp Vec3, maxYawDeg, maxPitchDeg, mix float64) *SkeletonBuilder {
	if localForward.LenSq() == 0 {
		localForward = Vec3{0, 1, 0}
	}
	if localUp.LenSq() == 0 {
		localUp = Vec3{0, 0, 1}
	}
	b.lookAtConstraints = append(b.lookAtConstraints, pendingLookAt{
		name:         name,
		boneName:     boneName,
		targetPos:    targetPos,
		targetName:   targetBone,
		localForward: localForward.Normalize(),
		localUp:      localUp.Normalize(),
		maxYawDeg:    maxYawDeg,
		maxPitchDeg:  maxPitchDeg,
		mix:          Clamp(mix, 0, 1),
		enabled:      true,
	})
	return b
}

// AddSpring registers a spring-damper secondary physics bone constraint.
func (b *SkeletonBuilder) AddSpring(name, boneName string, stiffness, damping float64, gravity Vec3, windInfluence, maxAngleDeg float64) *SkeletonBuilder {
	b.springConstraints = append(b.springConstraints, pendingSpring{
		name:          name,
		boneName:      boneName,
		stiffness:     stiffness,
		damping:       damping,
		gravity:       gravity,
		windInfluence: windInfluence,
		maxAngleDeg:   maxAngleDeg,
		enabled:       true,
	})
	return b
}

// SetDefaultSkin designates which skin name becomes SkeletonData.DefaultSkin.
func (b *SkeletonBuilder) SetDefaultSkin(name string) *SkeletonBuilder {
	b.defaultSkinName = name
	return b
}

// Attach adds an attachment to the named skin and slot, creating the skin if needed.
func (b *SkeletonBuilder) Attach(skinName, slotName string, att *Attachment) *SkeletonBuilder {
	sk := b.ensurePendingSkin(skinName)
	sk.attachments[slotName] = att
	return b
}

// SetSkinBindProj records the authoring CameraProj for a directional skin (used by BindMode2DPlane).
func (b *SkeletonBuilder) SetSkinBindProj(skinName string, proj CameraProj) *SkeletonBuilder {
	sk := b.ensurePendingSkin(skinName)
	sk.hasBindProj = true
	sk.bindProj = proj
	return b
}

func (b *SkeletonBuilder) ensurePendingSkin(name string) *pendingSkin {
	sk, ok := b.skins[name]
	if !ok {
		sk = &pendingSkin{
			name:        name,
			attachments: make(map[string]*Attachment),
		}
		b.skins[name] = sk
		if b.defaultSkinName == "" {
			b.defaultSkinName = name
		}
	}
	return sk
}

// Build validates the rig hierarchy, computes topological evaluation order and inverse bind poses,
// and returns an immutable SkeletonData.
func (b *SkeletonBuilder) Build() (*SkeletonData, error) {
	if len(b.bones) == 0 {
		return nil, fmt.Errorf("skel: skeleton requires at least one bone")
	}
	data := &SkeletonData{
		Bones:        make([]BoneDef, len(b.bones)),
		BoneByName:   make(map[string]int, len(b.bones)),
		Slots:        make([]SlotDef, len(b.slots)),
		SlotByName:   make(map[string]int, len(b.slots)),
		BindWorld:    make([]Transform3, len(b.bones)),
		InvBindWorld: make([]Transform3, len(b.bones)),
		InvBindMat:   make([]Mat3x4, len(b.bones)),
		Skins:        make(map[string]*Skin, len(b.skins)),
	}

	// Register bone names first so out-of-order parents resolve cleanly.
	for i, pb := range b.bones {
		if pb.name == "" {
			return nil, fmt.Errorf("skel: bone %d has empty name", i)
		}
		if _, dup := data.BoneByName[pb.name]; dup {
			return nil, fmt.Errorf("skel: duplicate bone name %q", pb.name)
		}
		data.BoneByName[pb.name] = i
	}
	for i, pb := range b.bones {
		parentIdx := -1
		if pb.parentName != "" {
			idx, ok := data.BoneByName[pb.parentName]
			if !ok {
				return nil, fmt.Errorf("skel: bone %q references missing parent %q", pb.name, pb.parentName)
			}
			if idx == i {
				return nil, fmt.Errorf("skel: bone %q cannot be its own parent", pb.name)
			}
			parentIdx = idx
		}
		data.Bones[i] = BoneDef{
			Name:         pb.name,
			Index:        i,
			Parent:       parentIdx,
			Length:       pb.length,
			BindPos:      pb.bindPos,
			BindRot:      pb.bindRot,
			BindScale:    pb.bindScale,
			InheritRot:   pb.inheritRot,
			InheritScale: pb.inheritScale,
		}
	}

	// Topological sort ensuring parents always precede children; detects cycles.
	order, err := topoSortBones(data.Bones)
	if err != nil {
		return nil, err
	}
	data.BoneOrder = order

	// Compute exact bind-pose world transforms and their inverses.
	for _, bi := range data.BoneOrder {
		bd := &data.Bones[bi]
		local := Transform3{Pos: bd.BindPos, Rot: bd.BindRot, Scale: bd.BindScale}
		if bd.Parent < 0 {
			data.BindWorld[bi] = local
		} else {
			data.BindWorld[bi] = evalBoneWorld(data.BindWorld[bd.Parent], local, bd.InheritRot, bd.InheritScale)
		}
		inv := data.BindWorld[bi].Inverse()
		data.InvBindWorld[bi] = inv
		data.InvBindMat[bi] = inv.ToMat3x4()
	}

	// Register slots.
	for i, ps := range b.slots {
		if ps.name == "" {
			return nil, fmt.Errorf("skel: slot %d has empty name", i)
		}
		if _, dup := data.SlotByName[ps.name]; dup {
			return nil, fmt.Errorf("skel: duplicate slot name %q", ps.name)
		}
		bi, ok := data.BoneByName[ps.boneName]
		if !ok {
			return nil, fmt.Errorf("skel: slot %q references missing bone %q", ps.name, ps.boneName)
		}
		data.SlotByName[ps.name] = i
		data.Slots[i] = SlotDef{
			Name:              ps.name,
			Index:             i,
			BoneIndex:         bi,
			BaseOrder:         ps.baseOrder,
			DepthBias:         ps.depthBias,
			DefaultAttachment: ps.defaultAttachment,
			Tint:              ps.tint,
			Visible:           ps.visible,
		}
	}

	// Resolve IK constraints.
	data.IKConstraints = make([]IKConstraintDef, 0, len(b.ikConstraints))
	for _, pi := range b.ikConstraints {
		ui, ok := data.BoneByName[pi.upperName]
		if !ok {
			return nil, fmt.Errorf("skel: IK %q references missing upper bone %q", pi.name, pi.upperName)
		}
		li, ok := data.BoneByName[pi.lowerName]
		if !ok {
			return nil, fmt.Errorf("skel: IK %q references missing lower bone %q", pi.name, pi.lowerName)
		}
		ei := -1
		if pi.endName != "" {
			ei, ok = data.BoneByName[pi.endName]
			if !ok {
				return nil, fmt.Errorf("skel: IK %q references missing end bone %q", pi.name, pi.endName)
			}
		}
		ti := -1
		if pi.targetName != "" {
			ti, ok = data.BoneByName[pi.targetName]
			if !ok {
				return nil, fmt.Errorf("skel: IK %q references missing target bone %q", pi.name, pi.targetName)
			}
		}
		data.IKConstraints = append(data.IKConstraints, IKConstraintDef{
			Name:       pi.name,
			UpperBone:  ui,
			LowerBone:  li,
			EndBone:    ei,
			TargetPos:  pi.targetPos,
			TargetBone: ti,
			PoleDir:    pi.poleDir,
			Mix:        pi.mix,
			Softness:   pi.softness,
			Enabled:    pi.enabled,
		})
	}

	// Resolve Look-At constraints.
	data.LookAtConstraints = make([]LookAtConstraintDef, 0, len(b.lookAtConstraints))
	for _, pl := range b.lookAtConstraints {
		bi, ok := data.BoneByName[pl.boneName]
		if !ok {
			return nil, fmt.Errorf("skel: LookAt %q references missing bone %q", pl.name, pl.boneName)
		}
		ti := -1
		if pl.targetName != "" {
			ti, ok = data.BoneByName[pl.targetName]
			if !ok {
				return nil, fmt.Errorf("skel: LookAt %q references missing target bone %q", pl.name, pl.targetName)
			}
		}
		data.LookAtConstraints = append(data.LookAtConstraints, LookAtConstraintDef{
			Name:         pl.name,
			Bone:         bi,
			TargetPos:    pl.targetPos,
			TargetBone:   ti,
			LocalForward: pl.localForward,
			LocalUp:      pl.localUp,
			MaxYawDeg:    pl.maxYawDeg,
			MaxPitchDeg:  pl.maxPitchDeg,
			Mix:          pl.mix,
			Enabled:      pl.enabled,
		})
	}

	// Resolve Spring constraints.
	data.SpringConstraints = make([]SpringConstraintDef, 0, len(b.springConstraints))
	for _, ps := range b.springConstraints {
		bi, ok := data.BoneByName[ps.boneName]
		if !ok {
			return nil, fmt.Errorf("skel: Spring %q references missing bone %q", ps.name, ps.boneName)
		}
		restDir := ps.restDir
		if restDir.LenSq() == 0 {
			restDir = Vec3{0, 0, 1}
		}
		data.SpringConstraints = append(data.SpringConstraints, SpringConstraintDef{
			Name:          ps.name,
			Bone:          bi,
			Stiffness:     ps.stiffness,
			Damping:       ps.damping,
			Gravity:       ps.gravity,
			WindInfluence: ps.windInfluence,
			MaxAngleDeg:   ps.maxAngleDeg,
			RestDir:       restDir.Normalize(),
			Enabled:       ps.enabled,
		})
	}

	// Build flat O(1) skins.
	for name, psk := range b.skins {
		sk := NewSkin(name, len(data.Slots))
		if psk.hasBindProj {
			sk.SetBindProj(psk.bindProj)
		}
		for slotName, att := range psk.attachments {
			si, ok := data.SlotByName[slotName]
			if !ok {
				return nil, fmt.Errorf("skel: skin %q references missing slot %q", name, slotName)
			}
			sk.Set(si, att)
		}
		data.Skins[name] = sk
	}
	if b.defaultSkinName != "" {
		data.DefaultSkin = data.Skins[b.defaultSkinName]
	}

	return data, nil
}

func topoSortBones(bones []BoneDef) ([]int, error) {
	n := len(bones)
	state := make([]uint8, n) // 0=unvisited, 1=visiting, 2=done
	order := make([]int, 0, n)

	var visit func(int) error
	visit = func(i int) error {
		if state[i] == 2 {
			return nil
		}
		if state[i] == 1 {
			return fmt.Errorf("skel: cycle detected involving bone %q", bones[i].Name)
		}
		state[i] = 1
		if p := bones[i].Parent; p >= 0 {
			if err := visit(p); err != nil {
				return err
			}
		}
		state[i] = 2
		order = append(order, i)
		return nil
	}

	for i := 0; i < n; i++ {
		if err := visit(i); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// evalBoneWorld combines parent world transform and child local transform honoring inheritance flags.
func evalBoneWorld(parent, local Transform3, inheritRot, inheritScale bool) Transform3 {
	posScale := parent.Scale
	if !inheritScale {
		posScale = Vec3{1, 1, 1}
	}
	scaledLocalPos := Vec3{
		X: local.Pos.X * posScale.X,
		Y: local.Pos.Y * posScale.Y,
		Z: local.Pos.Z * posScale.Z,
	}
	var pos Vec3
	var rot Quat
	if inheritRot {
		pos = parent.Pos.Add(parent.Rot.RotateVec(scaledLocalPos))
		rot = parent.Rot.Mul(local.Rot).Normalize()
	} else {
		pos = parent.Pos.Add(parent.Rot.RotateVec(scaledLocalPos))
		rot = local.Rot.Normalize()
	}
	scale := local.Scale
	if inheritScale {
		scale = Vec3{
			X: parent.Scale.X * local.Scale.X,
			Y: parent.Scale.Y * local.Scale.Y,
			Z: parent.Scale.Z * local.Scale.Z,
		}
	}
	return Transform3{Pos: pos, Rot: rot, Scale: scale}
}
