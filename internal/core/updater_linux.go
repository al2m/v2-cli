//go:build linux

package core

func validateAppBinary(data []byte) error {
	return validateBinaryForOS("linux", data)
}
