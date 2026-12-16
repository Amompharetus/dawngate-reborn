//go:build !windows

package launcher

func protectLocalBytes(plain []byte) ([]byte, error) {
	out := make([]byte, len(plain))
	copy(out, plain)
	return out, nil
}

func unprotectLocalBytes(enc []byte) ([]byte, error) {
	out := make([]byte, len(enc))
	copy(out, enc)
	return out, nil
}
