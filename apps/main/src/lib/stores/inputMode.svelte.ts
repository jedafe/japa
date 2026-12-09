// Session-wide input-modality detection.
//
// Hover-driven enhancements (entity hover cards) must never activate in
// touch-driven sessions: the card can open mid-gesture or cover the
// trigger, and the tap the user intended is swallowed. Media queries
// alone cannot gate this — Samsung/OnePlus devices report a phantom
// virtual mouse (Chromium issue 41445959, unfixed), iPadOS deliberately
// reports `hover: hover` + `pointer: fine` for "desktop-class browsing",
// so `(hover: hover) and (pointer: fine)` matches on millions of
// touch-primary devices.
//
// Real finger input always fires touch events regardless of how the
// device misreports its primary pointer, so the first genuine touch is a
// reliable signal. Once seen, the session is treated as touch-driven and
// hover-only upgrades stay off. Hybrid-device users who touch the screen
// lose the hover enhancement even when they later use a mouse — an
// accepted trade-off: a missing enhancement is benign, a swallowed tap
// is not.
//
// The flip is deferred until shortly after the gesture ends: reverting
// upgraded chips mid-tap would swap the pressed element out from under
// the finger before the click dispatches, and browsers may drop the
// click entirely. 150ms after `touchend` the tap's click has long been
// dispatched, so the DOM change can never eat it.
let touchUsed = $state(false);

if (typeof window !== 'undefined') {
	let flipTimer: ReturnType<typeof setTimeout> | null = null;
	const scheduleFlip = () => {
		if (touchUsed || flipTimer !== null) return;
		flipTimer = setTimeout(() => {
			flipTimer = null;
			touchUsed = true;
		}, 150);
	};
	const onPointerUp = (e: PointerEvent) => {
		if (e.pointerType === 'touch') scheduleFlip();
	};
	// touchend is redundant with pointerup on modern browsers but is kept
	// as a fallback for engines with partial pointer-event support.
	const onTouchEnd = () => scheduleFlip();
	window.addEventListener('pointerup', onPointerUp, { capture: true, passive: true });
	window.addEventListener('touchend', onTouchEnd, { capture: true, passive: true });
	// Gestures cancelled by the browser (scroll takeover, interruption)
	// never produce touchend — flip on touchcancel too so the session
	// still degrades to touch mode.
	window.addEventListener('touchcancel', onTouchEnd, { capture: true, passive: true });
}

/** True once any real touch input has been observed this session. */
export function touchSessionActive(): boolean {
	return touchUsed;
}
