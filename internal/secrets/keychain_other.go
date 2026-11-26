//go:build !darwin

package secrets

// Default returns this platform's store. Only macOS has one so far; elsewhere secrets cannot be stored
// and Tiimi says so rather than keeping them in a file.
func Default() Store {
	return Unsupported("this build supports the macOS Keychain only; Windows Credential Manager and the Linux Secret Service are not built yet")
}
