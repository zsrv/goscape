package req

import (
	"errors"
	"io"
	"testing"
)

// FuzzGameLogin: whatever somebody sends as a login block, reading it ends
// with an error or a login, or with the end of the data, which the connection
// recovers from.
func FuzzGameLogin(f *testing.F) {
	f.Add([]byte{16, 40, 255, 1, 35, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		defer func() {
			if r := recover(); r != nil {
				if err, ok := r.(error); ok && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
					return
				}
				panic(r)
			}
		}()
		if len(b) > 2 { // most of what is tried has the right opcode and length
			b = append([]byte{16, byte(len(b) - 2)}, b[2:]...)
		}
		var login GameLogin
		_ = login.UnmarshalBinary(b)
	})
}
