package katsu2d

import (
	"github.com/edwinsyarief/teishoku"
	"github.com/hajimehoshi/ebiten/v2"
)

type activeChordEntry struct {
	id       int
	primary  InputCode
	modCount int
}

// InputSystem polls device input states for all InputComponent entities.
type InputSystem struct {
	filter       *teishoku.Filter[InputComponent]
	blockHandle  teishoku.ResourceHandle[inputBlockState]
	routerHandle teishoku.ResourceHandle[InputRouter]
	activeChords []activeChordEntry
	pressedFn    func(id int, code InputCode) bool
	justPressFn  func(id int, code InputCode) bool
	justRelFn    func(id int, code InputCode) bool
	wheelFn      func() (float64, float64)
	initialized  bool
}

// NewInputSystem creates a new InputSystem.
func NewInputSystem() *InputSystem {
	return &InputSystem{}
}

// Initialize prepares the InputSystem's ECS filter.
func (s *InputSystem) Initialize(w *teishoku.World) {
	if s.initialized {
		return
	}
	s.filter = teishoku.NewFilter[InputComponent](w)
	res := w.Resources()
	if ok, _ := teishoku.HasResource[inputBlockState](res); !ok {
		teishoku.AddResource(res, &inputBlockState{})
	}
	s.blockHandle = teishoku.UseResource[inputBlockState](res)
	s.routerHandle = teishoku.UseResource[InputRouter](res)
	s.initialized = true
}

// Update polls keyboard, mouse, and gamepad states for all InputComponent entities.
func (s *InputSystem) Update(w *teishoku.World, dt float64) {
	if !s.initialized {
		s.Initialize(w)
	}

	if state := s.blockHandle.Get(); state != nil && state.blocked {
		s.filter.EachChunk(func(inputs []InputComponent) {
			for i := range inputs {
				clearInputComponentState(&inputs[i])
			}
		})
		return
	}

	router := s.routerHandle.Get()
	if router == nil && w != nil {
		if ok, _ := teishoku.HasResource[InputRouter](w.Resources()); ok {
			s.routerHandle = teishoku.UseResource[InputRouter](w.Resources())
			router = s.routerHandle.Get()
		}
	}

	var wx, wy float64
	if s.wheelFn != nil {
		wx, wy = s.wheelFn()
	} else {
		wx, wy = ebiten.Wheel()
	}

	s.activeChords = s.activeChords[:0]
	altMetaDown := s.isAnyAltOrMetaPressed()

	// Pass 1: record the highest active modifier count per (device ID, primary)
	// across all entities so more-specific chords preempt shorter chords and
	// unmodified bindings within and across entities.
	s.filter.EachChunk(func(inputs []InputComponent) {
		for i := range inputs {
			inp := &inputs[i]
			if inp.Scope != InputScopeNone && router != nil && !router.Allows(inp.Scope) {
				continue
			}
			for _, bindings := range inp.Bindings {
				for j := range bindings {
					binding := &bindings[j]
					if len(binding.Modifiers) == 0 {
						continue
					}
					if s.modifiersDown(inp.ID, binding.Modifiers) {
						s.recordActiveChord(inp.ID, binding.Primary, len(binding.Modifiers))
					}
				}
			}
		}
	})

	// Pass 2: evaluate bindings, suppressing shadowed chords and unmodified
	// keyboard bindings while Alt/Meta is held.
	s.filter.EachChunk(func(inputs []InputComponent) {
		for i := range inputs {
			inp := &inputs[i]
			if inp.Scope != InputScopeNone && router != nil && !router.Allows(inp.Scope) {
				clearInputComponentState(inp)
				continue
			}
			ensureInputStateMaps(inp)

			// Reset states for the current frame.
			for action := range inp.Bindings {
				inp.JustPressed[action] = false
				inp.JustReleased[action] = false
			}

			inp.MouseWheelX = wx
			inp.MouseWheelY = wy

			for action, bindings := range inp.Bindings {
				isAnyJustPressed := false
				isAnyPressed := false
				isAnyJustReleased := false

				for j := range bindings {
					binding := &bindings[j]
					if !s.modifiersDown(inp.ID, binding.Modifiers) || s.chordSuppressed(inp.ID, binding, altMetaDown) {
						continue
					}
					if s.isCodeJustPressed(inp.ID, binding.Primary) {
						isAnyJustPressed = true
					}
					if s.isCodePressed(inp.ID, binding.Primary) {
						isAnyPressed = true
					}
					if s.isCodeJustReleased(inp.ID, binding.Primary) {
						isAnyJustReleased = true
					}
				}

				inp.JustPressed[action] = isAnyJustPressed
				inp.JustReleased[action] = isAnyJustReleased
				inp.Pressed[action] = isAnyPressed
			}
		}
	})
}

