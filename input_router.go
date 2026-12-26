package katsu2d

// InputScope identifies an exclusive input focus layer or context (for example,
// gameplay vs modal dialog vs pause menu). InputScopeNone (0) is unscoped and
// is always allowed regardless of the active scope.
type InputScope uint16

// InputScopeNone represents unscoped input that is always allowed.
const InputScopeNone InputScope = 0

// InputRouter coordinates exclusive input scopes and single-frame input
// consumption across Engine systems and scenes with zero heap allocations.
type InputRouter struct {
	frameID      uint64
	activeScope  InputScope
	consumedTick uint64
}

// NewInputRouter creates a new InputRouter ready for frame 1.
func NewInputRouter() *InputRouter {
	return &InputRouter{
		frameID: 1,
	}
}

// BeginFrame advances the router to a new update frame, clearing any prior
// frame's consumption lock.
func (r *InputRouter) BeginFrame() {
	if r == nil {
		return
	}
	r.frameID++
}

// SetScope switches the active input scope. Changing to a different scope
// automatically consumes the remainder of the current frame so handlers cannot
// react to leftover keypresses or clicks from the transition. Calling SetScope
// with the already-active scope is a no-op.
func (r *InputRouter) SetScope(scope InputScope) {
	if r == nil || scope == r.activeScope {
		return
	}
	r.activeScope = scope
	r.consumedTick = r.frameID
}

// ActiveScope returns the currently active InputScope, or InputScopeNone if nil.
func (r *InputRouter) ActiveScope() InputScope {
	if r == nil {
		return InputScopeNone
	}
	return r.activeScope
}

// Allows reports whether handlers for scope are permitted to process input on
// the current frame. A nil router or InputScopeNone is always allowed.
func (r *InputRouter) Allows(scope InputScope) bool {
	if r == nil || scope == InputScopeNone {
		return true
	}
	return r.activeScope == scope && r.consumedTick != r.frameID
}

// Consume marks input as handled for the remainder of the current frame.
func (r *InputRouter) Consume() {
	if r == nil {
		return
	}
	r.consumedTick = r.frameID
}

// IsConsumed reports whether input has been consumed during the current frame.
func (r *InputRouter) IsConsumed() bool {
	return r != nil && r.consumedTick == r.frameID
}

// Reset clears the active scope back to InputScopeNone and clears any frame
// consumption lock.
func (r *InputRouter) Reset() {
	if r == nil {
		return
	}
	r.activeScope = InputScopeNone
	r.consumedTick = 0
}
