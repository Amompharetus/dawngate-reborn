package exepatch

import "bytes"

// Sub-millisecond clock accumulator fix for SporeApp::Tick (0x006B1B80).
//
// As shipped, SporeApp::Tick computes elapsedMs = (float)(deltaTicks * msPerTick), advances this->lastQPC (+0x10)
// by the FULL fractional elapsedMs * ticksPerMs, and then truncates elapsedMs to an integer millisecond (dtMs)
// before passing dtMs to SPAppSystem::Update (which drives camera, animations, VFX, and Scaleform UI).
// At framerates above 100 FPS (or non-divisors of 1000 like 60/144/240 FPS), discarding the fractional millisecond
// on every frame causes severe client clock slowdown (-4% at 60/240 FPS, -13.6% at 144 FPS, -100% / frozen above
// 1000 FPS where elapsedMs < 1.0 ms).
//
// Hooking the 40-byte QPC-advance block at 0x006B1BF7..0x006B1C1E into .dgx's clockfix piece computes the exact
// integer dtMs = (int32)trunc((float)elapsedMs) and advances this->lastQPC ONLY by round((double)dtMs * ticksPerMs),
// carrying any sub-millisecond remainder into the next frame. Frames with elapsedMs < 1.0 ms pass dtMs = 0 and leave
// lastQPC untouched so fractional ticks accumulate with zero drift.
const (
	clockFixSite   = 0x006B1BF7 // fild qword ptr [esp+0x10] ... adc dword ptr [esi+0x14], eax (40 bytes)
	clockFixResume = 0x006B1C1F // call 0x00A6F8C0 (next instruction after QPC advance)
)

var clockFixOrig = mustHex(
	"df6c2410" + // fild qword ptr [esp+0x10]
		"d84e18" + // fmul dword ptr [esi+0x18]
		"d954240c" + // fst dword ptr [esp+0x0c]
		"d84e1c" + // fmul dword ptr [esi+0x1c]
		"d95c2408" + // fstp dword ptr [esp+0x08]
		"d9442408" + // fld dword ptr [esp+0x08]
		"df7c2410" + // fistp qword ptr [esp+0x10]
		"8b542410" + // mov edx, dword ptr [esp+0x10]
		"015610" + // add dword ptr [esi+0x10], edx
		"8b442414" + // mov eax, dword ptr [esp+0x14]
		"114614") // adc dword ptr [esi+0x14], eax

// clockFixCode builds .dgx's clockfix piece: carries sub-millisecond QPC remainders across frames.
func clockFixCode() []byte {
	va, _, _ := dgxPieceAt("clockfix")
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

	// Guard deltaTicks <= 0 (signed 64-bit at [esp+0x10..0x17])
	emit("8b442414") // mov eax, dword ptr [esp+0x14] ; high32
	emit("85c0")     // test eax, eax
	emit("78")       // js zero_dt
	jNeg := len(c)
	c = append(c, 0)
	emit("0b442410") // or eax, dword ptr [esp+0x10]
	emit("74")       // jz zero_dt
	jZero := len(c)
	c = append(c, 0)

	// elapsedMs = (float)((double)deltaTicks * [esi+0x18])
	emit("df6c2410") // fild qword ptr [esp+0x10]
	emit("d84e18")   // fmul dword ptr [esi+0x18]
	emit("d95c240c") // fstp dword ptr [esp+0x0c] ; x87 stack empty

	// eax = (int32)trunc((float)elapsedMs)
	emit("f30f2c44240c") // cvttss2si eax, dword ptr [esp+0x0c]
	emit("85c0")         // test eax, eax
	emit("74")           // jz zero_dt (elapsedMs < 1.0 ms -> keep lastQPC untouched)
	jSubMs := len(c)
	c = append(c, 0)
	emit("78") // js overflow_dt (elapsedMs >= 2^31 ms -> resync lastQPC)
	jOvf := len(c)
	c = append(c, 0)

	// Normal frame (dtMs >= 1): advance lastQPC ONLY by round((double)dtMs * [esi+0x1c])
	emit("89442408") // mov dword ptr [esp+0x08], eax
	emit("db442408") // fild dword ptr [esp+0x08]
	emit("d84e1c")   // fmul dword ptr [esi+0x1c]
	emit("df7c2410") // fistp qword ptr [esp+0x10]
	emit("8b542410") // mov edx, dword ptr [esp+0x10]
	emit("015610")   // add dword ptr [esi+0x10], edx
	emit("8b442414") // mov eax, dword ptr [esp+0x14]
	emit("114614")   // adc dword ptr [esi+0x14], eax
	to("e9", clockFixResume)

	// overflow_dt: resync lastQPC += deltaTicks and pass dtMs = 0
	ovfOff := len(c)
	c[jOvf] = byte(ovfOff - (jOvf + 1))
	emit("8b542410") // mov edx, dword ptr [esp+0x10]
	emit("015610")   // add dword ptr [esi+0x10], edx
	emit("8b442414") // mov eax, dword ptr [esp+0x14]
	emit("114614")   // adc dword ptr [esi+0x14], eax

	// zero_dt: [esp+0x0c] = 0.0f
	zeroOff := len(c)
	c[jNeg] = byte(zeroOff - (jNeg + 1))
	c[jZero] = byte(zeroOff - (jZero + 1))
	c[jSubMs] = byte(zeroOff - (jSubMs + 1))
	emit("c744240c00000000") // mov dword ptr [esp+0x0c], 0
	to("e9", clockFixResume)
	return c
}

func clockFixSites() []dragGrabSite {
	va, _, _ := dgxPieceAt("clockfix")
	jmpSite := append(append([]byte{0xE9}, le32(va-(clockFixSite+5))...), bytes.Repeat([]byte{0x90}, len(clockFixOrig)-5)...)
	return []dragGrabSite{
		{clockFixSite, clockFixOrig, jmpSite},
	}
}

// describeClockFix is Description["clockfix"]: "on", "as-shipped" or "unknown".
func describeClockFix(img *peImage, dgx string) string {
	orig, patched := true, dgx == "on"
	for _, s := range clockFixSites() {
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
		va, _, _ := dgxPieceAt("clockfix")
		want := clockFixCode()
		if got, err := img.bytesAt(va, len(want)); err == nil && bytes.Equal(got, want) {
			return "on"
		}
	}
	return "unknown"
}
