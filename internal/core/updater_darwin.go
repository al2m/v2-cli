//go:build darwin

package core

func validateAppBinary(data []byte) error {
	return validateBinaryForOS("darwin", data)
}
