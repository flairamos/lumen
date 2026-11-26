//go:build !windows

package conpty

// Session is a pseudo terminal session. On platforms without ConPTY it is
// never created because Start always fails with ErrUnsupported.
type Session struct{}

// Start always returns ErrUnsupported on this platform.
func Start(Config) (*Session, error) {
	return nil, ErrUnsupported
}

// Read always returns ErrUnsupported on this platform.
func (s *Session) Read(p []byte) (int, error) {
	return 0, ErrUnsupported
}

// Write always returns ErrUnsupported on this platform.
func (s *Session) Write(p []byte) (int, error) {
	return 0, ErrUnsupported
}

// Resize always returns ErrUnsupported on this platform.
func (s *Session) Resize(cols, rows int) error {
	return ErrUnsupported
}

// Wait always returns ErrUnsupported on this platform.
func (s *Session) Wait() error {
	return ErrUnsupported
}

// Close always returns ErrUnsupported on this platform.
func (s *Session) Close() error {
	return ErrUnsupported
}

// Pid always returns 0 on this platform.
func (s *Session) Pid() int {
	return 0
}