func (s *InputSystem) modifiersDown(id int, modifiers []InputCode) bool {
	for _, mod := range modifiers {
		if !s.isCodePressed(id, mod) {
			return false
		}
	}
	return true
}

func (s *InputSystem) recordActiveChord(id int, primary InputCode, modCount int) {
	for i := range s.activeChords {
		entry := &s.activeChords[i]
		if entry.id == id && entry.primary == primary {
			if modCount > entry.modCount {
				entry.modCount = modCount
			}
			return
		}
	}
	s.activeChords = append(s.activeChords, activeChordEntry{
		id:       id,
		primary:  primary,
		modCount: modCount,
	})
}

func (s *InputSystem) chordSuppressed(id int, binding *KeyConfig, altMetaDown bool) bool {
	modCount := len(binding.Modifiers)
	for i := range s.activeChords {
		entry := &s.activeChords[i]
		if entry.id == id && entry.primary == binding.Primary && entry.modCount > modCount {
			return true
		}
	}
	if modCount == 0 && binding.Primary.Type == InputTypeKeyboard && altMetaDown && !isAltOrMetaKey(ebiten.Key(binding.Primary.Code)) {
		return true
	}
	return false
}

func (s *InputSystem) isAnyAltOrMetaPressed() bool {
	return s.isKeyPressed(ebiten.KeyAlt) ||
		s.isKeyPressed(ebiten.KeyAltLeft) ||
		s.isKeyPressed(ebiten.KeyAltRight) ||
		s.isKeyPressed(ebiten.KeyMeta) ||
		s.isKeyPressed(ebiten.KeyMetaLeft) ||
		s.isKeyPressed(ebiten.KeyMetaRight)
}

func (s *InputSystem) isKeyPressed(k ebiten.Key) bool {
	return s.isCodePressed(0, InputCode{Type: InputTypeKeyboard, Code: int(k)})
}

func (s *InputSystem) isCodePressed(id int, code InputCode) bool {
	if s.pressedFn != nil {
		return s.pressedFn(id, code)
	}
	return isPressed(id, code)
}

func (s *InputSystem) isCodeJustPressed(id int, code InputCode) bool {
	if s.justPressFn != nil {
		return s.justPressFn(id, code)
	}
	return isJustPressed(id, code)
}

func (s *InputSystem) isCodeJustReleased(id int, code InputCode) bool {
	if s.justRelFn != nil {
		return s.justRelFn(id, code)
	}
	return isJustReleased(id, code)
}

func isAltOrMetaKey(k ebiten.Key) bool {
	switch k {
	case ebiten.KeyAlt, ebiten.KeyAltLeft, ebiten.KeyAltRight,
		ebiten.KeyMeta, ebiten.KeyMetaLeft, ebiten.KeyMetaRight:
		return true
	}
	return false
}

func clearInputComponentState(inp *InputComponent) {
	ensureInputStateMaps(inp)
	for action := range inp.JustPressed {
		inp.JustPressed[action] = false
	}
	for action := range inp.Pressed {
		inp.Pressed[action] = false
	}
	for action := range inp.JustReleased {
		inp.JustReleased[action] = false
	}
	inp.MouseWheelX = 0
	inp.MouseWheelY = 0
}

func ensureInputStateMaps(inp *InputComponent) {
	if inp.JustPressed == nil {
		inp.JustPressed = make(map[Action]bool, len(inp.Bindings))
	}
	if inp.Pressed == nil {
		inp.Pressed = make(map[Action]bool, len(inp.Bindings))
	}
	if inp.JustReleased == nil {
		inp.JustReleased = make(map[Action]bool, len(inp.Bindings))
	}
}
