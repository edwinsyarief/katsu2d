package skel

// Attachment binds a deformable SkinnedMesh (with optional tint, visibility, and depth bias) to a slot.
type Attachment struct {
	Name      string
	Mesh      *SkinnedMesh
	Visible   bool
	Tint      [4]float32
	DepthBias float64
}

// NewAttachment wraps mesh as a visible white-tinted attachment.
func NewAttachment(name string, mesh *SkinnedMesh) *Attachment {
	return &Attachment{
		Name:    name,
		Mesh:    mesh,
		Visible: true,
		Tint:    [4]float32{1, 1, 1, 1},
	}
}

// Skin maps slot indices to attachments in a flat slice for O(1), zero-map-lookup rendering.
type Skin struct {
	Name        string
	Attachments []*Attachment
	hasBindProj bool
	bindProj    CameraProj
}

// NewSkin creates a skin sized for slotCount slots.
func NewSkin(name string, slotCount int) *Skin {
	return &Skin{
		Name:        name,
		Attachments: make([]*Attachment, slotCount),
	}
}

// Set assigns att to slotIdx (ignoring out-of-range indices).
func (s *Skin) Set(slotIdx int, att *Attachment) {
	if s == nil || slotIdx < 0 || slotIdx >= len(s.Attachments) {
		return
	}
	s.Attachments[slotIdx] = att
}

// Get returns the attachment at slotIdx, or nil if absent.
func (s *Skin) Get(slotIdx int) *Attachment {
	if s == nil || slotIdx < 0 || slotIdx >= len(s.Attachments) {
		return nil
	}
	return s.Attachments[slotIdx]
}

// SetBindProj stores the authoring CameraProj for this skin (used by BindMode2DPlane skinning).
func (s *Skin) SetBindProj(proj CameraProj) {
	if s == nil {
		return
	}
	s.hasBindProj = true
	s.bindProj = proj
}

// BindProj returns this skin's explicit authoring projection, if configured.
func (s *Skin) BindProj() (CameraProj, bool) {
	if s == nil || !s.hasBindProj {
		return CameraProj{}, false
	}
	return s.bindProj, true
}
