package exepatch

import "bytes"

// Fix keyboard arrow-key camera pan speed to match mouse edge-scroll speed at all framerates.
//
// In Dawngate.exe:
//   - Mouse edge-scroll (GameplayControls_UpdateEdgeAndDragScroll @ 0x00697D80):
//       frameScale = GetFrameDeltaSeconds(0x008F93A0) * 60.0 ([0x011BF878])
//       edgeSpeed  = GetEdgeScrollSpeed(0x006A4C00)
//       pan        = edgeSpeed * frameScale
//   - Keyboard camera pan (0x006A3E55 -> 0x0066BB70):
//       0x006A3E55: call 0x006A4C00   ; e8 a6 0d 00 00  -> st(0) = edgeSpeed (NO dt*60 scaling!)
//       0x006A3E5A: push ecx
//       0x006A3E5B: fstp dword ptr [esp]
//       0x006A3E5E: call 0x0066BB70   ; adds raw st(0) per frame to SPGearsCamera::AddTranslateInput!
//
// Because keyboard pan forgot the (dt * 60.0) factor, at 144 FPS it moved 2.4x faster and at
// 240 FPS 4.0x faster than mouse edge-scroll. Redirecting the call at 0x006A3E55 to .dgx's
// keycam cave computes edgeSpeed * (dt * 60.0), matching mouse edge-scroll identically at every FPS.
const (
	keyCamSite        = 0x006A3E55 // call 0x006A4C00 (5 bytes: e8 a6 0d 00 00)
	keyCamGetSpeed    = 0x006A4C00 // float __cdecl GetEdgeScrollSpeed() -> st(0)
	keyCamGetDeltaSec = 0x008F93A0 // float __cdecl GetFrameDeltaSeconds() -> st(0)
	keyCamFloat60VA   = 0x011BF878 // float 60.0f constant used by UpdateEdgeAndDragScroll
)

var keyCamSiteOrig = mustHex("e8a60d0000") // call 0x006A4C00

func keyCamCode() []byte {
	va, room, _ := dgxPieceAt("keycam")
	var c []byte
	emit := func(h string, tail ...[]byte) {
		c = append(c, mustHex(h)...)
		for _, t := range tail {
			c = append(c, t...)
		}
	}
	to := func(op string, target uint32) {
		emit(op)
		c = append(c, le32(target-(va+uint32(len(c))+4))...)
	}

	to("e8", keyCamGetSpeed)                 // call 0x006A4C00          ; st(0) = edgeSpeed
	to("e8", keyCamGetDeltaSec)              // call 0x008F93A0          ; st(0) = dt, st(1) = edgeSpeed
	emit("d80d", le32(keyCamFloat60VA))      // fmul dword ptr [0x11BF878] ; st(0) = dt * 60.0
	emit("dec9")                             // fmulp st(1), st(0)       ; st(0) = edgeSpeed * dt * 60.0
	emit("c3")                               // ret

	if uint32(len(c)) > room {
		panic("keycam: cave exceeds .dgx room")
	}
	return c
}

func keyCamSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("keycam")
	call := append([]byte{0xE8}, le32(va-(keyCamSite+5))...)
	return []dragGrabSite{
		{keyCamSite, keyCamSiteOrig, call},
	}
}

// describeKeyCam is Description["keycam"]: "on", "as-shipped" or "unknown".
func describeKeyCam(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range keyCamSites() {
		got, err := img.bytesAt(s.va, len(s.orig))
		if err != nil {
			return "unknown"
		}
		orig = orig && bytes.Equal(got, s.orig)
		patched = patched && bytes.Equal(got, s.new)
	}
	if orig {
		return "as-shipped"
	}
	if patched {
		va, _, _ := dgxPieceAt("keycam")
		want := keyCamCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}
